//go:build darwin || windows

package main

import (
	"reflect"
	"testing"
	"time"
)

func TestNativeProfileRoundTrip(t *testing.T) {
	first := nativeProfileFixture(t)
	assertProfile := func(want profile) {
		t.Helper()
		got, err := first.load()
		requireNativeProfile(t, err)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("stored profile does not match expected value")
		}
	}
	assertProfile(profile{})
	p := profile{
		Origin:      "https://example.test",
		AgentID:     "example-agent",
		Token:       "synthetic-token",
		TokenExpiry: time.Now().UTC().Truncate(time.Second),
		Device:      &pending{Code: "synthetic-device", Interval: 1},
	}
	requireNativeProfile(t, first.save(p))
	assertProfile(p)
	p.Device = nil
	p.Token = "new-synthetic-token"
	requireNativeProfile(t, first.save(p))
	assertProfile(p)
}

func TestNativeProfilePairingExclusion(t *testing.T) {
	p := nativeProfileLockFixture(t)
	unlock, err := p.lock()
	if err != nil {
		t.Fatal(err)
	}
	contender := make(chan error, 1)
	go func() {
		release, err := p.lock()
		if err == nil {
			release()
		}
		contender <- err
	}()
	err = <-contender
	unlock()
	if err == nil {
		t.Fatal("second pairing should fail while the first holds the profile lock")
	}
	unlock, err = p.lock()
	if err != nil {
		t.Fatalf("profile lock could not be acquired after release: %v", err)
	}
	unlock()
}
