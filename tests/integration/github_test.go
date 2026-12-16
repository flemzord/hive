//go:build integration

package integration_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/flemzord/hive/internal/api"
	"github.com/flemzord/hive/internal/client"
	"github.com/flemzord/hive/internal/engine"
)

func TestGitHubBroadcast(t *testing.T) {
	_, hived := buildHive(t)
	const secret = "local-test-secret-only"
	t.Setenv("HIVE_GITHUB_WEBHOOK_SECRET", secret)
	config := filepath.Join("..", "..", "docs", "github-webhooks.yaml")
	dir := t.TempDir()
	db, err := engine.Open(filepath.Join(dir, "development.db"), engine.Options{})
	if err != nil {
		t.Fatal(err)
	}
	created, err := db.Do(t.Context(), api.Identity{Login: "alice", Name: "alice"}, api.Request{Op: "create", Name: "pr-reviews"})
	closeErr := db.Close()
	if err != nil || closeErr != nil {
		t.Fatalf("prepare workspace: %v %v", err, closeErr)
	}
	address, hook := startHive(t, hived, dir, "--webhooks", config, "--webhook-listen", "127.0.0.1:0")
	if !strings.HasPrefix(hook, "http://127.0.0.1:") || strings.HasPrefix(hook, address+"/") {
		t.Fatalf("expected separate listener: %q", hook)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	connect := func(session api.Session) *client.Client {
		c, err := client.New(address, "alice", session)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		return c
	}
	do := func(c *client.Client, r api.Request) api.Result {
		res, err := c.Do(ctx, r)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	human := connect(api.Session{})
	ch := created.Channel.ID
	type outcome struct {
		result api.Result
		err    error
	}
	ready := make(chan outcome, 2)
	filters := []string{"source=github", "repo=ledger", "state=open"}
	for _, name := range []string{"Codex", "Claude"} {
		agent := connect(api.Session{ID: name, Name: name})
		do(agent, api.Request{Op: "join", Channel: ch})
		q := api.Request{Op: "events", Channel: ch, EventKind: "label_match", LabelFilters: filters}
		q.After = do(agent, q).Cursor
		q.TimeoutMS = 10000
		go func() { res, err := agent.Do(ctx, q); ready <- outcome{res, err} }()
	}
	// Ensure both subscribers are already blocked, so the test exercises the
	// post-commit wakeup as well as the durable event journal.
	for len(do(human, api.Request{Op: "read", Channel: ch}).Channel.LabelListeners) != 2 {
		select {
		case <-ctx.Done():
			t.Fatal("missing subscribers")
		case <-time.After(20 * time.Millisecond):
		}
	}
	const body = `{"repository":{"full_name":"example/ledger"},"action":"opened","number":17,"pull_request":{"title":"Check @channel","user":{"login":"alice"},"head":{"sha":"0123456789012345678901234567890123456789","ref":"fix"},"base":{"ref":"main"}}}`
	post := func(url string, want int) {
		req, err := http.NewRequestWithContext(ctx, "POST", url, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write([]byte(body))
		req.Header.Set("X-Hub-Signature-256", fmt.Sprintf("sha256=%x", mac.Sum(nil)))
		req.Header.Set("X-GitHub-Delivery", "723efba0-fc44-4f69-b76d-47f3a1637412")
		req.Header.Set("X-GitHub-Event", "pull_request")
		req.Header.Set("Content-Type", "application/json")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != want {
			t.Fatalf("%s returned %d, want %d", url, res.StatusCode, want)
		}
	}
	post(strings.TrimSuffix(hook, "/webhooks/github")+"/api/v1/action", 404)
	post(hook, 201)
	var messageID string
	for range 2 {
		got := <-ready
		if got.err != nil || len(got.result.Notifications) != 1 {
			t.Fatalf("watch: %+v %v", got.result, got.err)
		}
		id := got.result.Notifications[0].Message.ID
		if id == "" || (messageID != "" && messageID != id) {
			t.Fatalf("inconsistent message IDs %q %q", messageID, id)
		}
		messageID = id
	}
	post(hook, 204)
	messages := do(human, api.Request{Op: "read", Channel: ch, LabelFilters: filters}).Messages
	if len(messages) != 1 || messages[0].ID != messageID || messages[0].AuthorID != "i:github" || messages[0].Labels["number"] != "17" {
		t.Fatalf("unexpected messages: %+v", messages)
	}
	if len(do(human, api.Request{Op: "inbox"}).Notifications) != 0 {
		t.Fatal("PR title triggered a mention")
	}
}
