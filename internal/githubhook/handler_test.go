package githubhook

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/flemzord/hive/internal/api"
)

const (
	secret   = "webhook test secret"
	uuidText = "70d910fc-89f2-4c40-a247-7c03a7658853"
	sha      = "ee4bdb4894abb3ff23227e7432b8a4c7b2c1cc32"
	body     = `{
	  "action":"review_requested", "number":42, "repository":{"full_name":"Acme/Ledger"},
	  "requested_reviewer":{"login":"Alice"},
	  "pull_request":{
	    "user":{"login":"Bruno"}, "title":"Fix [link](https://other.invalid)\n@channel <img> 🚀",
	    "html_url":"https://other.invalid", "body":"private content", "draft":false,
	    "head":{"sha":"` + sha + `","ref":"fix","repo":{"full_name":"Fork/Ledger"}},
	    "base":{"ref":"main"}, "requested_reviewers":[{"login":"Alice"},{"login":"Cara"}],
	    "requested_teams":[{"slug":"core"}]
	  }
	}`
)

func signed(body string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/webhooks/github", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	req.Header.Set("X-GitHub-Delivery", uuidText)
	req.Header.Set("X-GitHub-Event", "pull_request")
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(body))
	req.Header.Set("X-Hub-Signature-256", fmt.Sprintf("sha256=%x", mac.Sum(nil)))
	return req
}

func routes() []Route {
	return []Route{
		{"#review", []string{"acme/ledger"}, []string{"pull_request.review_requested"}},
		{"all", []string{"ACME/*"}, []string{"pull_request.opened", "pull_request.review_requested", "pull_request.synchronize", "pull_request.ready_for_review", "pull_request.reopened", "pull_request.closed"}},
	}
}

func TestRouteValidation(t *testing.T) {
	if err := ValidateRoutes(routes()); err != nil {
		t.Fatal(err)
	}
	if err := ValidateRoutes(nil); err == nil {
		t.Fatal("accepted empty route list")
	}
	r := routes()[0]
	for _, bad := range []Route{
		{"invalid name", r.Repositories, r.Events},
		{r.Channel, r.Repositories, nil},
		{r.Channel, nil, r.Events},
		{r.Channel, r.Repositories, []string{"pull_request.*"}},
		{r.Channel, []string{"*/repo"}, r.Events},
		{r.Channel, []string{"acme/repo*"}, r.Events},
		{r.Channel, []string{"acme/.."}, r.Events},
		{r.Channel, []string{"acme/*/*"}, r.Events},
	} {
		if ValidateRoutes([]Route{r, bad}) == nil {
			t.Errorf("accepted invalid route %+v", bad)
		}
	}
}

func TestReceiverBoundary(t *testing.T) {
	h := New([]byte(secret), routes(), func(context.Context, string, string, api.Request) (bool, error) {
		t.Fatal("unexpected message")
		return false, nil
	})
	for _, tc := range []struct {
		name, body, header, value string
		want                      int
	}{
		{"api", body, "path", "/api/v1/action", 404},
		{"home", body, "path", "/", 404},
		{"method", body, "method", "GET", 405},
		{"unsigned", body, "X-Hub-Signature-256", "", 401},
		{"bad signature", body, "X-Hub-Signature-256", "sha256=" + strings.Repeat("0", 64), 401},
		{"tampered", body, "tamper", " ", 401},
		{"oversize", strings.Repeat("a", maxBody+1), "", "", 413},
		{"delivery", body, "X-GitHub-Delivery", "not a UUID", 400},
		{"missing event", body, "X-GitHub-Event", "", 400},
		{"type", body, "Content-Type", "text/plain", 415},
		{"unverified ping", "{}", "bad ping", "", 401},
		{"ping", "{}", "X-GitHub-Event", "ping", 204},
		{"push", body, "X-GitHub-Event", "push", 204},
		{"malformed", body + "{}", "", "", 400},
		{"bad sha", strings.Replace(body, sha, "x", 1), "", "", 400},
		{"wildcard payload", strings.Replace(body, "Acme/Ledger", "Acme/*", 1), "", "", 400},
		{"invalid repo", strings.Replace(body, "Acme/Ledger", "Acme/..", 1), "", "", 400},
		{"other organization", strings.Replace(body, "Acme/Ledger", "Acme2/Ledger", 1), "", "", 204},
		{"unmatched", strings.Replace(body, "review_requested", "edited", 1), "", "", 204},
		{"draft", strings.Replace(body, "false", "true", 1), "", "", 204},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := signed(tc.body)
			switch tc.header {
			case "bad ping":
				req.Header.Set("X-GitHub-Event", "ping")
				req.Header.Del("X-Hub-Signature-256")
			case "path":
				req.URL.Path = tc.value
			case "method":
				req.Method = tc.value
			case "tamper":
				req.Body = signed(tc.body + tc.value).Body
			case "":
			default:
				req.Header.Set(tc.header, tc.value)
			}
			resp := httptest.NewRecorder()
			h.ServeHTTP(resp, req)
			if resp.Code != tc.want {
				t.Fatalf("got %d, want %d", resp.Code, tc.want)
			}
		})
	}
}

func TestSignedMessage(t *testing.T) {
	var calls int
	h := New([]byte(secret), routes(), func(_ context.Context, id, digest string, req api.Request) (bool, error) {
		calls++
		if id != uuidText || digest != fmt.Sprintf("%x", sha256.Sum256([]byte(body))) || req.Channel != "#review" || req.Op != "send" {
			t.Fatalf("incorrect delivery %s %s %+v", id, digest, req)
		}
		want := map[string]string{"source": "github", "type": "pull_request", "org": "acme", "repo": "ledger", "number": "42", "author": "bruno", "action": "review_requested", "state": "open", "reviewer": "alice"}
		if !maps.Equal(req.Labels, want) {
			t.Fatal(req.Labels)
		}
		if !strings.Contains(req.Text, "[Acme/Ledger#42](https://github.com/Acme/Ledger/pull/42)") ||
			strings.Contains(req.Text, "https://other") || strings.Contains(req.Text, "@channel") ||
			strings.Contains(req.Text, "<img>") || strings.Count(req.Text, "\n") != 1 {
			t.Fatal(req.Text)
		}
		var meta map[string]any
		if err := json.Unmarshal(req.Metadata, &meta); err != nil || meta["head_sha"] != sha || meta["head_repo"] != "Fork/Ledger" ||
			meta["url"] != "https://github.com/Acme/Ledger/pull/42" || meta["delivery_id"] != uuidText ||
			!strings.Contains(string(req.Metadata), `"requested_reviewers":["Alice","Cara"]`) ||
			!strings.Contains(string(req.Metadata), `"requested_teams":["core"]`) || strings.Contains(string(req.Metadata), "private content") {
			t.Fatalf("metadata: %s", req.Metadata)
		}
		switch calls {
		case 1:
			return false, errors.New("private error")
		case 2:
			return true, nil
		default:
			return false, nil
		}
	})
	for _, want := range []int{503, 201, 204} {
		resp := httptest.NewRecorder()
		h.ServeHTTP(resp, signed(body))
		if resp.Code != want || resp.Body.Len() != 0 {
			t.Fatalf("got %d %q, want %d", resp.Code, resp.Body, want)
		}
	}
	if calls != 3 {
		t.Fatal(calls)
	}
}

func TestActivity(t *testing.T) {
	for _, action := range []string{"opened", "ready_for_review", "reopened", "synchronize", "closed", "review_requested"} {
		var p pullRequestEvent
		if err := json.Unmarshal([]byte(body), &p); err != nil {
			t.Fatal(err)
		}
		p.Action = action
		p.Repository.FullName = "acme/payments"
		p.RequestedReviewer.Login = ""
		p.RequestedTeam.Slug = "Core"
		if got := p.destination(routes(), false); got != "all" {
			t.Fatalf("%s routed to %q", action, got)
		}
		m, err := p.message("all", uuidText, false)
		if err != nil {
			t.Fatal(err)
		}
		if (m.Labels["team"] == "core") != (action == "review_requested") || m.Labels["action"] != action {
			t.Fatal(m.Labels)
		}
		if action == "closed" {
			if m.Labels["state"] != "closed" {
				t.Fatal(m.Labels)
			}
			p.PullRequest.Merged = true
			m, err = p.message("all", uuidText, false)
			if err != nil || m.Labels["state"] != "merged" {
				t.Fatalf("%+v %v", m, err)
			}
		}
	}
}

func TestDebouncedDelivery(t *testing.T) {
	routes := []Route{
		{"opened", []string{"acme/ledger"}, []string{"pull_request.opened"}},
		{"all", []string{"acme/*"}, []string{"pull_request.synchronize", "pull_request.ready_for_review", "pull_request.reopened"}},
	}
	if Destination(routes, "Acme/Ledger", "synchronize") != "all" || Destination(routes, "acme/ledger", "closed") != "" || Destination(routes, "other/ledger", "opened") != "" {
		t.Fatal("pending message did not match repository and action")
	}
	const timestamp = "2026-12-16T17:00:00Z"
	event := func(action string) string {
		return strings.NewReplacer(`"review_requested"`, `"`+action+`"`, `"draft":false`, `"draft":false, "updated_at":"`+timestamp+`"`).Replace(body)
	}
	for _, tc := range []struct {
		name, payload, channel, action string
		status                         int
	}{
		{"opened", event("opened"), "opened", "opened", 202},
		{"ready", event("ready_for_review"), "all", "ready_for_review", 202},
		{"reopened", event("reopened"), "all", "reopened", 202},
		{"updated", event("synchronize"), "all", "synchronize", 202},
		{"closed", event("closed"), "opened", "closed", 202},
		{"converted", event("converted_to_draft"), "opened", "converted_to_draft", 202},
		{"draft", strings.Replace(event("synchronize"), `"draft":false`, `"draft":true`, 1), "opened", "converted_to_draft", 202},
		{"review", strings.Replace(event("review_requested"), `"requested_reviewer":{"login":"Alice"}`, `"requested_reviewer":{"login":"Eve"},"requested_team":{"slug":"api"}`, 1), "opened", "review_requested", 202},
		{"unmatched action", event("edited"), "", "", 204},
		{"disallowed control", strings.Replace(event("closed"), "Acme/Ledger", "Other/Ledger", 1), "", "", 204},
		{"unconfigured trigger", strings.Replace(event("opened"), "Acme/Ledger", "Acme/Other", 1), "", "", 204},
		{"bad number", strings.Replace(event("closed"), `"number":42`, `"number":0`, 1), "", "", 400},
		{"bad timestamp", strings.Replace(event("opened"), timestamp, "invalid", 1), "", "", 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got api.Request
			h := NewDebounced([]byte(secret), routes, func(_ context.Context, id, digest string, r api.Request) (bool, error) {
				got = r
				return true, nil
			})
			resp := httptest.NewRecorder()
			h.ServeHTTP(resp, signed(tc.payload))
			if resp.Code != tc.status || got.Channel != tc.channel || got.Labels["action"] != tc.action {
				t.Fatalf("status %d channel %q labels %v", resp.Code, got.Channel, got.Labels)
			}
			if tc.status != 202 {
				return
			}
			var meta struct {
				Actions   []string
				UpdatedAt string   `json:"updated_at"`
				Reviewers []string `json:"requested_reviewers"`
				Teams     []string `json:"requested_teams"`
			}
			if err := json.Unmarshal(got.Metadata, &meta); err != nil || meta.UpdatedAt != timestamp || !slices.Equal(meta.Actions, []string{tc.action}) {
				t.Fatalf("metadata: %s (%v)", got.Metadata, err)
			}
			if tc.name == "review" && (!slices.Equal(meta.Reviewers, []string{"Alice", "Cara", "Eve"}) || !slices.Equal(meta.Teams, []string{"core", "api"})) {
				t.Fatalf("review metadata: %s", got.Metadata)
			}
		})
	}
}
