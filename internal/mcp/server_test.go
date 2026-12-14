package mcp_test

import (
	"context"
	"encoding/json"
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
		Arguments: map[string]any{"channel": "c1", "thread": "parent", "text": "Done", "metadata": map[string]any{"tests": 2}},
	})
	if err != nil || res.IsError {
		t.Fatalf("expected reply to succeed, got %#v and %v", res, err)
	}
	select {
	case call := <-calls:
		if call.Op != "send" || call.Channel != "c1" || call.Thread != "parent" || call.Text != "Done" || string(call.Metadata) != `{"tests":2}` {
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
		Name: "hive_reply", Arguments: map[string]any{"channel": "c1", "thread": "", "text": "not a top-level message"},
	})
	if err != nil || !res.IsError {
		t.Fatalf("expected a reply without a thread ID to fail, got %#v and %v", res, err)
	}
}
