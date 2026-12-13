package server_test

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/flemzord/hive/internal/api"
	"github.com/flemzord/hive/internal/server"
)

func TestWebAssets(t *testing.T) {
	for _, tc := range []struct {
		path   string
		status int
		want   string
	}{{"/", 200, "<title>Hive</title>"}, {"/favicon.svg", 200, "<svg/>"}, {"/assets/app.js", 200, "testJS"}, {"/assets/app.css", 200, "testCSS"}, {"/src/index.tsx", 404, ""}} {
		assets := fstest.MapFS{"dist/index.html": {Data: []byte("<title>Hive</title>")}, "dist/assets/app.js": {Data: []byte("testJS")}, "dist/assets/app.css": {Data: []byte("testCSS")}, "favicon.svg": {Data: []byte("<svg/>")}}
		app := server.New(nil, server.Development("alice"), assets, slog.New(slog.NewTextHandler(io.Discard, nil)))
		req := httptest.NewRequest("GET", "http://localhost:8989"+tc.path, nil)
		req.RemoteAddr = "127.0.0.1:1000"
		w := httptest.NewRecorder()
		app.ServeHTTP(w, req)
		if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.want) {
			t.Errorf("%s: %d %q", tc.path, w.Code, w.Body.String())
		}
	}
}

func TestBrowserRequests(t *testing.T) {
	srv := start(t)
	for _, tc := range []struct {
		media, body, origin string
		status              int
	}{
		{"application/json", `{"op":"state"}`, "", http.StatusOK},
		{"application/json", `{"op":"state","login":"bob"}`, "", http.StatusBadRequest},
		{"application/json", `{"op":"state"}{}`, "", http.StatusBadRequest},
		{"text/plain", `{"op":"state"}`, "", http.StatusBadRequest},
		{"application/json", `{"op":"state"}`, "https://outside.example", http.StatusForbidden},
	} {
		r, _ := http.NewRequestWithContext(t.Context(), "POST", srv.URL+"/api/v1/action", strings.NewReader(tc.body))
		r.Header.Set("Content-Type", tc.media)
		if tc.origin != "" {
			r.Header.Set("Origin", tc.origin)
		}
		resp, err := srv.Client().Do(r)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != tc.status {
			t.Errorf("%v: got %d", tc, resp.StatusCode)
		}
	}
}

func TestMetricsRequireAdministrator(t *testing.T) {
	srv := start(t)
	browser(t, srv.URL, api.Request{Op: "state"})
	for _, tc := range []struct {
		user   string
		status int
	}{{"alice", 200}, {"bob", 403}} {
		r, _ := http.NewRequestWithContext(t.Context(), "GET", srv.URL+"/api/v1/metrics", nil)
		r.Header.Set("X-Hive-Dev-User", tc.user)
		resp, err := srv.Client().Do(r)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil || resp.StatusCode != tc.status {
			t.Fatalf("metrics %s: %v %v", tc.user, resp.Status, err)
		}
		if tc.status == 200 && !strings.Contains(string(body), "hive_requests_total 1\n") {
			t.Fatalf("expected one recorded action: %s", body)
		}
	}
}
