package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"

	"github.com/danieljoos/wincred"
	"golang.org/x/sys/windows"
)

const windowsCredentialMaxSize = 2560

type windowsProfile struct {
	account string
}

func openProfile(_ string, name string) (profileStore, error) {
	name, err := validatedProfileName(name)
	if err != nil {
		return nil, err
	}
	// Windows credential names are case insensitive. Hash the user-provided
	// name so case-distinct profile names still refer to distinct credentials.
	return windowsProfile{account: fmt.Sprintf("%x", sha256.Sum256([]byte(name)))}, nil
}

func (s windowsProfile) target() string { return "com.formance.slack-agent.coord:" + s.account }

func (s windowsProfile) load() (profile, error) {
	var p profile
	credential, err := wincred.GetGenericCredential(s.target())
	if errors.Is(err, windows.ERROR_NOT_FOUND) {
		return p, nil
	}
	if err != nil {
		return p, err
	}
	if credential.Persist != wincred.PersistSession || len(credential.CredentialBlob) > windowsCredentialMaxSize {
		return p, errors.New("invalid session credential")
	}
	err = json.Unmarshal(credential.CredentialBlob, &p)
	return p, err
}

func (s windowsProfile) save(p profile) error {
	data, err := json.Marshal(p)
	if err != nil {
		return err
	}
	if len(data) > windowsCredentialMaxSize {
		return errors.New("profile exceeds Credential Manager limit")
	}
	credential := wincred.NewGenericCredential(s.target())
	credential.CredentialBlob = data
	credential.Persist = wincred.PersistSession
	return credential.Write()
}

func (s windowsProfile) lock() (func(), error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, err
	}
	name, err := windows.UTF16PtrFromString(`Local\com.formance.slack-agent.coord:` + user.User.Sid.String() + ":" + s.account)
	if err != nil {
		return nil, err
	}
	// Windows mutex ownership is per native thread. The caller must release
	// the lock from this same goroutine.
	runtime.LockOSThread()
	handle, err := windows.CreateMutexEx(nil, name, 0, windows.SYNCHRONIZE|windows.MUTEX_MODIFY_STATE)
	if err != nil && !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		runtime.UnlockOSThread()
		return nil, err
	}
	status, err := windows.WaitForSingleObject(handle, 0)
	if err != nil || (status != windows.WAIT_OBJECT_0 && status != windows.WAIT_ABANDONED) {
		_ = windows.CloseHandle(handle)
		runtime.UnlockOSThread()
		return nil, errors.New("profile is in use")
	}
	return func() {
		_ = windows.ReleaseMutex(handle)
		_ = windows.CloseHandle(handle)
		runtime.UnlockOSThread()
	}, nil
}

func (s windowsProfile) close() {}
