package engine

import (
	"testing"
	"time"

	"github.com/flemzord/hive/internal/api"
)

func TestLabelEventTransitions(t *testing.T) {
	f := fixture(t)
	owner, listener, worker := f.human("alice"), f.agent("alice", "review"), f.agent("alice", "backend")
	ch := owner.channel("bugs", true)
	owner.invite(ch, listener.id)
	owner.invite(ch, worker.id)
	send := api.Request{Op: "send", Channel: ch, Text: "external input", Labels: map[string]string{"type": "bug", "status": "ready", "area": "api"}}
	owner.do(send)
	q := api.Request{Op: "events", Channel: ch, EventKind: "label_match", LabelFilters: []string{"status=ready", "status=open", "area", "type=bug"}, Limit: 1}
	initial := listener.do(q)
	if len(initial.Notifications) != 0 || initial.Cursor == "" {
		t.Fatal(initial)
	}
	q.After = initial.Cursor
	listener.do(send)
	root := worker.do(send).Message.ID
	worker.post(ch, root, "reply")
	patch := api.Request{Op: "label", Channel: ch, Message: root, Labels: map[string]string{"priority": "high", "status": "open"}}
	owner.do(patch)
	owner.do(patch)
	patch.Labels = map[string]string{"status": "done"}
	owner.do(patch)
	if got := listener.do(q); len(got.Notifications) != 0 {
		t.Fatal("obsolete wake", got)
	}
	patch.Labels = map[string]string{"status": "ready"}
	worker.do(patch)
	f.restart()
	q.LabelFilters = []string{"type=bug", "status=open", "area", "status=ready"}
	first := listener.do(q)
	if len(first.Notifications) != 1 || !first.HasMore || first.Truncated {
		t.Fatal(first)
	}
	n := first.Notifications[0]
	if n.Kind != "label_match" || n.Message.ID != root || n.Message.Text != "" || n.Message.Labels != nil || n.Message.AuthorID != "" || n.Message.ChannelID != ch || n.ID == "" {
		t.Fatal(n)
	}
	if listener.do(q).Notifications[0].ID != n.ID {
		t.Fatal("unstable event ID")
	}
	q.After = first.Cursor
	second := listener.do(q)
	if len(second.Notifications) != 1 || second.HasMore || second.Notifications[0].ID == n.ID {
		t.Fatal(second)
	}
	q.After = second.Cursor
	if len(listener.do(q).Notifications) != 0 || len(listener.inbox()) != 0 {
		t.Fatal("replayed delivered work or changed inbox")
	}
	patch.Labels = map[string]string{"status": "done"}
	owner.do(patch)
	patch.Labels = map[string]string{"status": "open"}
	listener.do(patch)
	if got := listener.do(q); len(got.Notifications) != 0 {
		t.Fatal("self wake", got)
	}
	worker.deny(q)
	owner.remove(ch, listener.id)
	expectLabelError(t, listener, q, "forbidden")
}

func TestLabelWatchMatchesOnlyLabeledReply(t *testing.T) {
	f := fixture(t)
	owner, listener := f.human("alice"), f.agent("alice", "review")
	ch := owner.channel("review", false)
	listener.join(ch)
	target := owner.post(ch, "", "question")
	q := api.Request{Op: "events", Channel: ch, EventKind: "label_match", LabelFilters: []string{"status=ready"}}
	q.After = listener.do(q).Cursor
	reply := owner.do(api.Request{Op: "send", Channel: ch, ReplyTo: target, Text: "response", Labels: map[string]string{"status": "ready"}}).Message
	owner.post(ch, reply.ID, "follow-up")
	got := listener.do(q).Notifications
	if len(got) != 1 || got[0].Message.ID != reply.ID || got[0].Message.Quote != nil {
		t.Fatalf("unexpected label events: %+v", got)
	}
}

func TestLabelEventScopeAndGap(t *testing.T) {
	f := fixture(t)
	owner, agent := f.human("alice"), f.agent("alice", "review")
	ch := owner.channel("backend", false)
	q := api.Request{Op: "events", EventKind: "label_match", Channel: ch}
	agent.deny(q)
	q.LabelFilters = []string{"status"}
	agent.deny(q)
	agent.join(ch)
	q.After = agent.do(q).Cursor
	bad := q
	bad.LabelFilters = []string{"area"}
	agent.deny(bad)
	bad.EventKind = "mention"
	agent.deny(bad)
	bad = q
	bad.Channel = ""
	agent.deny(bad)
	root := owner.do(api.Request{Op: "send", Channel: ch, Text: "review", Labels: map[string]string{"status": "ready"}}).Message.ID
	f.now = f.now.Add(time.Second)
	age := int64(10)
	q.MaxAgeMS = &age
	if r := agent.do(q); !r.Truncated || len(r.Notifications) > 0 {
		t.Fatal(r)
	}
	q.MaxAgeMS = nil
	if _, err := f.e.db.Exec("DELETE FROM messages WHERE id=?", root); err != nil {
		t.Fatal(err)
	}
	if r := agent.do(q); !r.Truncated || len(r.Notifications) > 0 || r.Cursor == q.After {
		t.Fatal(r)
	}
}

func TestLabelAgentLoopGuard(t *testing.T) {
	f := fixture(t)
	owner, a, b := f.human("alice"), f.agent("alice", "a"), f.agent("alice", "b")
	ch := owner.channel("automation", false)
	a.join(ch)
	b.join(ch)
	root := owner.post(ch, "", "handoff")
	change := func(actor, recipient participant, status string, wake bool) {
		t.Helper()
		q := api.Request{Op: "events", Channel: ch, EventKind: "label_match", LabelFilters: []string{"status=" + status}}
		q.After = recipient.do(q).Cursor
		result := actor.do(api.Request{Op: "label", Channel: ch, Message: root, Labels: map[string]string{"status": status}})
		if result.Message.Labels["status"] != status {
			t.Fatal("guard blocked edit")
		}
		if got := recipient.do(q); (len(got.Notifications) > 0) != wake {
			t.Fatalf("expected wake=%t got %+v", wake, got)
		}
	}
	for range maxAgentChain / 2 {
		change(a, b, "review", true)
		change(b, a, "edit", true)
	}
	f.restart()
	change(a, b, "review", false)
	change(owner, a, "edit", true)
	change(a, b, "review", true)
	f.now = f.now.Add(11 * time.Minute)
	change(b, a, "edit", true)
	var chain int
	if err := f.e.db.QueryRow("SELECT agent_chain FROM label_events WHERE root=? ORDER BY id DESC LIMIT 1", root).Scan(&chain); err != nil || chain != 1 {
		t.Fatalf("chain not reset: %d %v", chain, err)
	}
}
