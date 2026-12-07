package main

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var migrations embed.FS

func migrate(ctx context.Context, pool *pgxpool.Pool) error {
	names, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SET LOCAL lock_timeout = '10s'"); err != nil {
			return errors.New("configuration de la migration impossible")
		}
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(507011553)"); err != nil {
			return errors.New("verrou de migration indisponible")
		}
		var fsync, commit, standby string
		if err := tx.QueryRow(ctx, `SELECT current_setting('fsync'), current_setting('synchronous_commit'),
			pg_is_in_recovery()::text`).Scan(&fsync, &commit, &standby); err != nil ||
			fsync != "on" || commit != "on" || standby != "false" {
			return errors.New("PostgreSQL doit être primaire avec fsync et synchronous_commit activés")
		}
		if _, err := tx.Exec(ctx, `CREATE TABLE IF NOT EXISTS coord_migrations (
			name text PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT clock_timestamp())`); err != nil {
			return errors.New("registre des migrations indisponible")
		}
		for _, name := range names {
			var applied bool
			if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM coord_migrations WHERE name=$1)", name).Scan(&applied); err != nil {
				return errors.New("lecture du registre des migrations impossible")
			}
			if applied {
				continue
			}
			sql, err := migrations.ReadFile(name)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, string(sql)); err != nil {
				return fmt.Errorf("échec de %s, vérifier la compatibilité puis relancer", name)
			}
			if _, err := tx.Exec(ctx, "INSERT INTO coord_migrations(name) VALUES($1)", name); err != nil {
				return errors.New("confirmation de la migration impossible")
			}
		}
		return nil
	})
}
