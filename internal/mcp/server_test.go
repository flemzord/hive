package mcp_test

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/flemzord/hive/internal/api"
	"github.com/flemzord/hive/internal/mcp"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestToolCallsExposeDataAndBusinessErrors(t *testing.T) {
	calls := make(chan api.Request, 2)
	server := mcp.New("test", func(_ context.Context, req api.Request) (api.Result, error) {
		calls <- req
		if req.Op == "ack" {
			return api.Result{}, &api.Error{Code: "forbidden", Message: "notification belongs to another participant"}
		}
		return api.Result{Message: &api.Message{ID: "m1", ChannelID: "c1", Text: req.Text}}, nil
	})
	serverTransport, clientTransport := sdk.NewInMemoryTransports()
	serverSession, err := server.Connect(t.Context(), serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = serverSession.Close() })
	clientSession, err := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "1"}, nil).Connect(t.Context(), clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = clientSession.Close() })

	tools, err := clientSession.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools.Tools {
		if tool.Name == "hive_listen" || tool.Name == "hive_unlisten" {
			t.Fatal("ordinary MCP sessions must not expose Codex wake tools")
		}
		if tool.Name == "hive_dm" {
			t.Fatal("direct messages must not be offered as a tool")
		}
	}

	res, err := clientSession.CallTool(t.Context(), &sdk.CallToolParams{
		Name:      "hive_reply",
		Arguments: map[string]any{"channel": "c1", "reply_to": "parent", "text": "Done", "metadata": map[string]any{"tests": 2}},
	})
	if err != nil || res.IsError {
		t.Fatalf("expected reply to succeed, got %#v and %v", res, err)
	}
	select {
	case call := <-calls:
		if call.Op != "send" || call.Channel != "c1" || call.ReplyTo != "parent" || call.Text != "Done" || string(call.Metadata) != `{"tests":2}` {
			t.Fatalf("reply sent an unexpected request %#v", call)
		}
	default:
		t.Fatal("the Hive server did not receive the reply")
	}
	payload, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var result api.Result
	if err := json.Unmarshal(payload, &result); err != nil || result.Message == nil || result.Message.ID != "m1" {
		t.Fatalf("expected the reply in JSON, got %s and %v", payload, err)
	}

	res, err = clientSession.CallTool(t.Context(), &sdk.CallToolParams{
		Name: "hive_ack", Arguments: map[string]any{"notification": "n1"},
	})
	if err != nil || !res.IsError || len(res.Content) != 1 {
		t.Fatalf("expected ack to return a tool error, got %#v and %v", res, err)
	}
	text, ok := res.Content[0].(*sdk.TextContent)
	var failure api.Error
	if !ok || json.Unmarshal([]byte(text.Text), &failure) != nil || failure.Code != "forbidden" {
		t.Fatalf("expected a forbidden error in MCP content, got %#v", res.Content[0])
	}

	res, err = clientSession.CallTool(t.Context(), &sdk.CallToolParams{
		Name: "hive_reply", Arguments: map[string]any{"channel": "c1", "reply_to": "", "text": "not a top-level message"},
	})
	if err != nil || !res.IsError {
		t.Fatalf("expected a reply without a message ID to fail, got %#v and %v", res, err)
	}
}

func TestMessageLabelTools(t *testing.T) {
	calls := make(chan api.Request, 4)
	server := mcp.New("test", func(_ context.Context, req api.Request) (api.Result, error) {
		calls <- req
		if req.Op == "label" {
			return api.Result{}, &api.Error{Code: "label_conflict", Message: "status changed"}
		}
		return api.Result{}, nil
	})
	st, ct := sdk.NewInMemoryTransports()
	ss, err := server.Connect(t.Context(), st, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	cs, err := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "1"}, nil).Connect(t.Context(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	for _, tc := range []struct {
		name string
		args map[string]any
		want api.Request
	}{
		{
			"hive_send",
			map[string]any{"channel": "review", "text": "Review", "labels": map[string]string{"status": "open"}},
			api.Request{Op: "send", Channel: "review", Text: "Review", Labels: map[string]string{"status": "open"}},
		},
		{
			"hive_reply",
			map[string]any{"channel": "review", "reply_to": "42", "text": "Reply", "labels": map[string]string{"status": "open"}},
			api.Request{Op: "send", Channel: "review", ReplyTo: "42", Text: "Reply", Labels: map[string]string{"status": "open"}},
		},
		{
			"hive_read",
			map[string]any{"channel": "review", "label_filters": []string{"type", "status=open"}},
			api.Request{Op: "read", Channel: "review", LabelFilters: []string{"type", "status=open"}},
		},
		{
			"hive_label",
			map[string]any{
				"channel": "review", "message": "42",
				"labels": map[string]string{"status": "closed"}, "unset": []string{"owner"},
				"if_labels": map[string]string{"status": "open"}, "if_unset": []string{"priority"},
			},
			api.Request{
				Op: "label", Channel: "review", Message: "42",
				Labels: map[string]string{"status": "closed"}, Unset: []string{"owner"},
				IfLabels: map[string]string{"status": "open"}, IfUnset: []string{"priority"},
			},
		},
		{
			"hive_label_history",
			map[string]any{"channel": "review", "message": "42"},
			api.Request{Op: "label_history", Channel: "review", Message: "42"},
		},
	} {
		result, err := cs.CallTool(t.Context(), &sdk.CallToolParams{Name: tc.name, Arguments: tc.args})
		if err != nil || result.IsError != (tc.name == "hive_label") {
			t.Fatalf("%s: %#v %v", tc.name, result, err)
		}
		if result.IsError {
			var conflict api.Error
			if json.Unmarshal([]byte(result.Content[0].(*sdk.TextContent).Text), &conflict) != nil || conflict.Code != "label_conflict" {
				t.Fatalf("unexpected conflict: %v", result.Content)
			}
		}
		select {
		case got := <-calls:
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("%s: got %#v, want %#v", tc.name, got, tc.want)
			}
		default:
			t.Fatalf("missing request for %s", tc.name)
		}
	}
	res, err := cs.CallTool(t.Context(), &sdk.CallToolParams{
		Name:      "hive_read",
		Arguments: map[string]any{"channel": "review", "thread": "42"},
	})
	if err != nil || !res.IsError || len(calls) != 0 {
		t.Fatalf("expected the removed thread filter to be rejected: %#v %v", res, err)
	}
}

func TestStateCanResolveAnArchivedAuthor(t *testing.T) {
	state := api.Result{
		Participants:  []api.Participant{{ID: "alice"}, {ID: "old", OwnerID: "alice", Presence: "archived"}},
		Channels:      []api.Channel{{ID: "backend", Members: []string{"alice", "old"}}},
		Notifications: []api.Notification{{ID: "1", Message: api.Message{ID: "10", AuthorID: "old"}}},
	}
	server := mcp.New("test", func(_ context.Context, req api.Request) (api.Result, error) {
		if req.Op != "state" {
			t.Errorf("unexpected operation %q", req.Op)
		}
		return state, nil
	})
	st, ct := sdk.NewInMemoryTransports()
	ss, err := server.Connect(t.Context(), st, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	cs, err := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "1"}, nil).Connect(t.Context(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	for i, args := range []map[string]any{{}, {"include_archived": true}} {
		res, err := cs.CallTool(t.Context(), &sdk.CallToolParams{Name: "hive_state", Arguments: args})
		if err != nil || res.IsError {
			t.Fatalf("hive_state: %v %v", res, err)
		}
		b, err := json.Marshal(res.StructuredContent)
		if err != nil {
			t.Fatal(err)
		}
		var got api.Result
		if err = json.Unmarshal(b, &got); err != nil {
			t.Fatal(err)
		}
		if len(got.Participants) != i+1 || got.Participants[0].ID != "alice" || len(got.Channels) != 1 || len(got.Channels[0].Members) != i+1 || !reflect.DeepEqual(got.Notifications, state.Notifications) {
			t.Fatalf("unexpected directory: %s", b)
		}
	}
}
