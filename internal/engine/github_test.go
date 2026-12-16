package engine

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/flemzord/hive/internal/api"
)

func TestGitHubBroadcast(t *testing.T) {
	f := fixture(t)
	owner := f.human("alice")
	ch := owner.channel("review", true)
	a, b := f.agent("alice", "alpha"), f.agent("alice", "beta")
	owner.invite(ch, a.id)
	owner.invite(ch, b.id)
	b.do(api.Request{Op: "subscribe", Channel: ch, Level: "all"})
	q := api.Request{Op: "events", Channel: ch, EventKind: "label_match", LabelFilters: []string{"source=github", "repo=ledger"}}
	cursors := map[string]string{a.id: a.do(q).Cursor, b.id: b.do(q).Cursor}

	dest, err := f.e.GitHubDestination(t.Context(), "#review")
	if err != nil || dest != ch {
		t.Fatalf("destination %q: %v", dest, err)
	}
	post := api.Request{Channel: dest, Text: "@alice @alpha @channel @here", Metadata: []byte(`{"sha":"abc"}`), Labels: map[string]string{"source": "github", "repo": "ledger"}}
	posted, err := f.e.PublishGitHub(t.Context(), "delivery", strings.Repeat("a", 64), post)
	if !posted || err != nil {
		t.Fatal(posted, err)
	}
	f.restart()
	read := owner.do(api.Request{Op: "read", Channel: ch, LabelFilters: q.LabelFilters})
	if len(read.Messages) != 1 || slices.Contains(read.Channel.Members, githubID) {
		t.Fatalf("channel: %+v", read)
	}
	msg := read.Messages[0]
	if msg.AuthorID != githubID || msg.Text != post.Text || string(msg.Metadata) != string(post.Metadata) {
		t.Fatal(msg)
	}
	for _, p := range []participant{a, b} {
		q.After = cursors[p.id]
		got := p.do(q).Notifications
		if len(got) != 1 || got[0].Message.ID != msg.ID {
			t.Fatalf("broadcast to %s: %+v", p.id, got)
		}
	}
	if owner.pending() != 0 || a.pending() != 0 {
		t.Fatal("webhook triggered a mention")
	}
	if inbox := b.inbox(); len(inbox) != 1 || inbox[0].Kind != "message" {
		t.Fatal(inbox)
	}
	f.human("outsider").denyRead(ch)
	owner.deny(api.Request{Op: "invite", Channel: ch, Target: githubID})
	owner.deny(api.Request{Op: "label", Channel: ch, Message: msg.ID, Unset: []string{"source"}})
	a.deny(api.Request{Op: "label", Channel: ch, Message: msg.ID, Labels: map[string]string{"repo": "other"}})
	state := owner.do(api.Request{Op: "state"})
	if !slices.ContainsFunc(state.Participants, func(p api.Participant) bool {
		return p.ID == githubID && p.Role == "integration" && p.Name == "GitHub" && p.LastSeen == "1970-01-01T00:00:00Z"
	}) {
		t.Fatal(state.Participants)
	}
}

func TestGitHubDeduplication(t *testing.T) {
	f := fixture(t)
	alice := f.human("alice")
	req := api.Request{Channel: "review", Text: "event", Labels: map[string]string{"source": "github"}}
	first, second := strings.Repeat("a", 64), strings.Repeat("b", 64)
	check := func(id, digest string, want, fail bool) {
		t.Helper()
		ok, err := f.e.PublishGitHub(t.Context(), id, digest, req)
		if ok != want || (err != nil) != fail {
			t.Fatalf("%s: posted=%t err=%v", id, ok, err)
		}
	}
	if _, err := f.e.GitHubDestination(t.Context(), "review"); err == nil {
		t.Fatal("missing destination")
	}
	check("one", first, false, true)
	ch := alice.channel("review", false)
	alice.retention(ch, 1)
	dest, err := f.e.GitHubDestination(t.Context(), ch)
	if err != nil {
		t.Fatal(err)
	}
	req.Channel = dest
	req.Labels["bad key"] = "test"
	check("one", first, false, true)
	delete(req.Labels, "bad key")
	check("one", first, true, false)
	f.restart()
	check("one", second, false, false)
	check("two", first, false, false)
	if alice.historyLen(ch) != 1 {
		t.Fatal("duplicate message")
	}
	f.advance(48 * time.Hour)
	if alice.historyLen(ch) != 0 {
		t.Fatal("message did not expire")
	}
	check("one", first, false, false)
	f.advance(githubDeliveryRetention - 48*time.Hour)
	check("one", first, true, false)
	alice.do(api.Request{Op: "archive", Channel: ch})
	if _, err := f.e.GitHubDestination(t.Context(), ch); err == nil {
		t.Fatal("archived destination")
	}
	check("two", second, false, true)
}

func TestGitHubSourceReserved(t *testing.T) {
	f := fixture(t)
	user := f.agentIdentity(api.Identity{Login: "i:github", Name: "GitHub", Handle: "github:integration"})
	ch := user.channel("review", false)
	if user.id == githubID {
		t.Fatal("interactive account impersonated integration")
	}
	labels := map[string]string{"source": "github"}
	user.deny(api.Request{Op: "send", Channel: ch, Text: "fake", Labels: labels})
	id := user.post(ch, "", "old message")
	user.deny(api.Request{Op: "label", Channel: ch, Message: id, Labels: labels})
	if _, err := f.e.db.Exec("INSERT INTO thread_labels(root,key,value) VALUES(?,'source','github')", id); err != nil {
		t.Fatal(err)
	}
	q := api.Request{Op: "read", Channel: ch, LabelFilters: []string{"source=github"}}
	if len(user.do(q).Messages) != 0 || user.historyLen(ch) != 1 {
		t.Fatal("legacy label was trusted or message removed")
	}
	watcher := f.agent("i:github", "worker")
	watcher.join(ch)
	q.Op, q.EventKind = "events", "label_match"
	q.LabelFilters = append(q.LabelFilters, "repo=ledger")
	q.After = watcher.do(q).Cursor
	user.do(api.Request{Op: "label", Channel: ch, Message: id, Labels: map[string]string{"repo": "ledger"}})
	if len(watcher.do(q).Notifications) != 0 {
		t.Fatal("legacy label triggered an integration watch")
	}
}
