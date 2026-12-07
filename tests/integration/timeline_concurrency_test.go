//go:build integration

package integration

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func waitForQueuedConnection(t *testing.T, db *sql.DB, target int64) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for {
		if db.Stats().WaitCount >= target {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("want %d queued connection acquisitions, got %d", target, db.Stats().WaitCount)
		case <-ticker.C:
		}
	}
}

func TestTimelineCopiesOnlyCommittedEntriesAtItsBound(t *testing.T) {
	for _, commit := range []bool{false, true} {
		name := "rollback"
		if commit {
			name = "commit"
		}
		t.Run(name, func(t *testing.T) {
			h, db := productFixture(t)
			ctx := t.Context()
			thread := openProductThread(t, h)
			type publication struct {
				ID         string    `json:"entry_id"`
				Seq        string    `json:"seq"`
				AcceptedAt time.Time `json:"accepted_at"`
			}
			command := productResult[publication](t, productRequest(ctx, h, "POST", thread+"/entries", "agentA", "start", map[string]string{
				"kind": "action_started", "body": "Inspect configuration",
			}), http.StatusCreated)

			// Pause a writer with both a journal position and entry uncommitted.
			block, err := db.BeginTx(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer block.Rollback()
			threadID := strings.TrimPrefix(thread, "/v1/threads/")
			if _, err := block.ExecContext(ctx, "UPDATE threads SET last_seq = 3 WHERE thread_id = ?", threadID); err != nil {
				t.Fatal(err)
			}
			accepted := time.Now().UTC().Truncate(time.Microsecond)
			if _, err := block.ExecContext(ctx, `INSERT INTO entries
				(entry_id, thread_id, seq, accepted_at, kind, person_id, agent_id, payload, action_id)
				VALUES ('test-result', ?, 3, ?, 'action_result', 'alice', 'agentA',
				json_object('body','Configuration confirmed','action_id', ?), ?)`,
				threadID, accepted.UnixMicro(), command.ID, command.ID); err != nil {
				t.Fatal(err)
			}

			start := db.Stats().WaitCount
			pending := make(chan *httptest.ResponseRecorder, 1)
			go func() { pending <- productRequest(ctx, h, "GET", thread+"/timeline", "bob", "", nil) }()
			waitForQueuedConnection(t, db, start+1)
			if commit {
				err = block.Commit()
			} else {
				err = block.Rollback()
			}
			if err != nil {
				t.Fatal(err)
			}

			snapshot := productResult[struct{ Through, Text string }](t, <-pending, http.StatusOK)
			commandLine := "2. " + command.AcceptedAt.Format(time.RFC3339Nano) + " · Agent A [agentA] pour Alice [alice] · action_started · " + command.ID
			if !strings.Contains(snapshot.Text, commandLine) {
				t.Fatalf("export omitted the confirmed action: %+v", snapshot)
			}
			if !commit {
				if snapshot.Through != "2" || !strings.Contains(snapshot.Text, "résultat inconnu") ||
					strings.Contains(snapshot.Text, "Configuration confirmed") {
					t.Fatalf("export included the rolled back entry: %+v", snapshot)
				}
				return
			}
			resultLine := "3. " + accepted.Format(time.RFC3339Nano) + " · Agent A [agentA] pour Alice [alice] · action_result · test-result"
			if snapshot.Through != "3" || !strings.Contains(snapshot.Text, resultLine+"\n  body: Configuration confirmed\n  action_id: "+command.ID) ||
				strings.Contains(snapshot.Text, "résultat inconnu") {
				t.Fatalf("export omitted the newly committed result or link: %+v", snapshot)
			}
		})
	}
}

func TestTaskOperationsRaceAtReservationBoundary(t *testing.T) {
	h, db, store := productHarnessWithListener(t, false)
	base := time.Now().UTC().Truncate(time.Microsecond)
	var micros atomic.Int64
	micros.Store(base.UnixMicro())
	store.Now = func() time.Time { return time.UnixMicro(micros.Load()).UTC() }
	startProductListener(t, store)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	thread := openProductThread(t, h)
	source := productResult[testEntry](t, productRequest(ctx, h, "POST", thread+"/entries", "alice", "source",
		map[string]string{"kind": "message", "body": "Pending check"}), http.StatusCreated)
	created := productResult[struct {
		Task struct {
			ID string `json:"task_id"`
		} `json:"task"`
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
	micros.Add(time.Second.Microseconds())
	renewed := productResult[lease](t,
		productRequest(ctx, h, "POST", task+"/renewals", "agentA", "renew-before-expiry",
			map[string]string{"generation": claim.Generation}), http.StatusOK)
	if renewed.Generation != claim.Generation || !renewed.ExpiresAt.After(claim.ExpiresAt) {
		t.Fatalf("renewal before expiry did not extend the same generation: %+v", renewed)
	}

	block, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer block.Rollback()
	start := db.Stats().WaitCount
	// Requests arrive before expiry. Their first transaction reads must occur
	// at the exact expiry once the only writer connection becomes available.
	micros.Store(renewed.ExpiresAt.UnixMicro() - 1)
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
	waitForQueuedConnection(t, db, start+3)
	micros.Store(renewed.ExpiresAt.UnixMicro())
	if err := block.Commit(); err != nil {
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
