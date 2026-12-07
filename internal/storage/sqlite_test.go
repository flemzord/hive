package storage

import (
	"os"
	"path/filepath"
	"testing"
)

func TestOpenSQLiteFileWithReservedURICharacters(t *testing.T) {
	path := filepath.Join(t.TempDir(), "coord #100%.sqlite")
	db, err := Open(path, true)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(t.Context(), "CREATE TABLE probe (id INTEGER)"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("SQLite did not use the requested path: %v", err)
	}
}
