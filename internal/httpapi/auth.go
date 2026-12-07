package httpapi

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"html/template"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/formancehq/slack-agent/internal/identity"
)

const loginProofCookie = "__Host-coord-login"

var authPages = template.Must(template.New("auth").Parse(`
{{define "device"}}<!doctype html>
<html lang="fr"><head><meta charset="utf-8"><title>Appairer un agent</title></head><body>
<main><h1>Appairer un agent</h1><p>Saisissez le code affiché par votre terminal.</p>
<form method="post" action="/device/inspect"><label>Code du terminal <input name="user_code" required maxlength="9" autocomplete="off"></label>
<input type="hidden" name="csrf" value="{{.}}"><button>Vérifier</button></form></main></body></html>{{end}}
{{define "approval"}}<!doctype html>
<html lang="fr"><head><meta charset="utf-8"><title>Autoriser un agent</title></head><body>
<main><h1>Autoriser un agent</h1>
<p>Code demandé : <strong>{{.Approval.UserCode}}</strong></p><p>Vérifiez qu’il correspond au code affiché dans votre terminal.</p>
<dl><dt>Espace</dt><dd>{{.Approval.SpaceName}}</dd><dt>Agent</dt><dd>{{.Approval.AgentName}}{{if .Approval.AgentID}} (instance {{.Approval.AgentID}}){{end}}</dd>
<dt>Autorisations</dt><dd>Lecture{{if .Approval.CanWrite}} et écriture{{end}}</dd></dl>
<form method="post" action="/device/decide">
<input type="hidden" name="csrf" value="{{.CSRF}}"><input type="hidden" name="user_code" value="{{.Approval.UserCode}}">
<input type="hidden" name="write" value="{{.Approval.CanWrite}}">
<button name="decision" value="allow">Autoriser</button><button name="decision" value="deny">Refuser</button></form></main></body></html>{{end}}
{{define "delegations"}}<!doctype html>
<html lang="fr"><head><meta charset="utf-8"><title>Délégations actives</title></head><body>
<main><h1>Délégations actives</h1><a href="/">Retour aux espaces</a>
<ul>{{range .Grants}}<li>{{.AgentName}} · {{.SpaceName}} · jusqu’à {{.ExpiresAt.UTC.Format "2006-01-02 15:04 UTC"}}
<form method="post" action="/delegations/revoke">
<input type="hidden" name="csrf" value="{{$.CSRF}}"><input type="hidden" name="grant_id" value="{{.GrantID}}">
<button>Révoquer</button></form></li>{{else}}<li>Aucune délégation active.</li>{{end}}</ul></main></body></html>{{end}}
`))

func RegisterAuth(mux *http.ServeMux, service *identity.Service) {
	mux.HandleFunc("GET /login", func(w http.ResponseWriter, r *http.Request) {
		noAuthCache(w)
		login, err := service.BeginLogin()
		if err != nil {
			authPageError(w, err)
			return
		}
		if r.URL.Query().Get("next") == "device" {
			setAuthCookie(w, "__Host-coord-return", "device", 300, true)
		}
		setAuthCookie(w, loginProofCookie, login.BrowserProof, 300, true)
		http.Redirect(w, r, login.URL.String(), http.StatusSeeOther)
	})
	mux.HandleFunc("GET /auth/callback", func(w http.ResponseWriter, r *http.Request) {
		noAuthCache(w)
		proof, err := r.Cookie(loginProofCookie)
		if err != nil {
			authPageError(w, identity.ErrUnauthenticated)
			return
		}
		bearer, err := service.FinishLogin(r.Context(), r.URL.Query().Get("state"), proof.Value, r.URL.Query().Get("code"))
		if err != nil {
			authPageError(w, err)
			return
		}
		setAuthCookie(w, loginProofCookie, "", -1, true)
		setAuthCookie(w, identity.SessionCookie, bearer, 1800, true)
		setAuthCookie(w, identity.CSRFCookie, identity.CSRFToken(bearer), 1800, false)
		next := "/"
		if saved, err := r.Cookie("__Host-coord-return"); err == nil && saved.Value == "device" {
			next = "/device"
		}
		setAuthCookie(w, "__Host-coord-return", "", -1, true)
		http.Redirect(w, r, next, http.StatusSeeOther)
	})
	mux.HandleFunc("POST /v1/auth/device", func(w http.ResponseWriter, r *http.Request) {
		if !readAuthForm(w, r) || r.PostForm.Get("client_id") != identity.DeviceClientID {
			deviceError(w, identity.ErrInvalidRequest)
			return
		}
		write := true
		switch r.PostForm.Get("write") {
		case "", "true":
		case "false":
			write = false
		default:
			deviceError(w, identity.ErrInvalidRequest)
			return
		}
		code, err := service.StartDevice(r.Context(), identity.DeviceRequest{
			SpaceID: r.PostForm.Get("space_id"), AgentName: r.PostForm.Get("agent_name"), AgentID: r.PostForm.Get("agent_id"), WantsWrite: write,
		})
		if err != nil {
			deviceError(w, err)
			return
		}
		deviceJSON(w, http.StatusOK, code)
	})
	mux.HandleFunc("POST /v1/auth/token", func(w http.ResponseWriter, r *http.Request) {
		if !readAuthForm(w, r) || r.PostForm.Get("client_id") != identity.DeviceClientID {
			deviceError(w, identity.ErrInvalidRequest)
			return
		}
		if r.PostForm.Get("grant_type") != identity.DeviceGrantType {
			deviceJSON(w, http.StatusBadRequest, map[string]string{"error": "unsupported_grant_type"})
			return
		}
		token, err := service.ExchangeDevice(r.Context(), r.PostForm.Get("device_code"))
		if err != nil {
			deviceError(w, err)
			return
		}
		deviceJSON(w, http.StatusOK, token)
	})
	mux.HandleFunc("GET /device", func(w http.ResponseWriter, r *http.Request) {
		_, csrf, err := browserPrincipal(w, r, service, false)
		if errors.Is(err, identity.ErrUnauthenticated) {
			http.Redirect(w, r, "/login?next=device", http.StatusSeeOther)
			return
		}
		if err != nil {
			authPageError(w, err)
			return
		}
		renderAuth(w, "device", csrf)
	})
	mux.HandleFunc("POST /device/inspect", func(w http.ResponseWriter, r *http.Request) {
		principal, csrf, err := browserPrincipal(w, r, service, true)
		if err != nil {
			authPageError(w, err)
			return
		}
		approval, err := service.InspectDevice(r.Context(), principal, r.PostForm.Get("user_code"))
		if err != nil {
			authPageError(w, err)
			return
		}
		renderAuth(w, "approval", struct {
			Approval identity.Approval
			CSRF     string
		}{approval, csrf})
	})
	mux.HandleFunc("POST /device/decide", func(w http.ResponseWriter, r *http.Request) {
		principal, _, err := browserPrincipal(w, r, service, true)
		if err != nil {
			authPageError(w, err)
			return
		}
		decision := r.PostForm.Get("decision")
		if decision != "allow" && decision != "deny" {
			authPageError(w, identity.ErrInvalidRequest)
			return
		}
		if err := service.ApproveDevice(r.Context(), principal, r.PostForm.Get("user_code"), decision == "allow", r.PostForm.Get("write") == "true"); err != nil {
			authPageError(w, err)
			return
		}
		http.Redirect(w, r, "/delegations", http.StatusSeeOther)
	})
	mux.HandleFunc("GET /delegations", func(w http.ResponseWriter, r *http.Request) {
		principal, csrf, err := browserPrincipal(w, r, service, false)
		if err != nil {
			authPageError(w, err)
			return
		}
		grants, err := service.Grants(r.Context(), principal)
		if err != nil {
			authPageError(w, err)
			return
		}
		renderAuth(w, "delegations", struct {
			Grants []identity.Grant
			CSRF   string
		}{grants, csrf})
	})
	mux.HandleFunc("POST /delegations/revoke", func(w http.ResponseWriter, r *http.Request) {
		principal, _, err := browserPrincipal(w, r, service, true)
		if err != nil {
			authPageError(w, err)
			return
		}
		if err := service.Revoke(r.Context(), principal, r.PostForm.Get("grant_id")); err != nil {
			authPageError(w, err)
			return
		}
		http.Redirect(w, r, "/delegations", http.StatusSeeOther)
	})
	mux.HandleFunc("GET /v1/auth/delegations", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Request-ID", rand.Text())
		principal, _, err := browserPrincipal(w, r, service, false)
		if err != nil {
			delegationAPIError(w, err)
			return
		}
		grants, err := service.Grants(r.Context(), principal)
		if err != nil {
			delegationAPIError(w, err)
			return
		}
		items := make([]delegationV1, len(grants))
		for i, grant := range grants {
			items[i] = delegationV1{GrantID: grant.GrantID, AgentName: grant.AgentName,
				SpaceName: grant.SpaceName, ExpiresAt: grant.ExpiresAt.UTC()}
		}
		deviceJSON(w, http.StatusOK, struct {
			Items []delegationV1 `json:"items"`
		}{items})
	})
	mux.HandleFunc("DELETE /v1/auth/delegations/{id}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Request-ID", rand.Text())
		principal, _, err := browserPrincipal(w, r, service, false)
		if err != nil {
			delegationAPIError(w, err)
			return
		}
		if !service.CheckCSRF(r) {
			delegationAPIError(w, identity.ErrAccessDenied)
			return
		}
		id := r.PathValue("id")
		if !idValid(id) {
			delegationAPIError(w, identity.ErrInvalidRequest)
			return
		}
		if err := service.Revoke(r.Context(), principal, id); err != nil {
			delegationAPIError(w, err)
			return
		}
		deviceJSON(w, http.StatusOK, struct {
			GrantID string `json:"grant_id"`
			Revoked bool   `json:"revoked"`
		}{id, true})
	})
}

type delegationV1 struct {
	GrantID   string    `json:"grant_id"`
	AgentName string    `json:"agent_name"`
	SpaceName string    `json:"space_name"`
	ExpiresAt time.Time `json:"expires_at"`
}

func delegationAPIError(w http.ResponseWriter, err error) {
	status, code := http.StatusServiceUnavailable, "temporarily_unavailable"
	switch {
	case errors.Is(err, identity.ErrUnauthenticated):
		status, code = http.StatusUnauthorized, "authentication_required"
	case errors.Is(err, identity.ErrInvalidRequest):
		status, code = http.StatusBadRequest, "invalid_input"
	case errors.Is(err, identity.ErrAccessDenied):
		status, code = http.StatusForbidden, "write_forbidden"
	case errors.Is(err, identity.ErrNotFound):
		status, code = http.StatusNotFound, "not_found"
	}
	deviceJSON(w, status, map[string]any{
		"error": map[string]string{"code": code, "request_id": w.Header().Get("X-Request-ID")},
	})
}

func noAuthCache(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'")
}

func setAuthCookie(w http.ResponseWriter, name, value string, maxAge int, httpOnly bool) {
	http.SetCookie(w, &http.Cookie{Name: name, Value: value, MaxAge: maxAge, Path: "/", Secure: true, HttpOnly: httpOnly, SameSite: http.SameSiteLaxMode})
}

func readAuthForm(w http.ResponseWriter, r *http.Request) bool {
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/x-www-form-urlencoded" {
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	if err := r.ParseForm(); err != nil {
		return false
	}
	for _, values := range r.PostForm {
		if len(values) != 1 {
			return false
		}
	}
	return true
}

func browserPrincipal(w http.ResponseWriter, r *http.Request, service *identity.Service, checkForm bool) (identity.Principal, string, error) {
	noAuthCache(w)
	cookie, cookieErr := r.Cookie(identity.SessionCookie)
	principal, err := service.Authenticate(r)
	if err != nil {
		return identity.Principal{}, "", err
	}
	if cookieErr != nil || principal.SessionID == "" || principal.AgentID != "" {
		return identity.Principal{}, "", identity.ErrUnauthenticated
	}
	if checkForm && (!readAuthForm(w, r) || !service.CheckFormCSRF(r, cookie.Value, r.PostForm.Get("csrf"))) {
		return identity.Principal{}, "", identity.ErrAccessDenied
	}
	return principal, identity.CSRFToken(cookie.Value), nil
}

func authPageError(w http.ResponseWriter, err error) {
	status := http.StatusServiceUnavailable
	switch {
	case errors.Is(err, identity.ErrUnauthenticated):
		status = http.StatusUnauthorized
	case errors.Is(err, identity.ErrInvalidRequest):
		status = http.StatusBadRequest
	case errors.Is(err, identity.ErrAccessDenied):
		status = http.StatusForbidden
	case errors.Is(err, identity.ErrNotFound):
		status = http.StatusNotFound
	case errors.Is(err, identity.ErrSlowDown):
		status = http.StatusTooManyRequests
		w.Header().Set("Retry-After", "60")
	}
	noAuthCache(w)
	http.Error(w, http.StatusText(status), status)
}

func renderAuth(w http.ResponseWriter, page string, data any) {
	var body strings.Builder
	if err := authPages.ExecuteTemplate(&body, page, data); err != nil {
		authPageError(w, identity.ErrUnavailable)
		return
	}
	// Browsers use the document policy when attaching Origin to native POST forms.
	w.Header().Set("Referrer-Policy", "same-origin")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(body.String()))
}

func deviceError(w http.ResponseWriter, err error) {
	status := http.StatusBadRequest
	code := err.Error()
	if errors.Is(err, identity.ErrUnavailable) {
		status, code = http.StatusServiceUnavailable, "temporarily_unavailable"
	}
	deviceJSON(w, status, map[string]string{"error": code})
}

func deviceJSON(w http.ResponseWriter, status int, value any) {
	noAuthCache(w)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
