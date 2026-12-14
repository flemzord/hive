package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/flemzord/hive/internal/api"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

func eventClient(t *testing.T, version string, optIn bool, call callFunc) *sdk.ClientSession {
	t.Helper()
	st, ct := sdk.NewInMemoryTransports()
	srv, err := New("test", call).Connect(t.Context(), st, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	caps := &sdk.ClientCapabilities{}
	if optIn {
		caps.AddExtension(eventsExtension, map[string]any{})
	}
	c := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "1"}, &sdk.ClientOptions{Capabilities: caps})
	if err := sdk.AddSendingCustomMethod[*sdk.ListResourcesParams, *listEventsResult](c, "events/list"); err != nil {
		t.Fatal(err)
	}
	if err := sdk.AddSendingCustomMethod[*pollParams, *pollResult](c, "events/poll"); err != nil {
		t.Fatal(err)
	}
	cs, err := c.Connect(t.Context(), ct, &sdk.ClientSessionOptions{ProtocolVersion: version})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

func wantRPCError(t *testing.T, err error, code int64) {
	t.Helper()
	var rpc *jsonrpc.Error
	if !errors.As(err, &rpc) || rpc.Code != code {
		t.Fatalf("expected JSON-RPC %d, got %v", code, err)
	}
}

func TestEventsRequireNegotiation(t *testing.T) {
	for _, test := range []struct {
		version string
		optIn   bool
	}{{"2025-11-25", true}, {"2026-07-28", false}} {
		cs := eventClient(t, test.version, test.optIn, nil)
		_, err := sdk.CallCustomMethod[*sdk.ListResourcesParams, *listEventsResult](t.Context(), cs, "events/list", &sdk.ListResourcesParams{})
		wantRPCError(t, err, jsonrpc.CodeMethodNotFound)
		_, err = sdk.CallCustomMethod[*pollParams, *pollResult](t.Context(), cs, "events/poll", &pollParams{Name: "hive.mention"})
		wantRPCError(t, err, jsonrpc.CodeMethodNotFound)
		if tools, err := cs.ListTools(t.Context(), nil); err != nil || len(tools.Tools) == 0 {
			t.Fatalf("missing fallback tools: %v", err)
		}
	}
}

func TestEventDiscoveryAndPoll(t *testing.T) {
	calls := make(chan api.Request, 1)
	cs := eventClient(t, "2026-07-28", true, func(_ context.Context, q api.Request) (api.Result, error) {
		calls <- q
		return api.Result{Cursor: "next", HasMore: true, Truncated: true, Notifications: []api.Notification{{ID: "11", Message: api.Message{ID: "7", AuthorID: "a", ChannelID: "c", Thread: "3", CreatedAt: "2026-12-14T12:00:00Z", Text: "private text", Metadata: json.RawMessage(`{"private":true}`)}}}}, nil
	})
	if cs.InitializeResult().Capabilities.Extensions[eventsExtension] == nil {
		t.Fatal("missing Events capability")
	}
	list, err := sdk.CallCustomMethod[*sdk.ListResourcesParams, *listEventsResult](t.Context(), cs, "events/list", &sdk.ListResourcesParams{})
	if err != nil || list.ResultType != "complete" || len(list.Events) != 3 {
		t.Fatalf("events/list: %+v %v", list, err)
	}
	for i, d := range list.Events {
		if len(d.Delivery) != 1 || d.Delivery[0] != "poll" || d.InputSchema["type"] != "object" || d.PayloadSchema["type"] != "object" {
			t.Fatalf("invalid descriptor: %+v", d)
		}
		age, limit, cursor := int64(30000), int64(1), "start"
		out, err := sdk.CallCustomMethod[*pollParams, *pollResult](t.Context(), cs, "events/poll", &pollParams{Name: d.Name, MaxAgeMS: &age, MaxEvents: &limit, Cursor: &cursor})
		if err != nil {
			t.Fatal(err)
		}
		q := <-calls
		if q.Op != "events" || q.EventKind != []string{"mention", "reply", "message"}[i] || q.MaxAgeMS == nil || *q.MaxAgeMS != age || q.Limit != 1 || q.After != cursor {
			t.Fatalf("wrong request: %+v", q)
		}
		if len(out.Events) != 1 || out.Events[0].Name != d.Name || out.Events[0].EventID != "11" || out.Events[0].Data["threadId"] != "3" || out.Cursor != "next" || !out.HasMore || !out.Truncated || out.NextPollMS < 1000 {
			t.Fatalf("wrong response: %+v", out)
		}
		data, _ := json.Marshal(out)
		if strings.Contains(string(data), "private") {
			t.Fatal("unexpected message content")
		}
	}
}

func TestInvalidEventSubscription(t *testing.T) {
	cs := eventClient(t, "2026-07-28", true, func(context.Context, api.Request) (api.Result, error) {
		return api.Result{}, &api.Error{Code: "forbidden"}
	})
	zero, negative, empty := int64(0), int64(-1), ""
	for _, tc := range []struct {
		p    pollParams
		code int64
	}{
		{pollParams{}, -32602},
		{pollParams{Name: "unknown"}, -32023},
		{pollParams{Name: "hive.direct_message"}, -32023},
		{pollParams{Name: "hive.mention", Arguments: map[string]any{"owner": "other"}}, -32602},
		{pollParams{Name: "hive.mention", Cursor: &empty}, -32602},
		{pollParams{Name: "hive.mention", MaxEvents: &zero}, -32602},
		{pollParams{Name: "hive.mention", MaxAgeMS: &negative}, -32602},
		{pollParams{Name: "hive.mention"}, -32024},
	} {
		_, err := sdk.CallCustomMethod[*pollParams, *pollResult](t.Context(), cs, "events/poll", &tc.p)
		wantRPCError(t, err, tc.code)
	}
}

func TestOldServerEventError(t *testing.T) {
	cs := eventClient(t, "2026-07-28", true, func(context.Context, api.Request) (api.Result, error) {
		return api.Result{}, &api.Error{Code: "invalid", Message: "unknown operation"}
	})
	_, err := sdk.CallCustomMethod[*pollParams, *pollResult](t.Context(), cs, "events/poll", &pollParams{Name: "hive.mention"})
	wantRPCError(t, err, -32026)
}

func TestMissingExtensionParams(t *testing.T) {
	ctx := t.Context()
	st, ct := sdk.NewInMemoryTransports()
	srv, err := New("test", nil).Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	conn, err := ct.Connect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	send := func(raw string) {
		t.Helper()
		msg, err := jsonrpc.DecodeMessage([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		if err := conn.Write(ctx, msg); err != nil {
			t.Fatal(err)
		}
	}
	read := func() error {
		t.Helper()
		msg, err := conn.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return msg.(*jsonrpc.Response).Error
	}
	send(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`)
	if err := read(); err != nil {
		t.Fatal(err)
	}
	send(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	for _, method := range []string{"skills/get", "events/list", "events/poll", "skills/list"} {
		send(`{"jsonrpc":"2.0","id":2,"method":"` + method + `"}`)
		err := read()
		if method != "skills/list" {
			wantRPCError(t, err, jsonrpc.CodeInvalidParams)
		} else if err != nil {
			t.Fatal(err)
		}
	}
}
