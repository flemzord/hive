//go:build integration

package integration

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/formancehq/slack-agent/internal/coord"
	"github.com/formancehq/slack-agent/internal/httpapi"
	"github.com/formancehq/slack-agent/internal/identity"
)

func TestVerifiedOIDCLoginBootstrapsSpace(t *testing.T) {
	const origin = "https://coord.example.invalid"
	db := newSQLiteFixture(t)
	issuer := newLoginIssuer(t)
	auth, err := identity.New(t.Context(), db, identity.Config{
		IssuerURL: issuer.server.URL, PublicURL: origin, ClientID: "test-client", AllowHTTPTestIssuer: true,
		Bootstrap: identity.BootstrapSpace{Subject: "fake-subject", SpaceID: "incident-fixture", SpaceName: "Incident fixture"},
	})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	httpapi.RegisterAuth(mux, auth)
	httpapi.RegisterProduct(mux, &coord.Store{DB: db}, func(r *http.Request) (coord.Actor, error) {
		principal, err := auth.Authenticate(r)
		return coord.Actor{PersonID: principal.PersonID, SessionID: principal.SessionID}, err
	})

	login := httptest.NewRecorder()
	mux.ServeHTTP(login, httptest.NewRequestWithContext(t.Context(), http.MethodGet, origin+"/login", nil))
	target, err := url.Parse(login.Header().Get("Location"))
	if err != nil || login.Code != http.StatusSeeOther {
		t.Fatalf("login did not go to the issuer: %d, %v", login.Code, err)
	}
	issuer.setAuthorization(target.Query())
	callback := httptest.NewRequestWithContext(t.Context(), http.MethodGet,
		origin+"/auth/callback?state="+url.QueryEscape(target.Query().Get("state"))+"&code=test-code", nil)
	for _, cookie := range login.Result().Cookies() {
		callback.AddCookie(cookie)
	}
	verified := httptest.NewRecorder()
	mux.ServeHTTP(verified, callback)
	if verified.Code != http.StatusSeeOther {
		t.Fatalf("OIDC login did not complete: %d", verified.Code)
	}
	list := httptest.NewRequestWithContext(t.Context(), http.MethodGet, origin+"/v1/spaces", nil)
	for _, cookie := range verified.Result().Cookies() {
		if cookie.Name == identity.SessionCookie {
			list.AddCookie(cookie)
		}
	}
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, list)
	var page coord.Page[coord.Space]
	err = json.Unmarshal(response.Body.Bytes(), &page)
	if err != nil || response.Code != http.StatusOK || len(page.Items) != 1 ||
		page.Items[0].ID != "incident-fixture" || !page.Items[0].CanManageAccess || !page.Items[0].CanWrite {
		t.Fatalf("verified operator could not see the space and its rights: %d, %v, %v", response.Code, page, err)
	}
}
