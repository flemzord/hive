package engine

import (
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/flemzord/hive/internal/api"
)

func expectLabelError(t *testing.T, p participant, r api.Request, code string) {
	t.Helper()
	_, err := p.e.Do(t.Context(), p.who, r)
	var e *api.Error
	if !errors.As(err, &e) || e.Code != code {
		t.Fatalf("%+v as %s: got %v, want %s", r, p.id, err, code)
	}
}

func TestLabelValidationAndRollback(t *testing.T) {
	f := fixture(t)
	alice := f.human("alice")
	ch := alice.channel("support", false)
	for _, pair := range [][2]string{
		{"", "bug"}, {"Bad", "bug"}, {"_area", "backend"}, {"hive.state", "open"},
		{strings.Repeat("x", 65), "ok"}, {"type", ""}, {"type", "  "},
		{"type", "a\nb"}, {"type", "\xff"}, {"type", strings.Repeat("é", 129)},
	} {
		expectLabelError(t, alice, api.Request{Op: "send", Channel: ch, Text: "invalid", Labels: map[string]string{pair[0]: pair[1]}}, "invalid")
	}
	if alice.historyLen(ch) != 0 {
		t.Fatal("invalid labels left messages behind")
	}
	labels := map[string]string{strings.Repeat("x", 64): strings.Repeat("é", 128)}
	for i := range 15 {
		labels["k-"+strconv.Itoa(i)] = "ok"
	}
	root := alice.do(api.Request{Op: "send", Channel: ch, Text: "valid", Labels: maps.Clone(labels)}).Message
	if !maps.Equal(root.Labels, labels) {
		t.Fatalf("send lost labels: %+v", root)
	}
	patch := api.Request{Op: "label", Channel: ch, Message: root.ID, Labels: map[string]string{"extra": "new", "k-0": "changed"}}
	expectLabelError(t, alice, patch, "invalid")
	patch.Unset = []string{"k-0"}
	expectLabelError(t, alice, patch, "invalid")
	patch.Unset = []string{"k-1"}
	patch.IfLabels = map[string]string{"k-0": "stale"}
	expectLabelError(t, alice, patch, "label_conflict")
	got := alice.do(api.Request{Op: "read", Channel: ch}).Messages[0]
	if !maps.Equal(got.Labels, labels) {
		t.Fatalf("partial update: %+v", got.Labels)
	}
	patch.IfLabels["k-0"] = "ok"
	updated := alice.do(patch).Message
	delete(labels, "k-1")
	maps.Copy(labels, patch.Labels)
	if !maps.Equal(updated.Labels, labels) {
		t.Fatalf("unexpected replacement: %+v", updated.Labels)
	}
	for _, filter := range []string{"", "type=", "invalid key", "=value"} {
		expectLabelError(t, alice, api.Request{Op: "read", Channel: ch, LabelFilters: []string{filter}}, "invalid")
	}
}

func TestLabelFiltersSelectMessagesBeforePagination(t *testing.T) {
	f := fixture(t)
	alice := f.human("alice")
	ch := alice.channel("triage", false)
	post := func(kind, area string) string {
		return alice.do(api.Request{Op: "send", Channel: ch, Text: "task", Labels: map[string]string{"type": kind, "area": area}}).Message.ID
	}
	bug := post("bug", "backend")
	frontend := post("bug", "frontend")
	reply := alice.post(ch, bug, "context")
	post("feature", "backend")
	task := post("task", "backend")
	alice.post(ch, "", "unlabeled")
	f.restart()
	read := api.Request{Op: "read", Channel: ch, LabelFilters: []string{"area=backend", "type=bug", "type=task"}}
	check := func(want ...string) {
		t.Helper()
		var ids []string
		for _, m := range alice.do(read).Messages {
			ids = append(ids, m.ID)
		}
		if !slices.Equal(ids, want) {
			t.Fatalf("request %+v: got %v, want %v", read, ids, want)
		}
	}
	check(bug, task)
	alice.do(api.Request{Op: "label", Channel: ch, Message: reply, Labels: map[string]string{"type": "bug", "area": "backend"}})
	check(bug, reply, task)
	read.Limit = 2
	check(reply, task)
	read.Before = task
	check(bug, reply)
	read.Before, read.After = "", bug
	check(reply, task)
	read.After = ""
	read.LabelFilters = []string{"area", "type=bug"}
	check(frontend, reply)
	read.LabelFilters = []string{"area=frontend"}
	check(frontend)
	alice.do(api.Request{Op: "label", Channel: ch, Message: bug, Labels: map[string]string{"area": "frontend"}})
	check(bug, frontend)
	read.LabelFilters = []string{"area=backend", "type=bug", "type=task"}
	check(reply, task)
}

func TestLabelPermissionsAndMessageScope(t *testing.T) {
	f := fixture(t)
	alice, bruno, admin := f.human("alice"), f.human("bruno"), f.human("root")
	agent := f.agent("bruno", "review")
	private, public := alice.channel("private", true), alice.channel("public", false)
	root := alice.post(private, "", "review")
	reply := alice.post(private, root, "reply")
	labels := map[string]string{"status": "open"}
	edit := api.Request{Op: "label", Channel: private, Message: root, Labels: labels}
	history := api.Request{Op: "label_history", Channel: private, Message: root}
	alice.invite(private, bruno.id)
	alice.invite(private, agent.id)
	agent.do(edit)
	if got := bruno.do(history).LabelHistory; len(got) != 1 || got[0].ActorID != agent.id {
		t.Fatalf("missing agent attribution: %+v", got)
	}
	alice.do(api.Request{Op: "send", Channel: private, ReplyTo: root, Text: "labeled reply", Labels: labels})
	for _, request := range []api.Request{edit, history} {
		request.Message = reply
		alice.do(request)
		request.Message, request.Channel = root, public
		alice.deny(request)
	}
	alice.remove(private, bruno.id)
	for _, p := range []participant{bruno, agent, admin} {
		for _, r := range []api.Request{edit, history, {Op: "read", Channel: private, LabelFilters: []string{"status"}}} {
			expectLabelError(t, p, r, "not_found")
		}
	}
	publicID := alice.post(public, "", "available")
	edit.Channel, edit.Message = public, publicID
	bruno.deny(edit)
	alice.do(edit)
	bruno.do(api.Request{Op: "label_history", Channel: public, Message: publicID})
	alice.do(api.Request{Op: "archive", Channel: public})
	edit.Unset, edit.Labels = []string{"status"}, nil
	alice.deny(edit)
}

func TestConditionalLabelsSerializeCompetingAgents(t *testing.T) {
	f := fixture(t)
	alice := f.human("alice")
	ch := alice.channel("bugs", false)
	root := alice.post(ch, "", "triage")
	a, b := f.agent("alice", "one"), f.agent("alice", "two")
	a.join(ch)
	b.join(ch)
	start := make(chan struct{})
	done := make(chan error, 2)
	for _, p := range []participant{a, b} {
		go func() {
			<-start
			_, err := f.e.Do(t.Context(), p.who, api.Request{Op: "label", Channel: ch, Message: root, Labels: map[string]string{"owner": p.id}, IfUnset: []string{"owner"}})
			done <- err
		}()
	}
	close(start)
	var successes int
	for range 2 {
		err := <-done
		var e *api.Error
		if err == nil {
			successes++
		} else if !errors.As(err, &e) || e.Code != "label_conflict" {
			t.Fatal(err)
		}
	}
	log := alice.do(api.Request{Op: "label_history", Channel: ch, Message: root}).LabelHistory
	if successes != 1 || len(log) != 1 || log[0].After != log[0].ActorID {
		t.Fatalf("successes=%d, history=%+v", successes, log)
	}
}

func TestLabelHistoryDoesNotChangeMessagingState(t *testing.T) {
	f := fixture(t)
	alice, bruno := f.human("alice"), f.human("bruno")
	ch := alice.channel("history", false)
	bruno.join(ch)
	bruno.do(api.Request{Op: "subscribe", Channel: ch, Level: "all"})
	msg := alice.do(api.Request{Op: "send", Channel: ch, Text: "hello", Metadata: json.RawMessage(`{"status":"original"}`), Labels: map[string]string{"status": "new"}}).Message
	bruno.markRead(ch)
	initial := bruno.inbox()
	edit := api.Request{Op: "label", Channel: ch, Message: msg.ID, Labels: map[string]string{"status": "@channel"}}
	alice.do(edit)
	alice.do(edit)
	bruno.do(api.Request{Op: "label", Channel: ch, Message: msg.ID, Unset: []string{"status"}})
	f.restart()
	history := api.Request{Op: "label_history", Channel: ch, Message: msg.ID}
	log := bruno.do(history).LabelHistory
	if len(log) != 3 || log[0].ActorID != bruno.id || log[0].Key != "status" ||
		log[0].Before != "@channel" || log[0].After != "" || log[1].Before != "new" ||
		log[2].Before != "" || log[2].After != "new" || log[2].CreatedAt == "" {
		t.Fatalf("unexpected history: %+v", log)
	}
	got := bruno.do(api.Request{Op: "read", Channel: ch})
	if got.Channel.Unread != 0 || got.Channel.ReadUntil != msg.ID || len(got.Messages) != 1 ||
		len(got.Messages[0].Labels) != 0 || string(got.Messages[0].Metadata) != string(msg.Metadata) {
		t.Fatalf("message or cursor changed: %+v", got)
	}
	if inbox := bruno.inbox(); len(initial) != 1 || len(inbox) != 1 || initial[0].ID != inbox[0].ID || alice.pending() != 0 {
		t.Fatalf("unexpected inbox: %+v", inbox)
	}
	for i := range 101 {
		edit.Labels["status"] = strconv.Itoa(i)
		alice.do(edit)
	}
	if log := alice.do(history).LabelHistory; len(log) != 100 || log[0].After != "100" || log[99].After != "1" {
		t.Fatal("history is not limited to the newest 100 changes")
	}
	var count int
	if err := f.e.db.QueryRow("SELECT COUNT(*) FROM label_history WHERE root=?", msg.ID).Scan(&count); err != nil || count != 100 {
		t.Fatalf("unexpected retained history size: %d (%v)", count, err)
	}
}

func TestRetentionExpiresOnlyOriginalLabels(t *testing.T) {
	f := fixture(t)
	alice := f.human("alice")
	ch := alice.channel("temporary", false)
	alice.retention(ch, 1)
	root := alice.post(ch, "", "expired root")
	alice.do(api.Request{Op: "label", Channel: ch, Message: root, Labels: map[string]string{"status": "open"}})
	f.advance(12 * time.Hour)
	next := alice.post(ch, root, "surviving reply")
	reply := alice.do(api.Request{Op: "send", Channel: ch, ReplyTo: root, Text: "another reply", Labels: map[string]string{"status": "open"}}).Message.ID
	f.advance(13 * time.Hour)
	f.restart()
	read := api.Request{Op: "read", Channel: ch, LabelFilters: []string{"status=open"}}
	page := alice.do(read).Messages
	if len(page) != 1 || page[0].ID != reply || page[0].ReplyTo != root || page[0].Quote != nil {
		t.Fatalf("wrong surviving labels: %+v", page)
	}
	alice.deny(api.Request{Op: "label_history", Channel: ch, Message: root})
	if log := alice.do(api.Request{Op: "label_history", Channel: ch, Message: next}).LabelHistory; len(log) != 0 {
		t.Fatal("expired label history leaked to a reply")
	}
	f.advance(12 * time.Hour)
	if got := alice.do(read).Messages; len(got) != 0 {
		t.Fatalf("expired message survived: %+v", got)
	}
}

func TestLabelUpgradeFromV1(t *testing.T) {
	f := fixture(t)
	alice, agent := f.human("alice"), f.agent("alice", "review")
	ch := alice.channel("upgrade", false)
	agent.join(ch)
	root := alice.post(ch, "", "@review existing request")
	reply := agent.post(ch, root, "existing reply")
	if _, err := f.e.db.Exec("DROP TABLE thread_labels; DROP TABLE label_history"); err != nil {
		t.Fatal(err)
	}
	f.restart()
	agent.do(api.Request{Op: "label", Channel: ch, Message: root, Labels: map[string]string{"status": "open"}})
	page := alice.do(api.Request{Op: "read", Channel: ch}).Messages
	if len(page) != 2 || page[0].ID != root || page[0].Labels["status"] != "open" || page[1].ID != reply || page[1].ReplyTo != root || page[1].Quote == nil || agent.pending() != 1 {
		t.Fatalf("migration changed existing messages or inbox: %+v", page)
	}
}
