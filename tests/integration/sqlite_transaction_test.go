//go:build integration

package integration

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestSQLiteMutationRollsBackWhenItsAuditFails(t *testing.T) {
	h, db, store := productHarness(t)
	ctx := t.Context()
	thread := openProductThread(t, h)
	if _, err := db.ExecContext(ctx, `CREATE TRIGGER reject_fixture_audit BEFORE INSERT ON access_audit
		WHEN NEW.operation = 'publish' BEGIN SELECT RAISE(FAIL, 'test audit failed'); END`); err != nil {
		t.Fatal(err)
	}
	response := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		response <- productRequest(ctx, h, "GET", thread+"/entries?after=1&wait_seconds=8", "bob", "", nil)
	}()
	awaitWaitStatus(t, store, 1)
	post := func() *httptest.ResponseRecorder {
		return productRequest(ctx, h, "POST", thread+"/entries", "agentA", "retry", map[string]string{
			"kind": "hypothesis", "body": "Rollback fixture",
		})
	}
	assertProductError(t, post(), http.StatusServiceUnavailable, "temporarily_unavailable")
	var lastSeq, entries, audits, mutations int
	if err := db.QueryRowContext(ctx, `SELECT last_seq,
		(SELECT count(*) FROM entries WHERE thread_id = t.thread_id),
		(SELECT count(*) FROM access_audit WHERE operation = 'publish'),
		(SELECT count(*) FROM confirmed_mutations WHERE operation = 'publish')
		FROM threads t WHERE thread_id = ?`, strings.TrimPrefix(thread, "/v1/threads/")).
		Scan(&lastSeq, &entries, &audits, &mutations); err != nil || lastSeq != 1 || entries != 1 || audits != 0 || mutations != 0 {
		t.Fatalf("audit failure left a partial publication: %d/%d/%d/%d (%v)", lastSeq, entries, audits, mutations, err)
	}
	if _, err := db.ExecContext(ctx, "DROP TRIGGER reject_fixture_audit"); err != nil {
		t.Fatal(err)
	}
	written := productResult[testEntry](t, post(), http.StatusCreated)
	got := productResult[struct{ Entries []testEntry }](t, <-response, http.StatusOK)
	if written.Seq != "2" || len(got.Entries) != 1 || got.Entries[0] != written {
		t.Fatalf("wait did not return the successful retry exactly once: %+v", got)
	}
}

func TestSQLiteContentionReturnsTemporaryError(t *testing.T) {
	h, db := productFixture(t)
	thread := openProductThread(t, h)
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	var sequence int
	var databaseName, databaseFile string
	if err := db.QueryRowContext(ctx, "PRAGMA database_list").Scan(&sequence, &databaseName, &databaseFile); err != nil {
		t.Fatal(err)
	}
	block := openSQLiteFixture(t, databaseFile, false)
	tx, err := block.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	assertProductError(t, productRequest(ctx, h, "GET", thread+"/timeline", "bob", "", nil),
		http.StatusServiceUnavailable, "temporarily_unavailable")
	if ctx.Err() != nil {
		t.Fatal("SQLite contention outlasted the server's transaction budget")
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	got := productResult[struct{ Through string }](t, productRequest(ctx, h, "GET", thread+"/timeline", "bob", "", nil), http.StatusOK)
	if got.Through != "1" {
		t.Fatalf("export after contention has an unexpected bound: %+v", got)
	}
}

func TestSQLiteConcurrentPublicationsFormOneCommittedSequence(t *testing.T) {
	h, _ := productFixture(t)
	thread := openProductThread(t, h)
	const writers = 12
	start := make(chan struct{})
	var results [writers]*httptest.ResponseRecorder
	var pending sync.WaitGroup
	for i := range writers {
		pending.Go(func() {
			<-start
			results[i] = productRequest(t.Context(), h, "POST", thread+"/entries", "agentA", fmt.Sprintf("race-%d", i),
				map[string]string{"kind": "hypothesis", "body": fmt.Sprintf("Observation %d", i)})
		})
	}
	close(start)
	pending.Wait()
	committed := map[string]string{}
	for _, result := range results {
		entry := productResult[testEntry](t, result, http.StatusCreated)
		committed[entry.Seq] = entry.ID
	}
	page := productResult[struct{ Entries []testEntry }](t, productRequest(t.Context(), h, "GET", thread+"/entries?after=1", "bob", "", nil), http.StatusOK)
	if len(page.Entries) != writers || len(committed) != writers {
		t.Fatalf("unexpected committed prefix: %+v", page)
	}
	for i, entry := range page.Entries {
		want := fmt.Sprint(i + 2)
		if entry.Seq != want || committed[want] != entry.ID {
			t.Fatalf("committed publication does not match position %s: %+v", want, entry)
		}
	}
}
