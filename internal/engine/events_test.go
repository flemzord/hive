package engine

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/flemzord/hive/internal/api"
)

func TestEventReplayIndependentOfInboxAndReadPosition(t *testing.T) {
	f := fixture(t)
	owner, agent := f.human("alice"), f.agent("alice", "review")
	ch := owner.channel("backend", false)
	agent.join(ch)
	owner.post(ch, "", "@review before subscription")

	req := api.Request{Op: "events", EventKind: "mention", Limit: 1}
	initial := agent.do(req)
	if initial.Cursor == "" || initial.HasMore || initial.Truncated || len(initial.Notifications) != 0 {
		t.Fatalf("initial poll must start from now: %+v", initial)
	}
	req.After = initial.Cursor
	first := owner.do(api.Request{Op: "send", Channel: ch, Text: "@review one", Metadata: json.RawMessage(`{"test":1}`)}).Message
	second := owner.post(ch, first.ID, "@review two")
	inbox := agent.inbox()
	agent.ack(inbox[1])
	f.restart()

	page := agent.do(req)
	if len(page.Notifications) != 1 || !page.HasMore || page.Truncated || page.Cursor == req.After {
		t.Fatalf("first page: %+v", page)
	}
	n := page.Notifications[0]
	m := n.Message
	if n.ID != inbox[1].ID || n.Kind != "mention" || m.ID != first.ID || m.ChannelID != ch || m.ReplyTo != "" ||
		m.AuthorID != owner.id || m.CreatedAt != first.CreatedAt || m.Text != "" || m.Metadata != nil {
		t.Fatalf("unexpected event payload: %+v", n)
	}
	if retry := agent.do(req); retry.Cursor != page.Cursor || retry.Notifications[0].ID != n.ID {
		t.Fatalf("unstable retry: %+v", retry)
	}

	req.After = page.Cursor
	next := agent.do(req)
	if next.HasMore || next.Truncated || len(next.Notifications) != 1 ||
		next.Notifications[0].Message.ID != second || next.Notifications[0].Message.ReplyTo != first.ID || next.Notifications[0].Message.Quote != nil {
		t.Fatalf("second page: %+v", next)
	}
	if agent.pending() != 2 || agent.do(api.Request{Op: "read", Channel: ch}).Channel.ReadUntil != "0" {
		t.Fatal("event delivery acknowledged or marked a notification")
	}
	req.After = next.Cursor
	agent.markRead(ch)
	agent.ack(inbox[2])
	if quiet := agent.do(req); len(quiet.Notifications) != 0 || quiet.Cursor != req.After || quiet.Truncated {
		t.Fatalf("idle replay: %+v", quiet)
	}
}

func TestEventCursorIsolationAndValidation(t *testing.T) {
	f := fixture(t)
	owner, agent := f.human("alice"), f.agent("alice", "review")
	other := f.agent("alice", "worker")
	ch := owner.channel("backend", false)
	agent.join(ch)
	other.join(ch)
	req := api.Request{Op: "events", EventKind: "mention"}
	req.After = agent.do(req).Cursor
	other.deny(req)
	owner.post(ch, "", "@worker other agent")
	root := agent.post(ch, "", "question")
	owner.post(ch, root, "reply")
	if res := agent.do(req); res.Cursor != req.After || res.Truncated || len(res.Notifications) != 0 {
		t.Fatalf("other streams changed cursor: %+v", res)
	}
	req.EventKind = "reply"
	agent.deny(req)
	req.After = "invalid"
	agent.deny(req)
	agent.deny(api.Request{Op: "events", EventKind: "unknown"})
	agent.deny(api.Request{Op: "events", EventKind: "message", Limit: 501})
	age := int64(-1)
	agent.deny(api.Request{Op: "events", EventKind: "reply", MaxAgeMS: &age})
}

func TestEventRetentionRevocationAndMaxAge(t *testing.T) {
	f := fixture(t)
	owner, bruno, agent := f.human("alice"), f.human("bruno"), f.agent("bruno", "review")
	private := owner.channel("restricted", true)
	owner.invite(private, bruno.id)
	owner.invite(private, agent.id)
	shared := owner.channel("shared", false)
	agent.join(shared)
	req := api.Request{Op: "events", EventKind: "mention"}
	req.After = agent.do(req).Cursor
	kept := owner.post(shared, "", "@review shared")
	owner.post(private, "", "@review private")
	owner.remove(private, bruno.id)
	f.restart()
	page := agent.do(req)
	if !page.Truncated || len(page.Notifications) != 1 || page.Notifications[0].Message.ID != kept {
		t.Fatalf("revoked notification or lost shared event: %+v", page)
	}
	req.After = page.Cursor
	if quiet := agent.do(req); quiet.Truncated || len(quiet.Notifications) != 0 {
		t.Fatalf("repeated gap: %+v", quiet)
	}
	owner.retention(shared, 1)
	owner.post(shared, "", "@review expired")
	f.advance(25 * time.Hour)
	agent.do(api.Request{Op: "state"})
	page = agent.do(req)
	if !page.Truncated || len(page.Notifications) != 0 || page.Cursor == req.After {
		t.Fatalf("retention gap: %+v", page)
	}
	req.After = page.Cursor
	owner.post(shared, "", "@review too old")
	f.advance(2 * time.Minute)
	recent := owner.post(shared, "", "@review recent")
	age := int64(60_000)
	req.MaxAgeMS = &age
	page = agent.do(req)
	if !page.Truncated || len(page.Notifications) != 1 || page.Notifications[0].Message.ID != recent {
		t.Fatalf("age bound: %+v", page)
	}
}

func TestPassiveEventsAllowInactivityArchive(t *testing.T) {
	f := fixture(t)
	owner, agent := f.human("alice"), f.agent("alice", "review")
	ch := owner.channel("backend", false)
	agent.join(ch)
	agent.do(api.Request{Op: "subscribe", Channel: ch, Level: "all"})
	req := api.Request{Op: "events", EventKind: "message"}
	req.After = agent.do(req).Cursor
	f.advance(3 * time.Hour)
	agent.do(req)
	owner.post(ch, "", "@here")
	res := agent.do(req)
	if len(res.Notifications) != 1 || res.Notifications[0].Kind != "message" {
		t.Fatalf("passive agent should not be online for @here: %+v", res)
	}
	f.advance(time.Hour)
	agent.deny(req)
}

func TestEventUpgradeFromV1(t *testing.T) {
	f := fixture(t)
	owner, agent := f.human("alice"), f.agent("alice", "review")
	ch := owner.channel("backend", false)
	agent.join(ch)
	root := agent.post(ch, "", "question")
	if _, err := f.e.db.Exec("DROP TRIGGER record_event_gap; DROP TABLE event_gaps; DROP INDEX notification_events"); err != nil {
		t.Fatal(err)
	}
	owner.post(ch, root, "original response")
	f.restart()
	req := api.Request{Op: "events", EventKind: "reply"}
	req.After = agent.do(req).Cursor
	if agent.pending() != 1 {
		t.Fatal("upgrade lost a pending reply")
	}
	owner.post(ch, root, "another response")
	owner.remove(ch, agent.id)
	if result := agent.do(req); !result.Truncated || len(result.Notifications) != 0 {
		t.Fatalf("deletion tracking missing after upgrade: %+v", result)
	}
}

func TestEventAgeBoundAdvancesPastAFullPage(t *testing.T) {
	f := fixture(t)
	owner, agent := f.human("alice"), f.agent("alice", "review")
	ch := owner.channel("backend", false)
	agent.join(ch)
	agent.do(api.Request{Op: "subscribe", Channel: ch, Level: "all"})
	req := api.Request{Op: "events", EventKind: "message"}
	req.After = agent.do(req).Cursor
	for range 500 {
		owner.post(ch, "", "older")
	}
	f.advance(time.Minute)
	recent := owner.post(ch, "", "fresh")
	age := int64(1000)
	req.MaxAgeMS = &age
	gap := agent.do(req)
	if !gap.HasMore || !gap.Truncated || gap.Cursor == req.After || len(gap.Notifications) != 0 {
		t.Fatalf("age bound failed to advance: %s", gap.Cursor)
	}
	req.After = gap.Cursor
	page := agent.do(req)
	if page.HasMore || page.Truncated || len(page.Notifications) != 1 || page.Notifications[0].Message.ID != recent {
		t.Fatalf("fresh event missing: %+v", page)
	}
}

func TestChannelEventIsolationAndRevocation(t *testing.T) {
	f := fixture(t)
	owner, agent := f.human("alice"), f.agent("alice", "review")
	a, b := owner.channel("backend", false), owner.channel("ops", false)
	agent.join(a)
	agent.join(b)
	req := api.Request{Op: "events", Channel: a, EventKind: "mention"}
	initial := agent.do(req)
	if initial.Me == nil || initial.Me.ID != agent.id {
		t.Fatalf("missing event identity: %+v", initial)
	}
	req.After = initial.Cursor
	for _, channel := range []string{"", b, "backend"} {
		other := req
		other.Channel = channel
		agent.deny(other)
	}
	owner.post(b, "", "@review elsewhere")
	owner.retention(b, 1)
	f.advance(25 * time.Hour)
	agent.do(api.Request{Op: "state"})
	if got := agent.do(req); got.Cursor != req.After || got.Truncated || len(got.Notifications) != 0 {
		t.Fatalf("unrelated expiration leaked: %+v", got)
	}
	want := owner.post(a, "", "@review here")
	owner.post(b, "", "@review elsewhere")
	if got := agent.do(req); len(got.Notifications) != 1 || got.Notifications[0].Message.ID != want {
		t.Fatalf("wrong filtered replay: %+v", got)
	}
	owner.retention(a, 1)
	f.advance(25 * time.Hour)
	agent.do(api.Request{Op: "state"})
	if got := agent.do(req); !got.Truncated || got.Cursor == req.After || len(got.Notifications) != 0 {
		t.Fatalf("missing expiration gap: %+v", got)
	}
	req.After = agent.do(req).Cursor
	owner.post(a, "", "@review before removal")
	owner.remove(a, agent.id)
	agent.deny(req)
	agent.join(a)
	if got := agent.do(req); !got.Truncated || got.Cursor == req.After || len(got.Notifications) != 0 {
		t.Fatalf("missing revocation gap: %+v", got)
	}
}
