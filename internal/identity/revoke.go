package identity

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

func (s *Service) Grants(ctx context.Context, principal Principal) ([]Grant, error) {
	if !human(principal) {
		return nil, ErrUnauthenticated
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, ErrUnavailable
	}
	defer tx.Rollback(ctx)
	if err := currentSession(ctx, tx, principal); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `SELECT g.grant_id,a.display_name,
		CASE WHEN m.can_read THEN s.name ELSE 'Espace inaccessible' END,g.expires_at FROM grants g
		JOIN agents a USING(agent_id) JOIN spaces s USING(space_id)
		LEFT JOIN memberships m ON m.space_id=g.space_id AND m.person_id=g.person_id
		WHERE g.person_id=$1 AND g.revoked_at IS NULL AND g.expires_at>clock_timestamp()
		ORDER BY g.expires_at DESC,g.grant_id LIMIT 100`, principal.PersonID)
	if err != nil {
		return nil, ErrUnavailable
	}
	defer rows.Close()
	grants, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Grant, error) {
		var grant Grant
		err := row.Scan(&grant.GrantID, &grant.AgentName, &grant.SpaceName, &grant.ExpiresAt)
		return grant, err
	})
	if err != nil {
		return nil, ErrUnavailable
	}
	if err := audit(ctx, tx, principal.PersonID, "", "", "grant_list"); err != nil {
		return nil, ErrUnavailable
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, ErrUnavailable
	}
	return grants, nil
}

func (s *Service) Revoke(ctx context.Context, principal Principal, grantID string) error {
	if !human(principal) {
		return ErrUnauthenticated
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return ErrUnavailable
	}
	defer tx.Rollback(ctx)
	var space, agentID string
	err = tx.QueryRow(ctx, "SELECT space_id,agent_id FROM grants WHERE grant_id=$1 AND person_id=$2", grantID, principal.PersonID).Scan(&space, &agentID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return ErrUnavailable
	}
	var locked string
	if err := tx.QueryRow(ctx, "SELECT space_id FROM spaces WHERE space_id=$1 FOR UPDATE", space).Scan(&locked); err != nil {
		return ErrUnavailable
	}
	if err := currentSession(ctx, tx, principal); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, "UPDATE grants SET revoked_at=clock_timestamp() WHERE grant_id=$1 AND revoked_at IS NULL", grantID)
	if err != nil {
		return ErrUnavailable
	}
	if tag.RowsAffected() == 1 {
		if err := audit(ctx, tx, principal.PersonID, agentID, space, "grant_revoke"); err != nil {
			return ErrUnavailable
		}
		if _, err := tx.Exec(ctx, "SELECT pg_notify('coord_wake',$1)", space); err != nil {
			return ErrUnavailable
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return ErrUnavailable
	}
	return nil
}
