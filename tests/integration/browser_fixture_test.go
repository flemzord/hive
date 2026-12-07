//go:build integration

package integration

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/formancehq/slack-agent/internal/coord"
	"github.com/formancehq/slack-agent/internal/httpapi"
	"github.com/formancehq/slack-agent/internal/identity"
)

func TestLocalBrowserFixture(t *testing.T) {
	if os.Getenv("COORD_TEST_BROWSER") != "1" {
		t.Skip("set COORD_TEST_BROWSER=1 for the local browser exercise")
	}
	_, pool := productFixture(t)
	fake := newLoginIssuer(t)
	if _, err := pool.Exec(t.Context(), "UPDATE people SET issuer=$1, subject='fake-subject' WHERE person_id='alice'", fake.server.URL); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	server := httptest.NewUnstartedServer(mux)
	origin := "https://" + server.Listener.Addr().String()
	auth, err := identity.New(t.Context(), pool, identity.Config{
		IssuerURL: fake.server.URL, PublicURL: origin, ClientID: "test-client", AllowHTTPTestIssuer: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	httpapi.RegisterAuth(mux, auth)
	httpapi.RegisterWeb(mux, func(r *http.Request) bool {
		p, err := auth.Authenticate(r)
		return err == nil && p.SessionID != ""
	})
	httpapi.RegisterBrowserTelemetry(mux, func(r *http.Request) bool {
		p, err := auth.Authenticate(r)
		return err == nil && p.SessionID != "" && auth.CheckCSRF(r)
	}, func(_ context.Context, operation, outcome string, duration time.Duration) {
		t.Logf("BROWSER_TELEMETRY=%s/%s/%dms", operation, outcome, duration.Milliseconds())
	})
	store := &coord.Store{Pool: pool}
	stopped := make(chan struct{})
	go func() { defer close(stopped); store.Listen(t.Context()) }()
	t.Cleanup(func() { <-stopped })
	httpapi.RegisterProduct(mux, store, func(r *http.Request) (coord.Actor, error) {
		p, err := auth.Authenticate(r)
		if errors.Is(err, identity.ErrUnavailable) {
			return coord.Actor{}, coord.ErrUnavailable
		}
		if err != nil {
			return coord.Actor{}, coord.ErrAuthentication
		}
		if p.SessionID != "" && r.Method != http.MethodGet && !auth.CheckCSRF(r) {
			return coord.Actor{}, coord.ErrWriteForbidden
		}
		return coord.Actor{PersonID: p.PersonID, AgentID: p.AgentID, GrantID: p.GrantID, SessionID: p.SessionID}, nil
	})
	done := make(chan struct{})
	finish := sync.OnceFunc(func() { close(done) })
	mux.HandleFunc("POST /__fixture_done", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
		finish()
	})
	server.StartTLS()
	t.Cleanup(server.Close)
	t.Logf("BROWSER_FIXTURE_URL=%s", origin)
	select {
	case <-done:
	case <-time.After(4 * time.Minute):
		t.Fatal("browser fixture timed out")
	}
}
