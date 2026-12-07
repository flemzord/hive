package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestDarwinStorageRejectsExtendedACLWithoutGroupModeBits(t *testing.T) {
	dir := privateTestDirectory(t, t.TempDir())
	path := filepath.Join(dir, "coord.sqlite")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := validatePrivateFile(path); err != nil {
		t.Fatalf("private file without extended ACL must be accepted: %v", err)
	}
	setACL := func(path, entry string, mode os.FileMode) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "/bin/chmod", "+a", entry, path)
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("could not create fixture ACL: %v (%s)", err, output)
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != mode {
			t.Fatalf("extended ACL unexpectedly changed Unix mode: %v", info.Mode().Perm())
		}
	}
	setACL(path, "everyone allow read", 0o600)
	if err := validatePrivateFile(path); err == nil {
		t.Fatal("SQLite file with extended public read access was accepted")
	}
	setACL(dir, "everyone allow list,search,file_inherit,directory_inherit", 0o700)
	if opened, err := openPrivateDirectory(dir); err == nil {
		_ = opened.Close()
		t.Fatal("directory with extended public access and inheritance was accepted")
	}
}
