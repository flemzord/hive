package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWebShellRequiresSession(t *testing.T) {
	mux := http.NewServeMux()
	RegisterWeb(mux, func(r *http.Request) bool { return r.Header.Get("X-Fixture-Session") == "active" })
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
