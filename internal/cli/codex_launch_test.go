package cli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCodexLaunch(t *testing.T) {
	dir := setupHome(t)
	if _, err := execute(t, nil, "codex"); err == nil || !strings.Contains(err.Error(), "hive install codex") {
		t.Fatalf("missing configuration: %v", err)
	}
	if _, err := execute(t, nil, "install", "codex"); err != nil {
		t.Fatal(err)
	}
	fake := `#!/bin/sh
set -eu
if test "$1" = --help; then echo "--no-daemon"; exit; fi
if test "$1" = queue; then echo "--thread --message"; exit; fi
test -z "${HIVE_SESSION-}${T3CODE_THREAD_ID-}${CODEX_THREAD_ID-}${PI_SESSION_ID-}"
printf '%s\n' "$@"
`
	if err := os.WriteFile(filepath.Join(dir, "codex"), []byte(fake), 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"HIVE_SESSION", "T3CODE_THREAD_ID", "CODEX_THREAD_ID", "PI_SESSION_ID"} {
		t.Setenv(name, "parent")
	}
	config := filepath.Join(dir, ".codex", "config.toml")
	before, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	args := []string{"--profile", "review", "resume", "sandbox", "--model", "test-model", "listen to #dev on my behalf"}
	got, err := execute(t, nil, append([]string{"codex", "--no-daemon"}, args...)...)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"--no-daemon", "-c", `mcp_servers.hive.args=["mcp","--codex-listen"]`,
		"-c", `mcp_servers.hive.env.CODEX_HOME="` + filepath.Join(dir, ".codex") + `"`,
		"-c", `mcp_servers.hive.env.HIVE_SERVER="http://localhost:8080"`,
		"-c", `mcp_servers.hive.env.HIVE_DEV_USER="alice"`,
	}
	if got != strings.Join(append(want, args...), "\n")+"\n" {
		t.Fatalf("unexpected launch arguments %q", got)
	}
	if after, err := os.ReadFile(config); err != nil || string(after) != string(before) {
		t.Fatalf("launcher modified MCP configuration: %s (%v)", after, err)
	}
}

func TestCodexRejectsNonInteractiveModes(t *testing.T) {
	setupHome(t)
	for _, args := range [][]string{{"--remote=unix://"}, {"resume", "--remote", "unix://"}, {"--cloud"}, {"exec", "prompt"}, {"--model", "custom", "app-server"}, {"remote-control", "start"}} {
		if _, err := execute(t, nil, append([]string{"codex"}, args...)...); err == nil || !strings.Contains(err.Error(), "local interactive") {
			t.Errorf("%v: %v", args, err)
		}
	}
}

func TestCodexChecksRequiredFeatures(t *testing.T) {
	dir := setupHome(t)
	if _, err := execute(t, nil, "install", "codex"); err != nil {
		t.Fatal(err)
	}
	for _, missing := range []string{"--no-daemon", "codex queue"} {
		fake := "#!/bin/sh\nexit 1\n"
		if missing == "codex queue" {
			fake = "#!/bin/sh\necho --no-daemon\n"
		}
		if err := os.WriteFile(filepath.Join(dir, "codex"), []byte(fake), 0700); err != nil {
			t.Fatal(err)
		}
		if _, err := execute(t, nil, "codex"); err == nil || !strings.Contains(err.Error(), missing) {
			t.Errorf("missing %s: %v", missing, err)
		}
	}
}
