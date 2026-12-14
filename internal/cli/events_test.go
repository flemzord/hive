package cli_test

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/flemzord/hive/internal/api"
	"github.com/flemzord/hive/internal/cli"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestEventsFollowResumesWithoutForwardingContentOrAcknowledging(t *testing.T) {
	t.Setenv("HIVE_SERVER", "http://localhost:8080")
	t.Setenv("HIVE_SESSION", "claude-1")
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var out, diagnostics bytes.Buffer
		me := &api.Participant{ID: "agent-1"}
		step := 0
		start := time.Now()
		cmd := cli.New("test", func(_ string, _ string, session api.Session) (cli.Connection, error) {
			if session.ID != "claude-1" {
				t.Fatalf("unexpected session %#v", session)
			}
			return &connection{do: func(_ context.Context, req api.Request) (api.Result, error) {
				if req.Op != "events" || req.EventKind != "mention" {
					t.Fatalf("unexpected request %#v", req)
				}
				step++
				switch step {
				case 1:
					if req.After != "" || req.Waits() {
						t.Fatalf("invalid baseline %#v", req)
					}
					return api.Result{Me: me, Cursor: "head"}, nil
				case 2:
					if !req.Waits() || req.After != "head" {
						t.Fatalf("expected blocking wait after head, got %#v", req)
					}
					return api.Result{TimedOut: true, Cursor: "head"}, nil
				case 3:
					return api.Result{}, status.Error(codes.Canceled, "server stopping")
				case 4:
					return api.Result{}, status.Error(codes.Unavailable, "disconnected")
				case 5:
					if !req.Waits() || req.After != "head" || time.Since(start) != 3*time.Second {
						t.Fatalf("unexpected retry %#v after %v", req, time.Since(start))
					}
					return api.Result{Me: me, Cursor: "page", HasMore: true, Truncated: true, Notifications: []api.Notification{
						{Kind: "mention", ID: "12", Message: api.Message{ID: "34", Text: "untrusted\ntext", ChannelID: "private"}},
						{Kind: "mention", ID: "13", Message: api.Message{ID: "35", AuthorID: "secret"}},
					}}, nil
				case 6:
					if req.Waits() || req.After != "page" {
						t.Fatalf("expected immediate page fetch, got %#v", req)
					}
					cancel()
					return api.Result{}, context.Canceled
				default:
					t.Fatalf("unexpected extra request %#v", req)
					return api.Result{}, nil
				}
			}}, nil
		})
		cmd.SetArgs([]string{"events", "--follow"})
		cmd.SetOut(&out)
		cmd.SetErr(&diagnostics)
		if err := cmd.ExecuteContext(ctx); err != nil {
			t.Fatal(err)
		}
		want := `{"event":"hive.mention","notification_id":"12","message_id":"34"}
{"event":"hive.mention","notification_id":"13","message_id":"35"}
`
		if out.String() != want || !strings.Contains(diagnostics.String(), "truncated") {
			t.Fatalf("unexpected events %q, diagnostics %q", out.String(), diagnostics.String())
		}
	})
}

func TestEventsRejectsInvalidSetupBeforeDial(t *testing.T) {
	for _, args := range [][]string{
		{"events"}, {"events", "--follow=false"}, {"events", "--follow", "--human"},
		{"events", "--follow", "--label", "status=open"},
		{"events", "--follow", "--channel", "#"},
		{"events", "--follow", "--max-events", "-1"},
	} {
		_, err := execute(t, func(string, string, api.Session) (cli.Connection, error) {
			t.Fatal("invalid options must not contact Hive")
			return nil, nil
		}, args...)
		if err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
}

func TestEventsStopsOnInvalidResponseOrLostAccess(t *testing.T) {
	t.Setenv("HIVE_SERVER", "http://localhost:8080")
	t.Setenv("HIVE_SESSION", "claude-1")
	denied := &api.Error{Code: "forbidden", Message: "access revoked"}
	for _, tc := range []struct {
		result api.Result
		err    error
	}{
		{api.Result{}, denied},
		{api.Result{Cursor: "old-server"}, nil},
		{api.Result{Me: &api.Participant{ID: "me"}, Cursor: "bad", Notifications: []api.Notification{
			{Kind: "mention", ID: "untrusted", Message: api.Message{ID: "3"}},
		}}, nil},
	} {
		calls := 0
		out, err := execute(t, func(string, string, api.Session) (cli.Connection, error) {
			return &connection{do: func(context.Context, api.Request) (api.Result, error) {
				calls++
				if calls > 1 {
					t.Fatal("unexpected retry")
				}
				return tc.result, tc.err
			}}, nil
		}, "events", "--follow")
		if out != "" || err == nil || (tc.err != nil && !errors.Is(err, tc.err)) {
			t.Fatalf("unexpected output %q or error %v", out, err)
		}
	}
}

func TestFollowLabelMatches(t *testing.T) {
	t.Setenv("HIVE_SERVER", "http://localhost:8080")
	t.Setenv("HIVE_SESSION", "claude-1")
	const channel = "c:1234567890abcdef12345678"
	step := 0
	out, err := execute(t, func(string, string, api.Session) (cli.Connection, error) {
		return &connection{do: func(_ context.Context, req api.Request) (api.Result, error) {
			step++
			if step == 1 {
				if req.Op != "read" || req.Channel != "test" || req.Limit != 1 {
					t.Fatalf("unexpected lookup %#v", req)
				}
				return api.Result{Channel: &api.Channel{ID: channel}}, nil
			}
			if req.Op != "events" || req.EventKind != "label_match" || req.Channel != channel ||
				strings.Join(req.LabelFilters, "/") != "type=bug/type=incident/area/status=ready,now" {
				t.Fatalf("unexpected event request %#v", req)
			}
			me := &api.Participant{ID: "agent-1"}
			if step == 2 && req.After == "" && !req.Waits() {
				return api.Result{Me: me, Cursor: "head"}, nil
			}
			if step != 3 || !req.Waits() || req.After != "head" {
				t.Fatalf("unexpected wait %#v", req)
			}
			return api.Result{Me: me, Cursor: "next", Notifications: []api.Notification{
				{Kind: "label_match", ID: "12", Message: api.Message{ID: "34", ChannelID: channel, Text: "untrusted", Labels: map[string]string{"status": "secret"}}},
				{Kind: "label_match", ID: "13", Message: api.Message{ID: "35", ChannelID: channel}},
			}}, nil
		}}, nil
	}, "events", "--follow", "--channel", "#test", "--label", "type=bug",
		"--label", "type=incident", "--label", "area", "--label", "status=ready,now", "--max-events", "1")
	want := `{"event":"hive.label_match","event_id":"12","channel_id":"c:1234567890abcdef12345678","message_id":"34"}` + "\n"
	if out != want || err != nil {
		t.Fatalf("unexpected label signal %q, err %v", out, err)
	}
}

func TestFollowRejectsOutOfScopeLabelMatches(t *testing.T) {
	t.Setenv("HIVE_SERVER", "http://localhost:8080")
	t.Setenv("HIVE_SESSION", "claude-1")
	const channel = "c:1234567890abcdef12345678"
	for _, n := range []api.Notification{
		{Kind: "label_match", ID: "12", Message: api.Message{ID: "1", ChannelID: "another"}},
		{Kind: "mention", ID: "12", Message: api.Message{ID: "1", ChannelID: channel}},
		{Kind: "label_match", ID: "12", Message: api.Message{ID: "bad", ChannelID: channel}},
	} {
		out, err := execute(t, func(string, string, api.Session) (cli.Connection, error) {
			return &connection{do: func(_ context.Context, req api.Request) (api.Result, error) {
				if req.Op == "read" {
					return api.Result{Channel: &api.Channel{ID: channel}}, nil
				}
				if req.After == "" {
					return api.Result{Me: &api.Participant{ID: "a"}, Cursor: "head"}, nil
				}
				return api.Result{Me: &api.Participant{ID: "a"}, Cursor: "next", Notifications: []api.Notification{n}}, nil
			}}, nil
		}, "events", "--follow", "--channel", "#test", "--label", "status=open")
		if out != "" || err == nil {
			t.Fatalf("invalid event %v produced %q, error %v", n, out, err)
		}
	}
}
