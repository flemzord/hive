package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/flemzord/hive/internal/api"
	"github.com/flemzord/hive/internal/wire"
	pb "github.com/flemzord/hive/proto/hive/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := ctx.Value(identityKey{}).(api.Identity)
	disconnect, err := s.db.Connect(ctx, id)
	if err != nil {
		writeError(w, fault(err))
		return
	}
	s.streams.Add(1)
	defer func() { disconnect(); s.streams.Add(-1); s.notify() }()
	s.notify()
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("X-Accel-Buffering", "no")
	ctrl := http.NewResponseController(w)
	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()
	data := "data: refresh\n\n"
	for {
		s.mu.Lock()
		changed, availability := s.changed, s.availability
		s.mu.Unlock()
		_ = ctrl.SetWriteDeadline(time.Now().Add(10 * time.Second))
		if _, err = io.WriteString(w, data); err != nil || ctrl.Flush() != nil {
			return
		}
		_ = ctrl.SetWriteDeadline(time.Time{})
		select {
		case <-ctx.Done():
			return
		case <-heartbeat.C:
			data = ": keepalive\n\n"
		case <-availability:
			data = "data: refresh\n\n"
		case <-changed:
			data = "data: refresh\n\n"
		}
	}
}

func waitDuration(ms int) (time.Duration, error) {
	if ms < 0 || ms > 3600000 {
		return 0, &api.Error{Code: "invalid", Message: "timeout_ms must be between 0 and 3600000"}
	}
	if ms == 0 {
		return time.Minute, nil
	}
	return time.Duration(ms) * time.Millisecond, nil
}

func (s *Server) wait(ctx context.Context, id api.Identity, q api.Request, start time.Time) (api.Result, error) {
	d, err := waitDuration(q.TimeoutMS)
	if err != nil {
		return api.Result{}, err
	}
	waiting, cancel := context.WithDeadline(ctx, start.Add(d))
	defer cancel()
	timeout := api.Result{TimedOut: true}
	if q.Op == "events" {
		// Never advance past undelivered events, even if the deadline
		// expires while queued for a transaction.
		timeout.Cursor = q.After
	} else {
		q.Op = "inbox"
	}
	for {
		changed := s.subscribe()
		res, err := s.db.Do(waiting, id, q)
		if waiting.Err() != nil {
			if ctx.Err() != nil {
				return api.Result{}, ctx.Err()
			}
			return timeout, nil
		}
		if err != nil || len(res.Notifications) > 0 || (q.Op == "events" && res.Cursor != q.After) {
			return res, err
		}
		// Only advertise a validated, pending mention or label stream. Baselines,
		// one-shot inbox waits and other event types do not qualify.
		if timeout.Me == nil && q.Op == "events" && (q.EventKind == "mention" || q.EventKind == "label_match") && id.Session.ID != "" && res.Me != nil {
			release := s.db.TrackStream(res.Me.ID, q.Channel, q.LabelFilters)
			s.refreshAvailability()
			defer func() { release(); s.refreshAvailability() }()
		}
		timeout.Me = res.Me
		select {
		case <-ctx.Done():
			return api.Result{}, ctx.Err()
		case <-waiting.Done():
			if ctx.Err() != nil {
				return api.Result{}, ctx.Err()
			}
			return timeout, nil
		case <-changed:
		}
	}
}

// watchStart establishes the cursor synchronously. A later send on the same
// stream cannot move the tail before this subscription has been registered.
func (s *Server) watchStart(ctx context.Context, id api.Identity, q api.Request) (api.Request, api.Result, <-chan struct{}, error) {
	start := time.Now()
	read := api.Request{Op: "read", Channel: q.Channel, After: q.After, Limit: 100}
	if q.After == "" {
		read.Limit = 1
	}
	changed := s.subscribe()
	page, err := s.db.Do(ctx, id, read)
	s.record(ctx, id, "watch", start, err)
	if q.After == "" {
		read.After = "0"
		if len(page.Messages) > 0 {
			read.After = page.Messages[0].ID
		}
		page = api.Result{}
		read.Limit = 100
	}
	return read, page, changed, err
}

func (s *Server) watch(ctx context.Context, id api.Identity, req api.Request, page api.Result, changed <-chan struct{}, send func(api.Result) error) error {
	for {
		n := len(page.Messages)
		if n > 0 {
			if err := send(page); err != nil {
				return err
			}
			req.After = page.Messages[n-1].ID
		}
		if n < req.Limit {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-changed:
			}
		}
		// Subscribe before reading so a commit during the query cannot be lost.
		changed = s.subscribe()
		var err error
		page, err = s.db.Do(ctx, id, req)
		if err != nil {
			return err
		}
	}
}

func frame(id uint64, r api.Result, err error, done bool) *pb.ServerFrame {
	f := &pb.ServerFrame{Id: id, Done: done}
	if err != nil {
		e := fault(err)
		f.Response = &pb.ServerFrame_Error{Error: &pb.Error{Code: e.Code, Message: e.Message}}
	} else {
		f.Response = &pb.ServerFrame_Result{Result: wire.EncodeResult(r)}
	}
	return f
}

// Exchange serializes normal operations in client order. Long reads can emit
// events while later commands run. Only this goroutine writes to the stream.
func (s *Server) Exchange(stream pb.Hive_ExchangeServer) error {
	ctx, cancel := context.WithCancel(stream.Context())
	defer cancel()
	id := ctx.Value(identityKey{}).(api.Identity)
	first, err := stream.Recv()
	if errors.Is(err, io.EOF) {
		return nil
	}
	if err != nil {
		return err
	}
	if sess := first.Session; sess != nil {
		if sess.Id == "" {
			return status.Error(codes.InvalidArgument, "empty session id")
		}
		id.Session = api.Session{ID: sess.Id, Name: sess.Name, Tool: sess.Tool}
	}
	firstStart := time.Now()
	// A host checking for notifications must not keep an idle agent online.
	// Admit the participant for presence only on the first interactive command.
	var disconnect func()
	s.streams.Add(1)
	defer func() {
		cancel()
		if disconnect != nil {
			disconnect()
		}
		s.streams.Add(-1)
	}()
	type received struct {
		cmd *pb.ClientFrame
		err error
	}
	in := make(chan received)
	go func() {
		for {
			next, err := stream.Recv()
			select {
			case in <- received{next, err}:
			case <-ctx.Done():
				return
			}
			if err != nil {
				return
			}
		}
	}()
	out := make(chan *pb.ServerFrame)
	emit := func(f *pb.ServerFrame) error {
		select {
		case out <- f:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	active := 0
	var previous uint64
	handle := func(cmd *pb.ClientFrame) error {
		if cmd.Id <= previous || cmd.Request == nil || (previous > 0 && cmd.Session != nil) {
			return status.Error(codes.InvalidArgument, "expected increasing frame id, request and stable session")
		}
		previous = cmd.Id
		// Reuse the exact start time for the first wait. Converting its
		// remaining budget to whole milliseconds can discard the entire wait.
		start := time.Now()
		if cmd == first {
			start = firstStart
		}
		if disconnect == nil && cmd.Request.GetOp() != "events" {
			// A wait can follow passive polls. Its own deadline includes
			// queuing for admission, and must not affect later commands.
			admission := ctx
			if cmd.Request.Op == "wait" {
				d, err := waitDuration(int(cmd.Request.TimeoutMs))
				if err != nil {
					return stream.Send(frame(cmd.Id, api.Result{}, err, true))
				}
				var stop context.CancelFunc
				admission, stop = context.WithDeadline(ctx, start.Add(d))
				defer stop()
			}
			release, err := s.db.Connect(admission, id)
			if err != nil {
				if admission.Err() != nil && ctx.Err() == nil {
					return stream.Send(frame(cmd.Id, api.Result{TimedOut: true}, nil, true))
				}
				return stream.Send(frame(cmd.Id, api.Result{}, err, true))
			}
			disconnect = release
			s.notify()
		}
		req := wire.DecodeRequest(cmd.Request)
		if req.Op != "watch" && !req.Waits() {
			res, err := s.run(ctx, id, req, start)
			return stream.Send(frame(cmd.Id, res, err, true))
		}
		if active >= 8 {
			return stream.Send(frame(cmd.Id, api.Result{}, &api.Error{Code: "invalid", Message: "at most eight pending reads per stream"}, true))
		}
		if req.Op == "watch" {
			read, page, changed, err := s.watchStart(ctx, id, req)
			if err != nil {
				return stream.Send(frame(cmd.Id, api.Result{}, err, true))
			}
			go func() {
				err := s.watch(ctx, id, read, page, changed, func(r api.Result) error { return emit(frame(cmd.Id, r, nil, false)) })
				_ = emit(frame(cmd.Id, api.Result{}, err, true))
			}()
		} else {
			go func() {
				res, err := s.run(ctx, id, req, start)
				_ = emit(frame(cmd.Id, res, err, true))
			}()
		}
		active++
		return nil
	}
	if err = handle(first); err != nil {
		return err
	}
	for in != nil || active > 0 {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case msg := <-in:
			if errors.Is(msg.err, io.EOF) {
				in = nil
				continue
			}
			if msg.err != nil {
				return msg.err
			}
			if err = handle(msg.cmd); err != nil {
				return err
			}
		case event := <-out:
			if event.Done {
				active--
			}
			if err = stream.Send(event); err != nil {
				return fmt.Errorf("send event: %w", err)
			}
		}
	}
	return nil
}

// Coalesce renewals and refresh browsers only. Waking every long poll on
// each listener change would cause unrelated agents to query SQLite.
func (s *Server) refreshAvailability() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.refreshPending || s.availability == nil {
		return
	}
	s.refreshPending = true
	time.AfterFunc(250*time.Millisecond, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		close(s.availability)
		s.availability = make(chan struct{})
		s.refreshPending = false
	})
}
