package main

import (
	"crypto/rand"
	"path/filepath"
	"testing"

	"github.com/ebitengine/purego"
)

func nativeProfileFixture(t *testing.T) profileStore {
	t.Helper()
	api, err := loadKeychainAPI()
	if err != nil {
		t.Fatal(err)
	}
	security, err := purego.Dlopen("/System/Library/Frameworks/Security.framework/Security", purego.RTLD_LAZY|purego.RTLD_LOCAL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = purego.Dlclose(security) })
	var create func(string, uint32, string, uint8, uintptr, *uintptr) int32
	var remove func(uintptr) int32
	purego.RegisterLibFunc(&create, security, "SecKeychainCreate")
	purego.RegisterLibFunc(&remove, security, "SecKeychainDelete")
	var keychain uintptr
	path := filepath.Join(t.TempDir(), "coord.keychain")
	password := rand.Text()
	if status := create(path, uint32(len(password)), password, 0, 0, &keychain); status != 0 {
		t.Fatalf("create test Keychain: OSStatus %d", status)
	}
	p := darwinProfile{api: api, keychain: keychain, account: rand.Text()}
	t.Cleanup(func() {
		if status := remove(keychain); status != 0 {
			t.Errorf("remove test Keychain: OSStatus %d", status)
		}
		p.close()
	})
	return p
}

func nativeProfileLockFixture(t *testing.T) profileStore {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	return darwinProfile{account: rand.Text()}
}

func requireNativeProfile(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
