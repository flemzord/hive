package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/formancehq/slack-agent/internal/identity"
)

func TestWebShellRequiresSession(t *testing.T) {
	mux := http.NewServeMux()
	RegisterWeb(mux, func(r *http.Request) (identity.Principal, error) {
		if r.Header.Get("X-Fixture-Session") == "active" {
			return identity.Principal{SessionID: "fixture"}, nil
		}
		return identity.Principal{}, identity.ErrUnauthenticated
	})
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	out := httptest.NewRecorder()
	mux.ServeHTTP(out, req)
	if out.Code != http.StatusSeeOther || out.Header().Get("Location") != "/login" {
		t.Fatalf("anonymous browser should be sent to login: %d", out.Code)
	}
	req.Header.Set("X-Fixture-Session", "active")
	out = httptest.NewRecorder()
	mux.ServeHTTP(out, req)
	if out.Code != 200 || !strings.Contains(out.Body.String(), "Coordination des incidents") ||
		!strings.Contains(out.Header().Get("Content-Security-Policy"), "default-src 'self'") {
		t.Fatalf("web shell should be served with its content policy: %d", out.Code)
	}
}

func TestWebShellKeepsSessionOnTransientAuthFailure(t *testing.T) {
	mux := http.NewServeMux()
	RegisterWeb(mux, func(*http.Request) (identity.Principal, error) {
		return identity.Principal{}, identity.ErrUnavailable
	})
	req := httptest.NewRequest(http.MethodGet, "/threads/incident", nil)
	req.AddCookie(&http.Cookie{Name: identity.SessionCookie, Value: "session-fixture"})
	out := httptest.NewRecorder()
	mux.ServeHTTP(out, req)
	if out.Code != http.StatusServiceUnavailable || out.Header().Get("Location") != "" ||
		len(out.Result().Cookies()) != 0 || out.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("storage unavailability should preserve the session and avoid login: %d, %v", out.Code, out.Header())
	}
}
