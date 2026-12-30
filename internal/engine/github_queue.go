package engine

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/flemzord/hive/internal/api"
)

type GitHubPolicy struct {
	Debounce    time.Duration
	Deduplicate bool
	Destination func(repo, action string) string
}

type reviewMetadata struct {
	Head      string    `json:"head_sha"`
	Updated   time.Time `json:"updated_at"`
	Actions   []string  `json:"actions"`
	Reviewers []string  `json:"requested_reviewers"`
	Teams     []string  `json:"requested_teams"`
}

func reviewUnion(old, newValues []string) []string {
	seen := make(map[string]bool)
	out := []string{}
	for _, values := range [][]string{old, newValues} {
		for _, v := range values {
			if !seen[v] {
				out = append(out, v)
				seen[v] = true
			}
		}
	}
	return out
}

// Keep the last code event as the message. Review requests only enrich it.
func mergeReview(prev, incoming api.Request, meta reviewMetadata) (api.Request, error) {
	var old reviewMetadata
	if err := json.Unmarshal(prev.Metadata, &old); err != nil {
		return api.Request{}, err
	}
	if incoming.Labels["action"] == "review_requested" {
		incoming = prev
	}
	var fields map[string]any
	if err := json.Unmarshal(incoming.Metadata, &fields); err != nil {
		return api.Request{}, err
	}
	fields["actions"] = reviewUnion(old.Actions, meta.Actions)
	fields["requested_reviewers"] = reviewUnion(old.Reviewers, meta.Reviewers)
	fields["requested_teams"] = reviewUnion(old.Teams, meta.Teams)
	var err error
	incoming.Metadata, err = json.Marshal(fields)
	return incoming, err
}

func (e *Engine) QueueGitHub(ctx context.Context, delivery, digest string, req api.Request, policy GitHubPolicy) (bool, error) {
	return e.acceptDelivery(ctx, githubID, delivery, digest, req, &policy)
}

func (c *command) queueGitHub(req api.Request, policy GitHubPolicy) (bool, error) {
	labels := req.Labels
	repo := labels["org"] + "/" + labels["repo"]
	// After publication only the key and ordering information remain.
	pr := fmt.Sprintf("%x", sha256.Sum256([]byte(repo+"#"+labels["number"])))
	var meta reviewMetadata
	if err := json.Unmarshal(req.Metadata, &meta); err != nil || meta.Head == "" || labels["number"] == "" {
		return false, invalid("invalid GitHub review")
	}
	var updated int64
	var cancelled bool
	var body []byte
	err := c.row("SELECT updated,cancelled,request FROM github_reviews WHERE pr=?", pr).Scan(&updated, &cancelled, &body)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	action := labels["action"]
	previousUpdate := updated
	if !meta.Updated.IsZero() {
		if meta.Updated.UnixMilli() < updated {
			return false, nil
		}
		// GitHub timestamps have second precision. A delayed push at the
		// same timestamp must not undo an explicit cancellation.
		if cancelled && meta.Updated.UnixMilli() == updated && (action == "synchronize" || action == "opened") {
			return false, nil
		}
		// Review metadata may arrive ahead of the push for this SHA.
		if action != "review_requested" {
			updated = meta.Updated.UnixMilli()
		}
	}
	// Keep a watermark so a delayed push cannot resurrect a closed PR.
	clear := func(cancel bool) (bool, error) {
		return false, c.exec(`INSERT INTO github_reviews(pr,updated,cancelled) VALUES(?,?,?)
 ON CONFLICT(pr) DO UPDATE SET updated=excluded.updated,cancelled=excluded.cancelled, due=NULL, request=NULL`, pr, updated, cancel)
	}
	switch action {
	case "closed", "converted_to_draft":
		if _, err := clear(true); err != nil || action != "closed" || labels["state"] != "merged" {
			return false, err
		}
		// Control events bypass event filtering. Resolve the actual merge
		// destination before publishing, independently of the reviewed SHA.
		req.Channel = policy.Destination(repo, action)
		if req.Channel == "" {
			return false, nil
		}
		return c.sendIntegration(githubID, req)
	case "review_requested":
		if body == nil {
			return false, nil
		}
	default:
		if policy.Destination(repo, labels["action"]) != req.Channel {
			return false, nil
		}
		if policy.Deduplicate {
			seen, err := c.publishedGitHub(pr, meta.Head, labels)
			if err != nil {
				return false, err
			}
			if seen {
				// A replay of an old SHA must not erase a newer pending push.
				if updated > previousUpdate {
					return clear(false)
				}
				return false, nil
			}
		}
	}
	if body != nil {
		var prev api.Request
		if err = json.Unmarshal(body, &prev); err != nil {
			return false, err
		}
		if prev.Channel == req.Channel || action == "review_requested" {
			req, err = mergeReview(prev, req, meta)
			if err != nil {
				return false, err
			}
		}
	}
	if len(req.Metadata) > 65536 || len(req.Text) > 65536 || req.Text == "" {
		return false, invalid("invalid GitHub message size")
	}
	if err := checkLabels(req.Labels, nil); err != nil {
		return false, err
	}
	ch, err := c.conversation(req.Channel)
	if err != nil {
		return false, err
	}
	if ch.v.Archived {
		return false, conflict("channel archived")
	}
	body, err = json.Marshal(req)
	if err != nil {
		return false, err
	}
	err = c.exec(`INSERT INTO github_reviews(pr,updated,due,request) VALUES(?,?,?,?)
 ON CONFLICT(pr) DO UPDATE SET updated=excluded.updated,cancelled=0,due=excluded.due,request=excluded.request`,
		pr, updated, c.now.Add(policy.Debounce).UnixMilli(), body)
	return err == nil, err
}

func fingerprint(pr, head string) []byte {
	sum := sha256.Sum256([]byte(pr + "@" + strings.ToLower(head)))
	return sum[:]
}

func (c *command) publishedGitHub(pr, head string, labels map[string]string) (bool, error) {
	// Also recognize retained messages published before the queue was enabled.
	var seen bool
	err := c.row(`SELECT EXISTS(SELECT 1 FROM github_published WHERE fingerprint=?) OR EXISTS(
 SELECT 1 FROM thread_labels n JOIN messages m ON m.id=n.root
 JOIN thread_labels r ON r.root=n.root AND r.key='repo'
 JOIN thread_labels o ON o.root=n.root AND o.key='org'
 WHERE n.key='number' AND n.value=? AND r.value=? AND o.value=? AND m.author=?
 AND json_extract(CAST(m.metadata AS TEXT),'$.head_sha')=? COLLATE NOCASE)`,
		fingerprint(pr, head), labels["number"], labels["repo"], labels["org"], githubID, head).Scan(&seen)
	return seen, err
}

// FlushGitHub handles one due PR under the same gate as incoming events.
// Commit the message, fanout, SHA and queue removal together. On failure
// the row stays pending. A zero deadline means the worker can sleep.
func (e *Engine) FlushGitHub(ctx context.Context, policy GitHubPolicy) (bool, time.Time, error) {
	if err := e.mu.enter(ctx); err != nil {
		return false, time.Time{}, err
	}
	defer e.mu.Unlock()
	var posted bool
	var next time.Time
	err := e.transaction(ctx, func(c *command) error {
		var pr string
		var due int64
		var body []byte
		err := c.row("SELECT pr,due,request FROM github_reviews WHERE due IS NOT NULL ORDER BY due LIMIT 1").Scan(&pr, &due, &body)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		next = time.UnixMilli(due)
		if c.now.Before(next) {
			return nil
		}
		var req api.Request
		if err = json.Unmarshal(body, &req); err != nil {
			return err
		}
		if err = c.exec("UPDATE github_reviews SET due=NULL,request=NULL WHERE pr=?", pr); err != nil {
			return err
		}
		// Re-check the active configuration after restarts. Never redirect a
		// queued message to a different channel if a route changed.
		repo := req.Labels["org"] + "/" + req.Labels["repo"]
		if policy.Destination(repo, req.Labels["action"]) != req.Channel {
			return nil
		}
		ch, err := c.conversation(req.Channel)
		if err != nil {
			return err
		}
		if ch.v.Archived {
			return nil
		}
		var meta reviewMetadata
		if err = json.Unmarshal(req.Metadata, &meta); err != nil {
			return err
		}
		result, err := c.tx.ExecContext(ctx, "INSERT OR IGNORE INTO github_published(fingerprint) VALUES(?)", fingerprint(pr, meta.Head))
		if err != nil {
			return err
		}
		if n, err := result.RowsAffected(); err != nil || (n == 0 && policy.Deduplicate) {
			return err
		}
		c.actor = person{id: githubID}
		_, err = c.send(ch, req)
		posted = err == nil
		return err
	})
	return posted && err == nil, next, err
}
