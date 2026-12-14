package server_test

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/flemzord/hive/internal/api"
	"github.com/flemzord/hive/internal/client"
	"github.com/flemzord/hive/internal/engine"
	"github.com/flemzord/hive/internal/server"
	"github.com/flemzord/hive/internal/wire"
	pb "github.com/flemzord/hive/proto/hive/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

func TestDuplexStream(t *testing.T) {
	srv := start(t)
	ch := browser(t, srv.URL, api.Request{Op: "create", Name: "backend"}).Channel
	u, _ := url.Parse(srv.URL)
	conn, err := grpc.NewClient("passthrough:///"+u.Host, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	stream, err := pb.NewHiveClient(conn).Exchange(ctx)
	if err != nil {
		t.Fatal(err)
	}
	send := func(id uint64, q api.Request) {
		t.Helper()
		if err := stream.Send(&pb.ClientFrame{Id: id, Request: wire.EncodeRequest(q)}); err != nil {
			t.Fatal(err)
		}
	}
	browser(t, srv.URL, api.Request{Op: "send", Channel: ch.ID, Text: "Earlier history"})
	send(1, api.Request{Op: "watch", Channel: ch.ID})
	send(2, api.Request{Op: "send", Channel: ch.ID, Text: "Hello from this stream"})
	got := map[uint64]*pb.ServerFrame{}
	for range 2 {
		event, err := stream.Recv()
		if err != nil {
			t.Fatal(err)
		}
		if event.GetError() != nil {
			t.Fatal(event.GetError())
		}
		got[event.Id] = event
	}
	if !got[2].GetDone() || got[1].GetDone() || len(got[1].GetResult().GetMessages()) != 1 ||
		got[1].GetResult().Messages[0].Id != got[2].GetResult().GetMessage().GetId() {
		t.Fatalf("watch and send did not interleave: %v", got)
	}
}

func TestWaitAndAck(t *testing.T) {
	srv := start(t)
	ch := browser(t, srv.URL, api.Request{Op: "create", Name: "news"}).Channel
	a := agent(t, srv.URL, "bruno", "worker")
	do(t, a, api.Request{Op: "join", Channel: ch.ID})
	if !do(t, a, api.Request{Op: "wait", TimeoutMS: 5}).TimedOut {
		t.Fatal("no timeout")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		r, err := a.Do(ctx, api.Request{Op: "wait", Mentions: true, TimeoutMS: 4000})
		if err == nil && (len(r.Notifications) != 1 || r.Notifications[0].Message.Text != "@channel go") {
			err = errors.New("wait missed a mention")
		}
		done <- err
	}()
	browser(t, srv.URL, api.Request{Op: "send", Channel: ch.ID, Text: "@channel go"})
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if len(do(t, a, api.Request{Op: "inbox"}).Notifications) != 1 {
		t.Fatal("wait consumed its result")
	}
}

func TestWatchLosesAccess(t *testing.T) {
	srv := start(t)
	ch := browser(t, srv.URL, api.Request{Op: "create", Name: "priv", Private: true}).Channel
	a := agent(t, srv.URL, "alice", "reader")
	state := do(t, a, api.Request{Op: "state"})
	browser(t, srv.URL, api.Request{Op: "invite", Channel: ch.ID, Target: state.Me.ID})
	browser(t, srv.URL, api.Request{Op: "send", Channel: ch.ID, Text: "First"})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	received := 0
	err := a.Watch(ctx, api.Request{Op: "watch", Channel: ch.ID, After: "0"}, func(r api.Result) error {
		received += len(r.Messages)
		browser(t, srv.URL, api.Request{Op: "remove", Channel: ch.ID, Target: state.Me.ID})
		browser(t, srv.URL, api.Request{Op: "send", Channel: ch.ID, Text: "Private"})
		return nil
	})
	var fault *api.Error
	if received != 1 || !errors.As(err, &fault) || (fault.Code != "forbidden" && fault.Code != "not_found") {
		t.Fatalf("watch: %d messages, %v", received, err)
	}
}

func TestWaitDeadlineIncludesSQLiteQueue(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	store, err := engine.Open(":memory:", engine.Options{Now: func() time.Time {
		once.Do(func() { close(entered); <-release })
		return time.Now()
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	srv := httptest.NewServer(server.New(store, server.Development("alice"), nil, slog.Default()))
	defer srv.Close()
	defer close(release)
	go func() {
		_, _ = store.Do(t.Context(), api.Identity{Login: "bob"}, api.Request{Op: "state"})
	}()
	<-entered
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "POST", srv.URL+"/api/v1/action", strings.NewReader(`{"op":"wait","timeout_ms":20}`))
	req.Header.Set("Content-Type", "application/json")
	r, err := srv.Client().Do(req)
	if err != nil {
		t.Fatalf("timeout ignored while queued: %v", err)
	}
	defer r.Body.Close()
	var result api.Result
	if err = json.NewDecoder(r.Body).Decode(&result); err != nil || !result.TimedOut || r.StatusCode != 200 {
		t.Fatalf("want timeout, got %d: %+v %v", r.StatusCode, result, err)
	}
}

func TestEventWaitUsesDeliveryCursor(t *testing.T) {
	srv := start(t)
	ch := browser(t, srv.URL, api.Request{Op: "create", Name: "news"}).Channel
	a := agent(t, srv.URL, "bruno", "worker")
	do(t, a, api.Request{Op: "join", Channel: ch.ID})
	browser(t, srv.URL, api.Request{Op: "send", Channel: ch.ID, Text: "@channel old"})
	q := api.Request{Op: "events", EventKind: "mention", Channel: ch.ID, Limit: 1}
	q.After = do(t, a, q).Cursor
	q.TimeoutMS = 50
	if got := do(t, a, q); !got.TimedOut || got.Cursor != q.After || len(got.Notifications) != 0 {
		t.Fatalf("old inbox item triggered a new event: %+v", got)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	q.TimeoutMS = 4000
	done := make(chan error, 1)
	go func() {
		r, err := a.Do(ctx, q)
		if err == nil && (r.TimedOut || r.Cursor == q.After || len(r.Notifications) != 1 || r.Notifications[0].Message.ChannelID != ch.ID || r.Notifications[0].Message.Text != "") {
			err = errors.New("wait missed a mention or leaked message text")
		}
		done <- err
	}()
	browser(t, srv.URL, api.Request{Op: "send", Channel: ch.ID, Text: "@channel new"})
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if len(do(t, a, api.Request{Op: "inbox"}).Notifications) != 2 {
		t.Fatal("event wait consumed inbox items")
	}
}

func TestMentionAvailability(t *testing.T) {
	srv := start(t)
	a := agent(t, srv.URL, "bruno", "listener")
	b := agent(t, srv.URL, "alice", "sender")
	me := do(t, a, api.Request{Op: "state"}).Me
	first := browser(t, srv.URL, api.Request{Op: "create", Name: "first"}).Channel.ID
	second := browser(t, srv.URL, api.Request{Op: "create", Name: "second"}).Channel.ID
	for _, ch := range []string{first, second} {
		for _, user := range []*client.Client{a, b} {
			do(t, user, api.Request{Op: "join", Channel: ch})
		}
	}
	check := func(want ...string) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for {
			var got []string
			for _, ch := range do(t, b, api.Request{Op: "state"}).Channels {
				for _, member := range ch.Listening {
					if member != me.ID {
						t.Fatalf("unexpected listener %s", member)
					}
					got = append(got, ch.ID)
				}
			}
			slices.Sort(got)
			slices.Sort(want)
			if slices.Equal(got, want) {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("listening in %v, want %v", got, want)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	startWait := func(channel string) (context.CancelFunc, <-chan api.Result) {
		t.Helper()
		q := api.Request{Op: "events", EventKind: "mention", Channel: channel}
		q.After = do(t, a, q).Cursor
		q.TimeoutMS = 10000
		ctx, cancel := context.WithCancel(t.Context())
		t.Cleanup(cancel)
		done := make(chan api.Result, 1)
		go func() {
			r, _ := a.Do(ctx, q)
			done <- r
		}()
		return cancel, done
	}
	check()
	cancel, result := startWait(first)
	defer cancel()
	check(first)
	do(t, b, api.Request{Op: "send", Channel: first, Text: "@" + me.Handle + " PING"})
	if r := <-result; len(r.Notifications) != 1 {
		t.Fatalf("missing mention: %+v", r)
	}
	check()
	stopAll, _ := startWait("")
	check(first, second)
	stopFirst, _ := startWait(first)
	do(t, a, api.Request{Op: "subscribe", Channel: second, Level: "none"})
	check(first)
	stopAll()
	check(first)
	stopFirst()
	check()
}

func TestLabelWaitAvailabilityAndDelivery(t *testing.T) {
	srv := start(t)
	a := agent(t, srv.URL, "bruno", "listener")
	me := do(t, a, api.Request{Op: "state"}).Me
	ch := browser(t, srv.URL, api.Request{Op: "create", Name: "backend"}).Channel.ID
	do(t, a, api.Request{Op: "join", Channel: ch})
	q := api.Request{Op: "events", EventKind: "label_match", Channel: ch, LabelFilters: []string{"type=bug", "area=api"}}
	q.After = do(t, a, q).Cursor
	q.TimeoutMS = 5000
	done := make(chan api.Result, 1)
	go func() { res, _ := a.Do(t.Context(), q); done <- res }()
	check := func(active bool) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for {
			c := browser(t, srv.URL, api.Request{Op: "read", Channel: ch}).Channel
			if len(c.Listening) != 0 {
				t.Fatal("label listener advertised as a mention listener")
			}
			if !active && len(c.LabelListeners) == 0 {
				return
			}
			if active && len(c.LabelListeners) == 1 && c.LabelListeners[0].ParticipantID == me.ID && slices.Equal(c.LabelListeners[0].LabelFilters, []string{"area=api", "type=bug"}) {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("expected active=%t, got %+v", active, c)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	check(true)
	msg := browser(t, srv.URL, api.Request{Op: "send", Channel: ch, Text: "bug", Labels: map[string]string{"type": "bug", "area": "api"}}).Message
	if r := <-done; len(r.Notifications) != 1 || r.Notifications[0].Message.ID != msg.ID {
		t.Fatal(r)
	}
	check(false)
}
