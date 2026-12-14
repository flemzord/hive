package cli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCodexApprovals(t *testing.T) {
	dir := setupHome(t)
	config := filepath.Join(dir, ".codex", "config.toml")
	const initial = "approval_policy='never'\n[mcp_servers.hive]\ncommand='hive'\nargs=['mcp']\n"
	write := func(data string) {
		t.Helper()
		if err := os.WriteFile(config, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(initial)
	if err := os.WriteFile(filepath.Join(dir, "hive"), []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	fake := `#!/bin/sh
if test "$1" = --help; then echo "--no-daemon"; exit; fi
if test "$1" = queue; then echo "--thread --message"; exit; fi
printf '%s\n' "$@"
`
	if err := os.WriteFile(filepath.Join(dir, "codex"), []byte(fake), 0700); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) string {
		t.Helper()
		out, err := execute(t, nil, args...)
		if err != nil {
			t.Fatalf("%v: %s %v", args, out, err)
		}
		return out
	}
	check := func(want bool) {
		t.Helper()
		out := run("codex")
		for _, tool := range []string{"state", "join", "listen", "unlisten", "read", "inbox", "ack", "send", "reply"} {
			if strings.Contains(out, "mcp_servers.hive.tools.hive_"+tool+".approval_mode=\"approve\"") != want {
				t.Fatalf("%s: %s", tool, out)
			}
		}
		if strings.Contains(out, "default_tools_approval_mode") || strings.Contains(out, "approval_policy") || strings.Contains(out, "hive_channel_") {
			t.Fatal(out)
		}
	}
	const approve = "--approve-codex-tools"
	if out := run("install", "codex"); !strings.Contains(out, "approval_policy=never") || !strings.Contains(out, approve) {
		t.Fatal(out)
	}
	check(false)
	run("install", "codex", approve, "--dry-run")
	check(false)
	run("install", "codex", approve)
	check(true)
	for _, args := range [][]string{{"--profile", "other"}, {"-pother"}, {"-c", "mcp_servers.hive.command=other"}, {"--config=profile=other"}} {
		if out := run(append([]string{"codex"}, args...)...); strings.Contains(out, "approval_mode=") {
			t.Fatal(out)
		}
	}
	if out := run("install", "codex", approve); strings.Contains(out, "changed") {
		t.Fatal(out)
	}
	if data, err := os.ReadFile(config); err != nil || string(data) != initial {
		t.Fatalf("config changed: %s %v", data, err)
	}
	run("install", "codex", approve+"=false")
	check(false)
	run("install", "codex", approve)
	write(initial + "disabled_tools=['hive_send']\n")
	check(false)
	if out := run("doctor", "codex"); !strings.Contains(out, "Codex excludes hive_send") || !strings.Contains(out, "Previous approval is inactive") {
		t.Fatal(out)
	}
	run("install", "codex", approve)
	run("uninstall", "codex")
	check(false)
}

func TestCodexPolicyDiagnostics(t *testing.T) {
	for _, test := range []struct{ policy, tools, expect string }{
		{"'never'", "default_tools_approval_mode='approve'", "already approved"},
		{"'never'", "default_tools_approval_mode='approve'\n[mcp_servers.hive.tools.hive_join]\napproval_mode='prompt'", "may be blocked: hive_join."},
		{"'on-request'", "enabled_tools=['hive_state']", "Codex excludes hive_join"},
		{"{granular={mcp_elicitations=false,rules=false,sandbox_approval=false}}", "", "disables MCP elicitation"},
	} {
		dir := setupHome(t)
		cfg := "approval_policy=" + test.policy + "\n[mcp_servers.hive]\ncommand='hive'\nargs=['mcp']\n" + test.tools
		if err := os.WriteFile(filepath.Join(dir, ".codex", "config.toml"), []byte(cfg), 0600); err != nil {
			t.Fatal(err)
		}
		if out, err := execute(t, nil, "install", "codex"); err != nil || !strings.Contains(out, test.expect) {
			t.Fatalf("expected %s: %v %s", test.expect, err, out)
		}
	}
}
