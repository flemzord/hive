package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/signal"
	"syscall"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	flush := startTelemetry(ctx, os.Getenv("COORD_TELEMETRY_URL"))
	exit := run(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Getenv, http.DefaultClient, openProfile)
	stop()
	flush()
	os.Exit(exit)
}

type failure struct {
	Code      string `json:"code"`
	RequestID string `json:"request_id,omitempty"`
}

func run(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer, env func(string) string, transport *http.Client, open profileOpener) (exit int) {
	ctx, observe := observeOperation(ctx, args)
	defer func() { observe(exit) }()
	data, problem := execute(ctx, args, stdin, env, transport, open)
	enc := json.NewEncoder(stdout)
	if problem != nil {
		_ = enc.Encode(struct {
			Error *failure `json:"error"`
		}{problem})
		return 1
	}
	if err := enc.Encode(data); err != nil {
		return 1
	}
	return 0
}

func execute(ctx context.Context, args []string, stdin io.Reader, env func(string) string, transport *http.Client, open profileOpener) (any, *failure) {
	command, problem := parseCommand(args, stdin)
	if problem != nil {
		return nil, problem
	}
	if command.action == "version" {
		return map[string]string{"api_version": "v1"}, nil
	}
	client, problem := newClient(env("COORD_URL"), transport)
	if problem != nil {
		return nil, problem
	}
	store, err := open(env("XDG_RUNTIME_DIR"), env("COORD_PROFILE"))
	if err != nil {
		return nil, &failure{Code: "secure_runtime_required"}
	}
	defer store.close()
	switch command.action {
	case "auth start", "auth finish":
		unlock, err := store.lock()
		if err != nil {
			return nil, &failure{Code: "secure_runtime_required"}
		}
		defer unlock()
		if command.action == "auth start" {
			return startDevice(ctx, client, store, command.form)
		}
		return finishDevice(ctx, client, store)
	default:
		state, err := store.load()
		if err != nil {
			return nil, &failure{Code: "secure_runtime_required"}
		}
		return requestProduct(ctx, client, command, state)
	}
}
