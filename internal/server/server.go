// Package server serves the web application and Hive's two network APIs on one listener.
package server

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/flemzord/hive/internal/api"
	"github.com/flemzord/hive/internal/engine"
	pb "github.com/flemzord/hive/proto/hive/v1"
	"google.golang.org/grpc"
)

type Authenticate func(*http.Request) (api.Identity, error)
type identityKey struct{}

type Server struct {
	pb.UnimplementedHiveServer
	db                       *engine.Engine
	authenticate             Authenticate
	log                      *slog.Logger
	grpc                     *grpc.Server
	web                      http.Handler
	mu                       sync.Mutex
	changed                  chan struct{}
	availability             chan struct{}
	refreshPending           bool
	calls, failed, latencyUS atomic.Uint64
	streams                  atomic.Int64
}

// Protocols enables unencrypted HTTP/2 exclusively on the development listener.
func Protocols(dev bool) *http.Protocols {
	p := new(http.Protocols)
	p.SetHTTP1(true)
	p.SetHTTP2(true)
	p.SetUnencryptedHTTP2(dev)
	return p
}

// Development is only used on a separate, explicitly enabled loopback listener.
func Development(defaultUser string) Authenticate {
	return func(r *http.Request) (api.Identity, error) {
		remote, _, err := net.SplitHostPort(r.RemoteAddr)
		host, _, hostErr := net.SplitHostPort(r.Host)
		if hostErr != nil {
			host = r.Host
		}
		if err != nil || !net.ParseIP(remote).IsLoopback() || !(net.ParseIP(host).IsLoopback() || strings.EqualFold(host, "localhost")) {
			return api.Identity{}, errors.New("development mode requires loopback")
		}
		user := strings.TrimSpace(r.Header.Get("X-Hive-Dev-User"))
		if user == "" {
			user = defaultUser
		}
		return api.Identity{Login: user, Name: user}, nil
	}
}

func New(db *engine.Engine, auth Authenticate, assets fs.FS, logger *slog.Logger) *Server {
	s := &Server{db: db, authenticate: auth, log: logger, changed: make(chan struct{}), availability: make(chan struct{}), grpc: grpc.NewServer(grpc.MaxRecvMsgSize(1 << 20))}
	pb.RegisterHiveServer(s.grpc, s)
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/action", s.action)
	mux.HandleFunc("GET /api/v1/events", s.events)
	mux.HandleFunc("GET /api/v1/metrics", s.metrics)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprintln(w, "ok") })
	if assets != nil {
		mux.Handle("GET /favicon.svg", http.FileServerFS(assets))
		dist, err := fs.Sub(assets, "dist")
		if err != nil {
			panic(err)
		}
		if _, err := fs.Stat(dist, "index.html"); err == nil {
			files := http.FileServerFS(dist)
			mux.Handle("GET /{$}", files)
			mux.Handle("GET /assets/", files)
		} else {
			mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
				http.Error(w, "Build the Hive web app with npm --prefix web run build, then recompile hived.", http.StatusServiceUnavailable)
			})
		}
	}
	s.web = http.NewCrossOriginProtection().Handler(mux)
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// Don't accept identity forwarded by HTTP headers in normal operation.
	id, err := s.authenticate(r)
	if err != nil || id.Login == "" {
		writeError(w, &api.Error{Code: "unauthenticated", Message: "a personal tailnet identity is required"})
		return
	}
	r = r.WithContext(context.WithValue(r.Context(), identityKey{}, id))
	if r.ProtoMajor == 2 && strings.HasPrefix(r.Header.Get("Content-Type"), "application/grpc") {
		s.grpc.ServeHTTP(w, r)
		return
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'; object-src 'none'; form-action 'self'")
	s.web.ServeHTTP(w, r)
}

func (s *Server) action(w http.ResponseWriter, r *http.Request) {
	typ, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || typ != "application/json" {
		writeError(w, &api.Error{Code: "invalid", Message: "Content-Type must be application/json"})
		return
	}
	body := http.MaxBytesReader(w, r.Body, 1<<20)
	dec := json.NewDecoder(body)
	dec.DisallowUnknownFields()
	var q api.Request
	if dec.Decode(&q) != nil || dec.Decode(new(any)) != io.EOF {
		writeError(w, &api.Error{Code: "invalid", Message: "expected a single Hive request, up to 1 MiB"})
		return
	}
	id := r.Context().Value(identityKey{}).(api.Identity)
	result, err := s.run(r.Context(), id, q, time.Now())
	if err != nil {
		writeError(w, fault(err))
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func fault(err error) *api.Error {
	var e *api.Error
	if errors.As(err, &e) {
		return e
	}
	return &api.Error{Code: "internal", Message: "Hive could not complete the request"}
}

func writeError(w http.ResponseWriter, e *api.Error) {
	status := http.StatusInternalServerError
	switch e.Code {
	case "invalid":
		status = http.StatusBadRequest
	case "unauthenticated":
		status = http.StatusUnauthorized
	case "forbidden":
		status = http.StatusForbidden
	case "not_found":
		status = http.StatusNotFound
	case "conflict", "label_conflict":
		status = http.StatusConflict
	}
	writeJSON(w, status, e)
}

// A mutation wakes readers; they re-check authorization and fetch the durable
// event, never a cached message. Taking a snapshot before reading avoids lost wakeups.
func (s *Server) subscribe() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.changed
}
func (s *Server) notify() {
	s.mu.Lock()
	defer s.mu.Unlock()
	close(s.changed)
	s.changed = make(chan struct{})
}

func (s *Server) record(ctx context.Context, id api.Identity, op string, start time.Time, err error) {
	s.calls.Add(1)
	took := time.Since(start)
	s.latencyUS.Add(uint64(took.Microseconds()))
	code := "ok"
	if err != nil {
		code = fault(err).Code
		s.failed.Add(1)
	}
	// Session identifiers can be tool-specific. Only log a fingerprint.
	actor := "human"
	if id.Session.ID != "" {
		sum := sha256.Sum256([]byte(id.Login + "\x00" + id.Session.ID))
		actor = fmt.Sprintf("%x", sum[:12])
	}
	if code == "invalid" || len(op) > 32 {
		op = "invalid"
	}
	s.log.InfoContext(ctx, "hive.action", "login", id.Login, "session", actor, "op", op, "result", code, "elapsed", took)
}

func (s *Server) run(ctx context.Context, id api.Identity, q api.Request, start time.Time) (out api.Result, err error) {
	defer func() { s.record(ctx, id, q.Op, start, err) }()
	if q.Waits() {
		return s.wait(ctx, id, q, start)
	}
	out, err = s.db.Do(ctx, id, q)
	if err == nil {
		switch q.Op {
		case "state", "read", "inbox", "events", "label_history":
		default:
			s.notify()
		}
	}
	return out, err
}

func (s *Server) metrics(w http.ResponseWriter, r *http.Request) {
	id := r.Context().Value(identityKey{}).(api.Identity)
	res, err := s.db.Do(r.Context(), id, api.Request{Op: "state", Limit: 1})
	if err != nil {
		writeError(w, fault(err))
		return
	}
	if res.Me.Role != "admin" {
		writeError(w, &api.Error{Code: "forbidden", Message: "server administrator required"})
		return
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	fmt.Fprintf(w, "hive_requests_total %d\nhive_errors_total %d\nhive_request_duration_seconds_sum %f\nhive_streams %d\n", s.calls.Load(), s.failed.Load(), float64(s.latencyUS.Load())/1e6, s.streams.Load())
}

func (s *Server) Maintain(ctx context.Context) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := s.db.Maintain(ctx); err != nil {
				s.log.Error("Hive maintenance failed", "error", err)
			}
			s.notify()
		}
	}
}

// PublishGitHub is called only by the signed webhook listener. As for normal
// sends, wake browser and agent streams only after a successful commit.
func (s *Server) PublishGitHub(ctx context.Context, delivery, digest string, req api.Request) (bool, error) {
	created, err := s.db.PublishGitHub(ctx, delivery, digest, req)
	return s.deliveryResult(ctx, "GitHub", delivery, created, err)
}

func (s *Server) PublishIncidentIO(ctx context.Context, delivery, digest string, req api.Request) (bool, error) {
	created, err := s.db.PublishIncidentIO(ctx, delivery, digest, req)
	return s.deliveryResult(ctx, "incident.io", delivery, created, err)
}

func (s *Server) deliveryResult(ctx context.Context, source, delivery string, created bool, err error) (bool, error) {
	if err != nil {
		s.log.ErrorContext(ctx, source+" delivery failed", "delivery", delivery, "result", fault(err).Code)
	} else if created {
		s.notify()
		s.log.InfoContext(ctx, source+" delivery committed", "delivery", delivery)
	}
	return created, err
}
