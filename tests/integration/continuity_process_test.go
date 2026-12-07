//go:build integration

package integration

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestProcessRestartReadsConfirmedTimeline(t *testing.T) {
	fixture := newServerProcessFixture(t)
	_, stop := fixture.start(t)
	other := fixture.command("serve")
	if output, err := other.CombinedOutput(); err == nil || !bytes.Contains(output, []byte("verrou exclusif SQLite")) {
		t.Fatalf("another process must fail at the SQLite directory lock: %v: %s", err, output)
	}
	thread := fixture.openThread(t, "restart-thread")
	request := map[string]string{"kind": "hypothesis", "body": "Restera disponible"}
	expected := productResult[testEntry](t, fixture.request(t, "POST", thread+"/entries",
		"before-restart", request), http.StatusCreated)
	productResult[struct{ Entries []testEntry }](t, fixture.request(t, "GET", thread+"/resume", "", nil), http.StatusOK)
	productResult[map[string]any](t, fixture.request(t, "PUT", thread+"/read-position", "",
		map[string]string{"through": "1"}), http.StatusOK)
	stop() // A forced stop exercises recovery without graceful shutdown or checkpoint.

	fixture.start(t)
	batch := productResult[struct{ Entries []testEntry }](t, fixture.request(t, "GET", thread+"/resume", "", nil), http.StatusOK)
	if len(batch.Entries) != 1 || batch.Entries[0] != expected {
		t.Fatalf("reopened service did not resume from the confirmed position: %+v", batch)
	}
	again := productResult[testEntry](t, fixture.request(t, "POST", thread+"/entries", "before-restart", request), http.StatusCreated)
	if again != expected {
		t.Fatalf("replay after restart changed the committed result: %+v; want %+v", again, expected)
	}
}

type serverProcessFixture struct {
	ctx                  context.Context
	client               *http.Client
	origin, bearer       string
	issuer               string
	binary, config, cert string
	backupDirectory      string
	issuerFixture        *loginIssuer
}

func newServerProcessFixture(t *testing.T) *serverProcessFixture {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	t.Cleanup(cancel)
	dir := t.TempDir()
	binary := buildCoordServer(t, ctx, dir)
	issuer := startLoginIssuer(t, true)
	certPath := filepath.Join(dir, "issuer.pem")
	cert := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: issuer.server.Certificate().Raw})
	if err := os.WriteFile(certPath, cert, 0600); err != nil {
		t.Fatal(err)
	}
	backup := filepath.Join(dir, "backup")
	database := filepath.Join(dir, "store")
	for _, path := range []string{backup, database} {
		makePrivateDir(t, path)
	}
	database = filepath.Join(database, "coord.sqlite")
	configPath, origin := writeServerProcessConfig(t, dir, database, backup, issuer.server.URL)
	f := &serverProcessFixture{
		ctx: ctx, client: &http.Client{Timeout: 5 * time.Second}, origin: origin, issuer: issuer.server.URL,
		bearer: rand.Text(), binary: binary, config: configPath, cert: certPath, backupDirectory: backup, issuerFixture: issuer,
	}
	if output, err := f.command("init-db").CombinedOutput(); err != nil {
		t.Fatalf("init-db failed: %v: %s", err, output)
	}
	db := openSQLiteFixture(t, database, false)
	seedProduct(t, db, f.bearer)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	return f
}

func writeServerProcessConfig(t *testing.T, dir, database, backup, issuer string) (path, origin string) {
	t.Helper()
	address := unusedLoopback(t)
	path = filepath.Join(dir, "coord.toml")
	config := fmt.Sprintf("listen_address = %q\ndatabase_path = %q\nbackup_directory = %q\npublic_url = %q\noidc_issuer = %q\noidc_client_id = \"test-client\"\n",
		address, database, backup, "https://coord.example.invalid", issuer)
	if err := os.WriteFile(path, []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	return path, "http://" + address
}

func buildCoordServer(t *testing.T, ctx context.Context, dir string) string {
	t.Helper()
	binary := filepath.Join(dir, "coord-server")
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	// Inject trust in the synthetic issuer into the fixture binary only. This
	// keeps certificate verification enabled without changing the OS trust store.
	source, err := filepath.Abs("testdata/issuer_ca.go")
	if err != nil {
		t.Fatal(err)
	}
	contents, err := json.Marshal(struct{ Replace map[string]string }{map[string]string{
		"../../cmd/coord-server/issuer_test_ca.go": source,
	}})
	if err != nil {
		t.Fatal(err)
	}
	overlay := filepath.Join(dir, "overlay.json")
	if err := os.WriteFile(overlay, contents, 0600); err != nil {
		t.Fatal(err)
	}
	build := exec.CommandContext(ctx, "go", "build", "-overlay", overlay, "-o", binary, "../../cmd/coord-server")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build server: %v: %s", err, output)
	}
	return binary
}

func (f *serverProcessFixture) command(operation string) *exec.Cmd {
	cmd := exec.CommandContext(f.ctx, f.binary, operation, "--config", f.config)
	cmd.Env = append(os.Environ(), "COORD_TEST_OIDC_CA_FILE="+f.cert)
	return cmd
}

func (f *serverProcessFixture) request(t *testing.T, method, path, key string, payload any) *httptest.ResponseRecorder {
	t.Helper()
	var body []byte
	if payload != nil {
		body, _ = json.Marshal(payload)
	}
	req, err := http.NewRequestWithContext(f.ctx, method, f.origin+path, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+f.bearer)
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	res, err := f.client.Do(req)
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

func (f *serverProcessFixture) openThread(t *testing.T, key string) string {
	t.Helper()
	thread := productResult[struct {
		Thread struct {
			ID string `json:"thread_id"`
		} `json:"thread"`
	}](t, f.request(t, "POST", "/v1/spaces/shared/threads", key, map[string]string{"title": "Restart fixture"}), http.StatusCreated)
	return "/v1/threads/" + thread.Thread.ID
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

func (f *serverProcessFixture) start(t *testing.T) (*os.Process, func()) {
	t.Helper()
	cmd := f.command("serve")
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
		f.client.CloseIdleConnections()
	}
	t.Cleanup(stop)
	ready, cancel := context.WithTimeout(f.ctx, 10*time.Second)
	defer cancel()
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for {
		req, err := http.NewRequestWithContext(ready, "GET", f.origin+"/_healthcheck", nil)
		if err != nil {
			t.Fatal(err)
		}
		if res, err := f.client.Do(req); err == nil {
			var body map[string]string
			_ = json.NewDecoder(res.Body).Decode(&body)
			_ = res.Body.Close()
			if res.StatusCode == http.StatusOK {
				if body["sqlite"] != "OK" || body["wakeups"] != "OK" {
					t.Fatalf("ready process did not expose working SQLite storage and wakeups: %v", body)
				}
				return cmd.Process, stop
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

func TestWakeupLossReleasesWaitAndRecoversFromDurablePosition(t *testing.T) {
	h, _, store := productHarnessWithListener(t, false)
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
	stopListener()
	select {
	case w := <-pending:
		assertProductError(t, w, http.StatusServiceUnavailable, "temporarily_unavailable")
	case <-time.After(5 * time.Second):
		t.Fatal("loss of wakeups did not release an outstanding wait")
	}

	if available, _ := store.WaitStatus(); available {
		t.Fatal("wakeups should be unavailable during publication")
	}
	payload := map[string]string{"kind": "message", "body": "Written while disconnected"}
	written := productResult[testEntry](t, productRequest(ctx, h, "POST", thread+"/entries", "agentB", "lost-notification", payload), http.StatusCreated)
	startProductListener(t, store)
	got := productResult[batch](t, productRequest(ctx, h, "GET", thread+"/resume?wait_seconds=12", "agentA", "", nil), http.StatusOK)
	if len(got.Entries) != 1 || got.Entries[0] != written {
		t.Fatalf("durable catch-up after wakeup restart failed: %+v", got)
	}
	again := productResult[testEntry](t, productRequest(ctx, h, "POST", thread+"/entries", "agentB", "lost-notification", payload), http.StatusCreated)
	if again != written {
		t.Fatalf("publication without a wakeup did not replay: %+v", again)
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
		t.Fatal("wakeup failed after reconnect")
	}
}
