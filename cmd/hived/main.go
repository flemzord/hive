package main

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/flemzord/hive/internal/engine"
	"github.com/flemzord/hive/internal/server"
	"github.com/flemzord/hive/internal/tailnet"
	"github.com/flemzord/hive/web"
	"github.com/gofrs/flock"
	"tailscale.com/tsnet"
)

var version = "dev"

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	cfg, err := parse(os.Args[1:], os.Stderr)
	if errors.Is(err, flag.ErrHelp) {
		return
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "hived:", err)
		os.Exit(2)
	}
	if cfg.version {
		fmt.Println("hived", version)
		return
	}
	log := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	if err = run(ctx, cfg, log); err != nil && !errors.Is(err, context.Canceled) {
		log.Error("hived stopped", "error", err)
		os.Exit(1)
	}
}

type config struct {
	version, dev                   bool
	listen, dir, devUser, hostname string
	webhooks, webhookListen        string
	opts                           engine.Options
}

func parse(args []string, out io.Writer) (config, error) {
	var cfg config
	fs := flag.NewFlagSet("hived", flag.ContinueOnError)
	fs.SetOutput(out)
	fs.BoolVar(&cfg.version, "version", false, "print the Hive server version")
	prod := fs.Bool("tailscale", false, "serve HTTPS on the embedded tailnet (default)")
	fs.StringVar(&cfg.hostname, "hostname", "hive", "Tailscale device name")
	fs.StringVar(&cfg.dir, "data-dir", "", "server state directory (default: user config directory under hive/server)")
	fs.BoolVar(&cfg.dev, "dev", false, "local development only, no Tailscale, separate database")
	fs.StringVar(&cfg.devUser, "dev-user", "", "default local identity (--dev only, defaults to alice)")
	fs.StringVar(&cfg.listen, "listen", "", "loopback IP and port (--dev only, defaults to 127.0.0.1:8080)")
	fs.StringVar(&cfg.webhooks, "webhooks", "", "webhook YAML file (enables public Tailscale Funnel on port 8443 outside --dev)")
	fs.StringVar(&cfg.webhookListen, "webhook-listen", "", "separate loopback IP and port (required with --dev --webhooks only)")
	admins := fs.String("admin", "", "comma-separated server admins (ts:<numeric user ID>, or usernames in --dev)")
	fs.DurationVar(&cfg.opts.OnlineFor, "online-for", 5*time.Minute, "presence after last activity")
	fs.DurationVar(&cfg.opts.ArchiveAfter, "archive-after", engine.DefaultArchiveAfter, "archive inactive agent sessions after this duration")
	if err := fs.Parse(args); err != nil {
		return cfg, err
	}
	if fs.NArg() > 0 {
		return cfg, errors.New("unexpected positional argument")
	}
	if cfg.version {
		return cfg, nil
	}
	if cfg.opts.OnlineFor <= 0 || cfg.opts.ArchiveAfter <= 0 {
		return cfg, errors.New("durations must be positive")
	}
	if cfg.dir == "" {
		base, err := os.UserConfigDir()
		if err != nil {
			return cfg, err
		}
		cfg.dir = filepath.Join(base, "hive", "server")
	}
	if cfg.dev {
		if *prod {
			return cfg, errors.New("--dev and --tailscale are mutually exclusive")
		}
		if cfg.devUser == "" {
			cfg.devUser = "alice"
		}
		if *admins == "" {
			*admins = cfg.devUser
		}
		if cfg.listen == "" {
			cfg.listen = "127.0.0.1:8080"
		}
		host, _, err := net.SplitHostPort(cfg.listen)
		if err != nil || !net.ParseIP(host).IsLoopback() {
			return cfg, errors.New("--dev requires a loopback IP and port")
		}
		if (cfg.webhooks != "") != (cfg.webhookListen != "") {
			return cfg, errors.New("in --dev mode specify both --webhooks and --webhook-listen")
		}
		if cfg.webhookListen != "" {
			host, port, err := net.SplitHostPort(cfg.webhookListen)
			if err != nil || !net.ParseIP(host).IsLoopback() || port == "" {
				return cfg, errors.New("--webhook-listen requires a loopback IP and port")
			}
		}
	} else if cfg.listen != "" || cfg.devUser != "" || cfg.webhookListen != "" {
		return cfg, errors.New("--listen, --dev-user and --webhook-listen require --dev")
	}
	if *admins != "" {
		for _, value := range strings.Split(*admins, ",") {
			login := strings.TrimSpace(value)
			if login == "" {
				return cfg, errors.New("empty administrator")
			}
			if !cfg.dev {
				raw, ok := strings.CutPrefix(login, "ts:")
				id, err := strconv.ParseUint(raw, 10, 63)
				if !ok || err != nil || id == 0 || strconv.FormatUint(id, 10) != raw {
					return cfg, errors.New("expected an administrator in the form ts:<numeric user ID>")
				}
			}
			cfg.opts.Admins = append(cfg.opts.Admins, login)
		}
	}
	return cfg, nil
}

func run(ctx context.Context, cfg config, log *slog.Logger) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	hooks, err := loadWebhooks(cfg.webhooks)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(cfg.dir, 0700); err != nil {
		return err
	}
	name := "hive.db"
	if cfg.dev {
		name = "development.db"
	}
	path := filepath.Join(cfg.dir, name)
	lock := flock.New(path + ".lock")
	ok, err := lock.TryLock()
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("another hived process is already using this database")
	}
	defer lock.Unlock()
	db, err := engine.Open(path, cfg.opts)
	if err != nil {
		return err
	}
	defer db.Close()
	if err = db.Maintain(ctx); err != nil {
		return err
	}

	if hooks != nil {
		for i, route := range hooks.routes {
			id, err := db.GitHubDestination(ctx, route.Channel)
			if err != nil {
				return fmt.Errorf("resolve GitHub channel %q: %w", route.Channel, err)
			}
			hooks.routes[i].Channel = id
		}
		for i, route := range hooks.incidentRoutes {
			id, err := db.IncidentIODestination(ctx, route.Channel)
			if err != nil {
				return fmt.Errorf("resolve incident.io channel %q: %w", route.Channel, err)
			}
			hooks.incidentRoutes[i].Channel = id
		}
	}

	var ln net.Listener
	var auth server.Authenticate
	var node *tsnet.Server
	var tlsConfig *tls.Config
	var address string
	if cfg.dev {
		ln, err = net.Listen("tcp", cfg.listen)
		if err != nil {
			return err
		}
		address = "http://" + ln.Addr().String()
		auth = server.Development(cfg.devUser)
		log.Warn("development mode: local clients can choose any development identity")
	} else {
		node = &tsnet.Server{Dir: filepath.Join(cfg.dir, "tailscale"), Hostname: cfg.hostname}
		defer node.Close()
		st, err := node.Up(ctx)
		if err != nil {
			return fmt.Errorf("start Tailscale: %w", err)
		}
		if st.CurrentTailnet == nil || !st.CurrentTailnet.MagicDNSEnabled || len(st.CertDomains) == 0 {
			return errors.New("enable MagicDNS and HTTPS certificates for this tailnet")
		}
		lc, err := node.LocalClient()
		if err != nil {
			return err
		}
		auth = tailnet.Authenticate(lc.WhoIsForIP)
		// ServeTLS sets ALPN for both browsers and native gRPC on a single port.
		tlsConfig = &tls.Config{MinVersion: tls.VersionTLS13, GetCertificate: lc.GetCertificate}
		ln, err = node.Listen("tcp", ":443")
		if err != nil {
			return err
		}
		address = "https://" + st.CertDomains[0]
	}
	defer ln.Close()
	app := server.New(db, auth, web.Assets(), log)
	httpd := &http.Server{
		Handler: app, TLSConfig: tlsConfig, Protocols: server.Protocols(cfg.dev),
		ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 32 << 10,
		BaseContext: func(net.Listener) context.Context { return ctx },
	}
	stopped := make(chan error, 2)
	var serving sync.WaitGroup
	var receiver *http.Server
	if hooks != nil {
		public, url, err := listenWebhooks(cfg, node, address)
		if err != nil {
			return fmt.Errorf("start webhook listener: %w", err)
		}
		queue := hooks.queue(app)
		if queue != nil {
			serving.Go(func() { queue.Run(ctx) })
		}
		receiver = &http.Server{
			Handler: hooks.handler(app, queue), DisableGeneralOptionsHandler: true,
			ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 8 * time.Second,
			WriteTimeout: 10 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16 << 10,
			BaseContext: func(net.Listener) context.Context { return ctx },
		}
		// ListenFunnel already wraps connections in TLS. Serve closes the
		// listener and removes the Funnel advertisement before node.Close.
		serving.Go(func() { stopped <- receiver.Serve(public) })
		if len(hooks.routes) > 0 {
			log.Info("GitHub webhook ready", "url", url+"/webhooks/github")
		}
		if len(hooks.incidentRoutes) > 0 {
			log.Info("incident.io webhook ready", "url", url+"/webhooks/incidentio")
		}
	}
	go app.Maintain(ctx)
	serving.Go(func() {
		if cfg.dev {
			stopped <- httpd.Serve(ln)
		} else {
			stopped <- httpd.ServeTLS(ln, "", "")
		}
	})
	log.Info("Hive ready", "url", address, "version", version)
	select {
	case <-ctx.Done():
	case err = <-stopped:
		cancel()
	}
	deadline, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	for _, srv := range []*http.Server{receiver, httpd} {
		if srv == nil {
			continue
		}
		if shutdownErr := srv.Shutdown(deadline); shutdownErr != nil {
			_ = srv.Close()
			err = errors.Join(err, shutdownErr)
		}
	}
	// A cancellation can race with Serve registering its listener.
	serving.Wait()
	return err
}
