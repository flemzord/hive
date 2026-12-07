//go:build integration

package integration

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/formancehq/slack-agent/internal/coord"
)

func TestReplyWaitEndsWhenReadAccessIsRevokedAndRestored(t *testing.T) {
	h, db, store := productHarness(t)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	thread := openProductThread(t, h)
	question := productResult[testEntry](t, productRequest(ctx, h, "POST", thread+"/entries", "agentB", "question",
		map[string]any{"kind": "message", "body": "Ready to review?", "mentions": []map[string]string{{"kind": "person", "id": "alice"}}}), http.StatusCreated)
	startWait := func() <-chan *httptest.ResponseRecorder {
		pending := make(chan *httptest.ResponseRecorder, 1)
		go func() {
			pending <- productRequest(ctx, h, "POST", thread+"/reply-waits", "agentB", "", map[string]string{
				"entry_id":       question.ID,
				"recipient_kind": "person",
				"recipient_id":   "alice",
				"deadline_at":    time.Now().Add(10 * time.Second).Format(time.RFC3339Nano),
			})
		}()
		return pending
	}
	old := startWait()
	awaitWaitStatus(t, store, 1)

	// Run both authorized rights changes without waking the original waiter
	// between commits, then deliver one coalesced wake.
	admin := productHandler(&coord.Store{DB: db})
	for _, read := range []bool{false, true} {
		productResult[map[string]any](t, productRequest(ctx, admin, "PUT", "/v1/spaces/shared/members/bob", "alice", "",
			map[string]bool{"read": read, "write": read, "manage_access": false}), http.StatusOK)
	}
	store.Wake("shared")
	select {
	case w := <-old:
		assertProductError(t, w, http.StatusForbidden, "access_revoked")
	case <-time.After(5 * time.Second):
		t.Fatal("old wait did not end after the rights changes")
	}
	awaitWaitStatus(t, store, 0)

	type waitResult struct {
		Status string
		Entry  testEntry
	}
	newWait := startWait()
	awaitWaitStatus(t, store, 1)
	answer := productResult[testEntry](t, productRequest(ctx, h, "POST", thread+"/entries", "alice", "answer",
		map[string]string{"kind": "message", "body": "Review complete.", "reply_to": question.ID}), http.StatusCreated)
	if got := productResult[waitResult](t, <-newWait, http.StatusOK); got.Status != "reply" || got.Entry != answer {
		t.Fatalf("new wait under restored access did not complete with the reply: %+v", got)
	}
}

func TestReplyWaitEndsWhenDelegationExpires(t *testing.T) {
	h, db, store := productHarness(t)
	ctx := t.Context()
	thread := openProductThread(t, h)
	question := productResult[testEntry](t, productRequest(ctx, h, "POST", thread+"/entries", "agentA", "question",
		map[string]any{"kind": "message", "body": "Ready to review?", "mentions": []map[string]string{{"kind": "person", "id": "bob"}}}), http.StatusCreated)
	if _, err := db.ExecContext(ctx, "UPDATE grants SET expires_at = ? WHERE grant_id = 'grantA'", time.Now().Add(time.Second).UnixMicro()); err != nil {
		t.Fatal(err)
	}
	pending := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		pending <- productRequest(ctx, h, "POST", thread+"/reply-waits", "agentA", "", map[string]string{
			"entry_id": question.ID, "recipient_kind": "person", "recipient_id": "bob",
			"deadline_at": time.Now().Add(8 * time.Second).Format(time.RFC3339Nano),
		})
	}()
	awaitWaitStatus(t, store, 1)
	select {
	case response := <-pending:
		assertProductError(t, response, http.StatusForbidden, "access_revoked")
	case <-time.After(5 * time.Second):
		t.Fatal("an outstanding wait must stop when its delegation expires")
	}
}
