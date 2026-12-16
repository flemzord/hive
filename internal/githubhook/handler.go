// Package githubhook translates authenticated GitHub deliveries into channel messages.
package githubhook

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/flemzord/hive/internal/api"
	"github.com/google/uuid"
)

const maxBody = 1 << 20

type Route struct {
	Channel      string   `yaml:"channel"`
	Repositories []string `yaml:"repositories"`
	Events       []string `yaml:"events"`
}

var channel = regexp.MustCompile(`^(#?[a-zA-Z0-9][a-zA-Z0-9_-]{0,79}|c:[0-9a-f]{24})$`)
var ownerName = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,100}$`)
var repoName = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,100}$`)

func validRepository(name string, allowWildcard bool) bool {
	owner, repo, ok := strings.Cut(name, "/")
	if !ok || !ownerName.MatchString(owner) {
		return false
	}
	return (allowWildcard && repo == "*") || (repo != "." && repo != ".." && repoName.MatchString(repo))
}

// ValidateRoutes checks the allowlist before the server opens a public listener.
func ValidateRoutes(routes []Route) error {
	if len(routes) == 0 {
		return errors.New("at least one GitHub route is required")
	}
	for i, r := range routes {
		if !channel.MatchString(r.Channel) || len(r.Repositories) == 0 || len(r.Events) == 0 {
			return fmt.Errorf("GitHub route %d requires a valid channel, repositories and events", i+1)
		}
		for _, repo := range r.Repositories {
			if !validRepository(repo, true) {
				return fmt.Errorf("GitHub route %d: expected owner/repo or owner/*", i+1)
			}
		}
		for _, event := range r.Events {
			switch event {
			case "pull_request.opened", "pull_request.ready_for_review", "pull_request.reopened",
				"pull_request.review_requested", "pull_request.synchronize", "pull_request.closed":
			default:
				return fmt.Errorf("GitHub route %d: unsupported event %q", i+1, event)
			}
		}
	}
	return nil
}

// New serves a dedicated listener. Call ValidateRoutes before starting it.
func New(secret []byte, routes []Route, publish func(context.Context, string, string, api.Request) (bool, error)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/webhooks/github" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 9*time.Second)
		defer cancel()
		sig, ok := strings.CutPrefix(r.Header.Get("X-Hub-Signature-256"), "sha256=")
		if !ok || len(sig) != 2*sha256.Size || len(bytes.TrimSpace(secret)) == 0 {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
		if err != nil {
			if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
				w.WriteHeader(http.StatusRequestEntityTooLarge)
			} else {
				w.WriteHeader(http.StatusBadRequest)
			}
			return
		}
		mac := hmac.New(sha256.New, secret)
		mac.Write(body)
		signature, err := hex.DecodeString(sig)
		if err != nil || !hmac.Equal(mac.Sum(nil), signature) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || media != "application/json" {
			w.WriteHeader(http.StatusUnsupportedMediaType)
			return
		}
		id := r.Header.Get("X-GitHub-Delivery")
		delivery, err := uuid.Parse(id)
		event := r.Header.Get("X-GitHub-Event")
		if len(id) != 36 || err != nil || delivery == uuid.Nil || event == "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if event != "pull_request" { // Includes GitHub's initial ping.
			w.WriteHeader(http.StatusNoContent)
			return
		}
		var payload pullRequestEvent
		if json.Unmarshal(body, &payload) != nil || payload.Action == "" || !validRepository(payload.Repository.FullName, false) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		channel := payload.destination(routes)
		if channel == "" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		req, err := payload.message(channel, delivery.String())
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		// GitHub signs the body only. Check its digest as well as the delivery
		// UUID in the same transaction that publishes the message.
		digest := sha256.Sum256(body)
		inserted, err := publish(ctx, delivery.String(), hex.EncodeToString(digest[:]), req)
		switch {
		case err != nil:
			w.WriteHeader(http.StatusServiceUnavailable)
		case !inserted:
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusCreated)
		}
	})
}

func (p pullRequestEvent) destination(routes []Route) string {
	if p.PullRequest.Draft && p.Action != "closed" {
		return ""
	}
	name := p.Repository.FullName
	owner, _, _ := strings.Cut(name, "/")
	for _, r := range routes {
		if !slices.Contains(r.Events, "pull_request."+p.Action) {
			continue
		}
		for _, pattern := range r.Repositories {
			if strings.EqualFold(name, pattern) || strings.EqualFold(owner+"/*", pattern) {
				return r.Channel
			}
		}
	}
	return ""
}
