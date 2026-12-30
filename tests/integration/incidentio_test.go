//go:build integration

package integration_test

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/flemzord/hive/internal/api"
	"github.com/flemzord/hive/internal/client"
	"github.com/flemzord/hive/internal/engine"
)

func TestIncidentIOWithGitHub(t *testing.T) {
	_, hived := buildHive(t)
	dir := t.TempDir()
	const secret = "local signing key"
	t.Setenv("HIVE_INCIDENTIO_WEBHOOK_SECRET", "whsec_"+base64.StdEncoding.EncodeToString([]byte(secret)))
	t.Setenv("HIVE_GITHUB_WEBHOOK_SECRET", "other-secret")
	example, err := os.ReadFile("../../docs/incidentio-webhooks.yaml")
	if err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(dir, "hooks.yaml")
	if err := os.WriteFile(config, append(example, []byte(`  github:
    secret_env: HIVE_GITHUB_WEBHOOK_SECRET
    debounce: 30s
    routes:
      - channel: events-github
        repositories: [example/ledger]
        events: [pull_request.opened]
`)...), 0600); err != nil {
		t.Fatal(err)
	}
	db, err := engine.Open(filepath.Join(dir, "development.db"), engine.Options{})
	if err != nil {
		t.Fatal(err)
	}
	var ch string
	for _, name := range []string{"events-github", "events-incidentio", "events-alerts"} {
		created, err := db.Do(t.Context(), api.Identity{Login: "alice"}, api.Request{Op: "create", Name: name})
		if err != nil {
			t.Fatal(err)
		}
		if name == "events-incidentio" {
			ch = created.Channel.ID
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	address, github := startHive(t, hived, dir, "--webhooks", config, "--webhook-listen", "127.0.0.1:0")
	agent, err := client.New(address, "alice", api.Session{ID: "responder", Name: "responder"})
	if err != nil {
		t.Fatal(err)
	}
	defer agent.Close()
	do := func(q api.Request) api.Result {
		r, err := agent.Do(t.Context(), q)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	do(api.Request{Op: "join", Channel: ch})
	watch := api.Request{Op: "events", Channel: ch, EventKind: "label_match", LabelFilters: []string{"source=incidentio", "severity=critical"}}
	watch.After = do(watch).Cursor
	const body = `{"event_type":"public_incident.incident_created_v2","public_incident.incident_created_v2":{"id":"123","visibility":"public","reference":"INC-7","name":"API outage","incident_status":{"name":"Investigating"},"severity":{"name":"Critical"}}}`
	url := strings.TrimSuffix(github, "/webhooks/github") + "/webhooks/incidentio"
	for _, want := range []int{201, 204} {
		req, err := http.NewRequestWithContext(t.Context(), "POST", url, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		ts := fmt.Sprint(time.Now().Unix())
		mac := hmac.New(sha256.New, []byte(secret))
		fmt.Fprintf(mac, "msg_123.%s.%s", ts, body)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("webhook-id", "msg_123")
		req.Header.Set("webhook-timestamp", ts)
		req.Header.Set("webhook-signature", "v1,"+base64.StdEncoding.EncodeToString(mac.Sum(nil)))
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != want {
			t.Fatalf("got %d want %d", res.StatusCode, want)
		}
	}
	got := do(watch).Notifications
	messages := do(api.Request{Op: "read", Channel: ch, LabelFilters: []string{"source=incidentio"}}).Messages
	if len(got) != 1 || len(messages) != 1 || got[0].Message.ID != messages[0].ID || messages[0].AuthorID != "i:incidentio" {
		t.Fatal(got)
	}
}
