package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/formancehq/slack-agent/internal/coord"
	"github.com/formancehq/slack-agent/internal/storage"
)

func TestAvailabilityRequiresSQLiteSchemaAndWakeups(t *testing.T) {
	db, err := storage.Open(filepath.Join(t.TempDir(), "coord.sqlite"), true)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := &coord.Store{DB: db}
	ready := new(atomic.Bool)
	ready.Store(true)
	check := func(status int, sqliteStatus, wakeups string) {
		t.Helper()
		w := httptest.NewRecorder()
		healthcheck(db, store, ready).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/_healthcheck", nil))
		var components map[string]string
		err := json.Unmarshal(w.Body.Bytes(), &components)
		if err != nil || w.Code != status || len(components) != 2 || components["sqlite"] != sqliteStatus || components["wakeups"] != wakeups {
			t.Fatalf("healthcheck: status %d, components %s (%v)", w.Code, w.Body, err)
		}
	}
	check(http.StatusServiceUnavailable, "unavailable", "unavailable")
	if err := migrate(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	check(http.StatusServiceUnavailable, "OK", "unavailable")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go store.Listen(ctx)
	until := time.Now().Add(time.Second)
	for listening, _ := store.WaitStatus(); !listening; listening, _ = store.WaitStatus() {
		if time.Now().After(until) {
			t.Fatal("wakeups did not start")
		}
		time.Sleep(time.Millisecond)
	}
	check(http.StatusOK, "OK", "OK")
	if _, err := db.ExecContext(t.Context(), "ALTER TABLE entries RENAME TO displaced_entries"); err != nil {
		t.Fatal(err)
	}
	check(http.StatusServiceUnavailable, "unavailable", "OK")
}
