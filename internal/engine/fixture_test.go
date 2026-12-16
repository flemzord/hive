package engine

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/flemzord/hive/internal/api"
)

type world struct {
	t    *testing.T
	e    *Engine
	now  time.Time
	path string
}
type participant struct {
	*world
	who api.Identity
	id  string
}

func fixture(t *testing.T) *world {
	t.Helper()
	f := &world{t: t, now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), path: filepath.Join(t.TempDir(), "hive.sqlite")}
	f.restart()
	t.Cleanup(func() { f.e.Close() })
	return f
}
func (f *world) restart() {
	f.t.Helper()
	if f.e != nil {
		if err := f.e.Close(); err != nil {
			f.t.Fatal(err)
		}
	}
	var err error
	f.e, err = Open(f.path, Options{Now: func() time.Time { return f.now }, Admins: []string{"root"}})
	if err != nil {
		f.t.Fatal(err)
	}
}
func (f *world) advance(d time.Duration) {
	f.now = f.now.Add(d)
	if err := f.e.Maintain(context.Background()); err != nil {
		f.t.Fatal(err)
	}
}
func (f *world) agent(login, session string) participant {
	p := participant{world: f, who: api.Identity{Login: login, Session: api.Session{ID: session, Name: session, Tool: "codex"}}}
	p.id = p.do(api.Request{Op: "state"}).Me.ID
	return p
}
func (f *world) human(login string) participant { return f.agentIdentity(api.Identity{Login: login}) }
func (f *world) agentIdentity(id api.Identity) participant {
	p := participant{world: f, who: id}
	p.id = p.do(api.Request{Op: "state"}).Me.ID
	return p
}
func (p participant) do(r api.Request) api.Result {
	p.t.Helper()
	v, err := p.e.Do(context.Background(), p.who, r)
	if err != nil {
		p.t.Fatalf("%s as %s: %v", r.Op, p.id, err)
	}
	return v
}
func (p participant) deny(r api.Request) {
	p.t.Helper()
	_, err := p.e.Do(context.Background(), p.who, r)
	if err == nil {
		p.t.Fatalf("%s as %s unexpectedly allowed", r.Op, p.id)
	}
}
func (p participant) channel(name string, private bool) string {
	return p.do(api.Request{Op: "create", Name: name, Private: private}).Channel.ID
}
func (p participant) join(c string)       { p.do(api.Request{Op: "join", Channel: c}) }
func (p participant) invite(c, id string) { p.do(api.Request{Op: "invite", Channel: c, Target: id}) }
func (p participant) remove(c, id string) { p.do(api.Request{Op: "remove", Channel: c, Target: id}) }
func (p participant) allowRead(c string)  { p.do(api.Request{Op: "read", Channel: c}) }
func (p participant) denyRead(c string)   { p.deny(api.Request{Op: "read", Channel: c}) }
func (p participant) denyPost(c string) {
	p.deny(api.Request{Op: "send", Channel: c, Text: "forbidden"})
}
func (p participant) post(c, parent, body string) string {
	return p.do(api.Request{Op: "send", Channel: c, ReplyTo: parent, Text: body}).Message.ID
}
func (p participant) inbox() []api.Notification { return p.do(api.Request{Op: "inbox"}).Notifications }
func (p participant) pending() int              { return len(p.inbox()) }
func (p participant) ack(n api.Notification)    { p.do(api.Request{Op: "ack", Notification: n.ID}) }
func (p participant) markRead(c string) {
	m := p.do(api.Request{Op: "read", Channel: c}).Messages
	p.do(api.Request{Op: "mark", Channel: c, Message: m[len(m)-1].ID})
}
func (p participant) retention(c string, d int) {
	p.do(api.Request{Op: "retention", Channel: c, RetentionDays: &d})
}
func (p participant) historyLen(c string) int {
	return len(p.do(api.Request{Op: "read", Channel: c}).Messages)
}
