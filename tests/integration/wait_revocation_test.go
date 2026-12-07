//go:build integration

package integration

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestReplyWaitEndsWhenReadAccessIsRevokedAndRestored(t *testing.T) {
	h, pool, store := productHarness(t)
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

	// Queue both authorized rights changes before the first notification can
	// wake the waiting read. The restored membership is what the read sees.
	lock, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Rollback(t.Context())
	if _, err := lock.Exec(ctx, "SELECT space_id FROM spaces WHERE space_id=$1 FOR UPDATE", "shared"); err != nil {
		t.Fatal(err)
	}
	change := func(read bool) <-chan *httptest.ResponseRecorder {
		result := make(chan *httptest.ResponseRecorder, 1)
		go func() {
			result <- productRequest(ctx, h, "PUT", "/v1/spaces/shared/members/bob", "alice", "",
				map[string]bool{"read": read, "write": read, "manage_access": false})
		}()
		return result
	}
	const updateLockQuery = "SELECT space_id FROM spaces WHERE space_id="
	revoked := change(false)
	waitQuery(t, pool, updateLockQuery, 1)
	restored := change(true)
	waitQuery(t, pool, updateLockQuery, 2)
	if err := lock.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	productResult[map[string]any](t, <-revoked, http.StatusOK)
	productResult[map[string]any](t, <-restored, http.StatusOK)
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
