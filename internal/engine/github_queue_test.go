package engine

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/flemzord/hive/internal/api"
)

func TestGitHubQueue(t *testing.T) {
	f := fixture(t)
	owner := f.human("alice")
	ch, err := f.e.GitHubDestination(t.Context(), owner.channel("reviews", false))
	if err != nil {
		t.Fatal(err)
	}
	policy := GitHubPolicy{Debounce: 30 * time.Second, Deduplicate: true, Destination: func(string, string) string { return ch }}
	seq := 0
	queue := func(number, action, sha string, updated int, want bool) {
		t.Helper()
		seq++
		data := fmt.Sprintf(`{"head_sha":%q,"updated_at":"2026-01-01T00:00:%02dZ","actions":[%q]}`, strings.Repeat(sha, 40), updated, action)
		req := api.Request{Channel: ch, Text: number + sha, Labels: map[string]string{"source": "github", "org": "example", "repo": "ledger", "number": number, "action": action}, Metadata: json.RawMessage(data)}
		got, err := f.e.QueueGitHub(t.Context(), fmt.Sprint(seq), fmt.Sprintf("%064x", seq), req, policy)
		if err != nil || got != want {
			t.Fatalf("queue %s %s: %v %v", number, action, got, err)
		}
	}
	flush := func(want bool) {
		t.Helper()
		posted, _, err := f.e.FlushGitHub(t.Context(), policy)
		if err != nil || posted != want {
			t.Fatalf("flush %v: %v", posted, err)
		}
	}
	queue("1", "opened", "a", 1, true)
	queue("2", "opened", "a", 1, true)
	f.advance(20 * time.Second)
	queue("1", "review_requested", "b", 4, true)
	queue("1", "synchronize", "b", 3, true)
	queue("1", "closed", "a", 2, false)
	f.restart()
	f.advance(10 * time.Second)
	flush(true)
	flush(false)
	f.advance(19 * time.Second)
	flush(false)
	f.advance(time.Second)
	flush(true)
	msgs := owner.do(api.Request{Op: "read", Channel: ch}).Messages
	if len(msgs) != 2 || msgs[0].Text != "2a" || msgs[1].Text != "1b" {
		t.Fatal(msgs)
	}
	f.restart()
	queue("1", "reopened", "b", 5, false)
	queue("1", "synchronize", "c", 6, true)
	queue("1", "synchronize", "b", 6, false)
	f.advance(30 * time.Second)
	flush(true)
	for i, action := range []string{"closed", "converted_to_draft"} {
		number := fmt.Sprint(i + 3)
		queue(number, "review_requested", "d", 1, false)
		queue(number, "opened", "d", 2, true)
		queue(number, action, "d", 3, false)
		f.restart()
		queue(number, "synchronize", "d", 3, false)
		f.advance(time.Minute)
		flush(false)
		queue(number, "ready_for_review", "d", 4, true)
		f.advance(30 * time.Second)
		flush(true)
	}
	// A failed send must leave the entire pending review available for retry.
	queue("6", "opened", "a", 1, true)
	f.advance(time.Minute)
	if _, err := f.e.db.Exec("CREATE TRIGGER fail BEFORE INSERT ON messages BEGIN SELECT RAISE(ABORT,'test'); END"); err != nil {
		t.Fatal(err)
	}
	if ok, _, err := f.e.FlushGitHub(t.Context(), policy); err == nil || ok {
		t.Fatal("expected rollback")
	}
	if _, err := f.e.db.Exec("DROP TRIGGER fail"); err != nil {
		t.Fatal(err)
	}
	f.restart()
	flush(true)
	flush(false)
	queue("7", "opened", "a", 1, true)
	policy.Destination = func(string, string) string { return "" }
	f.advance(time.Minute)
	flush(false)
	if owner.historyLen(ch) != 6 {
		t.Fatal("unexpected message count")
	}
}

func TestGitHubQueueUpgrade(t *testing.T) {
	f := fixture(t)
	owner := f.human("alice")
	ch, err := f.e.GitHubDestination(t.Context(), owner.channel("reviews", false))
	if err != nil {
		t.Fatal(err)
	}
	policy := GitHubPolicy{Debounce: 30 * time.Second, Deduplicate: true, Destination: func(string, string) string { return ch }}
	req := api.Request{Channel: ch, Text: "review", Labels: map[string]string{"source": "github", "org": "acme", "repo": "api", "number": "123", "action": "opened"}, Metadata: json.RawMessage(`{"head_sha":"abc123"}`)}
	if ok, err := f.e.PublishGitHub(t.Context(), "immediate", strings.Repeat("a", 64), req); err != nil || !ok {
		t.Fatalf("immediate %t %v", ok, err)
	}
	req.Labels["action"] = "reopened"
	if ok, err := f.e.QueueGitHub(t.Context(), "same", strings.Repeat("b", 64), req, policy); err != nil || ok {
		t.Fatalf("historical SHA %t %v", ok, err)
	}
	policy.Deduplicate = false
	if ok, err := f.e.QueueGitHub(t.Context(), "again", strings.Repeat("c", 64), req, policy); err != nil || !ok {
		t.Fatalf("opt out %t %v", ok, err)
	}
	f.advance(time.Minute)
	if ok, _, err := f.e.FlushGitHub(t.Context(), policy); err != nil || !ok || owner.historyLen(ch) != 2 {
		t.Fatalf("publish %t %v", ok, err)
	}
}

func TestGitHubMerge(t *testing.T) {
	f := fixture(t)
	owner := f.human("alice")
	reviews, err := f.e.GitHubDestination(t.Context(), owner.channel("reviews", false))
	if err != nil {
		t.Fatal(err)
	}
	merges, err := f.e.GitHubDestination(t.Context(), owner.channel("merges", false))
	if err != nil {
		t.Fatal(err)
	}
	mergeRoute := merges
	policy := GitHubPolicy{Debounce: time.Minute, Deduplicate: true, Destination: func(repo, action string) string {
		if action == "closed" {
			return mergeRoute
		}
		return reviews
	}}
	queue := func(id, number, action, state string, want bool) {
		t.Helper()
		req := api.Request{
			Channel: reviews, Text: state,
			Labels: map[string]string{
				"source": "github", "org": "acme", "repo": "api",
				"number": number, "action": action, "state": state,
			},
			Metadata: json.RawMessage(`{"head_sha":"abc123"}`),
		}
		ok, err := f.e.QueueGitHub(t.Context(), id, strings.Repeat(id, 64), req, policy)
		if err != nil || ok != want {
			t.Fatalf("delivery %s: %v %v", id, ok, err)
		}
	}
	queue("a", "1", "opened", "open", true)
	f.advance(time.Minute)
	if ok, _, err := f.e.FlushGitHub(t.Context(), policy); err != nil || !ok {
		t.Fatal(ok, err)
	}
	queue("b", "1", "closed", "merged", true) // Already reviewed SHA.
	queue("b", "1", "closed", "merged", false)
	queue("c", "2", "opened", "open", true)
	queue("d", "2", "closed", "merged", true) // Pending review.
	queue("e", "3", "closed", "closed", false)
	mergeRoute = ""
	queue("f", "4", "closed", "merged", false)
	msgs := owner.do(api.Request{Op: "read", Channel: merges}).Messages
	if len(msgs) != 2 || msgs[0].Labels["state"] != "merged" || msgs[1].Labels["number"] != "2" {
		t.Fatal(msgs)
	}
	f.advance(time.Minute)
	if ok, next, err := f.e.FlushGitHub(t.Context(), policy); err != nil || ok || !next.IsZero() || owner.historyLen(reviews) != 1 {
		t.Fatal(ok, next, err)
	}
}
