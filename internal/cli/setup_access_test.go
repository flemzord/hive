package cli_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flemzord/hive/internal/api"
	"github.com/flemzord/hive/internal/cli"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestCodexWorkspaceAccess(t *testing.T) {
	dir := setupHome(t)
	if err := os.WriteFile(filepath.Join(dir, "hive"), []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEX_THREAD_ID", "unrelated")
	var calls int
	var failure error
	dial := func(_ string, user string, session api.Session) (cli.Connection, error) {
		calls++
		if user != "alice" || session != (api.Session{}) {
			t.Fatalf("unexpected identity %q %+v", user, session)
		}
		return &connection{do: func(ctx context.Context, req api.Request) (api.Result, error) {
			if _, ok := ctx.Deadline(); !ok {
				t.Fatal("expected a bounded probe")
			}
			if req.Op != "state" && req.Op != "events" {
				t.Fatalf("unexpected operation %q", req.Op)
			}
			return api.Result{Me: &api.Participant{ID: "owner"}, Cursor: "cursor"}, failure
		}}, nil
	}
	if _, err := execute(t, dial, "install", "codex", "--dry-run"); err != nil || calls != 0 {
		t.Fatalf("dry run contacted Hive or failed: %v, %d calls", err, calls)
	}
	failure = fmt.Errorf("hive exchange: %w", status.Error(codes.Unavailable, "dial tcp: lookup hive.example: no such host"))
	if out, err := execute(t, dial, "install"); err != nil || calls != 1 || !strings.Contains(out, "warning") || !strings.Contains(out, "MagicDNS") || !strings.Contains(out, "hive.example") {
		t.Fatalf("auto-detection should warn without blocking installation: %v %s", err, out)
	}
	for _, test := range []struct {
		err  error
		hint string
	}{
		{failure, "MagicDNS"},
		{status.Error(codes.Unauthenticated, "401"), "personal Tailscale identity"},
		{&api.Error{Code: "forbidden", Message: "denied"}, "workspace permissions"},
		{status.Error(codes.Unavailable, "x509: expired"), "certificate"},
		{status.Error(codes.Unavailable, "connection refused"), "hived service"},
		{context.DeadlineExceeded, "Tailscale access rules"},
	} {
		failure = test.err
		if out, err := execute(t, dial, "doctor", "codex"); err == nil || !strings.Contains(out, test.hint) {
			t.Fatalf("missing hint %q: %v %s", test.hint, err, out)
		}
	}
	failure = nil
	if out, err := execute(t, dial, "install", "codex"); err != nil || !strings.Contains(out, "sandbox") || !strings.Contains(out, "mention cursor available") {
		t.Fatalf("missing shell access result: %v %s", err, out)
	}
}

func TestCodexInstallBeforeConnect(t *testing.T) {
	dir := setupHome(t)
	t.Setenv("HIVE_SERVER", "")
	t.Setenv("XDG_CONFIG_HOME", dir)
	dial := func(string, string, api.Session) (cli.Connection, error) {
		t.Fatal("unconfigured client must not dial")
		return nil, nil
	}
	if out, err := execute(t, dial, "install", "codex"); err != nil || !strings.Contains(out, "hive connect") || !strings.Contains(out, "warning") {
		t.Fatalf("missing connection guidance: %v %s", err, out)
	}
}
