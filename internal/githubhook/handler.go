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

type publisher = func(context.Context, string, string, api.Request) (bool, error)

// New serves a dedicated listener. Call ValidateRoutes before starting it.
func New(secret []byte, routes []Route, publish publisher) http.Handler {
	return receiver(secret, routes, publish, false)
}

// NewDebounced also forwards lifecycle events to update or cancel a pending
// review. A successful response acknowledges durable acceptance by the queue.
func NewDebounced(secret []byte, routes []Route, enqueue publisher) http.Handler {
	return receiver(secret, routes, enqueue, true)
}

func receiver(secret []byte, routes []Route, publish publisher, debounce bool) http.Handler {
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
		if debounce && payload.PullRequest.Draft && payload.Action != "closed" {
			payload.Action = "converted_to_draft"
		}
		channel := payload.destination(routes, debounce)
		if channel == "" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		req, err := payload.message(channel, delivery.String(), debounce)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		// GitHub signs the body only. Check its digest as well as the delivery
		// UUID in the same transaction that queues or publishes the message.
		digest := sha256.Sum256(body)
		inserted, err := publish(ctx, delivery.String(), hex.EncodeToString(digest[:]), req)
		switch {
		case err != nil:
			w.WriteHeader(http.StatusServiceUnavailable)
		case !inserted:
			w.WriteHeader(http.StatusNoContent)
		case debounce:
			w.WriteHeader(http.StatusAccepted)
		default:
			w.WriteHeader(http.StatusCreated)
		}
	})
}

func (p pullRequestEvent) destination(routes []Route, debounce bool) string {
	if !debounce && p.PullRequest.Draft && p.Action != "closed" {
		return ""
	}
	// Filtering these events would leave stale reviews in the queue. They
	// may only affect an existing pending review for an allowed repository.
	control := debounce && (p.Action == "closed" || p.Action == "converted_to_draft" || p.Action == "review_requested")
	return matchRoute(routes, p.Repository.FullName, p.Action, control)
}

// Destination returns the first route allowing this repository and action.
// Pending messages use it to check the current allowlist before publication.
func Destination(routes []Route, repo, action string) string {
	return matchRoute(routes, repo, action, false)
}

func matchRoute(routes []Route, name, action string, control bool) string {
	owner, _, _ := strings.Cut(name, "/")
	for _, r := range routes {
		if !control && !slices.Contains(r.Events, "pull_request."+action) {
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
