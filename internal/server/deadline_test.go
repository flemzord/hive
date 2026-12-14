package server

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"testing/synctest"
	"time"

	"github.com/flemzord/hive/internal/api"
	"github.com/flemzord/hive/internal/engine"
	pb "github.com/flemzord/hive/proto/hive/v1"
)

type singleWaitStream struct {
	pb.Hive_ExchangeServer
	ctx      context.Context
	request  *pb.ClientFrame
	response *pb.ServerFrame
}

func (s *singleWaitStream) Context() context.Context { return s.ctx }
func (s *singleWaitStream) Recv() (*pb.ClientFrame, error) {
	if s.request == nil {
		return nil, io.EOF
	}
	req := s.request
	s.request = nil
	return req, nil
}
func (s *singleWaitStream) Send(f *pb.ServerFrame) error { s.response = f; return nil }

func TestFirstWaitUsesRemainingFractionOfMillisecond(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var admissionDelay time.Duration
		db, err := engine.Open(":memory:", engine.Options{Now: func() time.Time {
			if admissionDelay > 0 {
				time.Sleep(admissionDelay)
				admissionDelay = 0
			}
			return time.Now()
		}})
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		alice, bruno := api.Identity{Login: "alice"}, api.Identity{Login: "bruno"}
		ctx := context.WithValue(t.Context(), identityKey{}, alice)
		for _, act := range []struct {
			actor   api.Identity
			request api.Request
		}{
			{alice, api.Request{Op: "create", Name: "team"}},
			{bruno, api.Request{Op: "join", Channel: "team"}},
			{bruno, api.Request{Op: "send", Channel: "team", Text: "@alice hello"}},
		} {
			if _, err := db.Do(ctx, act.actor, act.request); err != nil {
				t.Fatal(err)
			}
		}
		srv := New(db, nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
		for _, empty := range []bool{false, true} {
			if empty {
				inbox, err := db.Do(ctx, alice, api.Request{Op: "inbox"})
				if err != nil {
					t.Fatal(err)
				}
				if _, err = db.Do(ctx, alice, api.Request{Op: "ack", Notification: inbox.Notifications[0].ID}); err != nil {
					t.Fatal(err)
				}
			}
			stream := &singleWaitStream{ctx: ctx, request: &pb.ClientFrame{Id: 1, Request: &pb.Request{Op: "wait", TimeoutMs: 1}}}
			admissionDelay = 250 * time.Microsecond
			start := time.Now()
			if err := srv.Exchange(stream); err != nil {
				t.Fatal(err)
			}
			result := stream.response.GetResult()
			if result == nil {
				t.Fatalf("no response: %v", stream.response)
			}
			if !empty && len(result.Notifications) != 1 {
				t.Errorf("an existing notification should be delivered before the deadline: %v", result)
			}
			if empty && (!result.TimedOut || time.Since(start) != time.Millisecond) {
				t.Errorf("empty inbox should time out at 1 ms including admission, got %v after %v", result, time.Since(start))
			}
		}
	})
}

type admissionStream struct {
	singleWaitStream
	requests  chan *pb.ClientFrame
	responses chan *pb.ServerFrame
}

func (s *admissionStream) Recv() (*pb.ClientFrame, error) {
	f, ok := <-s.requests
	if !ok {
		return nil, io.EOF
	}
	return f, nil
}

func (s *admissionStream) Send(f *pb.ServerFrame) error {
	s.responses <- f
	return nil
}

func TestWaitAdmissionAfterPassivePoll(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		block := false
		locked, release := make(chan struct{}), make(chan struct{})
		db, err := engine.Open(":memory:", engine.Options{Now: func() time.Time {
			if block {
				block = false
				close(locked)
				<-release
			}
			return time.Now()
		}})
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		alice := api.Identity{Login: "alice"}
		ctx := context.WithValue(t.Context(), identityKey{}, alice)
		srv := New(db, nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
		stream := &admissionStream{singleWaitStream: singleWaitStream{ctx: ctx}, requests: make(chan *pb.ClientFrame), responses: make(chan *pb.ServerFrame)}
		done := make(chan error, 1)
		go func() { done <- srv.Exchange(stream) }()
		changed := srv.subscribe()
		stream.requests <- &pb.ClientFrame{Id: 1, Request: &pb.Request{Op: "events", EventKind: "mention"}}
		if f := <-stream.responses; f.GetResult().GetCursor() == "" {
			t.Fatal(f)
		}
		select {
		case <-changed:
			t.Fatal("passive poll announced presence")
		default:
		}

		// Hold the database lock longer than the wait budget.
		block = true
		go func() { _, _ = db.Do(ctx, alice, api.Request{Op: "state"}) }()
		<-locked
		stream.requests <- &pb.ClientFrame{Id: 2, Request: &pb.Request{Op: "wait", TimeoutMs: 1}}
		synctest.Wait()
		time.Sleep(time.Millisecond)
		synctest.Wait()
		select {
		case f := <-stream.responses:
			if !f.GetResult().GetTimedOut() {
				t.Error(f)
			}
		default:
			t.Error("wait did not expire while queuing for admission")
		}
		close(release)
		stream.requests <- &pb.ClientFrame{Id: 3, Request: &pb.Request{Op: "state"}}
		close(stream.requests)
		for f := range stream.responses {
			if f.Id == 3 {
				if f.GetResult().GetMe() == nil {
					t.Error(f)
				}
				break
			}
		}
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	})
}

func TestEventWaitAllowsConcurrentReadsAndCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		db, err := engine.Open(":memory:", engine.Options{})
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		ctx, cancel := context.WithCancel(context.WithValue(t.Context(), identityKey{}, api.Identity{Login: "alice"}))
		defer cancel()
		srv := New(db, nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
		stream := &admissionStream{singleWaitStream: singleWaitStream{ctx: ctx}, requests: make(chan *pb.ClientFrame), responses: make(chan *pb.ServerFrame)}
		defer close(stream.requests)
		done := make(chan error, 1)
		go func() { done <- srv.Exchange(stream) }()
		changed := srv.subscribe()
		stream.requests <- &pb.ClientFrame{Id: 1, Request: &pb.Request{Op: "events", EventKind: "mention"}}
		cursor := (<-stream.responses).GetResult().GetCursor()
		if cursor == "" {
			t.Fatal("missing initial cursor")
		}
		stream.requests <- &pb.ClientFrame{Id: 2, Request: &pb.Request{Op: "events", EventKind: "mention", TimeoutMs: 60000, After: cursor}}
		synctest.Wait()
		stream.requests <- &pb.ClientFrame{Id: 3, Request: &pb.Request{Op: "events", EventKind: "reply"}}
		if f := <-stream.responses; f.Id != 3 || f.GetResult().GetCursor() == "" {
			t.Fatal(f)
		}
		select {
		case <-changed:
			t.Fatal("passive wait announced presence")
		default:
		}
		cancel()
		if err := <-done; err != context.Canceled {
			t.Fatalf("exchange after cancellation: %v", err)
		}
	})
}
