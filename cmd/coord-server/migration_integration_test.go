//go:build integration

package main

import (
	"path/filepath"
	"testing"
	"testing/fstest"

	"github.com/formancehq/slack-agent/internal/storage"
)

func TestMigrationsAreDurableAndRepeatable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "coord.sqlite")
	ctx := t.Context()
	db, err := storage.Open(path, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO spaces(space_id, name) VALUES ('keep','Fixture')"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = storage.Open(path, false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// Each checkout now opens a fresh connection, including the writer.
	db.SetMaxIdleConns(0)
	if err := migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM spaces WHERE space_id='keep'").Scan(&count); err != nil || count != 1 {
		t.Fatalf("migration retry failed to preserve the fixture: count=%d, error=%v", count, err)
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO threads(thread_id,space_id,title,created_at) VALUES ('bad','unknown','Fixture',0)"); err == nil {
		t.Fatal("foreign keys were not enforced on a fresh connection")
	}
}

func TestInterruptedMigrationIsRetriedAtomically(t *testing.T) {
	db, err := storage.Open(filepath.Join(t.TempDir(), "coord.sqlite"), true)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := t.Context()
	files := fstest.MapFS{
		"migrations/001_sqlite.sql": {Data: []byte("CREATE TABLE fixture (value INTEGER) STRICT;")},
		"migrations/002_sqlite.sql": {Data: []byte("INSERT INTO missing VALUES(1);")},
	}
	if err := applyMigrations(ctx, db, files); err == nil {
		t.Fatal("invalid migration should fail")
	}
	var tables int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_schema WHERE name IN ('fixture','coord_migrations')").Scan(&tables); err != nil || tables != 0 {
		t.Fatalf("partial migrations survived: count=%d, error=%v", tables, err)
	}
	files["migrations/002_sqlite.sql"].Data = []byte("INSERT INTO fixture VALUES(1);")
	for range 2 {
		if err := applyMigrations(ctx, db, files); err != nil {
			t.Fatal(err)
		}
	}
	var rows int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM fixture").Scan(&rows); err != nil || rows != 1 {
		t.Fatalf("retried migrations produced count=%d, error=%v", rows, err)
	}
}
