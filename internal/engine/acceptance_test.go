package engine

import (
	"context"
	"github.com/flemzord/hive/internal/api"
	"sync"
	"testing"
	"time"
)

// These scenarios exercise only the command boundary. Each call authenticates
// the human again, including calls that resume an existing agent session.
func TestPrivateRevocationAndRestart(t *testing.T) {
	f := fixture(t)
	alice, bruno := f.human("alice"), f.human("bruno")
	a, b := f.agent("alice", "codex-1"), f.agent("bruno", "codex-2")
	c := alice.channel("triage", true)
	alice.invite(c, bruno.id)
	bruno.allowRead(c)
	b.denyRead(c)
	alice.invite(c, b.id)
	q := b.post(c, "", "private question")
	a.denyRead(c)
	alice.invite(c, a.id)
	a.post(c, q, "private reply")
	if len(b.inbox()) != 1 {
		t.Fatal("missing reply to participant")
	}
	f.restart()
	b = f.agent("bruno", "codex-2")
	if len(b.inbox()) != 1 {
		t.Fatal("lost agent inbox after restart")
	}
	alice.remove(c, bruno.id)
	b.denyRead(c)
	b.denyPost(c)
	if len(b.inbox()) != 0 {
		t.Fatal("revocation exposed private notification")
	}
}

func TestInboxIsolationAndConcurrentReplies(t *testing.T) {
	f := fixture(t)
	alice := f.human("alice")
	a, b := f.agent("alice", "codex-1"), f.agent("alice", "codex-2")
	if a.id == b.id {
		t.Fatal("distinct sessions collided")
	}
	c := alice.channel("backend", false)
	a.join(c)
	b.join(c)
	q := a.post(c, "", "question")
	b.post(c, q, "also participating")
	var wg sync.WaitGroup
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); alice.post(c, q, "@channel answer") }()
	}
	wg.Wait()
	items := a.inbox()
	if len(items) != 6 || len(b.inbox()) != 5 {
		t.Fatalf("duplicate/missing fanout: %d %d", len(items), len(b.inbox()))
	}
	a.ack(items[0])
	a.ack(items[1])
	a.markRead(c)
	if len(a.inbox()) != 4 || len(b.inbox()) != 5 {
		t.Fatal("cursor or acknowledgment crossed participant boundary")
	}
}

func TestPresenceArchiveAndRetention(t *testing.T) {
	f := fixture(t)
	alice := f.human("alice")
	a := f.agent("alice", "codex-1")
	c := alice.channel("debug", false)
	other := alice.channel("keep", false)
	a.join(c)
	a.join(other)
	alice.retention(c, 7)
	a.post(c, "", "ephemeral")
	a.post(other, "", "kept")
	f.advance(1 * time.Hour)
	alice.post(c, "", "@here offline")
	if a.pending() != 0 {
		t.Fatal("offline mention delivered")
	}
	alice.post(c, "", "@channel offline")
	if a.pending() != 1 {
		t.Fatal("offline member missed channel mention")
	}
	f.advance(8 * 24 * time.Hour)
	if n := alice.historyLen(c); n != 0 {
		t.Fatalf("retention left %d messages", n)
	}
	if n := alice.historyLen(other); n != 1 {
		t.Fatalf("global unlimited lost messages: %d", n)
	}
}

func TestDMPurposeAndDelegation(t *testing.T) {
	f := fixture(t)
	alice, root := f.human("alice"), f.human("root")
	a, b := f.agent("alice", "a"), f.agent("bruno", "b")
	bruno := f.human("bruno")
	c := a.do(api.Request{Op: "dm", Targets: []string{b.id}}).Channel
	if len(c.Observers) != 2 {
		t.Fatalf("owners not disclosed: %+v", c)
	}
	a.post(c.ID, "", "question")
	b.post(c.ID, "", "response")
	alice.allowRead(c.ID)
	bruno.allowRead(c.ID)
	alice.denyPost(c.ID)
	root.denyRead(c.ID)
	a.deny(api.Request{Op: "create", Name: "no", Private: true})
	a.deny(api.Request{Op: "archive_agent", Target: b.id})
}

func TestAgentCreatesPublicChannel(t *testing.T) {
	f := fixture(t)
	agent := f.agent("alice", "review")
	ch := agent.do(api.Request{Op: "create", Name: "ledger-pr-2763-review"}).Channel
	owner := f.human("alice")
	if ch.Kind != "public" || len(ch.Members) != 2 || len(ch.Admins) != 1 || ch.Admins[0] != owner.id {
		t.Fatalf("unexpected channel: %+v", ch)
	}
	f.restart()
	agent.post(ch.ID, "", "Ready for review")
	owner.post(ch.ID, "", "Thanks")
	agent.deny(api.Request{Op: "archive", Channel: ch.ID})
	owner.do(api.Request{Op: "archive", Channel: ch.ID})
}

func TestPresenceConnectionsAndArchive(t *testing.T) {
	f := fixture(t)
	alice := f.human("alice")
	a := f.agent("alice", "a")
	ctx := context.Background()
	off1, err := f.e.Connect(ctx, a.who)
	if err != nil {
		t.Fatal(err)
	}
	off2, err := f.e.Connect(ctx, a.who)
	if err != nil {
		t.Fatal(err)
	}
	f.advance(40 * 24 * time.Hour)
	off1()
	off1()
	get := func() string {
		for _, p := range alice.do(api.Request{Op: "state"}).Participants {
			if p.ID == a.id {
				return p.Presence
			}
		}
		return ""
	}
	if get() != "online" {
		t.Fatal("dropped live stream")
	}
	off2()
	f.advance(6 * time.Minute)
	if get() != "offline" {
		t.Fatal("agent not offline")
	}
	f.advance(31 * 24 * time.Hour)
	if get() != "archived" {
		t.Fatal("agent not archived")
	}
	a.deny(api.Request{Op: "state"})
}
