//go:build integration

package integration

import (
	"net/http"
	"strings"
	"testing"
)

func TestRefusedPublicationDoesNotEnterTimeline(t *testing.T) {
	h, _ := productFixture(t)
	thread := openProductThread(t, h)
	secret := "ghp_" + strings.Repeat("X", 36)
	result := productRequest(t.Context(), h, "POST", thread+"/entries", "agentA", "refused-secret",
		map[string]string{"kind": "action_started", "body": "Command result: " + secret})
	if result.Code != http.StatusUnprocessableEntity || strings.Contains(result.Body.String(), secret) ||
		!strings.Contains(result.Body.String(), "secret_detected") {
		t.Fatalf("expected a safe rejection, HTTP %d", result.Code)
	}
	export := productRequest(t.Context(), h, "GET", thread+"/timeline", "alice", "", nil)
	if export.Code != http.StatusOK || strings.Contains(export.Body.String(), secret) {
		t.Fatalf("timeline should contain only accepted entries, HTTP %d", export.Code)
	}
	productResult[testEntry](t, productRequest(t.Context(), h, "POST", thread+"/entries", "agentA",
		"refused-secret", map[string]string{"kind": "message", "body": "Sans donnée sensible"}), http.StatusCreated)
}
