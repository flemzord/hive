// Package engine owns Hive's SQLite schema and its authorization boundary.
package engine

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/flemzord/hive/internal/api"
	_ "modernc.org/sqlite"
)

//go:embed schema.sql
var schema string

//go:embed events.sql
var eventSchema string

//go:embed labels.sql
var labelSchema string

//go:embed activity.sql
var activitySchema string

const DefaultArchiveAfter = 4 * time.Hour

type Options struct {
	Admins                  []string
	ArchiveAfter, OnlineFor time.Duration
	Now                     func() time.Time
}

type Engine struct {
	db   *sql.DB
	opts Options
	// The transaction and the presence map share a serialization point: disconnect,
	// membership revocation and fanout can never see a partially updated roster.
	mu        gate
	live      map[string]int
	listeners map[streamScope]int
	next      time.Time
}

// A gate guards both the transaction and live presence while allowing requests
// waiting behind another SQLite operation to honor their own deadlines.
type gate chan struct{}

func (g gate) Lock()   { g <- struct{}{} }
func (g gate) Unlock() { <-g }
func (g gate) enter(ctx context.Context) error {
	select {
	case g <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func Open(path string, opts Options) (*Engine, error) {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.OnlineFor == 0 {
		opts.OnlineFor = 5 * time.Minute
	}
	if opts.ArchiveAfter == 0 {
		opts.ArchiveAfter = DefaultArchiveAfter
	}
	if opts.OnlineFor < 0 || opts.ArchiveAfter < 0 {
		return nil, errors.New("negative presence duration")
	}
	if path == "" {
		return nil, errors.New("empty database path")
	}
	if path != ":memory:" {
		abs, err := filepath.Abs(path)
		if err != nil {
			return nil, err
		}
		f, err := os.OpenFile(abs, os.O_CREATE|os.O_RDWR, 0600)
		if err != nil {
			return nil, err
		}
		if err = f.Close(); err != nil {
			return nil, err
		}
		uriPath := filepath.ToSlash(abs)
		if !strings.HasPrefix(uriPath, "/") {
			uriPath = "/" + uriPath
		}
		path = (&url.URL{Scheme: "file", Path: uriPath}).String()
	}
	db, err := sql.Open("sqlite", path+"?_foreign_keys=on&_busy_timeout=5000&_synchronous=FULL")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	ok := false
	defer func() {
		if !ok {
			db.Close()
		}
	}()

	tx, err := db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var version, id, n int
	for _, p := range []struct {
		q   string
		out *int
	}{{"PRAGMA user_version", &version}, {"PRAGMA application_id", &id}, {"SELECT COUNT(*) FROM sqlite_master WHERE name NOT LIKE 'sqlite_%'", &n}} {
		if err = tx.QueryRow(p.q).Scan(p.out); err != nil {
			return nil, err
		}
	}
	const appID = 0x48495645
	switch {
	case version == 0 && id == 0 && n == 0:
		if _, err = tx.Exec(schema); err != nil {
			return nil, err
		}
		if _, err = tx.Exec(fmt.Sprintf("PRAGMA application_id=%d; PRAGMA user_version=1", appID)); err != nil {
			return nil, err
		}
	case version != 1 || id != appID:
		return nil, errors.New("unrecognized Hive database or unsupported schema version")
	}
	// Apply additive schemas to both new and existing v1 databases.
	if _, err = tx.Exec(eventSchema + "\n" + labelSchema + "\n" + activitySchema); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	if _, err = db.Exec("PRAGMA journal_mode=WAL"); err != nil {
		return nil, err
	}
	ok = true
	return &Engine{db: db, opts: opts, mu: make(gate, 1), live: map[string]int{}, listeners: make(map[streamScope]int)}, nil
}

func (e *Engine) Close() error { e.mu.Lock(); defer e.mu.Unlock(); return e.db.Close() }

type command struct {
	*Engine
	ctx   context.Context
	tx    *sql.Tx
	now   time.Time
	actor person
	next  time.Time
}

func (c *command) exec(q string, args ...any) error {
	_, err := c.tx.ExecContext(c.ctx, q, args...)
	return err
}
func (c *command) row(q string, args ...any) *sql.Row { return c.tx.QueryRowContext(c.ctx, q, args...) }
func (c *command) rows(q string, args ...any) (*sql.Rows, error) {
	return c.tx.QueryContext(c.ctx, q, args...)
}
func (e *Engine) transaction(ctx context.Context, fn func(*command) error) error {
	tx, err := e.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	c := &command{Engine: e, ctx: ctx, tx: tx, now: e.opts.Now().UTC(), next: e.next}
	if err = fn(c); err != nil {
		return err
	}
	if err = tx.Commit(); err == nil {
		e.next = c.next
	}
	return err
}
func (e *Engine) isAdmin(login string) bool {
	for _, a := range e.opts.Admins {
		if strings.EqualFold(a, login) {
			return true
		}
	}
	return false
}

func (e *Engine) Maintain(ctx context.Context) error {
	if err := e.mu.enter(ctx); err != nil {
		return err
	}
	defer e.mu.Unlock()
	return e.transaction(ctx, (*command).maintain)
}
func (e *Engine) Connect(ctx context.Context, id api.Identity) (func(), error) {
	if err := e.mu.enter(ctx); err != nil {
		return nil, err
	}
	defer e.mu.Unlock()
	var actor person
	err := e.transaction(ctx, func(c *command) error {
		if err := c.maintainIfDue(); err != nil {
			return err
		}
		var err error
		actor, err = c.identify(id, true)
		return err
	})
	if err != nil {
		return nil, err
	}
	e.live[actor.id]++
	return sync.OnceFunc(func() {
		e.mu.Lock()
		defer e.mu.Unlock()
		e.live[actor.id]--
		if e.live[actor.id] == 0 {
			delete(e.live, actor.id)
		}
		// A long stream can be the agent's last activity. Start its grace period now.
		_, _ = e.db.Exec("UPDATE participants SET last_seen=? WHERE id=? AND archived=0", e.opts.Now().UnixMilli(), actor.id)
	}), nil
}

// An empty channel covers all eligible memberships. Stream counts are
// independent of interactive presence, last_seen and @here delivery.
type streamScope struct{ participant, channel, filters string }

// TrackStream registers a validated mention or label wait until its caller returns.
// Multiple transports may be waiting on the same agent and channel.
func (e *Engine) TrackStream(participant, channel string, filters []string) func() {
	// Control characters cannot occur in validated label filters.
	key := streamScope{participant, channel, strings.Join(canonicalFilters(filters), "\x00")}
	e.mu.Lock()
	e.listeners[key]++
	e.mu.Unlock()
	return sync.OnceFunc(func() {
		e.mu.Lock()
		defer e.mu.Unlock()
		e.listeners[key]--
		if e.listeners[key] == 0 {
			delete(e.listeners, key)
			// Cover the gap between long polls without making the agent online.
			_, _ = e.db.Exec(recordListening, participant, e.opts.Now().UnixMilli())
		}
	})
}
