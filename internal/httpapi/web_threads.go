package httpapi

import (
	"embed"
	"net/http"
)

//go:embed views/thread_read.html static/thread.js static/thread.css static/browser_telemetry.js
var web embed.FS

func RegisterWeb(mux *http.ServeMux, authenticated func(*http.Request) bool) {
	page := func(w http.ResponseWriter, r *http.Request) {
		if !authenticated(r) {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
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
