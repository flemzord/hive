//go:build integration

package integration

import (
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/formancehq/slack-agent/internal/httpapi"
	"github.com/formancehq/slack-agent/internal/identity"
)

func TestDelegationsJSONContract(t *testing.T) {
	const origin = "https://coord.example.invalid"
	const ownerToken = "synthetic-human-session"
	const agentToken = "synthetic-agent-delegation"
	const foreignToken = "other-synthetic-agent"
	db := newSQLiteFixture(t)
	fake := newLoginIssuer(t)
	if _, err := db.ExecContext(t.Context(), `
		INSERT INTO people VALUES ('owner','fixture','owner','Owner'),('other','fixture','other','Other');
		INSERT INTO spaces VALUES ('space-a','Incident A'),('space-b','Incident B');
		INSERT INTO memberships(space_id,person_id,can_read,can_write,can_manage_access) VALUES ('space-a','owner',1,1,1),('space-b','other',1,1,1);
		INSERT INTO agents VALUES ('agent-a','owner','Agent A'),('agent-b','other','Agent B');
	`); err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256([]byte(ownerToken))
	if _, err := db.ExecContext(t.Context(), `INSERT INTO sessions VALUES
		('session-a','owner',?,?)`, hash[:], time.Now().Add(time.Hour).UnixMicro()); err != nil {
		t.Fatal(err)
	}
	a, b := sha256.Sum256([]byte(agentToken)), sha256.Sum256([]byte(foreignToken))
	if _, err := db.ExecContext(t.Context(), `INSERT INTO grants
		(grant_id,person_id,agent_id,space_id,can_read,can_write,token_hash,expires_at) VALUES
		('own-grant','owner','agent-a','space-a',1,1,?1,?3),
		('foreign-grant','other','agent-b','space-b',1,1,?2,?3)`, a[:], b[:], time.Now().Add(15*time.Minute).UnixMicro()); err != nil {
		t.Fatal(err)
	}
	svc, err := identity.New(t.Context(), db, identity.Config{
		IssuerURL: fake.server.URL, PublicURL: origin, ClientID: "test-client", AllowHTTPTestIssuer: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	httpapi.RegisterAuth(mux, svc)

	call := func(method, path, session, bearer, csrf string) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(t.Context(), method, origin+path, nil)
		req.Header.Set("Origin", origin)
		if session != "" {
			req.AddCookie(&http.Cookie{Name: identity.SessionCookie, Value: session})
		}
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		if csrf != "" {
			req.Header.Set(identity.CSRFHeader, csrf)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		return w
	}
	assertError := func(w *httptest.ResponseRecorder, status int, code string) {
		t.Helper()
		var reply struct {
			Error struct {
				Code      string `json:"code"`
				RequestID string `json:"request_id"`
			} `json:"error"`
		}
		if w.Code != status || json.Unmarshal(w.Body.Bytes(), &reply) != nil ||
			reply.Error.Code != code || reply.Error.RequestID == "" ||
			reply.Error.RequestID != w.Header().Get("X-Request-ID") ||
			w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("error contract for %s: %d %s", code, w.Code, w.Body.String())
		}
	}

	const endpoint = "/v1/auth/delegations"
	assertError(call(http.MethodGet, endpoint, "", "", ""), http.StatusUnauthorized, "authentication_required")
	assertError(call(http.MethodGet, endpoint, "", agentToken, ""), http.StatusUnauthorized, "authentication_required")
	w := call(http.MethodGet, endpoint, ownerToken, "", "")
	var listing struct {
		Items []struct {
			ID        string    `json:"grant_id"`
			AgentName string    `json:"agent_name"`
			SpaceName string    `json:"space_name"`
			ExpiresAt time.Time `json:"expires_at"`
		} `json:"items"`
	}
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &listing) != nil || len(listing.Items) != 1 ||
		listing.Items[0].ID != "own-grant" || listing.Items[0].AgentName != "Agent A" ||
		listing.Items[0].SpaceName != "Incident A" || !listing.Items[0].ExpiresAt.After(time.Now()) ||
		strings.Contains(w.Body.String(), "token") || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("expected one active delegation scoped to owner: %d %s", w.Code, w.Body.String())
	}

	csrf := identity.CSRFToken(ownerToken)
	assertError(call(http.MethodDelete, endpoint+"/own-grant", ownerToken, "", ""), http.StatusForbidden, "write_forbidden")
	assertError(call(http.MethodDelete, endpoint+"/own-grant", "", agentToken, csrf), http.StatusUnauthorized, "authentication_required")
	assertError(call(http.MethodDelete, endpoint+"/foreign-grant", ownerToken, "", csrf), http.StatusNotFound, "not_found")
	assertError(call(http.MethodDelete, endpoint+"/unknown-grant", ownerToken, "", csrf), http.StatusNotFound, "not_found")
	assertError(call(http.MethodDelete, endpoint+"/invalid%20id", ownerToken, "", csrf), http.StatusBadRequest, "invalid_input")
	for range 2 {
		w = call(http.MethodDelete, endpoint+"/own-grant", ownerToken, "", csrf)
		var result struct {
			ID      string `json:"grant_id"`
			Revoked bool   `json:"revoked"`
		}
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &result) != nil ||
			result.ID != "own-grant" || !result.Revoked || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("revocation contract: %d %s", w.Code, w.Body.String())
		}
	}
	w = call(http.MethodGet, endpoint, ownerToken, "", "")
	if w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != `{"items":[]}` {
		t.Fatalf("empty list contract: %d %s", w.Code, w.Body.String())
	}

	auth := httptest.NewRequest(http.MethodGet, origin, nil)
	auth.Header.Set("Authorization", "Bearer "+agentToken)
	if _, err := svc.Authenticate(auth); err != identity.ErrUnauthenticated {
		t.Fatalf("revoked credential remains active: %v", err)
	}
	auth.Header.Set("Authorization", "Bearer "+foreignToken)
	if principal, err := svc.Authenticate(auth); err != nil || principal.PersonID != "other" {
		t.Fatalf("another owner's delegation was affected: %v", err)
	}
	var lists, revokes int
	if err := db.QueryRowContext(t.Context(), `SELECT
		count(*) FILTER (WHERE operation='grant_list' AND person_id='owner'),
		count(*) FILTER (WHERE operation='grant_revoke' AND person_id='owner' AND agent_id='agent-a' AND space_id='space-a')
		FROM access_audit`).Scan(&lists, &revokes); err != nil || lists != 2 || revokes != 1 {
		t.Fatalf("unexpected audited actions: lists=%d revokes=%d err=%v", lists, revokes, err)
	}
}
