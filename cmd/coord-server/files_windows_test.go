package main

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

func privateTestDirectory(t *testing.T, path string) string {
	t.Helper()
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	setTestDACL(t, path, "D:P(A;OICI;FA;;;"+user.User.Sid.String()+")(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)")
	return path
}

func setTestDACL(t *testing.T, path, sddl string) {
	t.Helper()
	descriptor, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		t.Fatal(err)
	}
	acl, _, err := descriptor.DACL()
	if err != nil {
		t.Fatal(err)
	}
	err = windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil)
	if err != nil {
		t.Fatal(err)
	}
}

func TestWindowsStorageRejectsNonLocalAndAlternateStreamPaths(t *testing.T) {
	for _, path := range []string{
		`\\localhost\share\coord.sqlite`,
		`\\?\UNC\localhost\share\coord.sqlite`,
		filepath.Join(t.TempDir(), "coord.sqlite:alternate"),
	} {
		if localStoragePath(path) {
			t.Errorf("non-local or alternate stream path accepted: %q", path)
		}
	}
}

func TestWindowsStorageRejectsNonPrivateDACL(t *testing.T) {
	dir := privateTestDirectory(t, t.TempDir())
	path := filepath.Join(dir, "coord.sqlite")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := validatePrivateFile(path); err != nil {
		t.Fatalf("created file did not inherit private permissions: %v", err)
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	setTestDACL(t, path, "D:P(A;;FA;;;"+user.User.Sid.String()+")(A;;FR;;;WD)")
	if err := validatePrivateFile(path); err == nil {
		t.Fatal("SQLite file with public read access was accepted")
	}
	setTestDACL(t, dir, "D:P(A;OICI;FA;;;"+user.User.Sid.String()+")(A;OICI;FR;;;WD)")
	if opened, err := openPrivateDirectory(dir); err == nil {
		_ = opened.Close()
		t.Fatal("directory with public inherited read access was accepted")
	}
}
