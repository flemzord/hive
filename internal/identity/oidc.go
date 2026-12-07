package identity

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/formancehq/slack-agent/internal/publish"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/oauth2"
)

var (
	ErrUnauthenticated = errors.New("authentication_required")
	ErrUnavailable     = errors.New("temporarily_unavailable")
	ErrNotFound        = errors.New("not_found")
)

const (
	SessionCookie = "__Host-coord-session"
	CSRFCookie    = "__Host-coord-csrf"
	CSRFHeader    = "X-CSRF-Token"
)

type Config struct {
	IssuerURL           string
	ClientID            string
	PublicURL           string
	AllowHTTPTestIssuer bool
}

type Service struct {
	pool                     *pgxpool.Pool
	issuer, origin           string
	oauth                    oauth2.Config
	verifier                 *oidc.IDTokenVerifier
	httpClient               *http.Client
	mu                       sync.Mutex
	logins                   map[string]loginAttempt
	deviceStarts, userChecks rateWindow
}

type Principal struct {
	PersonID, AgentID, GrantID, SessionID string
	ExpiresAt                             time.Time
}

type Login struct {
	URL          *url.URL
	BrowserProof string
}

type loginAttempt struct {
	proof           [32]byte
	verifier, nonce string
	expires         time.Time
}

func New(ctx context.Context, pool *pgxpool.Pool, cfg Config) (*Service, error) {
	public, err := url.Parse(cfg.PublicURL)
	if err != nil || public.Scheme != "https" || public.Host == "" || public.User != nil ||
		(public.Path != "" && public.Path != "/") || public.RawQuery != "" || public.Fragment != "" {
		return nil, errors.New("identity: public URL must be an HTTPS origin")
	}
	issuer, err := url.Parse(cfg.IssuerURL)
	if err != nil || (issuer.Scheme != "https" && !(cfg.AllowHTTPTestIssuer && issuer.Scheme == "http")) ||
		issuer.Host == "" || issuer.User != nil || issuer.RawQuery != "" || issuer.Fragment != "" || cfg.ClientID == "" {
		return nil, errors.New("identity: HTTPS issuer and client ID are required")
	}
	httpClient := &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	provider, err := oidc.NewProvider(oidc.ClientContext(ctx, httpClient), cfg.IssuerURL)
	if err != nil {
		return nil, errors.New("identity: OIDC discovery unavailable")
	}
	host := strings.ToLower(public.Host)
	if public.Port() == "443" {
		host = strings.TrimSuffix(host, ":443")
	}
	origin := (&url.URL{Scheme: public.Scheme, Host: host}).String()
	endpoint := provider.Endpoint()
	var discovery struct {
		JWKSURL string `json:"jwks_uri"`
	}
	if err := provider.Claims(&discovery); err != nil {
		return nil, errors.New("identity: OIDC discovery unavailable")
	}
	for _, raw := range []string{endpoint.AuthURL, endpoint.TokenURL, discovery.JWKSURL} {
		u, err := url.Parse(raw)
		if err != nil || u.Host == "" || u.User != nil || (u.Scheme != "https" && !(cfg.AllowHTTPTestIssuer && u.Scheme == "http")) {
			return nil, errors.New("identity: issuer endpoints must use HTTPS")
		}
	}
	endpoint.AuthStyle = oauth2.AuthStyleInParams
	return &Service{
		pool: pool, issuer: cfg.IssuerURL, origin: origin, httpClient: httpClient, verifier: provider.Verifier(&oidc.Config{ClientID: cfg.ClientID}),
		oauth:  oauth2.Config{ClientID: cfg.ClientID, Endpoint: endpoint, RedirectURL: origin + "/auth/callback", Scopes: []string{oidc.ScopeOpenID, "profile"}},
		logins: make(map[string]loginAttempt),
	}, nil
}

func (s *Service) BeginLogin() (Login, error) {
	state, browserProof, nonce, verifier := rand.Text(), rand.Text(), rand.Text(), oauth2.GenerateVerifier()
	now := time.Now()
	s.mu.Lock()
	for key, attempt := range s.logins {
		if !attempt.expires.After(now) {
			delete(s.logins, key)
		}
	}
	if len(s.logins) >= 2048 {
		s.mu.Unlock()
		return Login{}, ErrUnavailable
	}
	s.logins[state] = loginAttempt{proof: digest(browserProof), verifier: verifier, nonce: nonce, expires: now.Add(5 * time.Minute)}
	s.mu.Unlock()
	authURL, err := url.Parse(s.oauth.AuthCodeURL(state, oauth2.S256ChallengeOption(verifier), oidc.Nonce(nonce)))
	if err != nil {
		return Login{}, ErrUnavailable
	}
	return Login{URL: authURL, BrowserProof: browserProof}, nil
}

func (s *Service) FinishLogin(ctx context.Context, state, browserProof, code string) (string, error) {
	proof := digest(browserProof)
	s.mu.Lock()
	attempt, ok := s.logins[state]
	valid := ok && attempt.expires.After(time.Now()) && subtle.ConstantTimeCompare(proof[:], attempt.proof[:]) == 1
	if valid {
		delete(s.logins, state)
	}
	s.mu.Unlock()
	if !valid || code == "" {
		return "", ErrUnauthenticated
	}
	identityCtx := oidc.ClientContext(ctx, s.httpClient)
	token, err := s.oauth.Exchange(identityCtx, code, oauth2.VerifierOption(attempt.verifier))
	if err != nil {
		return "", ErrUnauthenticated
	}
	raw, _ := token.Extra("id_token").(string)
	idToken, err := s.verifier.Verify(identityCtx, raw)
	if err != nil || idToken.Nonce != attempt.nonce || idToken.Subject == "" || idToken.Issuer != s.issuer {
		return "", ErrUnauthenticated
	}
	var claims struct {
		Name            string `json:"name"`
		AuthorizedParty string `json:"azp"`
	}
	if err := idToken.Claims(&claims); err != nil {
		return "", ErrUnauthenticated
	}
	if (len(idToken.Audience) > 1 || claims.AuthorizedParty != "") && claims.AuthorizedParty != s.oauth.ClientID {
		return "", ErrUnauthenticated
	}
	return s.createSession(ctx, idToken.Issuer, idToken.Subject, claims.Name)
}

func (s *Service) createSession(ctx context.Context, issuer, subject, name string) (string, error) {
	if name == "" || len(name) > 160 || publish.Check(name) != nil {
		name = "Utilisateur"
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", ErrUnavailable
	}
	defer tx.Rollback(ctx)
	var personID string
	err = tx.QueryRow(ctx, `INSERT INTO people(person_id,issuer,subject,display_name) VALUES($1,$2,$3,$4)
		ON CONFLICT (issuer,subject) DO UPDATE SET display_name=EXCLUDED.display_name RETURNING person_id`, rand.Text(), issuer, subject, name).Scan(&personID)
	if err != nil {
		return "", ErrUnavailable
	}
	bearer := rand.Text()
	hash := digest(bearer)
	if _, err := tx.Exec(ctx, `INSERT INTO sessions(session_id,person_id,token_hash,expires_at)
		VALUES($1,$2,$3,clock_timestamp()+interval '30 minutes')`, rand.Text(), personID, hash[:]); err != nil {
		return "", ErrUnavailable
	}
	if err := audit(ctx, tx, personID, "", "", "session_login"); err != nil {
		return "", ErrUnavailable
	}
	if err := tx.Commit(ctx); err != nil {
		return "", ErrUnavailable
	}
	return bearer, nil
}

func digest(value string) [32]byte {
	return sha256.Sum256([]byte(value))
}

func (s *Service) VerificationURL() string { return s.origin + "/device" }

func csrfToken(bearer string) string {
	sum := digest("coord-csrf-v1\x00" + bearer)
	return encodeSecret(sum[:])
}

func CSRFToken(bearer string) string { return csrfToken(bearer) }

func (s *Service) CheckCSRF(r *http.Request) bool {
	if r.Header.Get("Authorization") != "" {
		return true // Caller first authenticates bearer, never falling back to cookies.
	}
	cookie, err := r.Cookie(SessionCookie)
	if err != nil {
		return false
	}
	return s.CheckFormCSRF(r, cookie.Value, r.Header.Get(CSRFHeader))
}

func (s *Service) CheckFormCSRF(r *http.Request, bearer, token string) bool {
	return r.Header.Get("Origin") == s.origin && bearer != "" &&
		subtle.ConstantTimeCompare([]byte(token), []byte(csrfToken(bearer))) == 1
}

func (s *Service) Authenticate(r *http.Request) (Principal, error) {
	if auth := r.Header.Get("Authorization"); auth != "" {
		scheme, token, ok := strings.Cut(auth, " ")
		if !ok || !strings.EqualFold(scheme, "Bearer") || token == "" || len(token) > 128 {
			return Principal{}, ErrUnauthenticated
		}
		hash := digest(token)
		var principal Principal
		err := s.pool.QueryRow(r.Context(), `SELECT grant_id, person_id, agent_id, expires_at FROM grants
			WHERE token_hash=$1 AND revoked_at IS NULL AND expires_at>clock_timestamp()`, hash[:]).
			Scan(&principal.GrantID, &principal.PersonID, &principal.AgentID, &principal.ExpiresAt)
		return principal, authResult(err)
	}
	cookie, err := r.Cookie(SessionCookie)
	if err != nil || cookie.Value == "" || len(cookie.Value) > 128 {
		return Principal{}, ErrUnauthenticated
	}
	hash := digest(cookie.Value)
	var principal Principal
	err = s.pool.QueryRow(r.Context(), `SELECT session_id, person_id, expires_at FROM sessions
		WHERE token_hash=$1 AND expires_at>clock_timestamp()`, hash[:]).
		Scan(&principal.SessionID, &principal.PersonID, &principal.ExpiresAt)
	return principal, authResult(err)
}

func authResult(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrUnauthenticated
	}
	if err != nil {
		return ErrUnavailable
	}
	return nil
}

func audit(ctx context.Context, tx pgx.Tx, personID, agentID, spaceID, operation string) error {
	_, err := tx.Exec(ctx, `INSERT INTO access_audit(audit_id,person_id,agent_id,space_id,operation,outcome)
		VALUES($1,$2,nullif($3,''),nullif($4,''),$5,'accepted')`, rand.Text(), personID, agentID, spaceID, operation)
	return err
}
