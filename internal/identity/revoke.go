package identity

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/formancehq/slack-agent/internal/storage"
)

func (s *Service) Grants(ctx context.Context, principal Principal) (_ []Grant, err error) {
	if !human(principal) {
		return nil, ErrUnauthenticated
	}
	ctx, cancel := context.WithTimeout(ctx, storage.OperationTimeout)
	defer cancel()
	tx, err := s.beginStorage(ctx)
	if err != nil {
		return nil, err
	}
	defer s.finishStorage(ctx, tx, time.Now(), &err)
	now := time.Now()
	if err := currentSession(ctx, tx, now, principal); err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT g.grant_id,a.display_name,
		CASE WHEN m.can_read THEN s.name ELSE 'Espace inaccessible' END,g.expires_at FROM grants g
		JOIN agents a USING(agent_id) JOIN spaces s USING(space_id)
		LEFT JOIN memberships m ON m.space_id=g.space_id AND m.person_id=g.person_id
		WHERE g.person_id=?1 AND g.revoked_at IS NULL AND g.expires_at>?2
		ORDER BY g.expires_at DESC,g.grant_id LIMIT 100`, principal.PersonID, now.UnixMicro())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	grants := []Grant{}
	for rows.Next() {
		var grant Grant
		var expiry int64
		if err := rows.Scan(&grant.GrantID, &grant.AgentName, &grant.SpaceName, &expiry); err != nil {
			return nil, err
		}
		grant.ExpiresAt = time.UnixMicro(expiry).UTC()
		grants = append(grants, grant)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := audit(ctx, tx, now, principal.PersonID, "", "", "grant_list"); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return grants, nil
}

func (s *Service) Revoke(ctx context.Context, principal Principal, grantID string) (err error) {
	if !human(principal) {
		return ErrUnauthenticated
	}
	ctx, cancel := context.WithTimeout(ctx, storage.OperationTimeout)
	defer cancel()
	tx, err := s.beginStorage(ctx)
	if err != nil {
		return err
	}
	started := time.Now()
	var wakeSpace string
	defer func() {
		s.finishStorage(ctx, tx, started, &err)
		if wakeSpace != "" && s.wake != nil {
			s.wake(wakeSpace)
		}
	}()
	now := time.Now()
	var space, agentID string
	err = tx.QueryRowContext(ctx, "SELECT space_id,agent_id FROM grants WHERE grant_id=?1 AND person_id=?2", grantID, principal.PersonID).Scan(&space, &agentID)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if err := currentSession(ctx, tx, now, principal); err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, "UPDATE grants SET revoked_at=?2 WHERE grant_id=?1 AND revoked_at IS NULL", grantID, now.UnixMicro())
	if err != nil {
		return err
	}
	revised, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if revised == 1 {
		if err := audit(ctx, tx, now, principal.PersonID, agentID, space, "grant_revoke"); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if revised == 1 {
		wakeSpace = space
	}
	return nil
}
