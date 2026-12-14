package engine

import (
	"testing"
	"time"

	"github.com/flemzord/hive/internal/api"
)

func agentPresence(t *testing.T, owner, agent participant) api.Participant {
	t.Helper()
	for _, p := range owner.do(api.Request{Op: "state"}).Participants {
		if p.ID == agent.id {
			return p
		}
	}
	t.Fatal("missing participant")
	return api.Participant{}
}

func TestInactivityResumeRespectsCurrentMembership(t *testing.T) {
	f := fixture(t)
	owner, agent := f.human("alice"), f.agent("alice", "writer")
	kept, revoked := owner.channel("kept", true), owner.channel("revoked", true)
	owner.invite(kept, agent.id)
	owner.invite(revoked, agent.id)
	agent.do(api.Request{Op: "subscribe", Channel: kept, Level: "mentions"})
	agent.do(api.Request{Op: "status", Status: "busy", Text: "old work"})
	root := owner.post(kept, "", "@writer before")
	agent.markRead(kept)
	before := agentPresence(t, owner, agent)
	f.advance(4*time.Hour - time.Millisecond)
	if agentPresence(t, owner, agent).Presence != "offline" {
		t.Fatal("archived too early")
	}
	f.advance(time.Millisecond)
	if agentPresence(t, owner, agent).Presence != "archived" {
		t.Fatal("not archived")
	}
	owner.remove(revoked, agent.id)
	owner.post(kept, "", "@writer during")
	f.restart()
	agent.deny(api.Request{Op: "events", EventKind: "mention"})
	if agentPresence(t, owner, agent).Presence != "archived" {
		t.Fatal("passive poll revived agent")
	}
	state := agent.do(api.Request{Op: "state"})
	if state.Me.ID != agent.id || state.Me.Handle != before.Handle || state.Me.Presence != "online" || state.Me.Status != "" || state.Me.Detail != "" {
		t.Fatal(state.Me)
	}
	if len(state.Notifications) != 1 || state.Notifications[0].Message.ID != root {
		t.Fatal(state.Notifications)
	}
	if len(state.Channels) != 1 || state.Channels[0].ID != kept || state.Channels[0].ReadUntil != root || state.Channels[0].Level != "mentions" {
		t.Fatal(state.Channels)
	}
	agent.denyRead(revoked)
	f.advance(4 * time.Hour)
	if agentPresence(t, owner, agent).Presence != "archived" {
		t.Fatal("archive deadline lost on resume")
	}
}

func TestManualArchiveCannotResume(t *testing.T) {
	f := fixture(t)
	owner, agent := f.human("alice"), f.agent("alice", "review")
	f.advance(4 * time.Hour)
	owner.do(api.Request{Op: "archive_agent", Target: agent.id})
	f.restart()
	agent.deny(api.Request{Op: "state"})
	if release, err := f.e.Connect(t.Context(), agent.who); err == nil {
		release()
		t.Fatal("manual archive bypassed")
	}
	if agentPresence(t, owner, agent).Presence != "archived" {
		t.Fatal("lost manual archive")
	}
}

func TestActiveWatchesProtectOfflineAgent(t *testing.T) {
	f := fixture(t)
	owner, agent := f.human("alice"), f.agent("alice", "review")
	ch := owner.channel("review", false)
	agent.join(ch)
	initial := agentPresence(t, owner, agent)
	stopMention := f.e.TrackStream(agent.id, ch, nil)
	stopLabels := f.e.TrackStream(agent.id, ch, []string{"status=ready"})
	f.advance(5 * time.Hour)
	stopMention()
	stopMention()
	f.advance(5 * time.Hour)
	p := agentPresence(t, owner, agent)
	if p.Presence != "offline" || p.LastSeen != initial.LastSeen {
		t.Fatal(p)
	}
	owner.post(ch, "", "@here")
	stopLabels()
	f.restart()
	f.advance(4*time.Hour - time.Millisecond)
	if agentPresence(t, owner, agent).Presence != "offline" {
		t.Fatal("grace period lost")
	}
	f.advance(time.Millisecond)
	if agentPresence(t, owner, agent).Presence != "archived" {
		t.Fatal("watch never expired")
	}
	if agent.pending() != 0 {
		t.Fatal("watch opted agent into @here")
	}
}
