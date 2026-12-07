package identity

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

func (s *Service) observeStorage(ctx context.Context, operation string, started time.Time, err error) {
	if s.storageTelemetry != nil {
		s.storageTelemetry(ctx, operation, time.Since(started), err)
	}
}

func (s *Service) beginStorage(ctx context.Context) (*sql.Tx, error) {
	started := time.Now()
	tx, err := s.db.BeginTx(ctx, nil)
	s.observeStorage(ctx, "identity_acquire", started, err)
	if err != nil {
		return nil, ErrUnavailable
	}
	return tx, nil
}

// finishStorage observes the transaction before translating an underlying
// database error. Outcomes of authorization checks and OAuth polling are
// normal results of a database operation.
func (s *Service) finishStorage(ctx context.Context, tx *sql.Tx, started time.Time, result *error) {
	err := tx.Rollback()
	if errors.Is(err, sql.ErrTxDone) {
		err = nil
	}
	switch *result {
	case nil, ErrUnauthenticated, ErrNotFound, ErrAuthorizationPending, ErrSlowDown, ErrExpiredToken, ErrAccessDenied:
	default:
		err = *result
		if errors.Is(err, sql.ErrTxDone) && ctx.Err() != nil {
			err = ctx.Err()
		}
		*result = ErrUnavailable
	}
	s.observeStorage(ctx, "identity_transaction", started, err)
}
