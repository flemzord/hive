package client_test

import (
	"testing"

	"github.com/flemzord/hive/internal/api"
	"github.com/flemzord/hive/internal/client"
)

func TestTargets(t *testing.T) {
	for _, tc := range []struct {
		url, user string
		allowed   bool
	}{
		{"http://127.0.0.1:8080", "alice", true},
		{"http://[::1]:8080/", "alice", true},
		{"http://localhost:8080", "", true},
		{"https://hive.team.ts.net", "", true},
		{"https://hive.team.ts.net", "alice", false},
		{"https://hive.team.ts.net/x", "", false},
		{"http://hive.name", "", false},
		{"https://bob@hive.team.ts.net", "", false},
		{"https://hive.local?query=a", "", false},
		{"https://:443", "", false},
		{"hive.local", "", false},
		{"", "", false},
	} {
		c, err := client.New(tc.url, tc.user, api.Session{})
		if err == nil {
			c.Close()
		}
		if (err == nil) != tc.allowed {
			t.Errorf("url %q user %q: %v", tc.url, tc.user, err)
		}
	}
}
