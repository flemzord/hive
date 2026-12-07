//go:build integration

package integration

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestProcessRestartReadsConfirmedTimeline(t *testing.T) {
	_, pool, _ := productHarnessWithListener(t, false)
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	tmp := t.TempDir()
	binary := filepath.Join(tmp, "coord-server")
	build := exec.CommandContext(ctx, "go", "build", "-o", binary, "../../cmd/coord-server")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build server: %v: %s", err, output)
	}
	issuer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/.well-known/openid-configuration" {
			http.NotFound(w, r)
			return
		}
		origin := "https://" + r.Host
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{
			"issuer": origin, "authorization_endpoint": origin + "/authorize",
			"token_endpoint": origin + "/token", "jwks_uri": origin + "/keys",
		})
	}))
	defer issuer.Close()
	certPath := filepath.Join(tmp, "issuer.pem")
	cert := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: issuer.Certificate().Raw})
	if err := os.WriteFile(certPath, cert, 0600); err != nil {
		t.Fatal(err)
	}
	bearer := rand.Text()
	digest := sha256.Sum256([]byte(bearer))
	if _, err := pool.Exec(ctx, "UPDATE grants SET token_hash=$1 WHERE grant_id='grantA'", digest[:]); err != nil {
		t.Fatal(err)
	}
	var schema string
	if err := pool.QueryRow(ctx, "SELECT current_schema()").Scan(&schema); err != nil {
		t.Fatal(err)
	}
	// productHarness applies the migrations before seeding the fixture data.
	if _, err := pool.Exec(ctx, `CREATE TABLE coord_migrations (
		name text PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT clock_timestamp())`); err != nil {
		t.Fatal(err)
	}
	migrations, err := filepath.Glob("../../cmd/coord-server/migrations/*.sql")
	if err != nil || len(migrations) == 0 {
		t.Fatalf("missing migrations: %v", err)
	}
	for _, file := range migrations {
		if _, err := pool.Exec(ctx, "INSERT INTO coord_migrations(name) VALUES($1)", "migrations/"+filepath.Base(file)); err != nil {
			t.Fatal(err)
		}
	}
	dsn, err := url.Parse(os.Getenv("COORD_TEST_DATABASE_URL"))
	if err != nil || (dsn.Scheme != "postgres" && dsn.Scheme != "postgresql") {
		t.Fatal("the restart fixture requires a PostgreSQL connection URL")
	}
	query := dsn.Query()
	query.Set("search_path", schema)
	dsn.RawQuery = query.Encode()
	address := unusedLoopback(t)
	configPath := filepath.Join(tmp, "coord.toml")
	config := fmt.Sprintf("listen_address = %q\ndatabase_url = %q\npublic_url = %q\noidc_issuer = %q\noidc_client_id = \"test-client\"\n",
		address, dsn.String(), "https://coord.example.invalid", issuer.URL)
	if err := os.WriteFile(configPath, []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Timeout: 2 * time.Second}
	origin := "http://" + address
	stop := startRestartServer(t, ctx, client, origin, binary, configPath, certPath)
	makeRequest := func(method, path, key string, payload any) *httptest.ResponseRecorder {
		t.Helper()
		var body []byte
		if payload != nil {
			body, _ = json.Marshal(payload)
		}
		req, err := http.NewRequestWithContext(ctx, method, origin+path, bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+bearer)
		if payload != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if key != "" {
			req.Header.Set("Idempotency-Key", key)
		}
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		w := httptest.NewRecorder()
		w.Code = res.StatusCode
		if _, err := w.Body.ReadFrom(res.Body); err != nil {
			t.Fatal(err)
		}
		return w
	}
	thread := productResult[struct {
		Thread struct {
			ID string `json:"thread_id"`
		}
	}](t, makeRequest("POST", "/v1/spaces/shared/threads", "restart-thread", map[string]string{"title": "Restart fixture"}), http.StatusCreated)
	path := "/v1/threads/" + thread.Thread.ID + "/entries"
	expected := productResult[testEntry](t, makeRequest("POST", path,
		"before-restart", map[string]string{"kind": "hypothesis", "body": "Restera disponible"}), http.StatusCreated)
	stop()
	startRestartServer(t, ctx, client, origin, binary, configPath, certPath)
	batch := productResult[struct{ Entries []testEntry }](t, makeRequest("GET", path, "", nil), http.StatusOK)
	if len(batch.Entries) != 2 || batch.Entries[1] != expected {
		t.Fatalf("reopened service did not observe the original committed entry: %+v", batch)
	}
}

func unusedLoopback(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	return listener.Addr().String()
}

func startRestartServer(t *testing.T, ctx context.Context, client *http.Client, origin, binary, config, cert string) func() {
	t.Helper()
	cmd := exec.CommandContext(ctx, binary, "serve", "--config", config)
	cmd.Env = append(os.Environ(), "SSL_CERT_FILE="+cert)
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	var stopped bool
	stop := func() {
		if stopped {
			return
		}
		stopped = true
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		client.CloseIdleConnections()
	}
	t.Cleanup(stop)
	ready, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for {
		req, err := http.NewRequestWithContext(ready, "GET", origin+"/_healthcheck", nil)
		if err != nil {
			t.Fatal(err)
		}
		if res, err := client.Do(req); err == nil {
			var body map[string]string
			_ = json.NewDecoder(res.Body).Decode(&body)
			_ = res.Body.Close()
			if res.StatusCode == http.StatusOK {
				if body["listener"] != "OK" {
					t.Fatalf("ready process did not expose a working PostgreSQL listener: %v", body)
				}
				return stop
			}
		}
		select {
		case <-ready.Done():
			stop()
			t.Fatalf("server not ready: %s", output.String())
		case <-ticker.C:
		}
	}
}

func TestListenerReleasesWaitAndRecoversAfterDisconnect(t *testing.T) {
	h, pool, store := productHarnessWithListener(t, false)
	stopListener := startProductListener(t, store)
	ctx := t.Context()
	thread := openProductThread(t, h)
	type batch struct{ Entries []testEntry }
	pending := make(chan *httptest.ResponseRecorder, 1)
	resume := func() {
		pending <- productRequest(ctx, h, "GET", thread+"/resume?wait_seconds=12", "agentA", "", nil)
	}
	productResult[batch](t, productRequest(ctx, h, "GET", thread+"/resume", "agentA", "", nil), http.StatusOK)
	productResult[map[string]any](t, productRequest(ctx, h, "PUT", thread+"/read-position", "agentA", "",
		map[string]string{"through": "1"}), http.StatusOK)
	go resume()
	awaitWaitStatus(t, store, 1)
	// Terminate only the LISTEN backend belonging to our isolated fixture.
	var pid int
	if err := pool.QueryRow(ctx, `SELECT pid FROM pg_stat_activity WHERE
	  application_name = current_setting('application_name') AND query = 'LISTEN coord_wake' AND state = 'idle'`).Scan(&pid); err != nil {
		t.Fatal(err)
	}
	var terminated bool
	if err := pool.QueryRow(ctx, "SELECT pg_terminate_backend($1, 2000)", pid).Scan(&terminated); err != nil || !terminated {
		t.Fatalf("did not terminate fixture listener: %t, %v", terminated, err)
	}
	select {
	case w := <-pending:
		assertProductError(t, w, http.StatusServiceUnavailable, "temporarily_unavailable")
	case <-time.After(5 * time.Second):
		t.Fatal("disconnection did not release an outstanding wait")
	}
	awaitWaitStatus(t, store, 0) // The same loop reconnects without intervention.

	stopListener() // Make the next missed-notification window deterministic.
	if listening, _ := store.WaitStatus(); listening {
		t.Fatal("listener should be disconnected during publication")
	}
	written := productResult[testEntry](t, productRequest(ctx, h, "POST", thread+"/entries", "agentB", "lost-notification",
		map[string]string{"kind": "message", "body": "Written while disconnected"}), http.StatusCreated)
	startProductListener(t, store)
	got := productResult[batch](t, productRequest(ctx, h, "GET", thread+"/resume?wait_seconds=12", "agentA", "", nil), http.StatusOK)
	if len(got.Entries) != 1 || got.Entries[0] != written {
		t.Fatalf("durable catch-up after listener restart failed: %+v", got)
	}
	productResult[map[string]any](t, productRequest(ctx, h, "PUT", thread+"/read-position", "agentA", "",
		map[string]string{"through": written.Seq}), http.StatusOK)
	go resume()
	awaitWaitStatus(t, store, 1)
	next := productResult[testEntry](t, productRequest(ctx, h, "POST", thread+"/entries", "agentB", "after-reconnect",
		map[string]string{"kind": "message", "body": "Written after reconnect"}), http.StatusCreated)
	select {
	case w := <-pending:
		got := productResult[batch](t, w, http.StatusOK)
		if len(got.Entries) != 1 || got.Entries[0] != next {
			t.Fatalf("reconnected listener missed the next wake: %+v", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("listener failed to wake after reconnection")
	}
}
