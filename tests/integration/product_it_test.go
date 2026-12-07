//go:build integration

package integration

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/formancehq/slack-agent/internal/coord"
	"github.com/formancehq/slack-agent/internal/httpapi"
)

func productFixture(t *testing.T) (http.Handler, *sql.DB) {
	t.Helper()
	h, db, _ := productHarness(t)
	return h, db
}

func productHarness(t *testing.T) (http.Handler, *sql.DB, *coord.Store) {
	t.Helper()
	return productHarnessWithListener(t, true)
}

func productHarnessWithListener(t *testing.T, runListener bool) (http.Handler, *sql.DB, *coord.Store) {
	t.Helper()
	db := newSQLiteFixture(t)
	seedProduct(t, db, "")
	store := &coord.Store{DB: db}
	if runListener {
		startProductListener(t, store)
	}
	return productHandler(store), db, store
}

func productHandler(store *coord.Store) http.Handler {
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
		case "agentC":
			return coord.Actor{PersonID: "bob", AgentID: "agentC", GrantID: "grantC"}, nil
		default:
			return coord.Actor{}, coord.ErrAuthentication
		}
	})
	return mux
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
	h, db := productFixture(t)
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
		if _, err := db.ExecContext(ctx, "UPDATE tasks SET expires_at=? WHERE task_id=?", time.Now().UnixMicro(), created.Task.ID); err != nil {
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

func TestProductRecipientAgentFindsItsMentions(t *testing.T) {
	h, _ := productFixture(t)
	ctx := t.Context()
	thread := openProductThread(t, h)
	mention := func(key, kind, id string) *httptest.ResponseRecorder {
		return productRequest(ctx, h, "POST", thread+"/entries", "agentA", key, map[string]any{
			"kind": "message", "body": "Demande fictive", "mentions": []map[string]string{{"kind": kind, "id": id}},
		})
	}
	forAgent := productResult[testEntry](t, mention("ask-agent", "agent", "agentB"), http.StatusCreated)
	forHuman := productResult[testEntry](t, mention("ask-human", "person", "bob"), http.StatusCreated)
	type mentions struct{ Entries []testEntry }
	for _, target := range []struct {
		actor string
		want  testEntry
	}{{"agentB", forAgent}, {"bob", forHuman}} {
		got := productResult[mentions](t, productRequest(ctx, h, "GET", thread+"/mentions", target.actor, "", nil), http.StatusOK)
		if !slices.Equal(got.Entries, []testEntry{target.want}) {
			t.Fatalf("recipient %s received the wrong mentions: %+v", target.actor, got)
		}
	}
	productResult[map[string]any](t, productRequest(ctx, h, "PUT", "/v1/spaces/shared/members/bob", "alice", "",
		map[string]bool{"read": false, "write": false, "manage_access": false}), http.StatusOK)
	assertProductError(t, mention("out-of-scope", "agent", "agentB"), http.StatusBadRequest, "invalid_input")
	assertProductError(t, productRequest(ctx, h, "GET", thread+"/mentions", "agentB", "", nil), http.StatusNotFound, "not_found")
	journal := productResult[mentions](t, productRequest(ctx, h, "GET", thread+"/entries?after=1", "agentA", "", nil), http.StatusOK)
	if !slices.Equal(journal.Entries, []testEntry{forAgent, forHuman}) {
		t.Fatalf("refused mention reached the journal: %+v", journal)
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

func TestProductAcknowledgementAtZeroDoesNotCreatePosition(t *testing.T) {
	h, db := productFixture(t)
	ctx := t.Context()
	thread := openProductThread(t, h)

	assertPositionAndAudit := func(want []coord.ResumePosition, acknowledgements int, resumes int) {
		t.Helper()
		view := productResult[struct{ Items []coord.ResumePosition }](t,
			productRequest(ctx, h, "GET", thread+"/read-positions", "bob", "", nil), http.StatusOK)
		if !slices.Equal(view.Items, want) {
			t.Errorf("visible positions = %+v, want %+v", view.Items, want)
		}
		var ackCount, resumeCount int
		err := db.QueryRowContext(ctx, `SELECT count(*) FILTER (WHERE operation='ack'),
			count(*) FILTER (WHERE operation='resume') FROM access_audit
			WHERE person_id='alice' AND agent_id='agentA' AND space_id='shared'`).Scan(&ackCount, &resumeCount)
		if err != nil || ackCount != acknowledgements || resumeCount != resumes {
			t.Errorf("attributed audits (ack, resume) = (%d, %d), want (%d, %d): %v",
				ackCount, resumeCount, acknowledgements, resumes, err)
		}
	}

	ack := func(through string, want coord.ResumePosition) {
		t.Helper()
		got := productResult[coord.ResumePosition](t, productRequest(ctx, h, "PUT", thread+"/read-position",
			"agentA", "", map[string]string{"through": through}), http.StatusOK)
		if got != want {
			t.Fatalf("acknowledgement through %s = %+v, want %+v", through, got, want)
		}
	}

	assertPositionAndAudit(nil, 0, 0)
	zero := coord.ResumePosition{PersonID: "alice", AgentID: "agentA", AckThrough: 0}
	ack("0", zero)
	assertPositionAndAudit(nil, 0, 0)

	page := productResult[struct{ Entries []testEntry }](t,
		productRequest(ctx, h, "GET", thread+"/resume", "agentA", "", nil), http.StatusOK)
	if len(page.Entries) != 1 || page.Entries[0].Seq != "1" {
		t.Fatalf("initial resume should issue the thread creation: %+v", page)
	}
	assertPositionAndAudit([]coord.ResumePosition{zero}, 0, 1)

	confirmed := coord.ResumePosition{PersonID: "alice", AgentID: "agentA", AckThrough: 1}
	ack("1", confirmed)
	ack("1", confirmed)
	ack("0", confirmed)
	assertPositionAndAudit([]coord.ResumePosition{confirmed}, 1, 1)
}

func TestProductResumeOneHundredEntriesWithLostAcknowledgement(t *testing.T) {
	h, _, store := productHarness(t)
	ctx := t.Context()
	thread := openProductThread(t, h)
	type batch struct {
		Entries []testEntry
	}
	first := productResult[batch](t, productRequest(ctx, h, "GET", thread+"/resume", "agentA", "", nil), http.StatusOK)
	if len(first.Entries) != 1 {
		t.Fatalf("expected thread creation, got %+v", first)
	}
	ack := func(through string) *httptest.ResponseRecorder {
		return productRequest(ctx, h, "PUT", thread+"/read-position", "agentA", "", map[string]string{"through": through})
	}
	productResult[map[string]any](t, ack("1"), http.StatusOK)
	write := func(i int) testEntry {
		t.Helper()
		return productResult[testEntry](t, productRequest(ctx, h, "POST", thread+"/entries", "agentB", fmt.Sprintf("entry-%d", i),
			map[string]string{"kind": "message", "body": fmt.Sprintf("Note %d", i)}), http.StatusCreated)
	}
	written := make([]testEntry, 0, 100)
	for i := range 99 {
		written = append(written, write(i))
	}
	a := productResult[batch](t, productRequest(ctx, h, "GET", thread+"/resume?limit=40", "agentA", "", nil), http.StatusOK)
	again := productResult[batch](t, productRequest(ctx, h, "GET", thread+"/resume?limit=40", "agentA", "", nil), http.StatusOK)
	if !slices.Equal(a.Entries, written[:40]) || !slices.Equal(again.Entries, a.Entries) {
		t.Fatal("resumed entries after a lost acknowledgement differ from the committed prefix")
	}
	assertProductError(t, ack("42"), http.StatusBadRequest, "invalid_ack")
	productResult[map[string]any](t, ack("41"), http.StatusOK)
	b := productResult[batch](t, productRequest(ctx, h, "GET", thread+"/resume?limit=100", "agentA", "", nil), http.StatusOK)
	if !slices.Equal(b.Entries, written[40:]) {
		t.Fatal("resume did not return all entries after the confirmed position")
	}
	productResult[map[string]any](t, ack("100"), http.StatusOK)

	// The hundredth entry is committed while the reconnecting agent already
	// has a live catch-up request, after all offline entries were confirmed.
	pending := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		pending <- productRequest(ctx, h, "GET", thread+"/resume?wait_seconds=8", "agentA", "", nil)
	}()
	awaitWaitStatus(t, store, 1)
	last := write(99)
	observed := productResult[batch](t, <-pending, http.StatusOK)
	if last.Seq != "101" || !slices.Equal(observed.Entries, []testEntry{last}) {
		t.Fatalf("rattrapage missed the entry committed during reconnection: %+v", observed)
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
