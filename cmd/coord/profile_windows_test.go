package main

import (
	"crypto/rand"
	"errors"
	"testing"

	"github.com/danieljoos/wincred"
	"golang.org/x/sys/windows"
)

func nativeProfileFixture(t *testing.T) profileStore {
	t.Helper()
	p := nativeProfileLockFixture(t).(windowsProfile)
	t.Cleanup(func() {
		credential, err := wincred.GetGenericCredential(p.target())
		switch {
		case errors.Is(err, windows.ERROR_NOT_FOUND), errors.Is(err, windows.ERROR_NO_SUCH_LOGON_SESSION):
			return
		case err != nil:
			t.Errorf("read credential for cleanup: %v", err)
		default:
			if err := credential.Delete(); err != nil {
				t.Errorf("delete fixture credential: %v", err)
			}
		}
	})
	return p
}

func nativeProfileLockFixture(t *testing.T) profileStore {
	t.Helper()
	p, err := openProfile("", rand.Text())
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func requireNativeProfile(t *testing.T, err error) {
	t.Helper()
	if errors.Is(err, windows.ERROR_NO_SUCH_LOGON_SESSION) {
		t.Skip("Credential Manager requires a local user logon session")
	}
	if err != nil {
		t.Fatal(err)
	}
}
