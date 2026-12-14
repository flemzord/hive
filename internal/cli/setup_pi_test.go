package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func piFixture(t *testing.T) (*setup, string, *strings.Builder) {
	t.Helper()
	home := t.TempDir()
	dir := filepath.Join(home, "custom pi")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PI_CODING_AGENT_DIR", dir)
	t.Setenv("PI_MCP_EVENTS_CONFIG", "")
	t.Setenv("PATH", home)
	out := new(strings.Builder)
	return &setup{home: home, ctx: t.Context(), mode: "install", owned: map[string]string{}, out: out}, dir, out
}

func TestPiInstallAndRemove(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake Pi command uses a POSIX shell")
	}
	s, dir, out := piFixture(t)
	program := `#!/bin/sh
set -eu
test "$npm_config_ignore_scripts" = true
test "$2" = "--no-approve"
test "$3" = "npm:@sanity-labs/pi-mcp-events@0.2.1"
cd "$PI_CODING_AGENT_DIR"
echo "$1" >> calls
case "$1" in
  install) echo '{"packages":["npm:@sanity-labs/pi-mcp-events@0.2.1"]}' > settings.json ;;
  remove) echo '{"packages":[]}' > settings.json ;;
  *) exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(s.home, "pi"), []byte(program), 0700); err != nil {
		t.Fatal(err)
	}
	s.dry = true
	s.pi()
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 || !strings.Contains(out.String(), "planned") || s.failed {
		t.Fatalf("dry run wrote files or failed: %v %v %s", entries, err, out)
	}
	s.dry = false
	s.pi()
	s.pi()
	config, err := os.ReadFile(filepath.Join(dir, "mcp-events-hive.json"))
	if err != nil || !json.Valid(config) || !strings.Contains(string(config), "HIVE_SESSION") || s.failed {
		t.Fatalf("invalid Events setup: %v %s", err, out)
	}
	edited := filepath.Join(dir, "extensions", "pi-hive.ts")
	if err := os.WriteFile(edited, []byte("edited"), 0600); err != nil {
		t.Fatal(err)
	}
	s.mode = "uninstall"
	s.pi()
	s.pi()
	if data, err := os.ReadFile(edited); err != nil || string(data) != "edited" {
		t.Fatal("lost custom extension")
	}
	delete(s.owned, "file:"+edited)
	calls, err := os.ReadFile(filepath.Join(dir, "calls"))
	if err != nil || string(calls) != "install\nremove\n" || len(s.owned) > 0 || s.failed {
		t.Fatalf("unexpected calls %q, err %v, owned %v: %s", calls, err, s.owned, out)
	}
}

func TestPiPreservesExistingSettings(t *testing.T) {
	s, dir, out := piFixture(t)
	for path, content := range map[string]string{
		"settings.json": `{"packages":[{"source":"npm:@sanity-labs/pi-mcp-events@0.2.1","extensions":[]}],"other":true}`,
		"mcp.json":      `{"mcpServers":{"hive":{"command":"custom-hive"}}}`,
	} {
		path := filepath.Join(dir, path)
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if data, err := os.ReadFile(path); err != nil || string(data) != content {
				t.Errorf("modified %s: %v", path, err)
			}
		})
	}
	s.pi()
	if s.failed || !strings.Contains(out.String(), "overrides") || !strings.Contains(out.String(), "filters") {
		t.Fatalf("unexpected report: %s", out)
	}
	s.mode = "uninstall"
	s.pi()
	if s.failed || len(s.owned) > 0 {
		t.Fatalf("unexpected uninstall: %s", out)
	}
}

func TestPiPreservesDeclarativeExtension(t *testing.T) {
	s, dir, out := piFixture(t)
	ext := filepath.Join(dir, "extensions")
	if err := os.MkdirAll(ext, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "managed.ts"), filepath.Join(ext, "pi-hive.ts")); err != nil {
		t.Skip(err)
	}
	s.pi()
	if s.failed || len(s.owned) != 0 || !strings.Contains(out.String(), "Externally managed") {
		t.Fatalf("expected to preserve managed extension: %s", out)
	}
}
