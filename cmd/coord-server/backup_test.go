package main

import (
	"crypto/sha256"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

func TestSQLiteBackupPreservesVerifiedSnapshot(t *testing.T) {
	sourcePath := filepath.Join(privateTestDirectory(t, t.TempDir()), "live.sqlite")
	source, err := sql.Open("sqlite", sourcePath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = source.Close() })
	source.SetMaxOpenConns(1)
	if _, err := source.ExecContext(t.Context(), `
		PRAGMA journal_mode=WAL;
		PRAGMA synchronous=FULL;
		PRAGMA foreign_keys=ON;
		PRAGMA wal_autocheckpoint=0;
	`); err != nil {
		t.Fatal(err)
	}
	if err := migrate(t.Context(), source); err != nil {
		t.Fatal(err)
	}
	if _, err := source.ExecContext(t.Context(), `
		INSERT INTO people VALUES ('person','issuer','subject','Alice');
		INSERT INTO spaces VALUES ('space','Fixture');
		INSERT INTO threads VALUES ('thread','space','Fixture',0,1);
		INSERT INTO entries(entry_id,thread_id,seq,accepted_at,kind,person_id,payload)
		VALUES ('committed','thread',1,0,'hypothesis','person','{}');
	`); err != nil {
		t.Fatal(err)
	}

	// Hold a write transaction open while the backup copies the committed WAL.
	writer, err := source.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Rollback()
	if _, err := writer.ExecContext(t.Context(), `INSERT INTO entries(entry_id,thread_id,seq,accepted_at,kind,person_id,payload) VALUES ('uncommitted','thread',2,0,'hypothesis','person','{}')`); err != nil {
		t.Fatal(err)
	}
	directory := privateTestDirectory(t, t.TempDir())
	if err := backupSQLite(t.Context(), sourcePath, directory); err != nil {
		t.Fatalf("committed WAL should be backed up while a write is open: %v", err)
	}
	if err := writer.Rollback(); err != nil {
		t.Fatal(err)
	}
	files, err := filepath.Glob(filepath.Join(directory, "coord-*", "coord.sqlite"))
	if err != nil || len(files) != 1 {
		t.Fatalf("want one published backup, got %v (%v)", files, err)
	}
	snapshotPath := files[0]
	if _, err := os.Stat(filepath.Join(filepath.Dir(snapshotPath), ".coord-staging")); !os.IsNotExist(err) {
		t.Fatalf("published snapshot still has a staging marker: %v", err)
	}
	if err := validatePrivateFile(snapshotPath); err != nil {
		t.Fatalf("snapshot is not private: %v", err)
	}
	snapshot, err := sql.Open("sqlite", snapshotPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = snapshot.Close() })
	var entry string
	if err := snapshot.QueryRowContext(t.Context(), "SELECT entry_id FROM entries GROUP BY thread_id HAVING COUNT(*)=1").Scan(&entry); err != nil || entry != "committed" {
		t.Fatalf("snapshot entry = %q, err = %v", entry, err)
	}
	if err := snapshot.Close(); err != nil {
		t.Fatal(err)
	}
	snapshotBytes, err := os.ReadFile(snapshotPath)
	if err != nil {
		t.Fatal(err)
	}
	checksum, err := os.ReadFile(snapshotPath + ".sha256")
	if err != nil {
		t.Fatal(err)
	}
	if want := fmt.Sprintf("%x  coord.sqlite\n", sha256.Sum256(snapshotBytes)); string(checksum) != want {
		t.Fatalf("checksum file = %q, want %q", checksum, want)
	}

	// Model an inconsistent source. The foreign key check must prevent publication.
	if _, err := source.ExecContext(t.Context(), `PRAGMA foreign_keys=OFF; INSERT INTO entries(entry_id,thread_id,seq,accepted_at,kind,person_id,payload) VALUES ('orphan','missing',2,0,'hypothesis','person','{}');`); err != nil {
		t.Fatal(err)
	}
	if err := backupSQLite(t.Context(), sourcePath, directory); err == nil {
		t.Fatal("snapshot with a foreign key violation was accepted")
	}
	if _, err := source.ExecContext(t.Context(), `
		DELETE FROM entries WHERE entry_id='orphan';
		UPDATE coord_migrations SET name='unknown';
	`); err != nil {
		t.Fatal(err)
	}
	if err := backupSQLite(t.Context(), sourcePath, directory); err == nil {
		t.Fatal("snapshot without initial migration marker was accepted")
	}
	remaining, err := filepath.Glob(filepath.Join(directory, "coord-*", "coord.sqlite"))
	if err != nil || len(remaining) != 1 || remaining[0] != snapshotPath {
		t.Fatalf("want previous verified snapshot only, got %v (%v)", remaining, err)
	}
}

func TestBackupCommandRunsBesideTheLiveDatabase(t *testing.T) {
	dbDir := privateTestDirectory(t, t.TempDir())
	backupDir := privateTestDirectory(t, t.TempDir())
	sourcePath := filepath.Join(dbDir, "data #%.sqlite")
	db, release, err := openDatabase(sourcePath, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(release)
	if err := migrate(t.Context(), db); err != nil {
		t.Fatal(err)
	}

	configPath := filepath.Join(t.TempDir(), "backup.toml")
	config := fmt.Sprintf("database_path = %q\nbackup_directory = %q\n", sourcePath, backupDir) +
		issuerConfig + "public_url = \"https://coord.example\"\n"
	if err := os.WriteFile(configPath, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}

	// A simultaneous backup is refused, while the SQLite writer can stay open.
	lock, err := openBackupLock(filepath.Join(backupDir, ".backup.lock"))
	if err != nil {
		t.Fatal(err)
	}
	backupErr := start("backup", configPath)
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
	if backupErr == nil || !strings.Contains(backupErr.Error(), "verrou exclusif") {
		t.Fatalf("concurrent backup must respect the backup lock, got %v", backupErr)
	}
	if err := start("backup", configPath); err != nil {
		t.Fatalf("backup beside a live database: %v", err)
	}
	files, err := filepath.Glob(filepath.Join(backupDir, "coord-*", "coord.sqlite.sha256"))
	if err != nil || len(files) != 1 {
		t.Fatalf("want exactly one verified backup, got %v (%v)", files, err)
	}
}
