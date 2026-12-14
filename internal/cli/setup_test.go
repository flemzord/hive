package cli_test

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/flemzord/hive/internal/api"
	"github.com/flemzord/hive/internal/cli"
)

func setupHome(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("uses POSIX CLI stand-ins")
	}
	dir := t.TempDir()
	for _, key := range []string{"HOME", "USERPROFILE", "PATH"} {
		t.Setenv(key, dir)
	}
	t.Setenv("CODEX_HOME", filepath.Join(dir, ".codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("HIVE_SERVER", "http://localhost:8080")
	t.Setenv("HIVE_DEV_USER", "alice")
	if err := os.Mkdir(filepath.Join(dir, ".codex"), 0700); err != nil {
		t.Fatal(err)
	}
	fake := `#!/bin/sh
set -eu
if test "$1" = --version; then echo codex-test; exit; fi
if test "$1" = --help; then echo "--no-daemon"; exit; fi
if test "$1" = queue && test "$2" = --help; then echo "--thread --message"; exit; fi
test "$1" = mcp
test "$3" = hive
echo "$2" >> "$HOME/calls"
case "$2" in
add) test "$4 $5 $6" = "-- hive mcp"
 printf '[mcp_servers.hive]\ncommand="hive"\nargs=["mcp"]\n' > "$CODEX_HOME/config.toml";;
remove) : > "$CODEX_HOME/config.toml";;
*) exit 1;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "codex"), []byte(fake), 0700); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestSetupLifecycle(t *testing.T) {
	dir := setupHome(t)
	run := func(args ...string) string {
		t.Helper()
		result, err := execute(t, nil, args...)
		if err != nil {
			t.Fatalf("%v: %v\n%s", args, err, result)
		}
		return result
	}
	for _, args := range [][]string{{"install", "unknown"}, {"install", "claude"}} {
		if _, err := execute(t, nil, args...); err == nil {
			t.Fatalf("expected %v to fail", args)
		}
	}
	if out := run("install", "--dry-run"); !strings.Contains(out, "planned") || !strings.Contains(out, "skipped") {
		t.Fatal(out)
	}
	for _, name := range []string{".agents", "calls"} {
		if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Fatalf("dry run wrote %s", name)
		}
	}
	if out := run("install", "codex"); !strings.Contains(out, "start hive codex") {
		t.Fatal(out)
	}
	if out := run("install", "codex"); strings.Contains(out, "changed") {
		t.Fatal(out)
	}
	run("uninstall", "codex", "--dry-run")
	run("uninstall", "codex")
	skill := filepath.Join(dir, ".agents", "skills", "hive", "SKILL.md")
	if _, err := os.Stat(skill); err != nil {
		t.Fatal(err)
	}
	run("uninstall")
	run("uninstall")
	if _, err := os.Stat(skill); !os.IsNotExist(err) {
		t.Fatal("shared skill not removed")
	}
	if data, err := os.ReadFile(filepath.Join(dir, "calls")); err != nil || string(data) != "add\nremove\n" {
		t.Fatalf("unexpected commands %q %v", data, err)
	}
}

func TestSetupPreservesExternalConfiguration(t *testing.T) {
	for _, test := range []string{"preexisting", "edited", "declarative", "malformed"} {
		t.Run(test, func(t *testing.T) {
			dir := setupHome(t)
			path := filepath.Join(dir, ".codex", "config.toml")
			contents := "[mcp_servers.hive]\ncommand='hive'\nargs=['mcp']\n"
			switch test {
			case "edited":
				if _, err := execute(t, nil, "install"); err != nil {
					t.Fatal(err)
				}
				contents += "startup_timeout_sec=25\n"
			case "declarative":
				if err := os.Symlink(filepath.Join(dir, "managed"), path); err != nil {
					t.Fatal(err)
				}
				contents = "[mcp_servers.other]\ncommand='other'\n"
			case "malformed":
				contents = "invalid toml"
			}
			if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
				t.Fatal(err)
			}
			for _, action := range []string{"install", "uninstall"} {
				out, err := execute(t, nil, action)
				if (err != nil) != (test == "malformed") {
					t.Fatalf("%s %v %s", action, err, out)
				}
				if data, err := os.ReadFile(path); err != nil || string(data) != contents {
					t.Fatalf("%s changed external file %q %v", action, data, err)
				}
			}
		})
	}
}

func TestDoctorChecksAccessWithoutCreatingAgent(t *testing.T) {
	dir := setupHome(t)
	if err := os.WriteFile(filepath.Join(dir, "hive"), []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := execute(t, nil, "install"); err != nil {
		t.Fatal(err)
	}
	dial := func(_ string, user string, session api.Session) (cli.Connection, error) {
		if user != "alice" || session.ID != "" {
			t.Fatalf("unexpected workspace check %s %+v", user, session)
		}
		return &connection{do: func(_ context.Context, req api.Request) (api.Result, error) {
			if req.Op != "state" && req.Op != "events" {
				t.Fatalf("unexpected check %s", req.Op)
			}
			return api.Result{Me: &api.Participant{ID: "owner"}, Cursor: "cursor"}, nil
		}}, nil
	}
	if out, err := execute(t, dial, "doctor", "codex"); err != nil || !strings.Contains(out, "mention cursor available") || !strings.Contains(out, "start hive codex") {
		t.Fatalf("doctor %s %v", out, err)
	}
}
