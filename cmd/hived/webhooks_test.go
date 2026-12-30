package main

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLoadWebhooks(t *testing.T) {
	if cfg, err := loadWebhooks(""); err != nil || cfg != nil {
		t.Fatalf("default: %v %v", cfg, err)
	}
	example := filepath.Join("..", "..", "docs", "github-webhooks.yaml")
	data, err := os.ReadFile(example)
	if err != nil {
		t.Fatal(err)
	}
	const env = "HIVE_GITHUB_WEBHOOK_SECRET"
	t.Setenv(env, " ")
	if _, err := loadWebhooks(example); err == nil {
		t.Fatal("accepted empty secret")
	}
	t.Setenv(env, "test-secret")
	cfg, err := loadWebhooks(example)
	if err != nil || string(cfg.secret) != "test-secret" || cfg.debounce != 30*time.Second || !cfg.deduplicate || len(cfg.routes) != 1 || cfg.routes[0].Channel != "events-github" {
		t.Fatalf("invalid example: %v", err)
	}
	for _, change := range [][2]string{
		{"true", "false"},
		{"30s", "-1s"},
		{"30s", "0s"},
		{"30s", "10us"},
		{"30s", "oops"},
		{"8443", "443"},
		{"tailscale-funnel", "http"},
		{"example/ledger", "*"},
		{"pull_request.synchronize", "push"},
		{"secret_env", "secret"},
		{"webhooks:", "webhooks:\n  unknown: true"},
		{"pull_request.synchronize", "pull_request.synchronize\n---\n{}"},
	} {
		path := filepath.Join(t.TempDir(), "bad.yaml")
		if err := os.WriteFile(path, []byte(strings.Replace(string(data), change[0], change[1], 1)), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := loadWebhooks(path); err == nil {
			t.Errorf("accepted %q", change)
		}
	}
}

func TestIncidentIOWebhooks(t *testing.T) {
	const env = "HIVE_INCIDENTIO_WEBHOOK_SECRET"
	path := filepath.Join("..", "..", "docs", "incidentio-webhooks.yaml")
	for _, secret := range []string{"", "whsec_", "whsec_!", "a2V5"} {
		t.Setenv(env, secret)
		if _, err := loadWebhooks(path); err == nil {
			t.Fatal("accepted invalid signing secret")
		}
	}
	t.Setenv(env, "whsec_a2V5")
	cfg, err := loadWebhooks(path)
	if err != nil || len(cfg.incidentRoutes) != 2 || string(cfg.incidentKey) != "key" || len(cfg.routes) != 0 {
		t.Fatal(err)
	}
	handler := cfg.handler(nil, nil)
	for path, want := range map[string]int{"/webhooks/github": 404, "/webhooks/incidentio": 405, "/api/v1/action": 404} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != want {
			t.Fatalf("%s: %d", path, w.Code)
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, change := range [][2]string{{"events-alerts", "bad channel"}, {"alert.firing", "alert.unknown"}, {"incidentio:", "unexpected:"}} {
		bad := filepath.Join(t.TempDir(), "bad.yaml")
		if err := os.WriteFile(bad, []byte(strings.Replace(string(data), change[0], change[1], 1)), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := loadWebhooks(bad); err == nil {
			t.Fatal(change)
		}
	}
}
