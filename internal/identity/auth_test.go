package identity_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/formancehq/slack-agent/internal/identity"
)

func TestIssuerDiscoveryAndBrowserAuthorization(t *testing.T) {
	var issuer *httptest.Server
	issuer = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/.well-known/openid-configuration" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"issuer":"` + issuer.URL + `","authorization_endpoint":"` + issuer.URL + `/authorize","token_endpoint":"` + issuer.URL + `/token","jwks_uri":"` + issuer.URL + `/keys"}`))
	}))
	defer issuer.Close()
	svc, err := identity.New(t.Context(), nil, identity.Config{
		IssuerURL: issuer.URL, PublicURL: "https://coord.example.invalid", ClientID: "coord-test", AllowHTTPTestIssuer: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	login, err := svc.BeginLogin()
	if err != nil {
		t.Fatal(err)
	}
	query := login.URL.Query()
	if login.URL.Host != issuer.Listener.Addr().String() || query.Get("redirect_uri") != "https://coord.example.invalid/auth/callback" || query.Get("code_challenge_method") != "S256" {
		t.Fatalf("unexpected authorization request: %s", login.URL)
	}
	if query.Get("state") == "" || query.Get("nonce") == "" || query.Get("code_challenge") == "" || login.BrowserProof == "" || query.Get("state") == login.BrowserProof {
		t.Fatal("login must bind state, nonce and proof to the browser")
	}
	if _, err := svc.FinishLogin(t.Context(), query.Get("state"), "wrong-proof", "unused"); err == nil {
		t.Fatal("callback must reject a different browser")
	}
}

func TestPlainHTTPPublicOriginIsRejected(t *testing.T) {
	_, err := identity.New(t.Context(), nil, identity.Config{PublicURL: "http://coord.example.invalid", IssuerURL: "https://sso.example.invalid", ClientID: "coord"})
	if err == nil {
		t.Fatal("must not advertise a cleartext coordination origin")
	}
}
