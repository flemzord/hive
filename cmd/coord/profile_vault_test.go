//go:build darwin || windows

package main

import (
	"encoding/json"
	"errors"
	"sync"
	"testing"
)

// Protocol tests do not require an unlocked Keychain or an interactive Windows
// logon session. Native storage is tested separately.
func cliEnvironment(_ *testing.T, address string) testCLIEnv {
	m := new(testProfile)
	return testCLIEnv{
		values: map[string]string{"COORD_URL": address, "COORD_PROFILE": "independent-test"},
		open:   func(_, _ string) (profileStore, error) { return m, nil },
	}
}

type testProfile struct {
	data         []byte
	mu           sync.Mutex
	pairingMutex sync.Mutex
}

func (s *testProfile) load() (profile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var p profile
	if len(s.data) == 0 {
		return p, nil
	}
	err := json.Unmarshal(s.data, &p)
	return p, err
}

func (s *testProfile) save(p profile) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var err error
	s.data, err = json.Marshal(p)
	return err
}

func (s *testProfile) lock() (func(), error) {
	if !s.pairingMutex.TryLock() {
		return nil, errors.New("profile is in use")
	}
	return s.pairingMutex.Unlock, nil
}

func (s *testProfile) close() {}
