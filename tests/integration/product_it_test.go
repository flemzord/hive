//go:build integration

package integration

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/formancehq/slack-agent/internal/coord"
	"github.com/formancehq/slack-agent/internal/httpapi"
	"github.com/jackc/pgx/v5/pgxpool"
)

func productFixture(t *testing.T) (http.Handler, *pgxpool.Pool) {
	t.Helper()
	h, pool, _ := productHarness(t)
	return h, pool
}

func productHarness(t *testing.T) (http.Handler, *pgxpool.Pool, *coord.Store) {
	t.Helper()
	return productHarnessWithListener(t, true)
}

func productHarnessWithListener(t *testing.T, runListener bool) (http.Handler, *pgxpool.Pool, *coord.Store) {
	t.Helper()
	dsn := os.Getenv("COORD_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set COORD_TEST_DATABASE_URL to use PostgreSQL")
	}
	ctx := t.Context()
	base, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(base.Close)
	schema := "coord_" + rand.Text()
	if _, err := base.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := base.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Error(err)
		}
	})
	conf, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	conf.ConnConfig.RuntimeParams["search_path"] = schema
	conf.ConnConfig.RuntimeParams["application_name"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, conf)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	migrations, err := filepath.Glob("../../cmd/coord-server/migrations/*.sql")
	if err != nil || len(migrations) == 0 {
		t.Fatalf("no migrations: %v", err)
	}
	for _, file := range migrations {
		sql, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, string(sql)); err != nil {
			t.Fatalf("%s: %v", file, err)
		}
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO people(person_id,issuer,subject,display_name) VALUES ('alice','test','a','Alice'),('bob','test','b','Bob');
		INSERT INTO agents(agent_id,person_id,display_name) VALUES ('agentA','alice','Agent A'),('agentB','bob','Agent B');
		INSERT INTO spaces(space_id,name) VALUES ('shared','Shared'),('hidden','Hidden');
		INSERT INTO memberships(space_id,person_id,can_read,can_write,can_manage_access) VALUES
		  ('shared','alice',true,true,true),('shared','bob',true,true,false),('hidden','alice',true,true,true);
		INSERT INTO grants(grant_id,person_id,agent_id,space_id,can_read,can_write,token_hash,expires_at) VALUES
		  ('grantA','alice','agentA','shared',true,true,decode(repeat('00',32),'hex'),clock_timestamp()+interval '1 hour'),
		  ('grantB','bob','agentB','shared',true,true,decode(repeat('01',32),'hex'),clock_timestamp()+interval '1 hour')
	`); err != nil {
		t.Fatal(err)
	}
	store := &coord.Store{Pool: pool}
	if runListener {
		startProductListener(t, store)
	}
	mux := http.NewServeMux()
	httpapi.RegisterProduct(mux, store, func(r *http.Request) (coord.Actor, error) {
		switch r.Header.Get("X-Fixture-Actor") {
		case "alice":
			return coord.Actor{PersonID: "alice"}, nil
		case "bob":
			return coord.Actor{PersonID: "bob"}, nil
		case "agentA":
			return coord.Actor{PersonID: "alice", AgentID: "agentA", GrantID: "grantA"}, nil
		case "agentB":
			return coord.Actor{PersonID: "bob", AgentID: "agentB", GrantID: "grantB"}, nil
		default:
			return coord.Actor{}, coord.ErrAuthentication
		}
	})
	return mux, pool, store
}

func startProductListener(t *testing.T, store *coord.Store) func() {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	stopped := make(chan struct{})
	go func() { defer close(stopped); store.Listen(ctx) }()
	stop := func() {
		cancel()
		<-stopped
	}
	t.Cleanup(stop)
	awaitWaitStatus(t, store, 0)
	return stop
}

func productRequest(ctx context.Context, h http.Handler, method, path, actor, key string, body any) *httptest.ResponseRecorder {
	var data []byte
	if body != nil {
		data, _ = json.Marshal(body)
	}
	r := httptest.NewRequestWithContext(ctx, method, path, bytes.NewReader(data))
	r.Header.Set("X-Fixture-Actor", actor)
	r.Header.Set("Idempotency-Key", key)
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func productResult[T any](t *testing.T, w *httptest.ResponseRecorder, status int) T {
	t.Helper()
	if w.Code != status {
		t.Fatalf("want HTTP %d, got %d: %s", status, w.Code, w.Body)
	}
	var result T
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	return result
}

func openProductThread(t *testing.T, h http.Handler) string {
	t.Helper()
	r := productResult[struct {
		Thread struct {
			ID string `json:"thread_id"`
		} `json:"thread"`
	}](t, productRequest(t.Context(), h, "POST", "/v1/spaces/shared/threads", "alice", "thread-1", map[string]string{"title": "Test thread"}), http.StatusCreated)
	return "/v1/threads/" + r.Thread.ID
}

type testEntry struct {
	ID  string `json:"entry_id"`
	Seq string `json:"seq"`
}

func TestProductIdempotentPublishAndTimeline(t *testing.T) {
	h, _ := productFixture(t)
	thread := openProductThread(t, h)
	post := func(key, body string) *httptest.ResponseRecorder {
		return productRequest(t.Context(), h, "POST", thread+"/entries", "agentA", key, map[string]string{"kind": "hypothesis", "body": body})
	}
	first := productResult[testEntry](t, post("publish", "Same hypothesis"), http.StatusCreated)
	again := productResult[testEntry](t, post("publish", "Same hypothesis"), http.StatusCreated)
	if first.ID == "" || again != first || first.Seq != "2" {
		t.Fatalf("unexpected replay %v %v", first, again)
	}
	productResult[map[string]any](t, post("publish", "Different hypothesis"), http.StatusConflict)
	productResult[testEntry](t, post("distinct", "Same hypothesis"), http.StatusCreated)
	export := productResult[struct{ Through, Text string }](t, productRequest(t.Context(), h, "GET", thread+"/timeline", "bob", "", nil), http.StatusOK)
	if export.Through != "3" || !bytes.Contains([]byte(export.Text), []byte("Agent A")) || bytes.Count([]byte(export.Text), []byte("Same hypothesis")) != 2 {
		t.Fatalf("unexpected export: %+v", export)
	}
}

func TestProductConcurrentClaimAndFencing(t *testing.T) {
	h, pool := productFixture(t)
	thread := openProductThread(t, h)
	first := productResult[testEntry](t, productRequest(t.Context(), h, "POST", thread+"/entries", "alice", "source", map[string]string{"kind": "hypothesis", "body": "Source"}), http.StatusCreated)
	const trials = 100
	ctx := t.Context()
	for i := range trials {
		created := productResult[struct {
			Task struct {
				ID string `json:"task_id"`
			} `json:"task"`
		}](t, productRequest(ctx, h, "POST", thread+"/tasks", "alice", fmt.Sprint("task-", i), map[string]string{"title": "Investigate", "source_entry_id": first.ID}), http.StatusCreated)
		task := thread + "/tasks/" + created.Task.ID
		start := make(chan struct{})
		var outs [2]*httptest.ResponseRecorder
		var wg sync.WaitGroup
		for i, actor := range []string{"agentA", "agentB"} {
			wg.Go(func() {
				<-start
				outs[i] = productRequest(ctx, h, "POST", task+"/claims", actor, "first", nil)
			})
		}
		close(start)
		wg.Wait()
		winner := "agentA"
		win, lose := outs[0], outs[1]
		if outs[1].Code == http.StatusOK {
			winner, win, lose = "agentB", outs[1], outs[0]
		}
		productResult[map[string]any](t, lose, http.StatusConflict)
		claim := productResult[struct{ Generation string }](t, win, http.StatusOK)
		if _, err := pool.Exec(ctx, "UPDATE tasks SET expires_at=clock_timestamp() WHERE task_id=$1", created.Task.ID); err != nil {
			t.Fatal(err)
		}
		assertProductError(t, productRequest(ctx, h, "POST", task+"/closure", winner, "old1", map[string]string{"generation": claim.Generation}), http.StatusConflict, "reservation_expired")
		assertProductError(t, productRequest(ctx, h, "POST", task+"/renewals", winner, "old-renewal", map[string]string{"generation": claim.Generation}), http.StatusConflict, "reservation_expired")
		reclaim := productResult[struct{ Generation string }](t, productRequest(ctx, h, "POST", task+"/claims", winner, "again", nil), http.StatusOK)
		if reclaim.Generation == claim.Generation {
			t.Fatal("reused reservation generation")
		}
		assertProductError(t, productRequest(ctx, h, "POST", task+"/closure", winner, "old2", map[string]string{"generation": claim.Generation}), http.StatusConflict, "reservation_lost")
		productResult[map[string]any](t, productRequest(ctx, h, "POST", task+"/closure", winner, "close", map[string]string{"generation": reclaim.Generation}), http.StatusOK)
		assertProductError(t, productRequest(ctx, h, "POST", task+"/renewals", winner, "closed", map[string]string{"generation": reclaim.Generation}), http.StatusConflict, "reservation_lost")
	}
}

func assertProductError(t *testing.T, response *httptest.ResponseRecorder, httpStatus int, code string) {
	t.Helper()
	got := productResult[struct {
		Error struct{ Code string }
	}](t, response, httpStatus)
	if got.Error.Code != code {
		t.Errorf("want %s, got %s", code, got.Error.Code)
	}
}

func TestProductMentionsAndResume(t *testing.T) {
	h, _ := productFixture(t)
	thread := openProductThread(t, h)
	ctx := t.Context()
	mention := productResult[testEntry](t, productRequest(ctx, h, "POST", thread+"/entries", "agentA", "ask",
		map[string]any{"kind": "message", "body": "What do you see?", "mentions": []any{map[string]string{"kind": "person", "id": "bob"}}}), http.StatusCreated)
	productResult[testEntry](t, productRequest(ctx, h, "POST", thread+"/entries", "bob", "reply",
		map[string]string{"kind": "message", "body": "Looks healthy", "reply_to": mention.ID}), http.StatusCreated)
	out := productResult[struct {
		Status string
		Entry  testEntry
	}](t, productRequest(ctx, h, "POST", thread+"/reply-waits", "agentA", "",
		map[string]string{"entry_id": mention.ID, "recipient_kind": "person", "recipient_id": "bob", "deadline_at": time.Now().Add(5 * time.Second).Format(time.RFC3339Nano)}), http.StatusOK)
	if out.Status != "reply" || out.Entry.Seq != "3" {
		t.Fatalf("unexpected wait result: %+v", out)
	}
	p := productResult[struct{ Entries []testEntry }](t, productRequest(ctx, h, "GET", thread+"/resume?limit=2", "agentA", "", nil), http.StatusOK)
	if len(p.Entries) != 2 || p.Entries[1].ID != mention.ID {
		t.Fatalf("unexpected initial batch %+v", p)
	}
	productResult[map[string]any](t, productRequest(ctx, h, "PUT", thread+"/read-position", "agentA", "", map[string]string{"through": "3"}), http.StatusBadRequest)
	productResult[map[string]any](t, productRequest(ctx, h, "PUT", thread+"/read-position", "agentA", "", map[string]string{"through": "2"}), http.StatusOK)
	q := productResult[struct{ Entries []testEntry }](t, productRequest(ctx, h, "GET", thread+"/resume", "agentA", "", nil), http.StatusOK)
	if len(q.Entries) != 1 || q.Entries[0] != out.Entry {
		t.Fatalf("unexpected resumed batch %+v", q)
	}
}

func TestProductClaimReplayCannotCrossThreads(t *testing.T) {
	h, _ := productFixture(t)
	ctx := t.Context()
	thread := openProductThread(t, h)
	source := productResult[testEntry](t, productRequest(ctx, h, "POST", thread+"/entries", "alice", "source", map[string]string{
		"kind": "hypothesis", "body": "Evidence from the first thread",
	}), http.StatusCreated)
	created := productResult[struct {
		Task struct {
			ID string `json:"task_id"`
		}
	}](t, productRequest(ctx, h, "POST", thread+"/tasks", "alice", "task", map[string]string{
		"title": "First task", "source_entry_id": source.ID,
	}), http.StatusCreated)
	other := productResult[struct {
		Thread struct {
			ID string `json:"thread_id"`
		}
	}](t, productRequest(ctx, h, "POST", "/v1/spaces/shared/threads", "alice", "other", map[string]string{"title": "Second thread"}), http.StatusCreated)
	suffix := "/tasks/" + created.Task.ID + "/claims"
	productResult[map[string]any](t, productRequest(ctx, h, "POST", thread+suffix, "agentA", "claim", nil), http.StatusOK)
	productResult[map[string]any](t, productRequest(ctx, h, "POST", "/v1/threads/"+other.Thread.ID+suffix, "agentA", "claim", nil), http.StatusNotFound)
}

func TestProductResumeOneHundredEntriesWithLostAcknowledgement(t *testing.T) {
	h, _ := productFixture(t)
	ctx := t.Context()
	thread := openProductThread(t, h)
	type batch struct {
		Entries []testEntry
	}
	first := productResult[batch](t, productRequest(ctx, h, "GET", thread+"/resume", "agentA", "", nil), http.StatusOK)
	if len(first.Entries) != 1 {
		t.Fatalf("expected thread creation, got %+v", first)
	}
	productResult[map[string]any](t, productRequest(ctx, h, "PUT", thread+"/read-position", "agentA", "", map[string]string{"through": "1"}), http.StatusOK)
	written := make([]testEntry, 0, 100)
	for i := range 100 {
		written = append(written, productResult[testEntry](t, productRequest(ctx, h, "POST", thread+"/entries", "agentB", fmt.Sprintf("entry-%d", i),
			map[string]string{"kind": "message", "body": fmt.Sprintf("Note %d", i)}), http.StatusCreated))
	}
	a := productResult[batch](t, productRequest(ctx, h, "GET", thread+"/resume?limit=40", "agentA", "", nil), http.StatusOK)
	again := productResult[batch](t, productRequest(ctx, h, "GET", thread+"/resume?limit=40", "agentA", "", nil), http.StatusOK)
	if !slices.Equal(a.Entries, written[:40]) || !slices.Equal(again.Entries, a.Entries) {
		t.Fatal("resumed entries after a lost acknowledgement differ from the committed prefix")
	}
	productResult[map[string]any](t, productRequest(ctx, h, "PUT", thread+"/read-position", "agentA", "", map[string]string{"through": "41"}), http.StatusOK)
	b := productResult[batch](t, productRequest(ctx, h, "GET", thread+"/resume?limit=100", "agentA", "", nil), http.StatusOK)
	if !slices.Equal(b.Entries, written[40:]) {
		t.Fatal("resume did not return all entries after the confirmed position")
	}
}

func awaitWaitStatus(t *testing.T, s *coord.Store, active int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for {
		if listening, authorized := s.WaitStatus(); listening && authorized == active {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("listener did not reach %d authorized waiters", active)
		case <-ticker.C:
		}
	}
}

func TestProductListenerWakesResumeAndRevokesReplyWait(t *testing.T) {
	h, _, s := productHarness(t)
	awaitWaitStatus(t, s, 0)
	ctx := t.Context()
	thread := openProductThread(t, h)
	type batch struct {
		Entries []testEntry
	}
	productResult[batch](t, productRequest(ctx, h, "GET", thread+"/resume", "agentA", "", nil), http.StatusOK)
	productResult[map[string]any](t, productRequest(ctx, h, "PUT", thread+"/read-position", "agentA", "", map[string]string{"through": "1"}), http.StatusOK)

	pending := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		pending <- productRequest(ctx, h, "GET", thread+"/resume?wait_seconds=8", "agentA", "", nil)
	}()
	awaitWaitStatus(t, s, 1)
	written := productResult[testEntry](t, productRequest(ctx, h, "POST", thread+"/entries", "agentB", "new", map[string]string{
		"kind": "message", "body": "Committed during the wait",
	}), http.StatusCreated)
	select {
	case w := <-pending:
		got := productResult[batch](t, w, http.StatusOK)
		if len(got.Entries) != 1 || got.Entries[0] != written {
			t.Fatalf("notification did not return the next durable entry: %+v", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("notification failed to wake the resume before its deadline")
	}
	awaitWaitStatus(t, s, 0)
	mention := productResult[testEntry](t, productRequest(ctx, h, "POST", thread+"/entries", "agentA", "question",
		map[string]any{"kind": "message", "body": "Ready?", "mentions": []any{map[string]string{"kind": "person", "id": "bob"}}}), http.StatusCreated)
	go func() {
		pending <- productRequest(ctx, h, "POST", thread+"/reply-waits", "agentA", "", map[string]string{
			"entry_id": mention.ID, "recipient_kind": "person", "recipient_id": "bob", "deadline_at": time.Now().Add(8 * time.Second).Format(time.RFC3339Nano),
		})
	}()
	awaitWaitStatus(t, s, 1)
	productResult[map[string]any](t, productRequest(ctx, h, "PUT", "/v1/spaces/shared/members/alice", "alice", "",
		map[string]bool{"read": false, "write": false, "manage_access": false}), http.StatusOK)
	productResult[testEntry](t, productRequest(ctx, h, "POST", thread+"/entries", "bob", "answer",
		map[string]string{"kind": "message", "body": "A late response", "reply_to": mention.ID}), http.StatusCreated)
	select {
	case w := <-pending:
		got := productResult[struct {
			Error struct{ Code string }
		}](t, w, http.StatusForbidden)
		if got.Error.Code != "access_revoked" || bytes.Contains(w.Body.Bytes(), []byte("A late response")) {
			t.Fatalf("wait did not fail closed: %s", w.Body)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("membership change did not wake the outstanding wait")
	}
}

func TestProductRejectsUnknownAndOversizedFieldsAndPages(t *testing.T) {
	h, _ := productFixture(t)
	ctx := t.Context()
	thread := openProductThread(t, h)
	productResult[map[string]any](t, productRequest(ctx, h, "POST", thread+"/entries", "alice", "extra",
		map[string]string{"kind": "message", "body": "A message", "author": "incorrect"}), http.StatusBadRequest)
	for _, length := range []int{16385, 65536} {
		productResult[map[string]any](t, productRequest(ctx, h, "POST", thread+"/entries", "alice", "large",
			map[string]string{"kind": "message", "body": strings.Repeat("x", length)}), http.StatusRequestEntityTooLarge)
	}
	productResult[map[string]any](t, productRequest(ctx, h, "POST", "/v1/spaces/shared/threads", "alice", "second", map[string]string{"title": "Second thread"}), http.StatusCreated)
	type threads struct {
		Items []struct {
			ID string `json:"thread_id"`
		}
		Next string
	}
	a := productResult[threads](t, productRequest(ctx, h, "GET", "/v1/spaces/shared/threads?limit=1", "alice", "", nil), http.StatusOK)
	if len(a.Items) != 1 || a.Next == "" {
		t.Fatalf("unexpected first page %+v", a)
	}
	b := productResult[threads](t, productRequest(ctx, h, "GET", "/v1/spaces/shared/threads?limit=1&cursor="+a.Next, "alice", "", nil), http.StatusOK)
	if len(b.Items) != 1 || b.Next != "" || b.Items[0].ID == a.Items[0].ID {
		t.Fatalf("unexpected second page %+v", b)
	}
	productResult[map[string]any](t, productRequest(ctx, h, "GET", "/v1/spaces/shared/threads?cursor="+a.Next+"&after="+a.Next, "alice", "", nil), http.StatusBadRequest)
}
