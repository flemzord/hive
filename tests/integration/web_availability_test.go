//go:build integration

package integration

import (
	"context"
	"crypto/sha256"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/formancehq/slack-agent/internal/httpapi"
	"github.com/formancehq/slack-agent/internal/identity"
)

func TestWebShellKeepsValidSessionDuringSQLiteContention(t *testing.T) {
	const origin = "https://coord.example.invalid"
	db := newSQLiteFixture(t)
	issuer := newLoginIssuer(t)
	auth, err := identity.New(t.Context(), db, identity.Config{
		IssuerURL: issuer.server.URL, PublicURL: origin, ClientID: "test-client", AllowHTTPTestIssuer: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256([]byte("browser-fixture"))
	if _, err := db.ExecContext(t.Context(), `INSERT INTO people VALUES('human','issuer','subject','Human');
		INSERT INTO sessions VALUES('session','human',?1,?2);`, hash[:], time.Now().Add(time.Minute).UnixMicro()); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	httpapi.RegisterWeb(mux, auth.Authenticate)
	call := func(ctx context.Context) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(ctx, http.MethodGet, origin+"/", nil)
		req.AddCookie(&http.Cookie{Name: identity.SessionCookie, Value: "browser-fixture"})
		out := httptest.NewRecorder()
		mux.ServeHTTP(out, req)
		return out
	}

	writer, err := db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Rollback()
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	blocked := call(ctx)
	if blocked.Code != http.StatusServiceUnavailable || blocked.Header().Get("Location") != "" || len(blocked.Result().Cookies()) != 0 {
		t.Fatalf("SQLite contention should be reported without restarting OIDC: %d, %v", blocked.Code, blocked.Header())
	}
	if err := writer.Rollback(); err != nil {
		t.Fatal(err)
	}
	if restored := call(t.Context()); restored.Code != http.StatusOK {
		t.Fatalf("session should remain valid after contention: %d", restored.Code)
	}
}
