package main

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"time"
)

//go:embed migrations/*_sqlite.sql
var migrations embed.FS

const initialMigration = "migrations/001_initial_sqlite.sql"

func requireInitialized(ctx context.Context, db *sql.DB) error {
	var initialized bool
	if err := db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM coord_migrations WHERE name=?1)", initialMigration).Scan(&initialized); err != nil || !initialized {
		return errors.New("base SQLite non initialisée : exécuter init-db ou restaurer une sauvegarde")
	}
	return nil
}

func hasSQLiteSchema(ctx context.Context, db *sql.DB) bool {
	const schema = `SELECT EXISTS(SELECT 1 FROM coord_migrations WHERE name=?1) AND
		(SELECT count(*) FROM sqlite_schema WHERE type='table' AND name IN
		 ('people','agents','spaces','memberships','sessions','grants','device_requests',
		  'access_audit','threads','entries','confirmed_mutations','tasks','mentions','read_positions'))=14`
	var healthy bool
	return db.QueryRowContext(ctx, schema, initialMigration).Scan(&healthy) == nil && healthy
}

func migrate(ctx context.Context, db *sql.DB) error {
	var journal string
	var syncMode, foreignKeys int
	if err := db.QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&journal); err != nil || journal != "wal" {
		return errors.New("SQLite WAL indisponible")
	}
	if err := db.QueryRowContext(ctx, "PRAGMA synchronous").Scan(&syncMode); err != nil || syncMode != 2 {
		return errors.New("SQLite synchronous=FULL indisponible")
	}
	if err := db.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&foreignKeys); err != nil || foreignKeys != 1 {
		return errors.New("SQLite foreign_keys indisponible")
	}
	return applyMigrations(ctx, db, migrations)
}

func applyMigrations(ctx context.Context, db *sql.DB, files fs.FS) error {
	names, err := fs.Glob(files, "migrations/*_sqlite.sql")
	if err != nil || len(names) == 0 {
		return errors.New("migrations SQLite indisponibles")
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return errors.New("transaction de migration indisponible")
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS coord_migrations (
		name TEXT NOT NULL PRIMARY KEY, applied_at INTEGER NOT NULL) STRICT`); err != nil {
		return errors.New("registre des migrations indisponible")
	}
	for _, name := range names {
		var applied bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM coord_migrations WHERE name=?1)", name).Scan(&applied); err != nil {
			return errors.New("lecture du registre des migrations impossible")
		}
		if applied {
			continue
		}
		query, err := fs.ReadFile(files, name)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, string(query)); err != nil {
			return fmt.Errorf("échec de %s, vérifier la compatibilité puis relancer", name)
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO coord_migrations(name,applied_at) VALUES(?1,?2)", name, time.Now().UnixMicro()); err != nil {
			return errors.New("confirmation de la migration impossible")
		}
	}
	if err := tx.Commit(); err != nil {
		return errors.New("validation de la migration SQLite impossible")
	}
	return nil
}
