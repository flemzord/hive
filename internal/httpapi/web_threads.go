package httpapi

import (
	"embed"
	"errors"
	"net/http"

	"github.com/formancehq/slack-agent/internal/identity"
)

//go:embed views/thread_read.html static/thread.js static/thread.css static/browser_telemetry.js
var web embed.FS

func RegisterWeb(mux *http.ServeMux, authenticate func(*http.Request) (identity.Principal, error)) {
	page := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		principal, err := authenticate(r)
		if errors.Is(err, identity.ErrUnavailable) {
			http.Error(w, "Coordination temporairement indisponible. Réessayez dans un instant.", http.StatusServiceUnavailable)
			return
		}
		if err != nil || principal.SessionID == "" {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		w.Header().Set("Content-Security-Policy", "default-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'")
		serveAsset(w, r, "views/thread_read.html")
	}
	mux.HandleFunc("GET /{$}", page)
	mux.HandleFunc("GET /threads/{thread}", page)
	mux.HandleFunc("GET /static/thread.js", func(w http.ResponseWriter, r *http.Request) {
		serveAsset(w, r, "static/thread.js")
	})
	mux.HandleFunc("GET /static/browser_telemetry.js", func(w http.ResponseWriter, r *http.Request) {
		serveAsset(w, r, "static/browser_telemetry.js")
	})
	mux.HandleFunc("GET /static/thread.css", func(w http.ResponseWriter, r *http.Request) {
		serveAsset(w, r, "static/thread.css")
	})
}

func serveAsset(w http.ResponseWriter, r *http.Request, path string) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeFileFS(w, r, web, path)
}
