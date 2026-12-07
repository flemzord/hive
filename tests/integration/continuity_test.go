//go:build integration

package integration

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/BurntSushi/toml"
	"github.com/formancehq/slack-agent/internal/coord"
	"github.com/formancehq/slack-agent/internal/identity"
)

func TestBackupRestoresConfirmedTimeline(t *testing.T) {
	f := newServerProcessFixture(t)
	process, _ := f.start(t)
	thread := f.openThread(t, "backup-thread")
	const visible = "Trace de recette"
	expected := productResult[testEntry](t, f.request(t, "POST", thread+"/entries",
		"before-backup", map[string]string{"kind": "hypothesis", "body": visible}), http.StatusCreated)
	secret := "ghp_" + strings.Repeat("X", 36)
	refusal := f.request(t, "POST", thread+"/entries", "refused-before-backup",
		map[string]string{"kind": "hypothesis", "body": secret})
	assertProductError(t, refusal, http.StatusUnprocessableEntity, "secret_detected")
	if strings.Contains(refusal.Body.String(), secret) {
		t.Fatal("refusal exposed the synthetic secret")
	}
	task := productResult[struct {
		Task struct {
			ID string `json:"task_id"`
		}
	}](t, f.request(t, "POST", thread+"/tasks", "before-backup-task", map[string]string{
		"title": "Investigation", "source_entry_id": expected.ID,
	}), http.StatusCreated)
	lease := productResult[struct{ Generation string }](t, f.request(t, "POST", thread+"/tasks/"+task.Task.ID+"/claims",
		"before-backup-claim", nil), http.StatusOK)
	if lease.Generation != "1" {
		t.Fatalf("unexpected fixture generation: %+v", lease)
	}
	productResult[struct{ Entries []testEntry }](t, f.request(t, "GET", thread+"/resume", "", nil), http.StatusOK)
	productResult[map[string]any](t, f.request(t, "PUT", thread+"/read-position", "",
		map[string]string{"through": expected.Seq}), http.StatusOK)

	if err := process.Signal(syscall.SIGUSR1); err != nil {
		t.Fatal(err)
	}
	for i := range 12 {
		productResult[testEntry](t, f.request(t, "POST", thread+"/entries", fmt.Sprintf("during-backup-%d", i),
			map[string]string{"kind": "hypothesis", "body": fmt.Sprintf("Écriture pendant la sauvegarde %d", i)}), http.StatusCreated)
	}
	snapshot := awaitSnapshot(t, f)
	data, err := os.ReadFile(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte(secret)) {
		t.Fatal("finished SQLite snapshot contains the synthetic secret")
	}
	checksum, err := os.ReadFile(snapshot + ".sha256")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(strings.TrimSpace(string(checksum)), fmt.Sprintf("%x", sha256.Sum256(data))) {
		t.Fatal("published checksum does not match the SQLite snapshot")
	}
	recoveryDir := t.TempDir()
	if err := os.Chmod(recoveryDir, 0700); err != nil {
		t.Fatal(err)
	}
	restoredPath := filepath.Join(recoveryDir, "restored.sqlite")
	if err := os.WriteFile(restoredPath, data, 0600); err != nil {
		t.Fatal(err)
	}
	restored := openSQLiteFixture(t, restoredPath, false)
	ctx := t.Context()
	var integrity string
	if err := restored.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&integrity); err != nil || integrity != "ok" {
		t.Fatalf("integrity check failed: %s (%v)", integrity, err)
	}
	var foreignKeyErrors int
	if err := restored.QueryRowContext(ctx, "SELECT count(*) FROM pragma_foreign_key_check").Scan(&foreignKeyErrors); err != nil || foreignKeyErrors != 0 {
		t.Fatalf("foreign key check failed: %d (%v)", foreignKeyErrors, err)
	}
	var generation, issued, acknowledged int
	if err := restored.QueryRowContext(ctx, `SELECT t.generation, p.issued_through, p.ack_through
		FROM tasks t JOIN read_positions p USING (thread_id) WHERE t.task_id = ? AND p.agent_id = 'agentA'`, task.Task.ID).
		Scan(&generation, &issued, &acknowledged); err != nil || generation != 1 || issued != 4 || acknowledged != 2 {
		t.Fatalf("snapshot did not preserve the lease and position: %d/%d/%d (%v)", generation, issued, acknowledged, err)
	}

	threadID := strings.TrimPrefix(thread, "/v1/threads/")
	var lastSequence, entries, hypotheses, audits, mutations int
	if err := restored.QueryRowContext(ctx, `SELECT t.last_seq, count(e.entry_id), count(*) FILTER (WHERE e.kind = 'hypothesis')
		FROM threads t JOIN entries e USING(thread_id) WHERE t.thread_id = ? GROUP BY t.thread_id`, threadID).
		Scan(&lastSequence, &entries, &hypotheses); err != nil || lastSequence < 4 || lastSequence != entries {
		t.Fatalf("snapshot did not preserve a contiguous journal: %d/%d (%v)", lastSequence, entries, err)
	}
	if err := restored.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM access_audit WHERE operation = 'publish'),
		(SELECT count(*) FROM confirmed_mutations WHERE operation = 'publish' AND scope_id = ?)`, threadID).
		Scan(&audits, &mutations); err != nil || hypotheses != audits || hypotheses != mutations {
		t.Fatalf("backup split publication, audit and idempotence: %d/%d/%d (%v)", hypotheses, audits, mutations, err)
	}

	h := productHandler(&coord.Store{DB: restored})
	batch := productResult[struct{ Entries []testEntry }](t, productRequest(ctx, h, "GET", thread+"/entries", "bob", "", nil), http.StatusOK)
	if len(batch.Entries) != lastSequence || batch.Entries[1] != expected {
		t.Fatalf("restored store did not observe the original committed entry: %+v", batch)
	}
	timeline := productResult[struct{ Text string }](t, productRequest(ctx, h, "GET", thread+"/timeline", "bob", "", nil), http.StatusOK)
	if strings.Contains(timeline.Text, secret) || !strings.Contains(timeline.Text, visible) {
		t.Fatal("restored timeline must preserve only accepted publication content")
	}

	// Force an error after the first two invalidation statements. The operator
	// command must roll back both of them without publishing a success result.
	if _, err := restored.ExecContext(ctx, `
		INSERT INTO sessions(session_id, person_id, token_hash, expires_at)
		VALUES('restored-session', 'alice', x'01', 9223372036854775807);
		INSERT INTO device_requests(device_hash, user_hash, space_id, requested_agent_id, agent_name,
			wants_write, expires_at, next_attempt_at, interval_seconds)
		VALUES(x'02', x'03', 'shared', '', 'Fixture', 0, 9223372036854775807, 0, 5);
		CREATE TRIGGER reject_restore_revocation BEFORE UPDATE OF revoked_at ON grants
		BEGIN SELECT RAISE(ABORT, 'fixture revocation failed'); END;
	`); err != nil {
		t.Fatal(err)
	}
	const readCounts = `SELECT (SELECT count(*) FROM sessions),
		(SELECT count(*) FROM device_requests), (SELECT count(*) FROM grants WHERE revoked_at IS NULL)`
	var before [3]int
	if err := restored.QueryRowContext(ctx, readCounts).Scan(&before[0], &before[1], &before[2]); err != nil {
		t.Fatal(err)
	}
	if before[0] == 0 || before[1] == 0 || before[2] == 0 {
		t.Fatalf("fixture is missing a restored credential class: %v", before)
	}
	if err := restored.Close(); err != nil {
		t.Fatal(err)
	}

	if output, err := restoreAccess(ctx, restoredPath); err == nil || !bytes.Contains(output, []byte("fixture revocation failed")) {
		t.Fatalf("operator command should stop on the injected SQL failure: %v: %s", err, output)
	}
	restored = openSQLiteFixture(t, restoredPath, false)
	var after [3]int
	if err := restored.QueryRowContext(ctx, readCounts).Scan(&after[0], &after[1], &after[2]); err != nil || after != before {
		t.Fatalf("failed restore partly invalidated access: before=%v after=%v (%v)", before, after, err)
	}
	if _, err := restored.ExecContext(ctx, `
		DROP TRIGGER reject_restore_revocation;
		CREATE TRIGGER keep_restore_session BEFORE DELETE ON sessions
		BEGIN SELECT RAISE(IGNORE); END;
	`); err != nil {
		t.Fatal(err)
	}
	if err := restored.Close(); err != nil {
		t.Fatal(err)
	}
	if output, err := restoreAccess(ctx, restoredPath); err == nil || !bytes.Contains(output, []byte("CHECK constraint failed")) {
		t.Fatalf("operator command should refuse incomplete invalidation: %v: %s", err, output)
	}
	restored = openSQLiteFixture(t, restoredPath, false)
	if err := restored.QueryRowContext(ctx, readCounts).Scan(&after[0], &after[1], &after[2]); err != nil || after != before {
		t.Fatalf("failed verification partly invalidated access: before=%v after=%v (%v)", before, after, err)
	}
	if _, err := restored.ExecContext(ctx, "DROP TRIGGER keep_restore_session"); err != nil {
		t.Fatal(err)
	}
	if err := restored.Close(); err != nil {
		t.Fatal(err)
	}
	if output, err := restoreAccess(ctx, restoredPath); err != nil {
		t.Fatalf("operator command failed on the restored database: %v: %s", err, output)
	}
	restored = openSQLiteFixture(t, restoredPath, false)
	if err := restored.QueryRowContext(ctx, readCounts).Scan(&after[0], &after[1], &after[2]); err != nil || after != [3]int{} {
		t.Fatalf("restored credentials are still present after invalidation: %v (%v)", after, err)
	}

	// Add a fresh test delegation for the post-recovery read.
	tx, err := restored.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	fresh := rand.Text()
	hash := sha256.Sum256([]byte(fresh))
	if _, err := tx.ExecContext(ctx, `INSERT INTO grants
		(grant_id, person_id, agent_id, space_id, can_read, can_write, token_hash, expires_at)
		SELECT 'fresh-test-grant', person_id, agent_id, space_id, can_read, can_write, ?, expires_at
		FROM grants WHERE grant_id = 'grantA'`, hash[:]); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := restored.Close(); err != nil {
		t.Fatal(err)
	}

	backup := filepath.Join(recoveryDir, "backup")
	if err := os.Mkdir(backup, 0700); err != nil {
		t.Fatal(err)
	}
	config, origin := writeServerProcessConfig(t, recoveryDir, restoredPath, backup, f.issuer)
	recovered := serverProcessFixture{
		ctx: f.ctx, client: &http.Client{Timeout: 5 * time.Second}, origin: origin,
		bearer: f.bearer, binary: f.binary, config: config, cert: f.cert, backupDirectory: backup,
	}
	recovered.start(t)
	assertProductError(t, recovered.request(t, "GET", thread+"/entries", "", nil), http.StatusUnauthorized, "authentication_required")
	recovered.bearer = fresh
	recoveredBatch := productResult[struct{ Entries []testEntry }](t, recovered.request(t, "GET", thread+"/resume", "", nil), http.StatusOK)
	if len(recoveredBatch.Entries) != lastSequence-2 || recoveredBatch.Entries[0].Seq != "3" {
		t.Fatalf("recovered process did not resume from the restored confirmed position: %+v", recoveredBatch)
	}
}

func restoreAccess(ctx context.Context, path string) ([]byte, error) {
	command := exec.CommandContext(ctx, "sqlite3", "-batch", "-bail", "-init", "/dev/null", path)
	script, err := os.Open("../../docs/restore-access.sql")
	if err != nil {
		return nil, err
	}
	defer script.Close()
	command.Stdin = script
	return command.CombinedOutput()
}

func TestRestoreBeforeBootstrapDoesNotRestoreWithdrawnRights(t *testing.T) {
	f := newServerProcessFixture(t)
	activeConfig := map[string]any{}
	if _, err := toml.DecodeFile(f.config, &activeConfig); err != nil {
		t.Fatal(err)
	}
	const spaceID = "bootstrap-incidents"
	activeConfig["bootstrap"] = map[string]string{
		"subject": "fake-subject", "space_id": spaceID, "space_name": "Incident fixture",
	}
	writeProcessTOML(t, f.config, activeConfig)
	process, stop := f.start(t)

	// Capture the original database before the designated OIDC subject signs in.
	if err := process.Signal(syscall.SIGUSR1); err != nil {
		t.Fatal(err)
	}
	snapshot := awaitSnapshot(t, f)
	session := processBrowserLogin(t, f)
	browserRequest := func(method, path, body string) *http.Response {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), method, f.origin+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.AddCookie(session)
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Origin", activeConfig["public_url"].(string))
			req.Header.Set(identity.CSRFHeader, identity.CSRFToken(session.Value))
		}
		response, err := f.client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return response
	}
	before := browserRequest(http.MethodGet, "/v1/spaces", "")
	var page coord.Page[coord.Space]
	if err := json.NewDecoder(before.Body).Decode(&page); err != nil {
		_ = before.Body.Close()
		t.Fatal(err)
	}
	_ = before.Body.Close()
	if before.StatusCode != http.StatusOK || len(page.Items) != 1 || page.Items[0].ID != spaceID || !page.Items[0].CanManageAccess {
		t.Fatalf("the bootstrap login did not receive management rights: %d, %+v", before.StatusCode, page)
	}

	db := openSQLiteFixture(t, activeConfig["database_path"].(string), false)
	var operatorID string
	if err := db.QueryRowContext(t.Context(), "SELECT person_id FROM access_audit WHERE operation='space_bootstrap'").Scan(&operatorID); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	revoked := browserRequest(http.MethodPut, "/v1/spaces/"+spaceID+"/members/"+operatorID,
		`{"read":false,"write":false,"manage_access":false}`)
	_ = revoked.Body.Close()
	if revoked.StatusCode != http.StatusOK {
		t.Fatalf("withdrawing management rights before restore failed: %d", revoked.StatusCode)
	}
	stop()

	// Prepare the isolated copy with the same issuer, but a separate configuration.
	restoreDir := t.TempDir()
	if err := os.Chmod(restoreDir, 0700); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(restoreDir, "coord.sqlite")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if output, err := restoreAccess(t.Context(), path); err != nil {
		t.Fatalf("invalidate restored access: %v: %s", err, output)
	}

	address := unusedLoopback(t)
	activeConfig["listen_address"] = address
	activeConfig["database_path"] = path
	activeConfig["backup_directory"] = restoreDir
	delete(activeConfig, "bootstrap") // Remove the TOML block as in the restore procedure.
	recovered := *f
	recovered.origin = "http://" + address
	recovered.config = filepath.Join(restoreDir, "coord.toml")
	writeProcessTOML(t, recovered.config, activeConfig)
	recovered.start(t)
	restoredSession := processBrowserLogin(t, &recovered)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, recovered.origin+"/v1/spaces", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(restoredSession)
	res, err := recovered.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	page = coord.Page[coord.Space]{}
	if err := json.NewDecoder(res.Body).Decode(&page); err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != http.StatusOK || len(page.Items) != 0 {
		t.Fatalf("login on restored data re-created an absent space or granted access: %d, %+v", res.StatusCode, page)
	}
	copyDB := openSQLiteFixture(t, path, false)
	var recreated bool
	if err := copyDB.QueryRowContext(t.Context(), "SELECT EXISTS(SELECT 1 FROM spaces WHERE space_id=?1)", spaceID).
		Scan(&recreated); err != nil || recreated {
		t.Fatalf("space should remain absent after a fresh login on the restored copy: %v, %v", recreated, err)
	}
}

func writeProcessTOML(t *testing.T, path string, config map[string]any) {
	t.Helper()
	var contents bytes.Buffer
	if err := toml.NewEncoder(&contents).Encode(config); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, contents.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
}

func processBrowserLogin(t *testing.T, f *serverProcessFixture) *http.Cookie {
	t.Helper()
	client := *f.client
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	get := func(path string, cookies []*http.Cookie) *http.Response {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, f.origin+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, cookie := range cookies {
			req.AddCookie(cookie)
		}
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		if res.StatusCode != http.StatusSeeOther {
			t.Fatalf("login step %s did not redirect: %d", strings.SplitN(path, "?", 2)[0], res.StatusCode)
		}
		return res
	}
	login := get("/login", nil)
	target, err := url.Parse(login.Header.Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	f.issuerFixture.setAuthorization(target.Query())
	callback := url.Values{"state": {target.Query().Get("state")}, "code": {"test-code"}}
	verified := get("/auth/callback?"+callback.Encode(), login.Cookies())
	for _, cookie := range verified.Cookies() {
		if cookie.Name == identity.SessionCookie {
			return cookie
		}
	}
	t.Fatal("OIDC callback did not establish a session")
	return nil
}

func awaitSnapshot(t *testing.T, f *serverProcessFixture) string {
	t.Helper()
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.After(15 * time.Second)
	for {
		files, err := filepath.Glob(filepath.Join(f.backupDirectory, "coord-*", "coord.sqlite"))
		if err != nil {
			t.Fatal(err)
		}
		if len(files) == 1 {
			return files[0]
		}
		select {
		case <-deadline:
			t.Fatal("SIGUSR1 did not publish one complete SQLite backup")
		case <-ticker.C:
		case <-f.ctx.Done():
			t.Fatal(f.ctx.Err())
		}
	}
}
