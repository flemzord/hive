package identity

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/formancehq/slack-agent/internal/storage"
)

func openIdentityFixture(t *testing.T) (*sql.DB, string) {
	t.Helper()
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "coord.db")
	db, err := storage.Open(path, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	schema, err := os.ReadFile("../../cmd/coord-server/migrations/001_initial_sqlite.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, string(schema)); err != nil {
		t.Fatal(err)
	}
	expiry := time.Now().Add(time.Minute).UnixMicro()
	sessionHash, grantHash := digest("session-token"), digest("grant-token")
	for _, step := range []struct {
		query string
		args  []any
	}{
		{query: "INSERT INTO people(person_id,issuer,subject,display_name) VALUES('person','issuer','subject','Name')"},
		{query: "INSERT INTO agents(agent_id,person_id,display_name) VALUES('agent','person','Agent')"},
		{query: "INSERT INTO spaces(space_id,name) VALUES('space','Space')"},
		{query: "INSERT INTO memberships(space_id,person_id,can_read,can_write,can_manage_access) VALUES('space','person',1,1,1)"},
		{query: "INSERT INTO sessions(session_id,person_id,token_hash,expires_at) VALUES('session','person',?1,?2)", args: []any{sessionHash[:], expiry}},
		{query: "INSERT INTO grants(grant_id,person_id,agent_id,space_id,can_read,can_write,token_hash,expires_at) VALUES('grant','person','agent','space',1,0,?1,?2)", args: []any{grantHash[:], expiry}},
	} {
		if _, err := db.ExecContext(ctx, step.query, step.args...); err != nil {
			t.Fatal(err)
		}
	}
	return db, path
}

func TestInspectDeviceDoesNotDeliverAfterSessionExpires(t *testing.T) {
	db, _ := openIdentityFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	service := &Service{db: db}
	code, err := service.StartDevice(ctx, DeviceRequest{SpaceID: "space", AgentName: "Agent"})
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/", nil).WithContext(ctx)
	request.AddCookie(&http.Cookie{Name: SessionCookie, Value: "session-token"})
	principal, err := service.Authenticate(request)
	if err != nil {
		t.Fatal(err)
	}
	writer, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Rollback()
	expires := time.Now().Add(150 * time.Millisecond)
	if _, err := writer.ExecContext(ctx, "UPDATE sessions SET expires_at=?1 WHERE session_id='session'", expires.UnixMicro()); err != nil {
		t.Fatal(err)
	}
	type result struct {
		approval Approval
		err      error
	}
	response := make(chan result, 1)
	waitCount := db.Stats().WaitCount
	go func() {
		approval, err := service.InspectDevice(ctx, principal, code.UserCode)
		response <- result{approval, err}
	}()
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for db.Stats().WaitCount == waitCount {
		select {
		case <-ctx.Done():
			t.Fatal("inspection did not wait for the connection")
		case <-ticker.C:
		}
	}
	timer := time.NewTimer(time.Until(expires))
	defer timer.Stop()
	select {
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	case <-timer.C:
	}
	if err := writer.Commit(); err != nil {
		t.Fatal(err)
	}
	got := <-response
	if !errors.Is(got.err, ErrUnauthenticated) || got.approval != (Approval{}) {
		t.Errorf("inspection after expiration must not deliver details: %+v", got)
	}
	var audits int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM access_audit WHERE operation='device_inspect'").Scan(&audits); err != nil || audits != 0 {
		t.Errorf("accepted inspections after expiry = %d, err = %v", audits, err)
	}
}

func TestInspectDeviceAuditsAuthorizedRead(t *testing.T) {
	db, _ := openIdentityFixture(t)
	ctx := t.Context()
	service := &Service{db: db}
	challenge, err := service.StartDevice(ctx, DeviceRequest{SpaceID: "space", AgentID: "agent", AgentName: "Existing agent", WantsWrite: true})
	if err != nil {
		t.Fatal(err)
	}
	person := Principal{PersonID: "person", SessionID: "session"}
	approval, err := service.InspectDevice(ctx, person, challenge.UserCode)
	if err != nil || approval.SpaceName != "Space" || approval.AgentID != "agent" || !approval.CanWrite {
		t.Fatalf("authorized inspection: %+v, %v", approval, err)
	}
	var audits int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM access_audit WHERE operation='device_inspect'
		AND person_id='person' AND agent_id='agent' AND space_id='space'`).Scan(&audits); err != nil || audits != 1 {
		t.Errorf("attributed inspection audits = %d, err = %v", audits, err)
	}
	if _, err := db.ExecContext(ctx, "UPDATE memberships SET can_read=0,can_write=0,can_manage_access=0"); err != nil {
		t.Fatal(err)
	}
	approval, err = service.InspectDevice(ctx, person, challenge.UserCode)
	if !errors.Is(err, ErrNotFound) || approval != (Approval{}) {
		t.Errorf("inspection after rights withdrawal must not deliver details: %+v, %v", approval, err)
	}
}

func TestRevocationSignalsOnlyCommittedChanges(t *testing.T) {
	db, _ := openIdentityFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	wakeups := 0
	service := &Service{db: db}
	recorded := false
	service.storageTelemetry = func(_ context.Context, operation string, _ time.Duration, err error) {
		if operation == "identity_transaction" && err == nil {
			recorded = true
		}
	}
	service.wake = func(space string) {
		wakeups++
		if !recorded {
			t.Error("transaction timing must end before waking waiters")
		}
		if space != "space" {
			t.Errorf("woke wrong space %q", space)
		}
		var auditCount int
		err := db.QueryRowContext(ctx, "SELECT count(*) FROM access_audit WHERE operation='grant_revoke'").Scan(&auditCount)
		if err != nil || auditCount != 1 {
			t.Errorf("wake must follow durable audit: count = %d, err = %v", auditCount, err)
		}
	}
	request := httptest.NewRequest(http.MethodGet, "/", nil).WithContext(ctx)
	request.Header.Set("Authorization", "Bearer grant-token")
	if _, err := service.Authenticate(request); err != nil {
		t.Fatalf("authenticate before revoke: %v", err)
	}
	human := Principal{PersonID: "person", SessionID: "session"}

	if _, err := db.ExecContext(ctx, `CREATE TRIGGER reject_audit BEFORE INSERT ON access_audit
		BEGIN SELECT RAISE(ABORT, 'fixture audit failure'); END`); err != nil {
		t.Fatal(err)
	}
	if err := service.Revoke(ctx, human, "grant"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("revoke with audit failure: %v", err)
	}
	if wakeups != 0 {
		t.Fatalf("wakes after rollback: %d", wakeups)
	}
	if _, err := service.Authenticate(request); err != nil {
		t.Fatalf("authenticate after rollback: %v", err)
	}
	if _, err := db.ExecContext(ctx, "DROP TRIGGER reject_audit"); err != nil {
		t.Fatal(err)
	}

	for range 2 {
		if err := service.Revoke(ctx, human, "grant"); err != nil {
			t.Fatalf("revoke: %v", err)
		}
	}
	if wakeups != 1 {
		t.Errorf("wakes after revoke and replay: %d", wakeups)
	}
	if _, err := service.Authenticate(request); !errors.Is(err, ErrUnauthenticated) {
		t.Errorf("authenticate after revoke: %v", err)
	}
}
