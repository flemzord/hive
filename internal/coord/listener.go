package coord

import (
	"cmp"
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// Listen maintains one dedicated PostgreSQL connection for notification hints.
// The durable entries, rather than the hints, decide every delivery.
func (s *Store) Listen(ctx context.Context) {
	for ctx.Err() == nil {
		s.listenOnce(ctx)
		timer := time.NewTimer(time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

func (s *Store) listenOnce(ctx context.Context) {
	conn, err := s.Pool.Acquire(ctx)
	if err != nil {
		return
	}
	defer func() {
		// A connection with an outstanding LISTEN must not be used by other
		// pool clients. Close it rather than attempting to drain notifications.
		raw := conn.Hijack()
		stop, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer cancel()
		_ = raw.Close(stop)
	}()
	if _, err := conn.Exec(ctx, "LISTEN coord_wake"); err != nil {
		return
	}
	s.wakeMu.Lock()
	s.listenError = make(chan struct{})
	s.wakeMu.Unlock()
	defer func() {
		s.wakeMu.Lock()
		close(s.listenError)
		s.listenError = nil
		s.wakeMu.Unlock()
	}()
	for ctx.Err() == nil {
		notification, err := conn.Conn().WaitForNotification(ctx)
		if err != nil {
			return
		}
		s.wakeMu.Lock()
		for wake := range s.wake[notification.Payload] {
			select {
			case wake <- struct{}{}:
			default:
			}
		}
		s.wakeMu.Unlock()
	}
}

func (s *Store) subscribe(space string) (<-chan struct{}, <-chan struct{}, func(), error) {
	s.wakeMu.Lock()
	defer s.wakeMu.Unlock()
	if s.listenError == nil {
		return nil, nil, nil, ErrUnavailable
	}
	if s.waiting >= cmp.Or(s.WaitCapacity, 128) {
		return nil, nil, nil, ErrWaitCapacity
	}
	if s.wake == nil {
		s.wake = make(map[string]map[chan struct{}]struct{})
	}
	if s.wake[space] == nil {
		s.wake[space] = make(map[chan struct{}]struct{})
	}
	wake := make(chan struct{}, 1)
	s.wake[space][wake] = struct{}{}
	s.waiting++
	return wake, s.listenError, func() {
		s.wakeMu.Lock()
		defer s.wakeMu.Unlock()
		delete(s.wake[space], wake)
		if len(s.wake[space]) == 0 {
			delete(s.wake, space)
		}
		s.waiting--
	}, nil
}

// WaitStatus reports whether notification delivery is available and the number
// of authorized requests that entered a wait. These are aggregate diagnostics.
func (s *Store) WaitStatus() (listening bool, active int) {
	s.wakeMu.Lock()
	defer s.wakeMu.Unlock()
	return s.listenError != nil, s.activeWaits
}

func (s *Store) activeWait(delta int) {
	s.wakeMu.Lock()
	defer s.wakeMu.Unlock()
	s.activeWaits += delta
}

type waitResult[T any] struct {
	out   T
	scope scope
	ready bool
}

func waitFor[T any](ctx context.Context, s *Store, a Actor, thread string, deadline time.Time,
	use func(pgx.Tx, scope, bool) (waitResult[T], error)) (T, error) {
	var zero T
	var initialRevision *int64
	read := func(final bool) (waitResult[T], error) {
		return transact(ctx, s, func(tx pgx.Tx) (waitResult[T], error) {
			access, err := threadScope(ctx, tx, a, thread, false)
			if err != nil {
				if initialRevision != nil && (errors.Is(err, ErrAuthentication) || errors.Is(err, ErrNotFound)) {
					return waitResult[T]{}, ErrAccessRevoked
				}
				return waitResult[T]{}, err
			}
			// Compare before reading or issuing data, while the shared space
			// lock still prevents concurrent membership changes.
			if initialRevision != nil && *initialRevision != access.readRevocationRevision {
				return waitResult[T]{}, ErrAccessRevoked
			}
			result, err := use(tx, access, final)
			result.scope = access
			return result, err
		})
	}
	if !time.Now().Before(deadline) {
		v, err := read(true)
		return v.out, err
	}
	var space string
	if err := s.Pool.QueryRow(ctx, "SELECT space_id FROM threads WHERE thread_id=$1", thread).Scan(&space); err != nil {
		return zero, notFound(err)
	}
	wake, lost, cancel, err := s.subscribe(space)
	if err != nil {
		// Reading immediately still succeeds when a result is already available.
		// Authorization is evaluated before revealing listener availability.
		first, readErr := read(false)
		if readErr != nil {
			return zero, readErr
		}
		if first.ready {
			return first.out, nil
		}
		return zero, err
	}
	defer cancel()
	defer func() {
		if initialRevision != nil {
			s.activeWait(-1)
		}
	}()
	for {
		final := !time.Now().Before(deadline)
		v, err := read(final)
		if err != nil {
			return zero, err
		}
		if v.ready || final {
			return v.out, nil
		}
		if initialRevision == nil {
			initialRevision = new(v.scope.readRevocationRevision)
			s.activeWait(1)
		}
		next := deadline
		if v.scope.expires != nil && v.scope.expires.Before(next) {
			next = *v.scope.expires
		}
		timer := time.NewTimer(time.Until(next))
		select {
		case <-ctx.Done():
			timer.Stop()
			return zero, ctx.Err()
		case <-lost:
			timer.Stop()
			return zero, ErrUnavailable
		case <-wake:
			timer.Stop()
		case <-timer.C:
		}
	}
}
