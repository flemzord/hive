package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/flemzord/hive/internal/api"
	"github.com/flemzord/hive/internal/cli"
)

func TestDirectMessageCommandIsUnavailable(t *testing.T) {
	_, err := execute(t, func(string, string, api.Session) (cli.Connection, error) {
		t.Fatal("a retired command must not contact Hive")
		return nil, nil
	}, "--server", "https://hive.example", "--human", "dm", "alice", "bruno")
	if err == nil || !strings.Contains(err.Error(), `unknown command "dm"`) {
		t.Fatalf("expected an unknown command error, got %v", err)
	}
}

func TestConnectVerifiesWorkspaceBeforeSavingServer(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("APPDATA", dir)
	t.Setenv("HOME", dir)
	t.Setenv("HIVE_SERVER", "")
	t.Setenv("HIVE_DEV_USER", "")
	t.Setenv("CODEX_THREAD_ID", "thread-1")
	failure := &api.Error{Code: "unauthenticated", Message: "identity unknown"}
	connect := func(server, devUser string, session api.Session) (cli.Connection, error) {
		if server != "https://hive.example" || devUser != "" || session.ID != "" {
			t.Fatalf("unexpected connection settings for server %q, dev user %q, and session %#v", server, devUser, session)
		}
		return &connection{do: func(_ context.Context, req api.Request) (api.Result, error) {
			if req.Op != "state" {
				t.Errorf("connect requested %q instead of state", req.Op)
			}
			if failure != nil {
				return api.Result{}, failure
			}
			return api.Result{Me: &api.Participant{ID: "u1"}}, nil
		}}, nil
	}
	_, err := execute(t, connect, "connect", "https://hive.example/")
	if !errors.Is(err, failure) {
		t.Fatalf("expected connect to return the authentication error, got %v", err)
	}
	_, err = execute(t, connect, "--human", "state")
	if err == nil || !strings.Contains(err.Error(), "hive connect") {
		t.Fatalf("expected the server URL to remain unset after access was denied, got %v", err)
	}
	failure = nil
	out, err := execute(t, connect, "connect", "https://hive.example/")
	if err != nil || !strings.Contains(out, `"server_url":"https://hive.example"`) {
		t.Fatalf("expected connect to return the server URL, got %q and %v", out, err)
	}
	out, err = execute(t, connect, "--human", "state")
	if err != nil || !strings.Contains(out, `"id":"u1"`) {
		t.Fatalf("expected state to use the saved server URL, got %q and %v", out, err)
	}
}

func TestReplyAndWaitUseSessionAndStableJSON(t *testing.T) {
	t.Setenv("HIVE_SERVER", "http://127.0.0.1:8080")
	t.Setenv("HIVE_SESSION", "work-1")
	t.Setenv("HIVE_TOOL", "codex")
	t.Setenv("HIVE_DEV_USER", "alice")
	connect := func(_ string, devUser string, session api.Session) (cli.Connection, error) {
		if session.ID != "work-1" || session.Tool != "codex" || devUser != "alice" {
			t.Fatalf("unexpected session %#v and dev user %q", session, devUser)
		}
		return &connection{do: func(ctx context.Context, req api.Request) (api.Result, error) {
			switch req.Op {
			case "send":
				if req.Channel != "backend" || req.ReplyTo != "m1" || req.Text != "Done" || string(req.Metadata) != `{"tests":2}` {
					t.Fatalf("unexpected reply request %#v", req)
				}
				return api.Result{Message: &api.Message{ID: "m2", ReplyTo: "m1", Quote: &api.Quote{AuthorID: "alice", Text: "Ready?"}}}, nil
			case "wait":
				deadline, hasDeadline := ctx.Deadline()
				if req.TimeoutMS != 250 || !req.Mentions || !hasDeadline || time.Until(deadline) <= 250*time.Millisecond {
					t.Fatalf("unexpected wait request %#v with deadline %v", req, deadline)
				}
				return api.Result{TimedOut: true}, nil
			default:
				t.Fatalf("unexpected operation %q", req.Op)
				return api.Result{}, nil
			}
		}}, nil
	}
	out, err := execute(t, connect, "reply", "#backend", "m1", "Done", "--metadata", `{"tests":2}`)
	var result api.Result
	if err != nil || json.Unmarshal([]byte(out), &result) != nil || result.Message == nil || result.Message.ID != "m2" ||
		result.Message.ReplyTo != "m1" || result.Message.Quote == nil || *result.Message.Quote != (api.Quote{AuthorID: "alice", Text: "Ready?"}) {
		t.Fatalf("expected the reply in JSON, got %q and %v", out, err)
	}
	out, err = execute(t, connect, "wait", "--mentions", "--timeout", "250ms")
	if err != nil || json.Unmarshal([]byte(out), &result) != nil || !result.TimedOut {
		t.Fatalf("expected a successful timeout result in JSON, got %q and %v", out, err)
	}
}

func TestWatchProducesOneJSONValuePerEvent(t *testing.T) {
	connect := func(_ string, _ string, _ api.Session) (cli.Connection, error) {
		return &connection{watch: func(_ context.Context, req api.Request, receive func(api.Result) error) error {
			if req.Op != "watch" || req.Channel != "backend" || req.After != "m1" {
				t.Fatalf("unexpected watch request %#v", req)
			}
			for _, id := range []string{"m2", "m3"} {
				if err := receive(api.Result{Messages: []api.Message{{ID: id, Text: "first\nsecond"}}}); err != nil {
					return err
				}
			}
			return nil
		}}, nil
	}
	out, err := execute(t, connect, "--server", "https://hive.example", "--human", "watch", "backend", "--after", "m1")
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if err != nil || len(lines) != 2 || !json.Valid([]byte(lines[0])) || !json.Valid([]byte(lines[1])) {
		t.Fatalf("expected one JSON object per event, got %q and %v", out, err)
	}
}

func TestReplyRequiresMessageIDBeforeContactingHive(t *testing.T) {
	out, err := execute(t, func(string, string, api.Session) (cli.Connection, error) {
		t.Fatal("a reply without a message ID must not contact Hive")
		return nil, nil
	}, "--server", "https://hive.example", "--human", "reply", "backend", "", "not a top-level message")
	if err == nil || !strings.Contains(err.Error(), "message ID") || out != "" {
		t.Fatalf("expected a missing message ID error, got %q and %v", out, err)
	}
}

func execute(t *testing.T, dial cli.DialFunc, args ...string) (string, error) {
	t.Helper()
	cmd := cli.New("test", dial)
	var stdout bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetArgs(args)
	err := cmd.ExecuteContext(t.Context())
	return stdout.String(), err
}

type connection struct {
	do    func(context.Context, api.Request) (api.Result, error)
	watch func(context.Context, api.Request, func(api.Result) error) error
}

func (c *connection) Do(ctx context.Context, req api.Request) (api.Result, error) {
	return c.do(ctx, req)
}

func (c *connection) Watch(ctx context.Context, req api.Request, receive func(api.Result) error) error {
	return c.watch(ctx, req, receive)
}

func (c *connection) Close() error { return nil }

func TestDirectoryFiltersArchivedAgents(t *testing.T) {
	t.Setenv("HIVE_SESSION", "session")
	t.Setenv("HIVE_SERVER", "https://hive.example")
	state := api.Result{
		Participants: []api.Participant{{ID: "alice"}, {ID: "retired", OwnerID: "alice", Presence: "archived"}, {ID: "offline", OwnerID: "alice", Presence: "offline"}},
		Channels:     []api.Channel{{ID: "backend", Members: []string{"alice", "retired", "offline"}}},
	}
	dial := func(string, string, api.Session) (cli.Connection, error) {
		return &connection{do: func(_ context.Context, r api.Request) (api.Result, error) {
			if r.Op != "state" {
				t.Fatalf("unexpected request %q", r.Op)
			}
			return state, nil
		}}, nil
	}
	for _, args := range [][]string{{"agents"}, {"agents", "list"}, {"channels"}, {"channels", "list"}, {"state"}} {
		out, err := execute(t, dial, args...)
		if err != nil || strings.Contains(out, "retired") || !strings.Contains(out, "offline") {
			t.Fatalf("%v: %s (%v)", args, out, err)
		}
		out, err = execute(t, dial, append(args, "--include-archived")...)
		if err != nil || !strings.Contains(out, "retired") || !strings.Contains(out, "offline") {
			t.Fatalf("%v with archives: %s (%v)", args, out, err)
		}
	}
}
