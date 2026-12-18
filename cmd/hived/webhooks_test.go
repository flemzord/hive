package main

import (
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
