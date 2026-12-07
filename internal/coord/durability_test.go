package coord

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/formancehq/slack-agent/internal/storage"
)

func TestCommittedEntrySurvivesProcessExitBeforeWake(t *testing.T) {
	const env = "COORD_TEST_EXIT_BEFORE_WAKE_DATABASE"
	const thread = "fixture-thread"
	const key = "publication-key"
	actor := Actor{PersonID: "alice", AgentID: "agent", GrantID: "grant"}
	publication := Publication{Kind: "hypothesis", Body: "fixture hypothesis"}
	if path := os.Getenv(env); path != "" {
		db, err := storage.Open(path, false)
		if err != nil {
			t.Fatal(err)
		}
		store := &Store{DB: db}
		// With the dispatcher lock held, the child stops at Wake after committing.
		store.wakeMu.Lock()
		defer store.wakeMu.Unlock()
		if _, err := store.Publish(t.Context(), actor, thread, publication, key); err != nil {
			t.Fatal(err)
		}
		t.Fatal("mutation returned before its wakeup")
	}

	path := filepath.Join(t.TempDir(), "coord.sqlite")
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	db, err := storage.Open(path, true)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	schema, err := os.ReadFile("../../cmd/coord-server/migrations/001_initial_sqlite.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, string(schema)); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO people VALUES('alice','issuer','subject','Alice');
		INSERT INTO agents VALUES('agent','alice','Agent');
		INSERT INTO spaces VALUES('space','Fixture');
		INSERT INTO memberships(space_id,person_id,can_read,can_write,can_manage_access) VALUES('space','alice',1,1,1);
		INSERT INTO grants VALUES('grant','alice','agent','space',1,1,x'01',9223372036854775807,NULL);
		INSERT INTO threads VALUES('fixture-thread','space','Fixture',0,0);
	`); err != nil {
		t.Fatal(err)
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, binary, "-test.run=^TestCommittedEntrySurvivesProcessExitBeforeWake$")
	cmd.Env = append(os.Environ(), env+"="+path)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()

	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	var committedID string
	for committedID == "" {
		select {
		case err := <-exited:
			t.Fatalf("child exited before the wakeup barrier: %v", err)
		case <-ctx.Done():
			t.Fatal("child did not commit the entry before timeout")
		case <-ticker.C:
			err := db.QueryRowContext(ctx, "SELECT entry_id FROM entries WHERE thread_id=?1", thread).Scan(&committedID)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				t.Fatal(err)
			}
		}
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if err := <-exited; err == nil {
		t.Fatal("child exited without a crash")
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = storage.Open(path, false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	restarted := &Store{DB: db}
	replayed, err := restarted.Publish(ctx, actor, thread, publication, key)
	if err != nil || replayed.ID != committedID {
		t.Fatalf("could not replay the committed publication: id=%q err=%v", replayed.ID, err)
	}
	history, err := restarted.Resume(ctx, actor, thread, 10, 0)
	if err != nil || len(history.Entries) != 1 || history.Entries[0].ID != committedID {
		t.Fatalf("expected exactly one committed entry after resuming: %+v, %v", history, err)
	}
}
