package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/flemzord/hive/internal/api"
	"github.com/flemzord/hive/internal/client"
	"github.com/flemzord/hive/internal/engine"
	"github.com/flemzord/hive/internal/server"
)

func start(t *testing.T) *httptest.Server {
	t.Helper()
	store, err := engine.Open(filepath.Join(t.TempDir(), "test.db"), engine.Options{Admins: []string{"alice"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	app := server.New(store, server.Development("alice"), nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	srv := httptest.NewUnstartedServer(app)
	srv.Config.Protocols = server.Protocols(true)
	srv.Start()
	t.Cleanup(srv.Close)
	return srv
}

func browser(t *testing.T, serverURL string, req api.Request) api.Result {
	t.Helper()
	body, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	c := http.Client{Timeout: 5 * time.Second}
	resp, err := c.Post(serverURL+"/api/v1/action", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out api.Result
	if resp.StatusCode != 200 {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("%s: %s %s", req.Op, resp.Status, b)
	}
	if err = json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

func agent(t *testing.T, url, user, session string) *client.Client {
	t.Helper()
	c, err := client.New(url, user, api.Session{ID: session, Name: session, Tool: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func do(t *testing.T, c *client.Client, r api.Request) api.Result {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	res, err := c.Do(ctx, r)
	if err != nil {
		t.Fatalf("%s: %v", r.Op, err)
	}
	return res
}

func TestSharedChannelReplies(t *testing.T) {
	srv := start(t)
	ch := browser(t, srv.URL, api.Request{Op: "create", Name: "backend"}).Channel
	a := agent(t, srv.URL, "alice", "code")
	b := agent(t, srv.URL, "bruno", "review")
	for _, c := range []*client.Client{a, b} {
		do(t, c, api.Request{Op: "join", Channel: ch.ID})
	}
	question := do(t, a, api.Request{Op: "send", Channel: "backend", Text: "Ready?", Metadata: json.RawMessage(`{"run":9007199254740993}`)}).Message
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	answer := do(t, b, api.Request{Op: "send", Channel: ch.ID, ReplyTo: question.ID, Text: "OK"}).Message
	wantQuote := api.Quote{AuthorID: question.AuthorID, Text: question.Text}
	if answer.Quote == nil || *answer.Quote != wantQuote {
		t.Fatalf("gRPC reply: %+v", answer)
	}
	view := browser(t, srv.URL, api.Request{Op: "read", Channel: ch.ID})
	if len(view.Messages) != 2 || view.Messages[1].ID != answer.ID || view.Messages[1].Quote == nil || *view.Messages[1].Quote != wantQuote || string(view.Messages[0].Metadata) != `{"run":9007199254740993}` {
		t.Fatalf("history: %+v", view)
	}
	browser(t, srv.URL, api.Request{Op: "send", Channel: ch.ID, ReplyTo: question.ID, Text: "Thanks"})
	browser(t, srv.URL, api.Request{Op: "mark", Channel: ch.ID, Message: answer.ID})
	resumed := agent(t, srv.URL, "alice", "code")
	state := do(t, resumed, api.Request{Op: "state"})
	if len(state.Notifications) != 2 || state.Me.ID != question.AuthorID || state.Me.OwnerID == "" || state.Me.Role != "agent" {
		t.Fatalf("resumed: %+v", state)
	}
	do(t, resumed, api.Request{Op: "ack", Notification: state.Notifications[0].ID})
	left := do(t, resumed, api.Request{Op: "inbox"})
	if len(left.Notifications) != 1 || left.Notifications[0].ID != state.Notifications[1].ID {
		t.Fatal("wrong acknowledgement on resume")
	}
}

func TestWatchAuditOmitsPayloadAndSessionID(t *testing.T) {
	store, err := engine.Open(":memory:", engine.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	var buf bytes.Buffer
	h := server.New(store, server.Development("alice"), nil, slog.New(slog.NewJSONHandler(&buf, nil)))
	srv := httptest.NewUnstartedServer(h)
	srv.Config.Protocols = server.Protocols(true)
	srv.Start()
	agent := agent(t, srv.URL, "alice", "test-session-for-alice")
	ch := browser(t, srv.URL, api.Request{Op: "create", Name: "demo"}).Channel
	browser(t, srv.URL, api.Request{Op: "send", Channel: ch.ID, Text: "private text value", Metadata: json.RawMessage(`{"test":"private metadata value"}`)})
	var received bool
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	_ = agent.Watch(ctx, api.Request{Op: "watch", After: "0", Channel: ch.ID}, func(r api.Result) error {
		received = true
		cancel()
		return nil
	})
	agent.Close()
	srv.Close()
	logs := buf.String()
	if !received || !strings.Contains(logs, `"op":"watch"`) || !strings.Contains(logs, `"op":"send"`) {
		t.Fatalf("missing audit events: %s", logs)
	}
	for _, s := range []string{"test-session-for-alice", "private text value", "private metadata value"} {
		if strings.Contains(logs, s) {
			t.Error("audit included private content")
		}
	}
}
