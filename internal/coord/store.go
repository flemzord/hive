package coord

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"github.com/formancehq/slack-agent/internal/storage"
	"sync"
	"time"
)

type Store struct {
	DB           *sql.DB
	Now          func() time.Time
	Telemetry    *Telemetry
	WaitCapacity int

	wakeMu      sync.Mutex
	wake        map[string]map[chan struct{}]struct{}
	listenError chan struct{}
	waiting     int
	activeWaits int
}

type Actor struct {
	PersonID  string
	AgentID   string
	GrantID   string
	SessionID string
}

type errorCode string

func (e errorCode) Error() string { return string(e) }

const (
	ErrAuthentication      errorCode = "authentication_required"
	ErrInvalidInput        errorCode = "invalid_input"
	ErrInvalidCursor       errorCode = "invalid_cursor"
	ErrInvalidAck          errorCode = "invalid_ack"
	ErrNotFound            errorCode = "not_found"
	ErrWriteForbidden      errorCode = "write_forbidden"
	ErrAccessRevoked       errorCode = "access_revoked"
	ErrTaskUnavailable     errorCode = "task_unavailable"
	ErrReservationLost     errorCode = "reservation_lost"
	ErrReservationExpired  errorCode = "reservation_expired"
	ErrIdempotencyConflict errorCode = "idempotency_conflict"
	ErrWaitCapacity        errorCode = "wait_capacity_reached"
	ErrUnavailable         errorCode = "temporarily_unavailable"
)

func PublicCode(err error) string {
	if code, ok := errors.AsType[errorCode](err); ok {
		return string(code)
	}
	return string(ErrUnavailable)
}

type Page[T any] struct {
	Items []T    `json:"items"`
	Next  string `json:"next,omitempty"`
}

type EntityActor struct {
	PersonID   string `json:"person_id"`
	PersonName string `json:"person_name"`
	AgentID    string `json:"agent_id,omitempty"`
	AgentName  string `json:"agent_name,omitempty"`
}

type Space struct {
	ID              string `json:"space_id"`
	Name            string `json:"name"`
	CanRead         bool   `json:"can_read"`
	CanWrite        bool   `json:"can_write"`
	CanManageAccess bool   `json:"can_manage_access"`
}

type Permissions struct {
	Read         bool `json:"read"`
	Write        bool `json:"write"`
	ManageAccess bool `json:"manage_access"`
}

type Thread struct {
	ID              string    `json:"thread_id"`
	SpaceID         string    `json:"space_id"`
	Title           string    `json:"title"`
	CreatedAt       time.Time `json:"created_at"`
	LastSeq         int64     `json:"last_seq,string"`
	CanWrite        bool      `json:"can_write"`
	CanManageAccess bool      `json:"can_manage_access"`
}

type scope struct {
	id                     string
	permission             Permissions
	expires                *time.Time
	readRevocationRevision int64
}

func newID() string { return rand.Text() }

type transaction struct {
	*sql.Tx
	now       time.Time
	wakeSpace string
}

func transact[T any](ctx context.Context, s *Store, use func(context.Context, *transaction) (T, error)) (result T, err error) {
	ctx, cancel := context.WithTimeout(ctx, storage.OperationTimeout)
	defer cancel()
	acquisition := time.Now()
	dbTx, err := s.DB.BeginTx(ctx, nil)
	s.Telemetry.Storage(ctx, "acquire", time.Since(acquisition), err)
	if err != nil {
		return result, err
	}
	started := time.Now()
	defer func() { s.Telemetry.Storage(ctx, "transaction", time.Since(started), err) }()
	defer dbTx.Rollback()
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	tx := &transaction{Tx: dbTx, now: now().UTC().Truncate(time.Microsecond)}
	result, err = use(ctx, tx)
	if err != nil {
		var zero T
		return zero, err
	}
	if err = tx.Commit(); err != nil {
		var zero T
		return zero, err
	}
	if tx.wakeSpace != "" {
		s.Wake(tx.wakeSpace)
	}
	return result, nil
}

func verifyIdentity(ctx context.Context, tx *transaction, a Actor) (*time.Time, error) {
	if a.PersonID == "" || (a.AgentID == "") != (a.GrantID == "") || (a.AgentID != "" && a.SessionID != "") {
		return nil, ErrAuthentication
	}
	var expires int64
	var err error
	switch {
	case a.GrantID != "":
		err = tx.QueryRowContext(ctx, `SELECT expires_at FROM grants
			WHERE grant_id=?1 AND person_id=?2 AND agent_id=?3 AND revoked_at IS NULL AND expires_at>?4`,
			a.GrantID, a.PersonID, a.AgentID, tx.now.UnixMicro()).Scan(&expires)
	case a.SessionID != "":
		err = tx.QueryRowContext(ctx, `SELECT expires_at FROM sessions
			WHERE session_id=?1 AND person_id=?2 AND expires_at>?3`, a.SessionID, a.PersonID, tx.now.UnixMicro()).Scan(&expires)
	default:
		return nil, nil
	}
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrAuthentication
	}
	if err != nil {
		return nil, err
	}
	return new(time.UnixMicro(expires).UTC()), nil
}

func spaceScope(ctx context.Context, tx *transaction, a Actor, space string, manage bool) (scope, error) {
	var out scope
	if err := tx.QueryRowContext(ctx, "SELECT space_id FROM spaces WHERE space_id=?1", space).Scan(&out.id); err != nil {
		return out, notFound(err)
	}
	expires, err := verifyIdentity(ctx, tx, a)
	if err != nil {
		return out, err
	}
	out.expires = expires
	err = tx.QueryRowContext(ctx, `SELECT can_read,can_write,can_manage_access,read_revocation_revision
		FROM memberships WHERE space_id=?1 AND person_id=?2`, space, a.PersonID).
		Scan(&out.permission.Read, &out.permission.Write, &out.permission.ManageAccess, &out.readRevocationRevision)
	if err != nil {
		return out, notFound(err)
	}
	if a.GrantID != "" {
		var read, write bool
		err = tx.QueryRowContext(ctx, `SELECT can_read,can_write FROM grants WHERE grant_id=?1 AND space_id=?2
			AND revoked_at IS NULL AND expires_at>?3`, a.GrantID, space, tx.now.UnixMicro()).Scan(&read, &write)
		if err != nil {
			return out, notFound(err)
		}
		out.permission.Read = out.permission.Read && read
		out.permission.Write = out.permission.Write && write
		out.permission.ManageAccess = false
	}
	if !out.permission.Read {
		return out, ErrNotFound
	}
	if manage && !out.permission.ManageAccess {
		return out, ErrWriteForbidden
	}
	return out, nil
}

func threadScope(ctx context.Context, tx *transaction, a Actor, thread string, write bool) (scope, error) {
	var space string
	if err := tx.QueryRowContext(ctx, "SELECT space_id FROM threads WHERE thread_id=?1", thread).Scan(&space); err != nil {
		return scope{}, notFound(err)
	}
	perms, err := spaceScope(ctx, tx, a, space, false)
	if err == nil && write && !perms.permission.Write {
		err = ErrWriteForbidden
	}
	return perms, err
}

func notFound(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

func audit(ctx context.Context, tx *transaction, a Actor, space, op string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO access_audit(audit_id,occurred_at,person_id,agent_id,space_id,operation,outcome)
		VALUES(?1,?2,?3,nullif(?4,''),nullif(?5,''),?6,'success')`, newID(), tx.now.UnixMicro(), a.PersonID, a.AgentID, space, op)
	return err
}

type scanner interface {
	Scan(...any) error
}

func collectRows[T any](rows *sql.Rows, scan func(scanner) (T, error)) ([]T, error) {
	defer rows.Close()
	items := make([]T, 0)
	for rows.Next() {
		item, err := scan(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func rowsPage[T any](rows *sql.Rows, limit int, scan func(scanner) (T, error), id func(T) string) (Page[T], error) {
	items, err := collectRows(rows, scan)
	if err != nil {
		return Page[T]{}, err
	}
	out := Page[T]{Items: items}
	if len(items) > limit {
		out.Items = items[:limit]
		out.Next = id(out.Items[limit-1])
	}
	return out, nil
}

func (s *Store) Spaces(ctx context.Context, a Actor, limit int, after string) (Page[Space], error) {
	return transact(ctx, s, func(ctx context.Context, tx *transaction) (Page[Space], error) {
		if _, err := verifyIdentity(ctx, tx, a); err != nil {
			return Page[Space]{}, err
		}
		rows, err := tx.QueryContext(ctx, `SELECT s.space_id,s.name,m.can_write AND coalesce(g.can_write,true),
			m.can_manage_access AND ?4=''
			FROM spaces s JOIN memberships m ON m.space_id=s.space_id
			LEFT JOIN grants g ON g.grant_id=?4 AND g.space_id=s.space_id AND g.revoked_at IS NULL
			  AND g.expires_at>?5
			WHERE m.person_id=?1 AND m.can_read AND s.space_id>?2 AND (?4='' OR g.can_read)
			ORDER BY s.space_id LIMIT ?3`, a.PersonID, after, limit+1, a.GrantID, tx.now.UnixMicro())
		if err != nil {
			return Page[Space]{}, err
		}
		out, err := rowsPage(rows, limit, func(r scanner) (Space, error) {
			v := Space{CanRead: true}
			err := r.Scan(&v.ID, &v.Name, &v.CanWrite, &v.CanManageAccess)
			return v, err
		}, func(v Space) string { return v.ID })
		if err != nil {
			return out, err
		}
		for _, v := range out.Items {
			if err := audit(ctx, tx, a, v.ID, "list_spaces"); err != nil {
				return out, err
			}
		}
		return out, nil
	})
}

func (s *Store) SetMember(ctx context.Context, a Actor, space, person string, p Permissions) (Permissions, error) {
	if p.Write && !p.Read || p.ManageAccess && !p.Read {
		return Permissions{}, ErrInvalidInput
	}
	return transact(ctx, s, func(ctx context.Context, tx *transaction) (Permissions, error) {
		if _, err := spaceScope(ctx, tx, a, space, true); err != nil {
			return Permissions{}, err
		}
		var found string
		if err := tx.QueryRowContext(ctx, "SELECT person_id FROM people WHERE person_id=?1", person).Scan(&found); err != nil {
			return Permissions{}, notFound(err)
		}
		result, err := tx.ExecContext(ctx, `INSERT INTO memberships(space_id,person_id,can_read,can_write,can_manage_access)
			VALUES(?1,?2,?3,?4,?5) ON CONFLICT(space_id,person_id) DO UPDATE SET
			can_read=excluded.can_read,can_write=excluded.can_write,can_manage_access=excluded.can_manage_access,
			read_revocation_revision=memberships.read_revocation_revision +
			  CASE WHEN memberships.can_read AND NOT excluded.can_read THEN 1 ELSE 0 END
			WHERE (memberships.can_read,memberships.can_write,memberships.can_manage_access) IS DISTINCT FROM
			  (excluded.can_read,excluded.can_write,excluded.can_manage_access)`, space, person, p.Read, p.Write, p.ManageAccess)
		if err != nil {
			return Permissions{}, err
		}
		changed, err := result.RowsAffected()
		if err != nil {
			return Permissions{}, err
		}
		if changed == 0 {
			return p, nil
		}
		if err := audit(ctx, tx, a, space, "set_member"); err != nil {
			return Permissions{}, err
		}
		tx.wakeSpace = space
		return p, nil
	})
}

func ensureAgent(a Actor) error {
	if a.AgentID == "" {
		return ErrWriteForbidden
	}
	return nil
}

// scopeKey uses lengths to avoid ambiguities when identifying one operation
// across callers and resources.
func scopeKey(parts ...string) string {
	var result []byte
	for _, v := range parts {
		result = fmt.Appendf(result, "%d:%s", len(v), v)
	}
	return string(result)
}
