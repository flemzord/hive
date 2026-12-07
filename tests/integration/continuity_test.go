//go:build integration

package integration

import (
	"bytes"
	"context"
	"crypto/rand"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/formancehq/slack-agent/internal/coord"
	"github.com/formancehq/slack-agent/internal/httpapi"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestRestartReadsConfirmedTimeline(t *testing.T) {
	first, pool := productFixture(t)
	thread := openProductThread(t, first)
	expected := productResult[testEntry](t, productRequest(t.Context(), first, "POST", thread+"/entries",
		"agentA", "before-restart", map[string]string{"kind": "hypothesis", "body": "Restera disponible"}), http.StatusCreated)

	restarted := http.NewServeMux()
	httpapi.RegisterProduct(restarted, &coord.Store{Pool: pool}, func(*http.Request) (coord.Actor, error) {
		return coord.Actor{PersonID: "bob"}, nil
	})
	batch := productResult[struct {
		Entries []testEntry
	}](t, productRequest(t.Context(), restarted, "GET", thread+"/entries", "bob", "", nil), http.StatusOK)
	if len(batch.Entries) != 2 || batch.Entries[1] != expected {
		t.Fatalf("reopened service did not observe the original committed entry: %+v", batch)
	}
}

func TestBackupRestoresConfirmedTimeline(t *testing.T) {
	if os.Getenv("COORD_TEST_RESTORE") != "1" {
		t.Skip("set COORD_TEST_RESTORE=1 on a disposable PostgreSQL server")
	}
	first, pool := productFixture(t)
	ctx := t.Context()
	thread := openProductThread(t, first)
	expected := productResult[testEntry](t, productRequest(ctx, first, "POST", thread+"/entries",
		"agentA", "before-backup", map[string]string{"kind": "hypothesis", "body": "Trace de recette"}), http.StatusCreated)
	value := "ghp_" + strings.Repeat("X", 36)
	refusal := productRequest(ctx, first, "POST", thread+"/entries", "agentA", "refused-before-backup",
		map[string]string{"kind": "hypothesis", "body": value})
	if refusal.Code != http.StatusUnprocessableEntity || strings.Contains(refusal.Body.String(), value) {
		t.Fatal("expected a refusal without retaining the synthetic secret")
	}
	var schema string
	if err := pool.QueryRow(ctx, "SELECT current_schema()").Scan(&schema); err != nil {
		t.Fatal(err)
	}
	dsn := os.Getenv("COORD_TEST_DATABASE_URL")
	db := "coord_restore_" + rand.Text()
	identifier := pgx.Identifier{db}.Sanitize()
	if _, err := pool.Exec(ctx, "CREATE DATABASE "+identifier); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := pool.Exec(cleanup, "DROP DATABASE "+identifier); err != nil {
			t.Error(err)
		}
	})
	restoreDSN, err := url.Parse(dsn)
	if err != nil || restoreDSN.Hostname() == "" {
		t.Fatal("a PostgreSQL URL is required for restoration")
	}
	restoreDSN.Path = "/" + db
	file := filepath.Join(t.TempDir(), "coord.dump")
	sourceConfig, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal("invalid source configuration")
	}
	source := sourceConfig.ConnConfig
	pgEnv := append(os.Environ(),
		"PGHOST="+source.Host,
		"PGPORT="+strconv.Itoa(int(source.Port)),
		"PGUSER="+source.User,
		"PGPASSWORD="+source.Password,
		"PGSSLMODE="+restoreDSN.Query().Get("sslmode"))
	dump := exec.CommandContext(ctx, "pg_dump", "--format=custom", "--no-owner", "--schema", schema, "--file", file)
	dump.Env = append(pgEnv, "PGDATABASE="+source.Database)
	if err := dump.Run(); err != nil {
		t.Fatalf("pg_dump: %v", err)
	}
	unpacked := exec.CommandContext(ctx, "pg_restore", "--no-owner", "--file", "-", file)
	data, err := unpacked.Output()
	if err != nil {
		t.Fatalf("inspect archive payload: %v", err)
	}
	if bytes.Contains(data, []byte(value)) {
		t.Fatal("the database archive contains the refused synthetic secret")
	}
	restore := exec.CommandContext(ctx, "pg_restore", "--no-owner", "--exit-on-error", "--dbname", db, file)
	restore.Env = pgEnv
	if err := restore.Run(); err != nil {
		t.Fatalf("pg_restore: %v", err)
	}
	conf, err := pgxpool.ParseConfig(restoreDSN.String())
	if err != nil {
		t.Fatal("invalid restore configuration")
	}
	conf.ConnConfig.RuntimeParams["search_path"] = schema
	restored, err := pgxpool.NewWithConfig(ctx, conf)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(restored.Close)
	h := http.NewServeMux()
	httpapi.RegisterProduct(h, &coord.Store{Pool: restored}, func(*http.Request) (coord.Actor, error) {
		return coord.Actor{PersonID: "bob"}, nil
	})
	batch := productResult[struct {
		Entries []testEntry
	}](t, productRequest(ctx, h, "GET", thread+"/entries", "bob", "", nil), http.StatusOK)
	if len(batch.Entries) != 2 || batch.Entries[1] != expected {
		t.Fatalf("restored store did not observe the original committed entry: %+v", batch)
	}
	timeline := productResult[struct{ Text string }](t,
		productRequest(ctx, h, "GET", thread+"/timeline", "bob", "", nil), http.StatusOK)
	if strings.Contains(timeline.Text, value) || !strings.Contains(timeline.Text, "Trace de recette") {
		t.Fatal("restored timeline must preserve only accepted publication content")
	}
}
