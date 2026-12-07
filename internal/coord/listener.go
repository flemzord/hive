package coord

import (
	"cmp"
	"context"
	"errors"
	"github.com/formancehq/slack-agent/internal/storage"
	"time"
)

// Listen enables in-process notifications for the lifetime of ctx. Entries
// and permissions are always re-read from SQLite before delivering a result.
func (s *Store) Listen(ctx context.Context) {
	s.wakeMu.Lock()
	if s.listenError != nil {
		s.wakeMu.Unlock()
		return
	}
	stopped := make(chan struct{})
	s.listenError = stopped
	s.wakeMu.Unlock()
	<-ctx.Done()
	s.wakeMu.Lock()
	close(stopped)
	s.listenError = nil
	s.wakeMu.Unlock()
}

// Wake broadcasts a hint after a committed change in the space.
func (s *Store) Wake(space string) {
	s.wakeMu.Lock()
	defer s.wakeMu.Unlock()
	for wake := range s.wake[space] {
		select {
		case wake <- struct{}{}:
		default:
		}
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
	use func(context.Context, *transaction, scope, bool) (waitResult[T], error)) (result T, err error) {
	started := time.Now()
	defer func() {
		outcome := "success"
		if err != nil {
			outcome = PublicCode(err)
		}
		s.Telemetry.recordOperation(ctx, "wakeups", "read", outcome, time.Since(started))
	}()
	var zero T
	var initialRevision *int64
	read := func(final bool) (waitResult[T], error) {
		return transact(ctx, s, func(ctx context.Context, tx *transaction) (waitResult[T], error) {
			access, err := threadScope(ctx, tx, a, thread, false)
			if err != nil {
				if initialRevision != nil && (errors.Is(err, ErrAuthentication) || errors.Is(err, ErrNotFound)) {
					return waitResult[T]{}, ErrAccessRevoked
				}
				return waitResult[T]{}, err
			}
			// Compare before reading or issuing data in the same transaction.
			if initialRevision != nil && *initialRevision != access.readRevocationRevision {
				return waitResult[T]{}, ErrAccessRevoked
			}
			result, err := use(ctx, tx, access, final)
			result.scope = access
			return result, err
		})
	}
	if !time.Now().Before(deadline) {
		v, err := read(true)
		return v.out, err
	}
	var space string
	lookup, cancelLookup := context.WithTimeout(ctx, storage.OperationTimeout)
	err = s.DB.QueryRowContext(lookup, "SELECT space_id FROM threads WHERE thread_id=?1", thread).Scan(&space)
	cancelLookup()
	if err != nil {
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
