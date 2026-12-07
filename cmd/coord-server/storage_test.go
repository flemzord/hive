package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestServeRejectsAnExistingUninitializedFile(t *testing.T) {
	fixture := t.TempDir()
	data, backup := filepath.Join(fixture, "data"), filepath.Join(fixture, "backup")
	for _, dir := range []string{data, backup} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		privateTestDirectory(t, dir)
	}
	path := filepath.Join(data, "coord.sqlite")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	err := serve(t.Context(), config{
		DatabasePath: path, BackupDirectory: backup,
		OIDCIssuer: "https://127.0.0.1:1", OIDCClientID: "test",
		PublicURL: "https://coord.example",
	})
	if err == nil || !strings.Contains(err.Error(), "init-db") {
		t.Fatalf("serve must reject an uninitialized SQLite file: %v", err)
	}
}

func TestDatabaseDirectoryLockIsExclusive(t *testing.T) {
	dir := privateTestDirectory(t, t.TempDir())
	_, release, err := openDatabase(filepath.Join(dir, "first.sqlite"), true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(release)
	if _, secondRelease, err := openDatabase(filepath.Join(dir, "second.sqlite"), true); err == nil {
		secondRelease()
		t.Fatal("two processes could own the same SQLite directory")
	} else if !strings.Contains(err.Error(), "verrou exclusif") {
		t.Fatalf("expected the directory lock to block a second open: %v", err)
	}
}
