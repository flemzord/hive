//go:build integration

package integration

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestReplyWaitKeepsLateReplyInTheThread(t *testing.T) {
	h, _ := productFixture(t)
	ctx := t.Context()
	thread := openProductThread(t, h)
	mention := productResult[testEntry](t, productRequest(ctx, h, "POST", thread+"/entries",
		"agentA", "deadline-mention", map[string]any{
			"kind": "message", "body": "Demande fictive",
			"mentions": []map[string]string{{"kind": "person", "id": "bob"}},
		}), http.StatusCreated)
	const tries = 2
	deadline := time.Now().Add(-time.Second).UTC().Format(time.RFC3339Nano)
	for attempt := range tries {
		result := productResult[struct {
			Status string
			Entry  *testEntry
		}](t, productRequest(ctx, h, "POST", thread+"/reply-waits", "agentA", "", map[string]string{
			"entry_id": mention.ID, "recipient_kind": "person", "recipient_id": "bob", "deadline_at": deadline,
		}), http.StatusOK)
		if result.Status != "deadline" || result.Entry != nil {
			t.Fatalf("expected deadline without response for attempt %d", attempt+1)
		}
		if attempt == 0 {
			productResult[testEntry](t, productRequest(ctx, h, "POST", thread+"/entries",
				"bob", "deadline-reply", map[string]string{"kind": "message", "body": "Réponse tardive", "reply_to": mention.ID}),
				http.StatusCreated)
		}
	}
	page := productResult[struct{ Entries []testEntry }](t,
		productRequest(ctx, h, "GET", thread+"/entries", "agentA", "", nil), http.StatusOK)
	if len(page.Entries) != 3 || page.Entries[2].Seq != "3" {
		t.Fatal("late reply should still be readable in the thread")
	}
}

func TestSQLiteReplyWaitUsesStrictSubmicrosecondDeadline(t *testing.T) {
	h, _, store := productHarnessWithListener(t, false)
	accepted := time.Now().Add(-time.Second).UTC().Truncate(time.Microsecond)
	store.Now = func() time.Time { return accepted }
	startProductListener(t, store)
	ctx := t.Context()
	thread := openProductThread(t, h)
	question := productResult[testEntry](t, productRequest(ctx, h, "POST", thread+"/entries", "agentA", "question",
		map[string]any{"kind": "message", "body": "Question", "mentions": []map[string]string{{"kind": "person", "id": "bob"}}}), http.StatusCreated)
	reply := productResult[testEntry](t, productRequest(ctx, h, "POST", thread+"/entries", "bob", "reply",
		map[string]string{"kind": "message", "body": "Reply", "reply_to": question.ID}), http.StatusCreated)
	for _, test := range []struct {
		delta  time.Duration
		status string
	}{{-time.Nanosecond, "deadline"}, {0, "deadline"}, {time.Nanosecond, "reply"}} {
		result := productResult[struct {
			Status string
			Entry  *testEntry
		}](t, productRequest(ctx, h, "POST", thread+"/reply-waits", "agentA", "",
			map[string]string{"entry_id": question.ID, "recipient_kind": "person", "recipient_id": "bob",
				"deadline_at": accepted.Add(test.delta).Format(time.RFC3339Nano)}), http.StatusOK)
		if result.Status != test.status || (test.status == "reply" && (result.Entry == nil || *result.Entry != reply)) ||
			(test.status == "deadline" && result.Entry != nil) {
			t.Fatalf("unexpected decision at deadline delta %s: %+v", test.delta, result)
		}
	}
}

func TestSQLiteWaitFindsReplyCommittedAfterItsDeadline(t *testing.T) {
	h, db, store := productHarnessWithListener(t, false)
	var holdNext atomic.Bool
	readTime := make(chan time.Time, 1)
	release := make(chan struct{})
	resumeWrite := sync.OnceFunc(func() { close(release) })
	defer resumeWrite()
	store.Now = func() time.Time {
		accepted := time.Now().UTC().Truncate(time.Microsecond)
		if holdNext.Swap(false) {
			readTime <- accepted
			<-release
		}
		return accepted
	}
	startProductListener(t, store)
	ctx := t.Context()
	thread := openProductThread(t, h)
	question := productResult[testEntry](t, productRequest(ctx, h, "POST", thread+"/entries", "agentA", "question",
		map[string]any{"kind": "message", "body": "Question", "mentions": []map[string]string{{"kind": "person", "id": "bob"}}}), http.StatusCreated)
	wait := make(chan *httptest.ResponseRecorder, 1)
	deadline := time.Now().Add(1500 * time.Millisecond)
	go func() {
		wait <- productRequest(ctx, h, "POST", thread+"/reply-waits", "agentA", "",
			map[string]string{"entry_id": question.ID, "recipient_kind": "person", "recipient_id": "bob",
				"deadline_at": deadline.Format(time.RFC3339Nano)})
	}()
	awaitWaitStatus(t, store, 1)
	queued := db.Stats().WaitCount
	holdNext.Store(true)
	written := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		written <- productRequest(ctx, h, "POST", thread+"/entries", "bob", "reply",
			map[string]string{"kind": "message", "body": "Reply", "reply_to": question.ID})
	}()
	select {
	case accepted := <-readTime:
		if !accepted.Before(deadline) {
			t.Fatal("fixture accepted the reply after the deadline")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("reply did not acquire the writer")
	}
	waitForQueuedConnection(t, db, queued+1)
	if time.Now().Before(deadline) {
		t.Fatal("fixture released the reply before the deadline")
	}
	resumeWrite()
	reply := productResult[testEntry](t, <-written, http.StatusCreated)
	result := productResult[struct {
		Status string
		Entry  testEntry
	}](t, <-wait, http.StatusOK)
	if result.Status != "reply" || result.Entry != reply {
		t.Fatalf("deadline skipped the reply that was accepted before it: %+v", result)
	}
}

func TestSQLiteReplyWaitRequiresTheMentionedAgentInstance(t *testing.T) {
	h, db, store := productHarness(t)
	ctx := t.Context()
	if _, err := db.ExecContext(ctx, `
		INSERT INTO agents (agent_id, person_id, display_name) VALUES ('agentC', 'bob', 'Another agent');
		INSERT INTO grants (grant_id, person_id, agent_id, space_id, can_read, can_write, token_hash, expires_at)
		SELECT 'grantC', person_id, 'agentC', space_id, can_read, can_write, zeroblob(32), expires_at
		FROM grants WHERE grant_id = 'grantB';
	`); err != nil {
		t.Fatal(err)
	}
	thread := openProductThread(t, h)
	question := productResult[testEntry](t, productRequest(ctx, h, "POST", thread+"/entries", "agentA", "question",
		map[string]any{"kind": "message", "body": "Question", "mentions": []map[string]string{{"kind": "agent", "id": "agentB"}}}), http.StatusCreated)
	payload := map[string]string{
		"entry_id": question.ID, "recipient_kind": "agent", "recipient_id": "agentB",
		"deadline_at": time.Now().Add(10 * time.Second).Format(time.RFC3339Nano),
	}
	pending := make(chan *httptest.ResponseRecorder, 1)
	go func() { pending <- productRequest(ctx, h, "POST", thread+"/reply-waits", "agentA", "", payload) }()
	awaitWaitStatus(t, store, 1)

	postReply := func(actor, body string) testEntry {
		t.Helper()
		return productResult[testEntry](t, productRequest(ctx, h, "POST", thread+"/entries", actor, "reply-"+actor,
			map[string]string{"kind": "message", "body": body, "reply_to": question.ID}), http.StatusCreated)
	}
	postReply("bob", "Réponse de la personne représentée")
	postReply("agentC", "Réponse d’une autre instance de la même personne")
	want := postReply("agentB", "Réponse de l’instance mentionnée")

	type answer struct {
		Status string
		Entry  testEntry
	}
	check := func(response *httptest.ResponseRecorder) {
		t.Helper()
		got := productResult[answer](t, response, http.StatusOK)
		if got.Status != "reply" || got.Entry != want {
			t.Fatalf("expected the mentioned instance's answer, got %+v", got)
		}
	}
	select {
	case response := <-pending:
		check(response)
	case <-time.After(5 * time.Second):
		t.Fatal("the mentioned instance's reply did not wake the waiter")
	}
	check(productRequest(ctx, h, "POST", thread+"/reply-waits", "agentA", "", payload))
}
