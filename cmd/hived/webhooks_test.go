package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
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
	if err != nil || string(cfg.secret) != "test-secret" || len(cfg.routes) != 1 || cfg.routes[0].Channel != "pr-reviews" {
		t.Fatalf("invalid example: %v", err)
	}
	for _, change := range [][2]string{{"true", "false"}, {"8443", "443"}, {"tailscale-funnel", "http"}, {"example/ledger", "*"}, {"pull_request.closed", "push"}, {"secret_env", "secret"}, {"webhooks:", "webhooks:\n  unknown: true"}, {"pull_request.closed", "pull_request.closed\n---\n{}"}} {
		path := filepath.Join(t.TempDir(), "bad.yaml")
		if err := os.WriteFile(path, []byte(strings.Replace(string(data), change[0], change[1], 1)), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := loadWebhooks(path); err == nil {
			t.Errorf("accepted %q", change)
		}
	}
}
