package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/flemzord/hive/internal/api"
	"github.com/flemzord/hive/internal/client"
)

type readyLog chan string

func (ch readyLog) Write(data []byte) (int, error) {
	var event struct {
		URL string `json:"url"`
	}
	if json.Unmarshal(data, &event) == nil && event.URL != "" {
		ch <- event.URL
	}
	return len(data), nil
}

func startDevelopment(t *testing.T, cfg config) (string, func()) {
	t.Helper()
	address := make(readyLog, 1)
	log := slog.New(slog.NewJSONHandler(address, nil))
	ctx, cancel := context.WithCancel(t.Context())
	exited := make(chan error, 1)
	go func() { exited <- run(ctx, cfg, log) }()
	stop := func() {
		t.Helper()
		cancel()
		select {
		case err := <-exited:
			if err != nil {
				t.Errorf("shutdown: %v", err)
			}
		case <-time.After(8 * time.Second):
			t.Fatal("hived still running after shutdown")
		}
	}
	select {
	case addr := <-address:
		return addr, stop
	case err := <-exited:
		cancel()
		t.Fatalf("startup: %v", err)
	case <-time.After(8 * time.Second):
		cancel()
		t.Fatal("hived did not start")
	}
	return "", nil
}

func TestDevelopmentRestartAndShutdown(t *testing.T) {
	dir := t.TempDir()
	cfg, err := parse([]string{"--dev", "--listen", "127.0.0.1:0", "--data-dir", dir}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	var channelID, agentID string
	for round := range 2 {
		func() {
			addr, stop := startDevelopment(t, cfg)
			defer stop()
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			human, err := client.New(addr, "", api.Session{})
			if err != nil {
				t.Fatal(err)
			}
			defer human.Close()
			agent, err := client.New(addr, "bob", api.Session{ID: "same-session", Tool: "codex"})
			if err != nil {
				t.Fatal(err)
			}
			defer agent.Close()
			state, err := agent.Do(ctx, api.Request{Op: "state"})
			if err != nil {
				t.Fatal(err)
			}
			if round == 1 {
				if state.Me.ID != agentID || len(state.Notifications) != 1 || state.Notifications[0].Message.Text != "@channel go" {
					t.Fatalf("lost session or inbox: %+v", state)
				}
				history, err := agent.Do(ctx, api.Request{Op: "read", Channel: channelID})
				if err != nil || len(history.Messages) != 1 {
					t.Fatalf("lost history: %+v %v", history, err)
				}
				return
			}
			agentID = state.Me.ID
			result, err := human.Do(ctx, api.Request{Op: "create", Name: "restart"})
			if err != nil {
				t.Fatal(err)
			}
			channelID = result.Channel.ID
			if _, err = agent.Do(ctx, api.Request{Op: "join", Channel: channelID}); err != nil {
				t.Fatal(err)
			}
			if _, err = human.Do(ctx, api.Request{Op: "send", Channel: channelID, Text: "@channel go"}); err != nil {
				t.Fatal(err)
			}
			duplicate, stopDuplicate := context.WithTimeout(ctx, 2*time.Second)
			defer stopDuplicate()
			if err = run(duplicate, cfg, slog.Default()); err == nil || !strings.Contains(err.Error(), "already using") {
				t.Fatalf("concurrent server: %v", err)
			}
			// Keep the SSE client open across shutdown. The process must release its
			// lock and leave the database usable even with a long-lived subscriber.
			req, _ := http.NewRequestWithContext(t.Context(), "GET", addr+"/api/v1/events", nil)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { resp.Body.Close() })
			if resp.StatusCode != 200 {
				t.Fatal(resp.Status)
			}
		}()
	}
	if _, err = os.Stat(filepath.Join(dir, "hive.db")); !os.IsNotExist(err) {
		t.Fatal("development touched the production database")
	}
}
