//go:build integration

package integration

import (
	"net/http"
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
