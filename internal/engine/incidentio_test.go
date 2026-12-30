package engine

import (
	"strings"
	"testing"

	"github.com/flemzord/hive/internal/api"
)

func TestIncidentIOBroadcast(t *testing.T) {
	f := fixture(t)
	owner := f.human("alice")
	ch := owner.channel("incidents", true)
	agent := f.agent("alice", "responder")
	owner.invite(ch, agent.id)
	q := api.Request{Op: "events", Channel: ch, EventKind: "label_match", LabelFilters: []string{"source=incidentio", "severity=critical"}}
	q.After = agent.do(q).Cursor
	if dest, err := f.e.IncidentIODestination(t.Context(), "incidents"); err != nil || dest != ch {
		t.Fatal(dest, err)
	}
	post := api.Request{Channel: ch, Text: "@alice @responder", Labels: map[string]string{"source": "incidentio", "severity": "critical"}}
	digest := strings.Repeat("a", 64)
	if ok, err := f.e.PublishIncidentIO(t.Context(), "msg_1", digest, post); !ok || err != nil {
		t.Fatal(ok, err)
	}
	f.restart()
	for _, pair := range [][2]string{{"msg_1", strings.Repeat("b", 64)}, {"msg_2", digest}} {
		if ok, err := f.e.PublishIncidentIO(t.Context(), pair[0], pair[1], post); ok || err != nil {
			t.Fatal(ok, err)
		}
	}
	if _, err := f.e.GitHubDestination(t.Context(), ch); err != nil {
		t.Fatal(err)
	}
	post.Labels["source"] = "github"
	if ok, err := f.e.PublishGitHub(t.Context(), "msg_1", digest, post); !ok || err != nil {
		t.Fatal(ok, err)
	}
	got := agent.do(q).Notifications
	messages := agent.do(api.Request{Op: "read", Channel: ch, LabelFilters: []string{"source=incidentio"}}).Messages
	if len(got) != 1 || len(messages) != 1 || got[0].Message.ID != messages[0].ID || messages[0].AuthorID != incidentioID || owner.pending() != 0 || agent.pending() != 0 {
		t.Fatal(got)
	}
	owner.deny(api.Request{Op: "invite", Channel: ch, Target: incidentioID})
	owner.deny(api.Request{Op: "label", Channel: ch, Message: got[0].Message.ID, Unset: []string{"severity"}})
	owner.deny(api.Request{Op: "send", Channel: ch, Text: "fake", Labels: map[string]string{"source": "incidentio"}})
	f.human("outsider").denyRead(ch)
}
