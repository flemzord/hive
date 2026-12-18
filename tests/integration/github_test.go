//go:build integration

package integration_test

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/flemzord/hive/internal/api"
	"github.com/flemzord/hive/internal/client"
	"github.com/flemzord/hive/internal/engine"
	"github.com/google/uuid"
)

func TestGitHubBroadcast(t *testing.T) {
	_, hived := buildHive(t)
	const secret = "local-test-secret-only"
	t.Setenv("HIVE_GITHUB_WEBHOOK_SECRET", secret)
	example, err := os.ReadFile(filepath.Join("..", "..", "docs", "github-webhooks.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	config := filepath.Join(dir, "github-webhooks.yaml")
	if !bytes.Contains(example, []byte("debounce: 30s")) {
		t.Fatal("expected 30s debounce in example config")
	}
	if err := os.WriteFile(config, bytes.Replace(example, []byte("debounce: 30s"), []byte("debounce: 1s"), 1), 0600); err != nil {
		t.Fatal(err)
	}
	db, err := engine.Open(filepath.Join(dir, "development.db"), engine.Options{})
	if err != nil {
		t.Fatal(err)
	}
	created, err := db.Do(t.Context(), api.Identity{Login: "alice", Name: "alice"}, api.Request{Op: "create", Name: "events-github"})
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
	const firstSHA = "0123456789012345678901234567890123456789"
	const lastSHA = "abcdef0123456789abcdef0123456789abcdef01"
	post := func(url, action, sha string, want int) {
		t.Helper()
		reviewer := ""
		if action == "review_requested" {
			reviewer = `"requested_reviewer":{"login":"bob"},`
		}
		body := fmt.Sprintf(`{"repository":{"full_name":"example/ledger"},"action":%q,%s"number":17,"pull_request":{"title":"Check @channel","user":{"login":"alice"},"head":{"sha":%q,"ref":"fix"},"base":{"ref":"main"}}}`, action, reviewer, sha)
		req, err := http.NewRequestWithContext(ctx, "POST", url, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write([]byte(body))
		req.Header.Set("X-Hub-Signature-256", fmt.Sprintf("sha256=%x", mac.Sum(nil)))
		req.Header.Set("X-GitHub-Delivery", uuid.NewString())
		req.Header.Set("X-GitHub-Event", "pull_request")
		req.Header.Set("Content-Type", "application/json")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != want {
			t.Fatalf("%s %s returned %d, want %d", url, action, res.StatusCode, want)
		}
	}
	post(strings.TrimSuffix(hook, "/webhooks/github")+"/api/v1/action", "opened", firstSHA, 404)
	post(hook, "opened", firstSHA, 202)
	post(hook, "opened", firstSHA, 204) // identical signed body, new delivery ID
	post(hook, "review_requested", firstSHA, 202)
	if len(do(human, api.Request{Op: "read", Channel: ch}).Messages) != 0 {
		t.Fatal("published before the debounce window elapsed")
	}
	// Spread the burst across the window. Check the persisted creation time
	// rather than the time the test process happens to receive the signal.
	time.Sleep(300 * time.Millisecond)
	lastPush := time.Now().Truncate(time.Millisecond)
	post(hook, "synchronize", lastSHA, 202)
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
	// A different action and delivery for the published SHA must not queue a second review.
	post(hook, "reopened", lastSHA, 204)
	time.Sleep(1200 * time.Millisecond)
	messages := do(human, api.Request{Op: "read", Channel: ch}).Messages
	if len(messages) != 1 || messages[0].ID != messageID || messages[0].AuthorID != "i:github" || messages[0].Labels["number"] != "17" {
		t.Fatalf("unexpected messages: %+v", messages)
	}
	published, err := time.Parse(time.RFC3339Nano, messages[0].CreatedAt)
	if err != nil || published.Before(lastPush.Add(time.Second)) {
		t.Fatalf("published at %s after last push at %s: %v", published, lastPush, err)
	}
	var metadata struct {
		HeadSHA   string   `json:"head_sha"`
		Actions   []string `json:"actions"`
		Reviewers []string `json:"requested_reviewers"`
	}
	if err := json.Unmarshal(messages[0].Metadata, &metadata); err != nil {
		t.Fatal(err)
	}
	slices.Sort(metadata.Actions)
	if metadata.HeadSHA != lastSHA || !slices.Equal(metadata.Actions, []string{"opened", "review_requested", "synchronize"}) || !slices.Equal(metadata.Reviewers, []string{"bob"}) {
		t.Fatalf("unexpected merged metadata: %+v", metadata)
	}
	if len(do(human, api.Request{Op: "inbox"}).Notifications) != 0 {
		t.Fatal("PR title triggered a mention")
	}
}
