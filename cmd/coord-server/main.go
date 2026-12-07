package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/formancehq/slack-agent/internal/coord"
	"github.com/formancehq/slack-agent/internal/httpapi"
	"github.com/formancehq/slack-agent/internal/identity"
	"github.com/jackc/pgx/v5/pgxpool"
)

var version = "dev"

func main() {
	if len(os.Args) == 2 && os.Args[1] == "version" {
		fmt.Println(version)
		return
	}
	if len(os.Args) < 2 || os.Args[1] != "serve" {
		fmt.Fprintln(os.Stderr, "usage: coord-server serve --config PATH")
		os.Exit(2)
	}
	flags := flag.NewFlagSet("serve", flag.ExitOnError)
	configPath := flags.String("config", "", "chemin du fichier TOML")
	_ = flags.Parse(os.Args[2:])
	if *configPath == "" || flags.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "--config PATH requis")
		os.Exit(2)
	}
	if err := start(*configPath); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func start(path string) error {
	file, err := os.Open(path)
	if err != nil {
		return errors.New("fichier de configuration inaccessible")
	}
	cfg, err := decodeConfig(file)
	_ = file.Close()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return serve(ctx, cfg)
}

func serve(ctx context.Context, cfg config) error {
	setup, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	telemetry, closeTelemetry, err := coord.NewTelemetry(setup, cfg.TelemetryURL)
	if err != nil {
		return err
	}
	poolCfg, err := pgxpool.ParseConfig(cfg.DatabaseURL)
	if err != nil {
		return errors.New("configuration PostgreSQL invalide")
	}
	poolCfg.ConnConfig.Tracer = telemetry
	poolCfg.ConnConfig.RuntimeParams["synchronous_commit"] = "on"
	pool, err := pgxpool.NewWithConfig(setup, poolCfg)
	if err != nil {
		return errors.New("initialisation de PostgreSQL impossible")
	}
	defer pool.Close()
	defer func() {
		closing, stop := context.WithTimeout(context.Background(), 3*time.Second)
		defer stop()
		_ = closeTelemetry(closing)
	}()
	if err := migrate(setup, pool); err != nil {
		return err
	}
	auth, err := identity.New(setup, pool, identity.Config{
		IssuerURL: cfg.OIDCIssuer, ClientID: cfg.OIDCClientID, PublicURL: cfg.PublicURL,
	})
	if err != nil {
		return err
	}
	store := &coord.Store{Pool: pool, WaitCapacity: cfg.MaxWaits}
	live, stopLive := context.WithCancel(context.Background())
	defer stopLive()
	listenerDone := make(chan struct{})
	go func() {
		defer close(listenerDone)
		store.Listen(live)
	}()
	defer func() {
		stopLive()
		<-listenerDone
	}()
	ready := new(atomic.Bool)
	ready.Store(true)
	handler := application(pool, auth, store, ready, telemetry)
	server := http.Server{
		Addr: cfg.ListenAddress, Handler: telemetry.HTTP(handler), ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout: 15 * time.Second, WriteTimeout: 75 * time.Second, IdleTimeout: 90 * time.Second,
		BaseContext: func(net.Listener) context.Context { return live },
	}
	done := make(chan error, 1)
	go func() { done <- server.ListenAndServe() }()
	select {
	case err := <-done:
		if !errors.Is(err, http.ErrServerClosed) {
			return errors.New("serveur HTTP indisponible")
		}
		return nil
	case <-ctx.Done():
		ready.Store(false)
		stopLive()
		drain, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := server.Shutdown(drain); err != nil {
			_ = server.Close()
			return errors.New("arrêt HTTP hors délai")
		}
		return nil
	}
}

func application(pool *pgxpool.Pool, auth *identity.Service, store *coord.Store, ready *atomic.Bool, telemetry *coord.Telemetry) http.Handler {
	mux := http.NewServeMux()
	httpapi.RegisterAuth(mux, auth)
	httpapi.RegisterProduct(mux, store, func(r *http.Request) (coord.Actor, error) {
		principal, err := auth.Authenticate(r)
		if errors.Is(err, identity.ErrUnavailable) {
			return coord.Actor{}, coord.ErrUnavailable
		}
		if err != nil {
			return coord.Actor{}, coord.ErrAuthentication
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead && principal.AgentID == "" && !auth.CheckCSRF(r) {
			return coord.Actor{}, coord.ErrWriteForbidden
		}
		return coord.Actor{
			PersonID: principal.PersonID, AgentID: principal.AgentID,
			GrantID: principal.GrantID, SessionID: principal.SessionID,
		}, nil
	})
	httpapi.RegisterWeb(mux, func(r *http.Request) bool {
		principal, err := auth.Authenticate(r)
		return err == nil && principal.SessionID != ""
	})
	httpapi.RegisterBrowserTelemetry(mux, func(r *http.Request) bool {
		principal, err := auth.Authenticate(r)
		return err == nil && principal.SessionID != "" && auth.CheckCSRF(r)
	}, telemetry.RecordBrowser)
	mux.HandleFunc("GET /_info", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"version": version, "debug": false})
	})
	mux.HandleFunc("GET /_healthcheck", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		ctx, cancel := context.WithTimeout(r.Context(), time.Second)
		defer cancel()
		dbReady := ready.Load() && pool.Ping(ctx) == nil
		listening, _ := store.WaitStatus()
		if !dbReady || !listening {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
		components := map[string]string{"postgresql": "unavailable", "listener": "unavailable"}
		if dbReady {
			components["postgresql"] = "OK"
		}
		if listening {
			components["listener"] = "OK"
		}
		_ = json.NewEncoder(w).Encode(components)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		mux.ServeHTTP(w, r)
	})
}
