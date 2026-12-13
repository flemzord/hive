package main

import (
	"bytes"
	"testing"
)

func TestDevModeScope(t *testing.T) {
	for _, args := range [][]string{
		{"--dev", "--listen", "0.0.0.0:8000"},
		{"--dev", "--listen", "[::]:8000"},
		{"--dev", "--listen", "public.test:8000"},
		{"--listen", "127.0.0.1:8000"},
		{"--dev-user", "bob"},
		{"--dev", "--tailscale"},
		{"--admin", "alice"},
		{"--online-for", "-1s"},
		{"--archive-after", "0s"},
		{"--dev", "ignored"},
	} {
		if _, err := parse(args, new(bytes.Buffer)); err == nil {
			t.Errorf("%v should fail", args)
		}
	}
	for _, args := range [][]string{{"--dev"}, {"--dev", "--listen", "127.0.0.1:0"}, {"--tailscale", "--admin", "ts:42,ts:123"}, {}} {
		if _, err := parse(args, new(bytes.Buffer)); err != nil {
			t.Errorf("%v should pass: %v", args, err)
		}
	}
}
