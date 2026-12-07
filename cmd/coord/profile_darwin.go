package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/formancehq/slack-agent/internal/fileacl"
)

const (
	keychainService = "com.formance.slack-agent.coord"
	errSecNotFound  = -25300
)

func validateProfileACL(f *os.File) error { return fileacl.RequireEmpty(f) }

// These Security.framework APIs use the default file-based Keychain. A native
// CLI without an application entitlement cannot use the Data Protection Keychain.
type keychainAPI struct {
	copyDefault func(*uintptr) int32
	find        func(uintptr, uint32, string, uint32, string, *uint32, *unsafe.Pointer, *uintptr) int32
	add         func(uintptr, uint32, string, uint32, string, uint32, *byte, *uintptr) int32
	update      func(uintptr, uintptr, uint32, *byte) int32
	freeContent func(uintptr, unsafe.Pointer) int32
	release     func(uintptr)
}

var loadKeychainAPI = sync.OnceValues(func() (keychainAPI, error) {
	const frameworks = "/System/Library/Frameworks/"
	var api keychainAPI
	security, err := purego.Dlopen(frameworks+"Security.framework/Security", purego.RTLD_LAZY|purego.RTLD_LOCAL)
	if err != nil {
		return api, err
	}
	core, err := purego.Dlopen(frameworks+"CoreFoundation.framework/CoreFoundation", purego.RTLD_LAZY|purego.RTLD_LOCAL)
	if err != nil {
		_ = purego.Dlclose(security)
		return api, err
	}
	for _, entry := range []struct {
		handle uintptr
		name   string
		fn     any
	}{
		{security, "SecKeychainCopyDefault", &api.copyDefault},
		{security, "SecKeychainFindGenericPassword", &api.find},
		{security, "SecKeychainAddGenericPassword", &api.add},
		{security, "SecKeychainItemModifyAttributesAndData", &api.update},
		{security, "SecKeychainItemFreeContent", &api.freeContent},
		{core, "CFRelease", &api.release},
	} {
		symbol, err := purego.Dlsym(entry.handle, entry.name)
		if err != nil {
			_ = purego.Dlclose(core)
			_ = purego.Dlclose(security)
			return keychainAPI{}, err
		}
		purego.RegisterFunc(entry.fn, symbol)
	}
	return api, nil
})

type darwinProfile struct {
	api      keychainAPI
	keychain uintptr
	account  string
}

func openProfile(_ string, name string) (profileStore, error) {
	name, err := validatedProfileName(name)
	if err != nil {
		return nil, err
	}
	api, err := loadKeychainAPI()
	if err != nil {
		return nil, err
	}
	var keychain uintptr
	if status := api.copyDefault(&keychain); status != 0 || keychain == 0 {
		return nil, fmt.Errorf("open default Keychain: OSStatus %d", status)
	}
	return darwinProfile{api: api, keychain: keychain, account: fmt.Sprintf("%x", sha256.Sum256([]byte(name)))}, nil
}

func (s darwinProfile) load() (profile, error) {
	var p profile
	var size uint32
	var data unsafe.Pointer
	status := s.api.find(s.keychain, uint32(len(keychainService)), keychainService, uint32(len(s.account)), s.account, &size, &data, nil)
	if status == errSecNotFound {
		return p, nil
	}
	if status != 0 {
		return p, fmt.Errorf("read Keychain profile: OSStatus %d", status)
	}
	defer s.api.freeContent(0, data)
	if data == nil || size > requestLimit {
		return p, fmt.Errorf("invalid Keychain profile size: %d", size)
	}
	err := json.Unmarshal(unsafe.Slice((*byte)(data), size), &p)
	return p, err
}

func (s darwinProfile) save(p profile) error {
	data, err := json.Marshal(p)
	if err != nil {
		return err
	}
	if len(data) > requestLimit {
		return fmt.Errorf("invalid Keychain profile size: %d", len(data))
	}
	var item uintptr
	status := s.api.find(s.keychain, uint32(len(keychainService)), keychainService, uint32(len(s.account)), s.account, nil, nil, &item)
	switch status {
	case errSecNotFound:
		status = s.api.add(s.keychain, uint32(len(keychainService)), keychainService, uint32(len(s.account)), s.account, uint32(len(data)), &data[0], nil)
	case 0:
		defer s.api.release(item)
		status = s.api.update(item, 0, uint32(len(data)), &data[0])
	}
	if status != 0 {
		return fmt.Errorf("write Keychain profile: OSStatus %d", status)
	}
	return nil
}

func (s darwinProfile) lock() (func(), error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return nil, err
	}
	path := filepath.Join(cache, keychainService)
	if err := os.MkdirAll(path, 0700); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	directory, err := root.Open(".")
	if err != nil {
		return nil, err
	}
	defer directory.Close()
	if err := validateFile(directory, 0700, true); err != nil {
		return nil, err
	}
	return lockProfileFile(root, s.account+".lock")
}

func (s darwinProfile) close() { s.api.release(s.keychain) }
