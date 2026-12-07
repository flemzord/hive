//go:build integration

package integration

import (
	"net/http"
	"os"
	"testing"
	"time"
)

func TestReservationExpiresAfterFiveMinutes(t *testing.T) {
	if os.Getenv("COORD_TEST_REAL_EXPIRY") != "1" {
		t.Skip("set COORD_TEST_REAL_EXPIRY=1 for the five-minute exercise")
	}
	h, _ := productFixture(t)
	ctx := t.Context()
	thread := openProductThread(t, h)
	source := productResult[testEntry](t, productRequest(ctx, h, "POST", thread+"/entries",
		"alice", "expiry-source", map[string]string{"kind": "hypothesis", "body": "Piste test"}), http.StatusCreated)
	created := productResult[struct {
		Task struct {
			ID string `json:"task_id"`
		}
	}](t, productRequest(ctx, h, "POST", thread+"/tasks", "alice", "expiry-task",
		map[string]string{"title": "Expiration réelle", "source_entry_id": source.ID}), http.StatusCreated)
	task := thread + "/tasks/" + created.Task.ID
	before := time.Now()
	claim := productResult[struct {
		ExpiresAt  time.Time `json:"expires_at"`
		Generation string
	}](t, productRequest(ctx, h, "POST", task+"/claims", "agentA", "expiry-claim", nil), http.StatusOK)
	if claim.ExpiresAt.Before(before.Add(5*time.Minute)) || claim.ExpiresAt.After(time.Now().Add(5*time.Minute)) {
		t.Fatal("expected a five-minute reservation measured by the service")
	}
	productResult[map[string]any](t, productRequest(ctx, h, "POST", task+"/claims", "agentB", "expiry-early", nil), http.StatusConflict)
	timer := time.NewTimer(time.Until(claim.ExpiresAt) + 100*time.Millisecond)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	case <-timer.C:
	}
	assertProductError(t, productRequest(ctx, h, "POST", task+"/closure", "agentA", "expiry-old-close",
		map[string]string{"generation": claim.Generation}), http.StatusConflict, "reservation_expired")
	productResult[map[string]any](t, productRequest(ctx, h, "POST", task+"/claims", "agentB", "expiry-reclaim", nil), http.StatusOK)
}
