package mcp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/flemzord/hive/internal/api"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestStreamTransport(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	st, ct := sdk.NewInMemoryTransports()
	done := make(chan error, 1)
	stopped := make(chan string, 3)
	call := func(ctx context.Context, q api.Request) (api.Result, error) {
		if q.Op != "events" || q.Limit != 1 || q.Channel != "c:1" {
			t.Errorf("unexpected query %+v", q)
		}
		if q.EventKind == "label_match" && (len(q.LabelFilters) != 1 || q.LabelFilters[0] != "type=bug") {
			t.Errorf("lost label filter: %+v", q)
		}
		r := api.Result{Me: &api.Participant{ID: "agent"}, Cursor: "current"}
		if q.After == "old" {
			r.Truncated = true
			r.Notifications = []api.Notification{{ID: "11", Kind: q.EventKind, Message: api.Message{ID: "12", ChannelID: "c:1", Text: "private text"}}}
		} else if q.After != "" {
			if q.After != "current" || q.TimeoutMS != 60000 || q.MaxAgeMS != nil {
				t.Errorf("unexpected wait %+v", q)
			}
			<-ctx.Done()
			stopped <- q.EventKind
			return api.Result{}, ctx.Err()
		}
		return r, nil
	}
	go func() { done <- Run(ctx, st, "test", "", call) }()
	conn, err := ct.Connect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	send := func(id any, method string, params map[string]any) {
		t.Helper()
		params["_meta"] = sdk.Meta{sdk.MetaKeyProtocolVersion: "2026-07-28", sdk.MetaKeyClientCapabilities: sdk.ClientCapabilities{Extensions: map[string]any{eventsExtension: map[string]any{}}}}
		b, _ := json.Marshal(params)
		rid, err := jsonrpc.MakeID(id)
		if err != nil {
			t.Fatal(err)
		}
		if err = conn.Write(ctx, &jsonrpc.Request{ID: rid, Method: method, Params: b}); err != nil {
			t.Fatal(err)
		}
	}
	read := func() string {
		t.Helper()
		msg, err := conn.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := jsonrpc.EncodeMessage(msg)
		return string(b)
	}
	expect := func(fields ...string) {
		t.Helper()
		raw := read()
		for _, f := range fields {
			if !strings.Contains(raw, f) || strings.Contains(raw, "private text") {
				t.Fatalf("expected %q in %s", f, raw)
			}
		}
	}
	send("invalid", "events/stream", map[string]any{"name": "hive.mention", "heartbeatMs": 0})
	expect(`"code":-32602`)
	send("a", "events/stream", map[string]any{"name": "hive.mention", "arguments": map[string]string{"channelId": "c:1"}, "cursor": "old", "maxAgeMs": 100, "heartbeatMs": 1})
	expect("notifications/events/active", `"cursor":"old"`, `"truncated":true`, `"heartbeatMs":1000`, `"io.modelcontextprotocol/subscriptionId":"a"`)
	expect("notifications/events/event", `"cursor":"current"`, `"eventId":"11"`)
	send(float64(2), "events/stream", map[string]any{"name": "hive.thread_reply", "arguments": map[string]string{"channelId": "c:1"}, "heartbeatMs": 1000})
	expect("notifications/events/active", `"io.modelcontextprotocol/subscriptionId":2`)
	send("labels", "events/stream", map[string]any{"name": "hive.label_match", "arguments": map[string]any{"channelId": "c:1", "labelFilters": []string{"type=bug"}}, "cursor": "old"})
	expect("notifications/events/active", `"cursor":"old"`, `"io.modelcontextprotocol/subscriptionId":"labels"`)
	expect("notifications/events/event", `"eventId":"label_match:11"`, `"cursor":"current"`, `"data":{"channelId":"c:1","messageId":"12"}`)
	send("list", "events/list", map[string]any{})
	expect(`"delivery":["push","poll"]`, "channelId")
	send(nil, "notifications/cancelled", map[string]any{"requestId": "a"})
	select {
	case kind := <-stopped:
		if kind != "mention" {
			t.Fatal(kind)
		}
	case <-ctx.Done():
		t.Fatal("cancellation timed out")
	}
	conn.Close()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("server did not stop on EOF")
	}
}

func TestStreamHeartbeatAndRevocation(t *testing.T) {
	resume := make(chan struct{})
	calls := 0
	fetch := func(context.Context, api.Request) (api.Result, error) {
		calls++
		if calls > 1 {
			<-resume
			return api.Result{}, &api.Error{Code: "forbidden"}
		}
		return api.Result{Cursor: "pos"}, nil
	}
	var kinds []string
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	err := stream(ctx, fetch, api.Request{}, "hive.mention", 20, func(kind string, params map[string]any) error {
		if kind == "heartbeat" {
			if params["cursor"] != "pos" {
				t.Fatal(params)
			}
			if len(kinds) > 1 {
				return nil
			}
			close(resume)
		}
		kinds = append(kinds, kind)
		if kind == "terminated" && params["error"].(*jsonrpc.Error).Code != -32024 {
			t.Fatal(params)
		}
		return nil
	})
	if err != nil || strings.Join(kinds, ",") != "active,heartbeat,terminated" {
		t.Fatalf("%v %v", kinds, err)
	}
}

func TestFilteredPollRequiresUpdatedServer(t *testing.T) {
	cs := eventClient(t, "2026-07-28", true, func(context.Context, api.Request) (api.Result, error) { return api.Result{Cursor: "unfiltered"}, nil })
	_, err := sdk.CallCustomMethod[*pollParams, *pollResult](t.Context(), cs, "events/poll", &pollParams{Name: "hive.mention", Arguments: map[string]any{"channelId": "c:1"}})
	wantRPCError(t, err, -32026)
}
