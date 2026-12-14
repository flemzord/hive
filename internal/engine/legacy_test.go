package engine

import (
	"testing"

	"github.com/flemzord/hive/internal/api"
)

func TestLegacyDirectConversationsStayInaccessible(t *testing.T) {
	f := fixture(t)
	owner, author := f.human("alice"), f.human("bruno")
	agent, admin := f.agent("alice", "review"), f.human("root")
	req := api.Request{Op: "events", EventKind: "mention"}
	req.After = agent.do(req).Cursor

	// Reproduce the original v1 conversations table on an empty workspace.
	// The remaining tables and indexes keep their v1 shape.
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := f.e.db.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`DROP TABLE conversations;
 CREATE TABLE conversations (
    id TEXT PRIMARY KEY,
    kind TEXT NOT NULL CHECK (kind IN ('public','private','dm')),
    name TEXT NOT NULL,
    creator TEXT NOT NULL REFERENCES participants(id),
    dm_key TEXT UNIQUE,
    archived INTEGER NOT NULL DEFAULT 0,
    retention INTEGER CHECK (retention >= 0)
 );
 CREATE UNIQUE INDEX channel_names ON conversations(name COLLATE NOCASE) WHERE kind <> 'dm';`)
	for _, id := range []string{"d:pair", "d:group"} {
		exec("INSERT INTO conversations(id,kind,name,creator,dm_key) VALUES(?,'dm','legacy',?,?)", id, author.id, id)
		exec("INSERT INTO members(conversation,participant) VALUES(?,?),(?,?)", id, author.id, id, agent.id)
		if id == "d:group" {
			exec("INSERT INTO members(conversation,participant) VALUES(?,?)", id, admin.id)
		}
		exec("INSERT INTO messages(conversation,author,body,created) VALUES(?,?,'@review private',?)", id, author.id, f.now.UnixMilli())
		// Removing only the old notification kind would still expose mentions.
		reason := "dm"
		if id == "d:group" {
			reason = "mention"
		}
		exec("INSERT INTO notifications(participant,message,reason) SELECT ?,id,? FROM messages WHERE conversation=?", agent.id, reason, id)
	}
	f.restart()
	for _, p := range []participant{owner, author, agent, admin} {
		state := p.do(api.Request{Op: "state"})
		if len(state.Channels) != 0 || len(state.Notifications) != 0 || p.pending() != 0 {
			t.Fatal("legacy conversation or notification exposed")
		}
		for _, id := range []string{"d:pair", "d:group", "legacy"} {
			p.denyRead(id)
			p.denyPost(id)
			p.deny(api.Request{Op: "mark", Channel: id, Message: "1"})
			p.deny(api.Request{Op: "invite", Channel: id, Target: owner.id})
		}
	}
	agent.deny(api.Request{Op: "ack", Notification: "1"})
	agent.deny(api.Request{Op: "events", EventKind: "dm"})
	agent.deny(api.Request{Op: "dm"})
	if r := agent.do(req); r.Cursor != req.After || len(r.Notifications) > 0 || r.Truncated {
		t.Fatalf("legacy mention affected event delivery: %+v", r)
	}
	channel := author.channel("legacy", false)
	agent.join(channel)
	msg := author.post(channel, "", "@review public")
	f.restart()
	if r := agent.do(req); len(r.Notifications) != 1 || r.Notifications[0].Message.ID != msg || agent.pending() != 1 || agent.historyLen(channel) != 1 {
		t.Fatal("channel and legacy messages mixed")
	}
	var kept int
	if err := f.e.db.QueryRow("SELECT COUNT(*) FROM messages m JOIN conversations c ON m.conversation=c.id WHERE c.kind='dm'").Scan(&kept); err != nil || kept != 2 {
		t.Fatalf("legacy data was not preserved: %d %v", kept, err)
	}
}
