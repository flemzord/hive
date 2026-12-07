package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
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
)

var version = "dev"

func main() {
	if len(os.Args) == 2 && os.Args[1] == "version" {
		fmt.Println(version)
		return
	}
	if len(os.Args) < 2 || (os.Args[1] != "serve" && os.Args[1] != "init-db" && os.Args[1] != "backup") {
		fmt.Fprintln(os.Stderr, "usage: coord-server (serve|init-db|backup) --config PATH")
		os.Exit(2)
	}
	command := os.Args[1]
	flags := flag.NewFlagSet(command, flag.ExitOnError)
	configPath := flags.String("config", "", "chemin du fichier TOML")
	_ = flags.Parse(os.Args[2:])
	if *configPath == "" || flags.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "--config PATH requis")
		os.Exit(2)
	}
	if err := start(command, *configPath); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func start(command, path string) error {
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
	if command == "backup" {
		return backupCommand(ctx, cfg)
	}
	if command == "init-db" {
		db, release, err := openDatabase(cfg.DatabasePath, true)
		if err != nil {
			return err
		}
		defer release()
		setup, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		return migrate(setup, db)
	}
	return serve(ctx, cfg)
}

func serve(ctx context.Context, cfg config) error {
	setup, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	db, release, err := openDatabase(cfg.DatabasePath, false)
	if err != nil {
		return err
	}
	defer release()
	backupDir, err := openPrivateDirectory(cfg.BackupDirectory)
	if err != nil {
		return errors.New("répertoire de sauvegarde privé requis")
	}
	_ = backupDir.Close()
	if err := requireInitialized(setup, db); err != nil {
		return err
	}
	if err := migrate(setup, db); err != nil {
		return err
	}
	telemetry, closeTelemetry, err := coord.NewTelemetry(setup, cfg.TelemetryURL)
	if err != nil {
		return err
	}
	defer func() {
		closing, stop := context.WithTimeout(context.Background(), 3*time.Second)
		defer stop()
		_ = closeTelemetry(closing)
	}()
	store := &coord.Store{DB: db, WaitCapacity: cfg.MaxWaits, Telemetry: telemetry}
	auth, err := identity.New(setup, db, identity.Config{
		IssuerURL: cfg.OIDCIssuer, ClientID: cfg.OIDCClientID, PublicURL: cfg.PublicURL, Wake: store.Wake,
		Bootstrap: cfg.Bootstrap, StorageTelemetry: telemetry.Storage,
	})
	if err != nil {
		return err
	}
	live, stopLive := context.WithCancel(context.Background())
	requests := make(chan os.Signal, 1)
	stopBackupSignal := notifyBackupSignal(requests)
	defer stopBackupSignal()
	backupDone := make(chan struct{})
	go func() {
		defer close(backupDone)
		runBackups(live, requests, cfg.DatabasePath, cfg.BackupDirectory, func(ctx context.Context, duration time.Duration, err error) {
			telemetry.Storage(ctx, "backup", duration, err)
			if err != nil {
				log.Print("sauvegarde SQLite échouée")
			} else {
				log.Print("sauvegarde SQLite vérifiée et publiée")
			}
		})
	}()
	listenerDone := make(chan struct{})
	go func() {
		defer close(listenerDone)
		store.Listen(live)
	}()
	defer func() {
		stopLive()
		<-listenerDone
		<-backupDone
	}()
	ready := new(atomic.Bool)
	ready.Store(true)
	handler := application(db, auth, store, ready, telemetry)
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

func application(db *sql.DB, auth *identity.Service, store *coord.Store, ready *atomic.Bool, telemetry *coord.Telemetry) http.Handler {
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
	httpapi.RegisterWeb(mux, auth.Authenticate)
	httpapi.RegisterBrowserTelemetry(mux, func(r *http.Request) bool {
		principal, err := auth.Authenticate(r)
		return err == nil && principal.SessionID != "" && auth.CheckCSRF(r)
	}, telemetry.RecordBrowser)
	mux.HandleFunc("GET /_info", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"version": version, "debug": false})
	})
	mux.Handle("GET /_healthcheck", healthcheck(db, store, ready))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		mux.ServeHTTP(w, r)
	})
}

func healthcheck(db *sql.DB, store *coord.Store, ready *atomic.Bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		ctx, cancel := context.WithTimeout(r.Context(), time.Second)
		defer cancel()
		available := ready.Load() && hasSQLiteSchema(ctx, db)
		wakeup, _ := store.WaitStatus()
		components := map[string]string{"sqlite": "unavailable", "wakeups": "unavailable"}
		if available {
			components["sqlite"] = "OK"
		}
		if wakeup {
			components["wakeups"] = "OK"
		}
		if !available || !wakeup {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
		_ = json.NewEncoder(w).Encode(components)
	})
}
