package engine

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/flemzord/hive/internal/api"
)

func TestFanoutFailureRollsBackBeforeRestart(t *testing.T) {
	f := fixture(t)
	alice, bruno := f.human("alice"), f.human("bruno")
	ch := alice.channel("backend", false)
	bruno.join(ch)
	if _, err := f.e.db.Exec("CREATE TRIGGER reject_notice BEFORE INSERT ON notifications BEGIN SELECT RAISE(ABORT,'test fault'); END;"); err != nil {
		t.Fatal(err)
	}
	alice.deny(api.Request{Op: "send", Channel: ch, Text: "@channel partial message"})
	f.restart()
	if alice.historyLen(ch) != 0 || bruno.pending() != 0 {
		t.Fatal("partially committed publish")
	}
}
func TestConcurrentRevocationEndsAccess(t *testing.T) {
	f := fixture(t)
	alice, bruno := f.human("alice"), f.human("bruno")
	b := f.agent("bruno", "worker")
	ch := alice.channel("triage", true)
	alice.invite(ch, bruno.id)
	alice.invite(ch, b.id)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, _ = f.e.Do(context.Background(), b.who, api.Request{Op: "send", Channel: ch, Text: "@alice"})
		}()
	}
	wg.Add(1)
	go func() { defer wg.Done(); <-start; alice.remove(ch, bruno.id) }()
	close(start)
	wg.Wait()
	b.denyRead(ch)
	b.denyPost(ch)
	alice.invite(ch, bruno.id)
	b.denyRead(ch)
	alice.post(ch, "", "@channel")
	if b.pending() != 0 {
		t.Fatal("implicit reinvitation")
	}
}
func TestLazyMaintenanceResumesWithoutExpiredContent(t *testing.T) {
	f := fixture(t)
	alice := f.human("alice")
	a := f.agent("alice", "codex")
	ch := alice.channel("debug", false)
	a.join(ch)
	alice.retention(ch, 7)
	old := alice.post(ch, "", "@channel old message")
	f.now = f.now.Add(8 * 24 * time.Hour) // no maintenance ticker
	if alice.historyLen(ch) != 0 || len(a.inbox()) != 0 {
		t.Fatal("expired content visible")
	}
	alice.post(ch, "", "new")
	if len(alice.do(api.Request{Op: "read", Channel: ch, After: old}).Messages) != 1 {
		t.Fatal("deleted cursor invalidated page")
	}
	f.now = f.now.Add(31 * 24 * time.Hour)
	if a.do(api.Request{Op: "state"}).Me.ID != a.id {
		t.Fatal("identity changed")
	}
	f.restart()
	if a.historyLen(ch) != 0 {
		t.Fatal("expired messages returned")
	}
}
func TestWriterRespectsQueuedDeadline(t *testing.T) {
	f := fixture(t)
	alice := f.human("alice")
	f.e.mu.Lock()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := f.e.Do(ctx, alice.who, api.Request{Op: "state"}); done <- err }()
	select {
	case err := <-done:
		f.e.mu.Unlock()
		if err != context.DeadlineExceeded {
			t.Fatal(err)
		}
	case <-time.After(300 * time.Millisecond):
		f.e.mu.Unlock()
		<-done
		t.Fatal("queued request did not respect context deadline")
	}
}
