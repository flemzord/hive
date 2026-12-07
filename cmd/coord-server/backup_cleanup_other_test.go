//go:build darwin || windows

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBackupLeavesInterruptedStagingInPlace(t *testing.T) {
	dir := privateTestDirectory(t, t.TempDir())
	source := filepath.Join(dir, "live.sqlite")
	db, release, err := openDatabase(source, true)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if err := migrate(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	staging := filepath.Join(dir, ".coord-20300102T150405.001122334Z-42")
	if err := os.Mkdir(staging, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(staging, backupStagingMarker), []byte(backupMarkerContent), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := backupSQLite(t.Context(), source, dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(staging, backupStagingMarker)); err != nil {
		t.Fatalf("interrupted staging must be left alone without mount-aware cleanup: %v", err)
	}
}
