//go:build integration

package integration

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/formancehq/slack-agent/internal/httpapi"
	"github.com/formancehq/slack-agent/internal/identity"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestBrowserApprovalAndAgentRevocation(t *testing.T) {
	const origin = "https://coord.example.invalid"
	db := isolatedIdentityDatabase(t)
	fake := newLoginIssuer(t)
	_, err := db.Exec(t.Context(), `INSERT INTO people(person_id,issuer,subject,display_name) VALUES('engineer',$1,'fake-subject','Ingénieure')`, fake.server.URL)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(t.Context(), `INSERT INTO spaces VALUES('space-a','Incident A'),('space-b','Incident B');
	INSERT INTO memberships VALUES('space-a','engineer',true,true,true)`)
	if err != nil {
		t.Fatal(err)
	}
	svc, err := identity.New(t.Context(), db, identity.Config{IssuerURL: fake.server.URL, PublicURL: origin, ClientID: "test-client", AllowHTTPTestIssuer: true})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	httpapi.RegisterAuth(mux, svc)

	request := func(method, path string, form url.Values, cookies ...*http.Cookie) *http.Request {
		r := httptest.NewRequestWithContext(t.Context(), method, origin+path, strings.NewReader(form.Encode()))
		if form != nil {
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			r.Header.Set("Origin", origin)
		}
		for _, cookie := range cookies {
			r.AddCookie(cookie)
		}
		return r
	}
	call := func(request *http.Request) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, request)
		return w
	}
	login := call(request(http.MethodGet, "/login", nil))
	loginTo, err := url.Parse(login.Header().Get("Location"))
	if login.Code != http.StatusSeeOther || err != nil {
		t.Fatalf("login status %d, url error %v", login.Code, err)
	}
	fake.setAuthorization(loginTo.Query())
	callback := call(request(http.MethodGet, "/auth/callback?state="+url.QueryEscape(loginTo.Query().Get("state"))+"&code=test-code", nil, login.Result().Cookies()...))
	if callback.Code != http.StatusSeeOther || callback.Header().Get("Location") != "/" {
		t.Fatalf("login callback: %d %s", callback.Code, callback.Body.String())
	}
	var browser []*http.Cookie
	var csrf string
	for _, cookie := range callback.Result().Cookies() {
		switch cookie.Name {
		case identity.CSRFCookie:
			csrf = cookie.Value
		case identity.SessionCookie:
			if !cookie.HttpOnly || !cookie.Secure {
				t.Fatal("session cookie is exposed")
			}
			browser = append(browser, cookie)
		}
	}
	if csrf == "" || len(browser) != 1 {
		t.Fatal("missing browser credentials")
	}
	devicePage := call(request(http.MethodGet, "/device", nil, browser...))
	if devicePage.Code != http.StatusOK || devicePage.Header().Get("Referrer-Policy") != "same-origin" {
		t.Fatal("native form must preserve the same-origin Origin header")
	}
	start := func(space string) identity.DeviceCode {
		t.Helper()
		w := call(request(http.MethodPost, "/v1/auth/device", url.Values{"client_id": {"coord"}, "space_id": {space}, "agent_name": {"Codex"}}))
		var code identity.DeviceCode
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &code) != nil {
			t.Fatalf("start: %d %s", w.Code, w.Body.String())
		}
		if code.UserCode == "" || code.DeviceCode == "" || code.DeviceCode == code.UserCode || code.VerificationURI != origin+"/device" {
			t.Fatal("bad device challenge")
		}
		return code
	}
	foreign := start("space-b")
	if got := call(request(http.MethodPost, "/device/inspect", url.Values{"csrf": {csrf}, "user_code": {foreign.UserCode}}, browser...)).Code; got != http.StatusNotFound {
		t.Fatalf("foreign space disclosure: %d", got)
	}
	challenge := start("space-a")
	exchange := func() *httptest.ResponseRecorder {
		return call(request(http.MethodPost, "/v1/auth/token", url.Values{"client_id": {"coord"}, "device_code": {challenge.DeviceCode}, "grant_type": {identity.DeviceGrantType}}))
	}
	if pending := exchange(); pending.Code != http.StatusBadRequest || !strings.Contains(pending.Body.String(), "authorization_pending") {
		t.Fatalf("token before approval: %d %s", pending.Code, pending.Body.String())
	}
	inspect := call(request(http.MethodPost, "/device/inspect", url.Values{"csrf": {csrf}, "user_code": {challenge.UserCode}}, browser...))
	if inspect.Code != http.StatusOK || !strings.Contains(inspect.Body.String(), "Incident A") || strings.Contains(inspect.Body.String(), challenge.DeviceCode) {
		t.Fatalf("approval page: %d %s", inspect.Code, inspect.Body.String())
	}
	approval := url.Values{"csrf": {csrf}, "user_code": {challenge.UserCode}, "decision": {"allow"}, "write": {"true"}}
	failedCSRF := request(http.MethodPost, "/device/decide", approval, browser...)
	failedCSRF.Header.Set("Origin", "https://elsewhere.example.invalid")
	if got := call(failedCSRF).Code; got != http.StatusForbidden {
		t.Fatalf("cross-origin approval: %d", got)
	}
	if approved := call(request(http.MethodPost, "/device/decide", approval, browser...)); approved.Code != http.StatusSeeOther {
		t.Fatalf("approval failed: %d %s", approved.Code, approved.Body.String())
	}
	select {
	case <-time.After(time.Duration(challenge.Interval) * time.Second):
	case <-t.Context().Done():
		t.Fatal(t.Context().Err())
	}
	redeemed := exchange()
	var token identity.DeviceToken
	if redeemed.Code != http.StatusOK || json.Unmarshal(redeemed.Body.Bytes(), &token) != nil || token.ExpiresIn != 900 || token.AgentID == "" {
		t.Fatalf("token issue: %d %s", redeemed.Code, redeemed.Body.String())
	}
	if repeated := exchange(); repeated.Code != http.StatusBadRequest || !strings.Contains(repeated.Body.String(), "expired_token") {
		t.Fatalf("device code replay: %d %s", repeated.Code, repeated.Body.String())
	}
	agent := request(http.MethodGet, "/test", nil)
	agent.Header.Set("Authorization", "Bearer "+token.Token)
	principal, err := svc.Authenticate(agent)
	if err != nil || principal.PersonID != "engineer" || principal.AgentID != token.AgentID || principal.GrantID == "" {
		t.Fatalf("agent attribution: %v %v", principal, err)
	}
	list := call(request(http.MethodGet, "/delegations", nil, browser...))
	if list.Code != http.StatusOK || !strings.Contains(list.Body.String(), principal.GrantID) {
		t.Fatalf("delegations view: %d %s", list.Code, list.Body.String())
	}
	revoke := call(request(http.MethodPost, "/delegations/revoke", url.Values{"csrf": {csrf}, "grant_id": {principal.GrantID}}, browser...))
	if revoke.Code != http.StatusSeeOther {
		t.Fatalf("revocation: %d %s", revoke.Code, revoke.Body.String())
	}
	if _, err := svc.Authenticate(agent); !errors.Is(err, identity.ErrUnauthenticated) {
		t.Fatalf("revoked credential remains valid: %v", err)
	}
}

func isolatedIdentityDatabase(t *testing.T) *pgxpool.Pool {
	t.Helper()
	url := os.Getenv("COORD_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("COORD_TEST_DATABASE_URL is required for PostgreSQL integration")
	}
	admin, err := pgxpool.New(t.Context(), url)
	if err != nil {
		t.Fatal(err)
	}
	schema := pgx.Identifier{"coord_identity_" + strings.ToLower(rand.Text())}.Sanitize()
	if _, err := admin.Exec(t.Context(), "CREATE SCHEMA "+schema); err != nil {
		admin.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		defer admin.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := admin.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Error(err)
		}
	})
	conf, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	conf.ConnConfig.RuntimeParams["search_path"] = schema
	db, err := pgxpool.NewWithConfig(t.Context(), conf)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	migration, err := os.ReadFile("../../cmd/coord-server/migrations/001_access.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(t.Context(), string(migration)); err != nil {
		t.Fatal(err)
	}
	return db
}

type loginIssuer struct {
	server           *httptest.Server
	mu               sync.Mutex
	nonce, challenge string
}

func (i *loginIssuer) setAuthorization(params url.Values) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.nonce, i.challenge = params.Get("nonce"), params.Get("code_challenge")
}

func newLoginIssuer(t *testing.T) *loginIssuer {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	b64 := base64.RawURLEncoding.EncodeToString
	i := &loginIssuer{}
	i.server = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		issuer := "http://" + i.server.Listener.Addr().String()
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			_ = json.NewEncoder(w).Encode(map[string]any{"issuer": issuer, "authorization_endpoint": issuer + "/authorize", "token_endpoint": issuer + "/token", "jwks_uri": issuer + "/keys", "id_token_signing_alg_values_supported": []string{"RS256"}})
		case "/authorize":
			params := r.URL.Query()
			callback, err := url.Parse(params.Get("redirect_uri"))
			if err != nil || callback.Scheme != "https" || callback.Hostname() != "127.0.0.1" || callback.Path != "/auth/callback" {
				http.Error(w, "unexpected test origin", http.StatusBadRequest)
				return
			}
			i.setAuthorization(params)
			callback.RawQuery = url.Values{"state": {params.Get("state")}, "code": {"test-code"}}.Encode()
			http.Redirect(w, r, callback.String(), http.StatusSeeOther)
		case "/keys":
			_ = json.NewEncoder(w).Encode(map[string]any{"keys": []any{map[string]string{"kty": "RSA", "alg": "RS256", "kid": "test-key", "n": b64(key.N.Bytes()), "e": b64(big.NewInt(int64(key.E)).Bytes())}}})
		case "/token":
			_ = r.ParseForm()
			i.mu.Lock()
			nonce, challenge := i.nonce, i.challenge
			i.mu.Unlock()
			verifier := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
			if nonce == "" || b64(verifier[:]) != challenge || r.PostForm.Get("code") != "test-code" || r.PostForm.Get("client_id") != "test-client" {
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant"})
				return
			}
			now := time.Now()
			claims, _ := json.Marshal(map[string]any{"iss": issuer, "sub": "fake-subject", "aud": "test-client", "iat": now.Unix(), "exp": now.Add(time.Minute).Unix(), "nonce": nonce, "name": "Ingénieure"})
			unsigned := b64([]byte(`{"alg":"RS256","kid":"test-key"}`)) + "." + b64(claims)
			digest := sha256.Sum256([]byte(unsigned))
			sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
			if err != nil {
				http.Error(w, "test issuer error", http.StatusInternalServerError)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"id_token": unsigned + "." + b64(sig), "access_token": "synthetic-issuer-access", "token_type": "Bearer", "expires_in": 60})
		default:
			http.NotFound(w, r)
		}
	}))
	i.server.Start()
	t.Cleanup(i.server.Close)
	return i
}
