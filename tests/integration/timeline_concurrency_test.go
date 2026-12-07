//go:build integration

package integration

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func waitQuery(t *testing.T, pool *pgxpool.Pool, prefix string, count int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		var found int
		err := pool.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity
			WHERE application_name = current_setting('application_name')
			AND pid <> pg_backend_pid() AND wait_event_type = 'Lock' AND query LIKE $1`, prefix+"%").Scan(&found)
		if err != nil {
			t.Fatal(err)
		}
		if found >= count {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("want %d blocked queries, got %d", count, found)
		case <-ticker.C:
		}
	}
}

func TestTimelineCopiesOnlyCommittedEntriesAtItsBound(t *testing.T) {
	h, pool := productFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	thread := openProductThread(t, h)
	type publication struct {
		ID         string    `json:"entry_id"`
		Seq        string    `json:"seq"`
		AcceptedAt time.Time `json:"accepted_at"`
	}
	command := productResult[publication](t, productRequest(ctx, h, "POST", thread+"/entries", "agentA", "start", map[string]string{
		"kind": "action_started", "body": "Inspect configuration",
	}), http.StatusCreated)
	const barrier = 680540510
	// The trigger pauses the first publication after its sequence was assigned.
	if _, err := pool.Exec(ctx, `CREATE FUNCTION fixture_wait_for_commit() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
		  IF NEW.payload->>'body' = 'Configuration confirmed' THEN
		    PERFORM pg_advisory_xact_lock(680540510);
		  END IF;
		  RETURN NEW;
		END; $$;
		CREATE TRIGGER fixture_delay_commit BEFORE INSERT ON entries
		  FOR EACH ROW EXECUTE FUNCTION fixture_wait_for_commit()`); err != nil {
		t.Fatal(err)
	}
	block, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer block.Rollback(t.Context())
	if _, err := block.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", barrier); err != nil {
		t.Fatal(err)
	}
	first := make(chan *httptest.ResponseRecorder, 1)
	second := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		first <- productRequest(ctx, h, "POST", thread+"/entries", "agentA", "result", map[string]string{
			"kind": "action_result", "body": "Configuration confirmed", "action_id": command.ID,
		})
	}()
	waitQuery(t, pool, "INSERT INTO entries(", 1)
	go func() {
		second <- productRequest(ctx, h, "POST", thread+"/entries", "bob", "reply", map[string]string{
			"kind": "message", "body": "Reviewed", "reply_to": command.ID,
		})
	}()
	waitQuery(t, pool, "SELECT thread_id FROM threads WHERE thread_id=", 1)

	type export struct{ Through, Text string }
	timeline := func() export {
		return productResult[export](t, productRequest(ctx, h, "GET", thread+"/timeline", "bob", "", nil), http.StatusOK)
	}
	snapshot := timeline()
	if snapshot.Through != "2" || !strings.Contains(snapshot.Text, "résultat inconnu") ||
		strings.Contains(snapshot.Text, "Configuration confirmed") || strings.Contains(snapshot.Text, "Reviewed") {
		t.Fatalf("uncommitted entries must be absent at the original export bound: %+v", snapshot)
	}
	if err := block.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	result := productResult[publication](t, <-first, http.StatusCreated)
	reply := productResult[publication](t, <-second, http.StatusCreated)
	journal := productResult[struct{ Entries []publication }](t,
		productRequest(ctx, h, "GET", thread+"/entries?after=1", "bob", "", nil), http.StatusOK)
	if len(journal.Entries) != 3 || journal.Entries[0] != command || journal.Entries[1] != result ||
		journal.Entries[2] != reply || result.Seq != "3" || reply.Seq != "4" {
		t.Fatalf("unexpected committed sequence: %+v", journal.Entries)
	}
	complete := timeline()
	commandLine := "2. " + command.AcceptedAt.Format(time.RFC3339Nano) + " · Agent A [agentA] pour Alice [alice] · action_started · " + command.ID
	resultLine := "3. " + result.AcceptedAt.Format(time.RFC3339Nano) + " · Agent A [agentA] pour Alice [alice] · action_result · " + result.ID
	replyLine := "4. " + reply.AcceptedAt.Format(time.RFC3339Nano) + " · Bob [bob] · message · " + reply.ID
	if complete.Through != "4" || !strings.Contains(complete.Text, commandLine) ||
		!strings.Contains(complete.Text, resultLine+"\n  body: Configuration confirmed\n  action_id: "+command.ID) ||
		!strings.Contains(complete.Text, replyLine+"\n  body: Reviewed\n  reply_to: "+command.ID) ||
		strings.Contains(complete.Text, "résultat inconnu") {
		t.Fatalf("export did not describe the committed actions and replies: %+v", complete)
	}
}

func TestTaskOperationsRaceAtReservationBoundary(t *testing.T) {
	h, pool := productFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	thread := openProductThread(t, h)
	source := productResult[testEntry](t, productRequest(ctx, h, "POST", thread+"/entries", "alice", "source",
		map[string]string{"kind": "message", "body": "Pending check"}), http.StatusCreated)
	created := productResult[struct {
		Task struct {
			ID string `json:"task_id"`
		}
	}](t,
		productRequest(ctx, h, "POST", thread+"/tasks", "alice", "task",
			map[string]string{"title": "Configuration", "source_entry_id": source.ID}), http.StatusCreated)
	task := thread + "/tasks/" + created.Task.ID
	type lease struct {
		Generation string
		ExpiresAt  time.Time `json:"expires_at"`
	}
	claim := productResult[lease](t,
		productRequest(ctx, h, "POST", task+"/claims", "agentA", "claim", nil), http.StatusOK)
	renewed := productResult[lease](t,
		productRequest(ctx, h, "POST", task+"/renewals", "agentA", "renew-before-expiry",
			map[string]string{"generation": claim.Generation}), http.StatusOK)
	if renewed.Generation != claim.Generation || !renewed.ExpiresAt.After(claim.ExpiresAt) {
		t.Fatalf("renewal before expiry did not extend the same generation: %+v", renewed)
	}
	lock, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Rollback(t.Context())
	if _, err := lock.Exec(ctx, "SELECT thread_id FROM threads WHERE thread_id=$1 FOR UPDATE", strings.TrimPrefix(thread, "/v1/threads/")); err != nil {
		t.Fatal(err)
	}
	// Keep the initial lease live while queuing concurrent requests. Expire it
	// in the transaction holding the thread lock before any request can read it.
	var replies [3]*httptest.ResponseRecorder
	var pending sync.WaitGroup
	for i, op := range []string{"renewals", "closure", "claims"} {
		pending.Go(func() {
			if op == "claims" {
				replies[i] = productRequest(ctx, h, "POST", task+"/"+op, "agentB", "new-claim", nil)
				return
			}
			replies[i] = productRequest(ctx, h, "POST", task+"/"+op, "agentA", op, map[string]string{"generation": claim.Generation})
		})
	}
	waitQuery(t, pool, "SELECT thread_id FROM threads WHERE thread_id=", 3)
	if _, err := lock.Exec(ctx, "UPDATE tasks SET expires_at=clock_timestamp() WHERE task_id=$1", created.Task.ID); err != nil {
		t.Fatal(err)
	}
	if err := lock.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	pending.Wait()
	for _, response := range replies[:2] {
		got := productResult[struct{ Error struct{ Code string } }](t, response, http.StatusConflict)
		if got.Error.Code != "reservation_expired" && got.Error.Code != "reservation_lost" {
			t.Fatalf("expired contenders received unexpected code %q", got.Error.Code)
		}
	}
	next := productResult[struct{ Generation, State string }](t, replies[2], http.StatusOK)
	if next.Generation == claim.Generation || next.State != "reserved" {
		t.Fatalf("new holder did not get a fresh reservation: %+v", next)
	}
}
