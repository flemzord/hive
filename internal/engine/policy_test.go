package engine

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/flemzord/hive/internal/api"
)

func TestQuoteAndDirectReplyNotifications(t *testing.T) {
	f := fixture(t)
	alice, bruno, cara := f.human("alice"), f.human("bruno"), f.human("cara")
	ch := alice.channel("incident", false)
	bruno.join(ch)
	cara.join(ch)
	preview := strings.Repeat("💡", 240)
	first := alice.post(ch, "", preview+"more")
	second := bruno.do(api.Request{Op: "send", Channel: ch, ReplyTo: first, Text: "second"}).Message
	if second.ReplyTo != first || second.Quote == nil || *second.Quote != (api.Quote{AuthorID: alice.id, Text: preview}) {
		t.Fatalf("bad preview: %+v", second)
	}
	cara.post(ch, first, "another response")
	last := cara.post(ch, second.ID, "third")
	f.restart()
	page := alice.do(api.Request{Op: "read", Channel: ch, Limit: 1}).Messages
	if len(page) != 1 || page[0].ID != last || page[0].ReplyTo != second.ID || page[0].Quote == nil || *page[0].Quote != (api.Quote{AuthorID: bruno.id, Text: "second"}) {
		t.Fatalf("bad quote of out-of-page reply: %+v", page)
	}
	if got := alice.inbox(); len(got) != 2 || got[0].Message.Quote == nil || *got[0].Message.Quote != *second.Quote {
		t.Fatalf("wrong original author inbox: %+v", got)
	}
	if got := bruno.inbox(); len(got) != 1 || got[0].Kind != "reply" || got[0].Message.ID != last {
		t.Fatalf("wrong reply author inbox: %+v", got)
	}
	alice.deny(api.Request{Op: "read", Channel: ch, ReplyTo: first})
}

func TestExpiryRemovesOnlyQuote(t *testing.T) {
	f := fixture(t)
	alice := f.human("alice")
	ch := alice.channel("debug", false)
	alice.retention(ch, 7)
	old := alice.post(ch, "", "old root")
	f.advance(4 * 24 * time.Hour)
	first := alice.post(ch, old, "first response")
	second := alice.post(ch, old, "second response")
	f.advance(4 * 24 * time.Hour)
	page := alice.do(api.Request{Op: "read", Channel: ch}).Messages
	if len(page) != 2 || page[0].ID != first || page[1].ID != second {
		t.Fatalf("surviving replies lost: %+v", page)
	}
	for _, m := range page {
		if m.ReplyTo != old || m.Quote != nil {
			t.Fatalf("expired target was retained or replaced: %+v", m)
		}
	}
	alice.deny(api.Request{Op: "send", Channel: ch, ReplyTo: old, Text: "expired"})
	alice.post(ch, first, "continue")
}
func TestRulesPaginationMetadataAndCursors(t *testing.T) {
	f := fixture(t)
	root, alice, bruno := f.human("root"), f.human("alice"), f.human("bruno")
	a := f.agent("alice", "one")
	ch := alice.channel("db", false)
	other := bruno.channel("infra", true)
	a.allowRead(ch)
	a.denyPost(ch)
	a.join(ch)
	bruno.join(ch)
	m := alice.do(api.Request{Op: "send", Channel: ch, Text: "**state**", Metadata: json.RawMessage(`{"ok":true}`)}).Message
	if m.AuthorID != alice.id || string(m.Metadata) != `{"ok":true}` {
		t.Fatal(m)
	}
	alien := bruno.post(other, "", "wrong conversation")
	a.deny(api.Request{Op: "send", ReplyTo: alien, Channel: ch, Text: "wrong root"})
	a.deny(api.Request{Op: "mark", Message: alien, Channel: ch})
	a.post(ch, m.ID, "reply")
	a.deny(api.Request{Op: "send", ReplyTo: "0", Channel: ch, Text: "zero"})
	a.deny(api.Request{Op: "send", Channel: ch, Text: "invalid", Metadata: json.RawMessage("[1]")})
	bruno.post(ch, "", "one")
	last := bruno.post(ch, "", "two")
	recent := alice.do(api.Request{Op: "read", Channel: ch, Limit: 2})
	if len(recent.Messages) != 2 || recent.Messages[1].ID != last || recent.Channel.Unread != 3 {
		t.Fatal(recent)
	}
	first := alice.do(api.Request{Op: "read", Channel: ch, Before: recent.Messages[0].ID, Limit: 2})
	if len(first.Messages) != 2 || string(first.Messages[0].Metadata) != `{"ok":true}` {
		t.Fatal(first)
	}
	alice.do(api.Request{Op: "mark", Channel: ch, Message: last})
	alice.do(api.Request{Op: "mark", Channel: ch, Message: m.ID})
	if v := alice.do(api.Request{Op: "read", Channel: ch}).Channel; v.Unread != 0 || v.ReadUntil != last {
		t.Fatal(v)
	}
	d := 1
	alice.deny(api.Request{Op: "retention", RetentionDays: &d})
	root.retention("", 1)
	alice.retention(ch, 0)
	f.advance(2 * 24 * time.Hour)
	if alice.historyLen(ch) != 4 || bruno.historyLen(other) != 0 {
		t.Fatal("global and override retention")
	}
	alice.do(api.Request{Op: "retention", Channel: ch})
	if alice.historyLen(ch) != 0 {
		t.Fatal("reset retention did not inherit")
	}
}
func TestRolesIdentityAndSubscription(t *testing.T) {
	f := fixture(t)
	alice, bruno := f.human("alice"), f.human("bruno")
	a, b := f.agent("alice", "shared"), f.agent("bruno", "shared")
	if a.id == b.id {
		t.Fatal("session id not scoped by owner")
	}
	ch := alice.channel("releases", true)
	alice.invite(ch, bruno.id)
	alice.invite(ch, b.id)
	alice.deny(api.Request{Op: "role", Channel: ch, Role: "admin", Target: b.id})
	bruno.deny(api.Request{Op: "archive", Channel: ch})
	alice.do(api.Request{Op: "role", Channel: ch, Role: "admin", Target: bruno.id})
	b.deny(api.Request{Op: "archive", Channel: ch})
	alice.deny(api.Request{Op: "rename", Name: "no", Target: b.id})
	alice.do(api.Request{Op: "rename", Name: "my session", Target: a.id})
	if a.do(api.Request{Op: "state"}).Me.Name != "my session" {
		t.Fatal("lost rename")
	}
	b.do(api.Request{Op: "subscribe", Channel: ch, Level: "none"})
	alice.post(ch, "", "@channel muted")
	if b.pending() != 0 || b.historyLen(ch) != 1 {
		t.Fatal("muted subscription leaked or hid history")
	}
	b.do(api.Request{Op: "subscribe", Channel: ch, Level: "mentions"})
	h := b.do(api.Request{Op: "state"}).Me.Handle
	alice.post(ch, "", "mail"+"@"+h)
	alice.post(ch, "", "@"+h+"2")
	alice.post(ch, "", "hello @"+h+".")
	if b.pending() != 1 {
		t.Fatal("incorrect mention boundaries", b.inbox())
	}
	b.do(api.Request{Op: "status", Status: "offline", Text: "away"})
	alice.post(ch, "", "@here")
	if b.pending() != 1 {
		t.Fatal("declared offline still got here")
	}
	bruno.do(api.Request{Op: "archive", Channel: ch})
	b.denyPost(ch)
	b.allowRead(ch)
	_, err := f.e.Do(context.Background(), api.Identity{Name: "alice"}, api.Request{Op: "state"})
	var typed *api.Error
	if !errors.As(err, &typed) || typed.Code != "unauthenticated" {
		t.Fatalf("unverified human: %v", err)
	}
}

func TestHiddenConversationNotDiscoverableByMutation(t *testing.T) {
	f := fixture(t)
	alice, bruno := f.human("alice"), f.human("bruno")
	c := alice.channel("triage", true)
	for _, op := range []string{"read", "send", "join", "subscribe", "invite"} {
		_, err := f.e.Do(context.Background(), bruno.who, api.Request{Op: op, Channel: c, Text: "probe"})
		var e *api.Error
		if !errors.As(err, &e) || e.Code != "not_found" {
			t.Errorf("%s disclosed existence: %v", op, err)
		}
	}
}

func TestVerifiedIdentityOutlivesDisplayAndHandleChanges(t *testing.T) {
	f := fixture(t)
	a := f.agentIdentity(api.Identity{Login: "ts:123", Handle: "alice", Name: "Alice Doe"})
	me := a.do(api.Request{Op: "state"}).Me
	if me.Handle != "alice" {
		t.Fatalf("expected trusted handle suggestion, got %q", me.Handle)
	}
	resumed := f.agentIdentity(api.Identity{Login: "ts:123", Handle: "alice2", Name: "Alice"})
	stranger := f.agentIdentity(api.Identity{Login: "ts:124", Handle: "alice", Name: "Alice Doe"})
	if resumed.id != a.id || stranger.id == a.id || stranger.do(api.Request{Op: "state"}).Me.Handle == "alice" {
		t.Fatal("display identity confused with authority")
	}
}

func TestMetadataMustBeUTF8BeforeFanout(t *testing.T) {
	f := fixture(t)
	alice, bruno := f.human("alice"), f.human("bruno")
	ch := alice.channel("reports", false)
	bruno.join(ch)
	_, err := f.e.Do(t.Context(), alice.who, api.Request{
		Op: "send", Channel: ch, Text: "@bruno status",
		Metadata: json.RawMessage("{\"summary\":\"\xff\"}"),
	})
	var e *api.Error
	if !errors.As(err, &e) || e.Code != "invalid" {
		t.Fatalf("expected invalid metadata, got %v", err)
	}
	if alice.historyLen(ch) != 0 || bruno.pending() != 0 {
		t.Fatal("invalid metadata reached history or inbox")
	}
}

func TestHumanReadSyncScopesAndBacklog(t *testing.T) {
	f := fixture(t)
	alice, bob, agent := f.human("alice"), f.human("bob"), f.agent("alice", "review")
	team, other := alice.channel("team", false), alice.channel("other", false)
	bob.join(team)
	bob.join(other)
	agent.join(team)
	var unrelated string
	for i := 0; i < 101; i++ {
		unrelated = bob.post(other, "", "@alice backlog")
	}
	first := bob.post(team, "", "@alice @review root")
	reply := bob.post(team, first, "@alice reply")
	next := bob.post(team, "", "@alice new")
	seen := api.Request{Op: "seen", Channel: team, Message: first, MessageIDs: []string{first, unrelated}}
	agent.deny(seen)
	alice.do(seen)
	alice.do(seen)
	pending := func() []api.Notification { return alice.do(api.Request{Op: "inbox", Limit: 500}).Notifications }
	if p := pending(); len(p) != 103 || p[100].Message.ID != unrelated || p[101].Message.ID != reply {
		t.Fatal("visible messages must be scoped to the current channel")
	}
	all := api.Request{Op: "mark_all", Channel: team, Message: reply}
	agent.deny(all)
	alice.do(all)
	if p := pending(); len(p) != 102 || p[101].Message.ID != next || agent.pending() != 1 {
		t.Fatal("acknowledged another channel, newer message or agent")
	}
	alice.deny(api.Request{Op: "mark_all", Channel: team, Message: unrelated})
	alice.deny(api.Request{Op: "seen", Channel: team, Message: next, MessageIDs: []string{"invalid"}})
	alice.deny(api.Request{Op: "seen", Channel: team, MessageIDs: make([]string, 501)})
	if ch := alice.do(api.Request{Op: "read", Channel: team}).Channel; ch.ReadUntil != reply || ch.Unread != 1 {
		t.Fatal(ch)
	}
}
