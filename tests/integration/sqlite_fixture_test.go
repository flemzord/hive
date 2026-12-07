//go:build integration

package integration

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/formancehq/slack-agent/internal/storage"
)

func TestSQLiteServerRequiresExplicitInitialization(t *testing.T) {
	dir := t.TempDir()
	store := filepath.Join(dir, "store")
	backup := filepath.Join(dir, "backups")
	for _, path := range []string{store, backup} {
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	database := filepath.Join(store, "coord.sqlite")
	configPath := filepath.Join(dir, "coord.toml")
	config := fmt.Sprintf("listen_address = %q\ndatabase_path = %q\nbackup_directory = %q\npublic_url = %q\noidc_issuer = %q\noidc_client_id = \"test-client\"\n",
		"127.0.0.1:0", database, backup, "https://coord.example.invalid", "https://issuer.example.invalid")
	if err := os.WriteFile(configPath, []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	binary := buildCoordServer(t, t.Context(), dir)

	serve := exec.CommandContext(t.Context(), binary, "serve", "--config", configPath)
	if output, err := serve.CombinedOutput(); err == nil || !bytes.Contains(output, []byte("fichier SQLite indisponible")) {
		t.Fatalf("serve must reject a missing database: %v: %s", err, output)
	}
	if _, err := os.Stat(database); !os.IsNotExist(err) {
		t.Fatalf("serve modified the missing database path: %v", err)
	}

	init := exec.CommandContext(t.Context(), binary, "init-db", "--config", configPath)
	if output, err := init.CombinedOutput(); err != nil {
		t.Fatalf("init-db failed: %v: %s", err, output)
	}
	if info, err := os.Stat(database); err != nil || info.Size() == 0 {
		t.Fatalf("init-db did not create a populated SQLite file: %v", err)
	}
}

func newSQLiteFixture(t *testing.T) *sql.DB {
	t.Helper()
	db := openSQLiteFixture(t, filepath.Join(t.TempDir(), "coord.sqlite"), true)
	migration, err := os.ReadFile("../../cmd/coord-server/migrations/001_initial_sqlite.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(t.Context(), string(migration)); err != nil {
		t.Fatal(err)
	}
	return db
}

func openSQLiteFixture(t *testing.T, path string, create bool) *sql.DB {
	t.Helper()
	db, err := storage.Open(path, create)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func seedProduct(t *testing.T, db *sql.DB, bearer string) {
	t.Helper()
	ctx := t.Context()
	if _, err := db.ExecContext(ctx, `
		INSERT INTO people(person_id,issuer,subject,display_name) VALUES ('alice','test','a','Alice'),('bob','test','b','Bob');
		INSERT INTO agents(agent_id,person_id,display_name) VALUES ('agentA','alice','Agent A'),('agentB','bob','Agent B');
		INSERT INTO spaces(space_id,name) VALUES ('shared','Shared'),('hidden','Hidden');
		INSERT INTO memberships(space_id,person_id,can_read,can_write,can_manage_access) VALUES
		  ('shared','alice',1,1,1),('shared','bob',1,1,0),('hidden','alice',1,1,1);
	`); err != nil {
		t.Fatal(err)
	}
	a, b := sha256.Sum256([]byte(bearer)), sha256.Sum256([]byte("fixture-b"))
	if _, err := db.ExecContext(ctx, `
		INSERT INTO grants(grant_id,person_id,agent_id,space_id,can_read,can_write,token_hash,expires_at) VALUES
		  ('grantA','alice','agentA','shared',1,1,?1,?3),
		  ('grantB','bob','agentB','shared',1,1,?2,?3)
	`, a[:], b[:], time.Now().Add(time.Hour).UnixMicro()); err != nil {
		t.Fatal(err)
	}
}
