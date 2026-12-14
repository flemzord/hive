package mcp

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/flemzord/hive/internal/api"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

func testHook(pin string, key []byte) *webhookParams {
	p := &webhookParams{pollParams: pollParams{Name: "hive.mention"}}
	p.Delivery.Mode = "webhook"
	p.Delivery.URL = pin
	p.Delivery.Secret = "whsec_" + base64.StdEncoding.EncodeToString(key)
	return p
}

func TestWebhookRPC(t *testing.T) {
	ctx := t.Context()
	const pin = "https://receiver.example/hive"
	st, ct := sdk.NewInMemoryTransports()
	srv := New("test", nil)
	call := func(ctx context.Context, q api.Request) (api.Result, error) {
		if q.TimeoutMS > 0 {
			<-ctx.Done()
			return api.Result{}, ctx.Err()
		}
		return api.Result{Me: &api.Participant{ID: "agent"}, Cursor: "current"}, nil
	}
	registerWebhooks(ctx, srv, call, pin)
	ss, err := srv.Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	caps := &sdk.ClientCapabilities{}
	caps.AddExtension(eventsExtension, map[string]any{})
	client := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "1"}, &sdk.ClientOptions{Capabilities: caps})
	if err := sdk.AddSendingCustomMethod[*webhookParams, *webhookResult](client, "events/subscribe"); err != nil {
		t.Fatal(err)
	}
	if err := sdk.AddSendingCustomMethod[*webhookParams, *unsubscribeResult](client, "events/unsubscribe"); err != nil {
		t.Fatal(err)
	}
	cs, err := client.Connect(ctx, ct, &sdk.ClientSessionOptions{ProtocolVersion: "2026-07-28"})
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	p := testHook(pin, bytes.Repeat([]byte{1}, 32))
	result, err := sdk.CallCustomMethod[*webhookParams, *webhookResult](ctx, cs, "events/subscribe", p)
	if err != nil || result.Cursor != "current" || result.ID == "" || !result.RefreshBefore.After(time.Now()) {
		t.Fatalf("subscribe: %+v %v", result, err)
	}
	p.Delivery.Mode = ""
	p.Delivery.Secret = ""
	if _, err := sdk.CallCustomMethod[*webhookParams, *unsubscribeResult](ctx, cs, "events/unsubscribe", p); err != nil {
		t.Fatal(err)
	}
	_, err = sdk.CallCustomMethod[*webhookParams, *unsubscribeResult](ctx, cs, "events/unsubscribe", p)
	wantRPCError(t, err, -32023)
}

func TestWebhookValidation(t *testing.T) {
	for _, raw := range []string{"", "http://example.org", "https:///path", "https://user@localhost/", "https://localhost/#fragment"} {
		if ValidWebhookURL(raw) {
			t.Fatalf("accepted %q", raw)
		}
	}
	ctx := t.Context()
	const pin = "https://receiver.example/hive"
	if !ValidWebhookURL(pin) {
		t.Fatal("valid pin rejected")
	}
	w := newWebhooks(ctx, func(context.Context, api.Request) (api.Result, error) {
		return api.Result{}, nil
	}, pin)
	key := bytes.Repeat([]byte{1}, 32)
	for _, p := range []*webhookParams{testHook(pin+"-other", key), testHook(pin, key[:23]), testHook(pin, bytes.Repeat(key, 3))} {
		_, err := w.subscribe(ctx, p)
		wantRPCError(t, err, jsonrpc.CodeInvalidParams)
	}
	_, err := w.subscribe(ctx, testHook(pin, key))
	wantRPCError(t, err, -32024)
}

func TestWebhookReplayRetryAndRotation(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	type post struct {
		header http.Header
		body   []byte
	}
	posts := make(chan post, 4)
	var attempts atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/receive" || r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("wrong delivery %s %s", r.Method, r.URL)
		}
		body, _ := io.ReadAll(r.Body)
		posts <- post{r.Header.Clone(), body}
		if attempts.Add(1) == 1 {
			http.Redirect(w, r, "/other", http.StatusTemporaryRedirect)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	pin := srv.URL + "/receive"
	waiting := make(chan struct{}, 1)
	stopped := make(chan struct{}, 1)
	w := newWebhooks(ctx, func(ctx context.Context, q api.Request) (api.Result, error) {
		if q.Op != "events" || q.Limit != 1 || q.EventKind != "mention" {
			t.Errorf("unexpected request: %+v", q)
		}
		if q.TimeoutMS > 0 {
			if q.MaxAgeMS != nil {
				t.Error("live delivery retained max age")
			}
			if q.After != "current" {
				t.Errorf("wrong watermark: %q", q.After)
			}
			waiting <- struct{}{}
			<-ctx.Done()
			stopped <- struct{}{}
			return api.Result{}, ctx.Err()
		}
		if attempts.Load() > 0 && q.MaxAgeMS != nil && *q.MaxAgeMS < 1000 {
			t.Error("retry moved the replay cutoff")
		}
		return api.Result{Me: &api.Participant{ID: "agent"}, Cursor: "current", Notifications: []api.Notification{{ID: "11", Message: api.Message{ID: "7", Text: "private text", AuthorID: "a", ChannelID: "c"}}}}, nil
	}, pin)
	w.client.Transport = srv.Client().Transport
	firstKey, secondKey := bytes.Repeat([]byte{1}, 32), bytes.Repeat([]byte{2}, 32)
	p := testHook(pin, firstKey)
	age := int64(100)
	p.MaxAgeMS = &age
	before := "start"
	p.Cursor = &before
	sub, err := w.subscribe(ctx, p)
	if err != nil || sub.Cursor != before {
		t.Fatalf("initial subscribe: %+v %v", sub, err)
	}
	receive := func(keys ...[]byte) string {
		t.Helper()
		select {
		case <-ctx.Done():
			t.Fatal("missing POST")
		case d := <-posts:
			var body map[string]any
			id := d.header.Get("webhook-id")
			stamp := d.header.Get("webhook-timestamp")
			if json.Unmarshal(d.body, &body) != nil || body["eventId"] != "11" || body["cursor"] != "current" || strings.Contains(string(d.body), "private") || !strings.HasPrefix(id, "msg_") || stamp == "" || d.header.Get("X-MCP-Subscription-Id") != sub.ID {
				t.Fatalf("unexpected delivery: %+v %s", d.header, d.body)
			}
			var expected []string
			for _, key := range keys {
				mac := hmac.New(sha256.New, key)
				mac.Write([]byte(id + "." + stamp + "." + string(d.body)))
				expected = append(expected, "v1,"+base64.StdEncoding.EncodeToString(mac.Sum(nil)))
			}
			if d.header.Get("webhook-signature") != strings.Join(expected, " ") {
				t.Fatal("invalid signature")
			}
			return id
		}
		return ""
	}
	id := receive(firstKey)
	p = testHook(pin, secondKey)
	p.Cursor = &before
	refresh, err := w.subscribe(ctx, p)
	if err != nil || refresh.ID != sub.ID || refresh.Cursor != before {
		t.Fatalf("refresh skipped pending event: %+v %v", refresh, err)
	}
	if receive(secondKey, firstKey) != id {
		t.Fatal("retry changed webhook-id")
	}
	select {
	case <-waiting:
	case <-ctx.Done():
		t.Fatal("never resumed after retry")
	}
	refresh, err = w.subscribe(ctx, p)
	if err != nil || refresh.Cursor != "current" {
		t.Fatalf("bad watermark: %+v %v", refresh, err)
	}
	if err := w.unsubscribe(ctx, p); err != nil {
		t.Fatal(err)
	}
	select {
	case <-stopped:
	case <-ctx.Done():
		t.Fatal("unsubscribe left worker running")
	}
	if attempts.Load() != 2 {
		t.Fatalf("unexpected attempts: %d", attempts.Load())
	}
}

func TestWebhookExpires(t *testing.T) {
	ctx := t.Context()
	const pin = "https://receiver.example/hive"
	stopped := make(chan struct{})
	w := newWebhooks(ctx, func(ctx context.Context, q api.Request) (api.Result, error) {
		if q.TimeoutMS > 0 {
			<-ctx.Done()
			close(stopped)
			return api.Result{}, ctx.Err()
		}
		return api.Result{Me: &api.Participant{ID: "agent"}, Cursor: "current"}, nil
	}, pin)
	p := testHook(pin, bytes.Repeat([]byte{1}, 32))
	ttl := int64(1000)
	p.TTL = &ttl
	if _, err := w.subscribe(ctx, p); err != nil {
		t.Fatal(err)
	}
	select {
	case <-stopped:
	case <-time.After(4 * time.Second):
		t.Fatal("TTL did not stop worker")
	}
	wantRPCError(t, w.unsubscribe(ctx, p), -32023)
}

func TestWebhookGapAndRevocation(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	posts := make(chan string, 3)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Type   string         `json:"type"`
			Cursor string         `json:"cursor"`
			Error  *jsonrpc.Error `json:"error"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if !strings.HasPrefix(r.Header.Get("webhook-id"), "msg_"+body.Type+"_") || r.Header.Get("webhook-signature") == "" {
			t.Errorf("control envelope missing headers: %v", r.Header)
		}
		if body.Type == "gap" && body.Cursor != "new" {
			t.Errorf("missing gap cursor: %+v", body)
		}
		if body.Type == "terminated" && (body.Error == nil || body.Error.Code != -32024) {
			t.Errorf("wrong termination error: %+v", body)
		}
		posts <- body.Type
		w.WriteHeader(http.StatusGone)
	}))
	defer srv.Close()
	w := newWebhooks(ctx, func(ctx context.Context, q api.Request) (api.Result, error) {
		switch q.After {
		case "":
			return api.Result{Me: &api.Participant{ID: "agent"}, Cursor: "old"}, nil
		case "old":
			return api.Result{Cursor: "new", Truncated: true}, nil
		default:
			return api.Result{}, &api.Error{Code: "forbidden"}
		}
	}, srv.URL)
	w.client.Transport = srv.Client().Transport
	p := testHook(srv.URL, bytes.Repeat([]byte{1}, 32))
	if _, err := w.subscribe(ctx, p); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"gap", "terminated"} {
		select {
		case got := <-posts:
			if got != want {
				t.Fatalf("expected %s, got %s", want, got)
			}
		case <-ctx.Done():
			t.Fatalf("missing %s", want)
		}
	}
	// Receiving the POST precedes the worker reading its HTTP response.
	// Wait for that worker to retire before testing a second unsubscribe.
	for {
		w.mu.Lock()
		retired := len(w.live) == 0
		w.mu.Unlock()
		if retired {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("terminated subscription remained active")
		case <-time.After(time.Millisecond):
		}
	}
	wantRPCError(t, w.unsubscribe(ctx, p), -32023)
}

func TestLabelWebhookScope(t *testing.T) {
	const pin = "https://receiver.example/hive"
	w := newWebhooks(t.Context(), func(context.Context, api.Request) (api.Result, error) {
		return api.Result{Me: &api.Participant{ID: "agent"}}, nil
	}, pin)
	lookup := func(filters ...any) string {
		t.Helper()
		p := testHook(pin, bytes.Repeat([]byte{1}, 32))
		p.Name = "hive.label_match"
		p.Arguments = map[string]any{"channelId": "c:1", "labelFilters": filters}
		id, _, _, err := w.lookup(t.Context(), p)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	id := lookup("status=open", "area")
	if id != lookup("area", "status=open", "area") || id == lookup("area", "status=review") {
		t.Fatal("webhook identity must include the filter set")
	}
}
