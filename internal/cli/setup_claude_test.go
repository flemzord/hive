package cli

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestClaudeMarketplace(t *testing.T) {
	files, version := claudeMarketplace()
	_, second := claudeMarketplace()
	if version == "" || version != second || !strings.Contains(files[filepath.Join("plugins/hive/.claude-plugin/plugin.json")], version) {
		t.Fatalf("unstable plugin version %q, %q", version, second)
	}
	for path, data := range skillFiles(filepath.FromSlash("plugins/hive/skills/hive")) {
		if files[path] != data {
			t.Fatalf("plugin missing %s", path)
		}
	}
}

func TestClaudePluginConflicts(t *testing.T) {
	for name, conflict := range map[string]string{
		"other plugin": `{"plugins":{"other@hive-local":[{"scope":"user"}]}}`,
		"other source": `{"plugins":{"hive@custom":[{"scope":"user"}]}}`,
		"other scope":  `{"plugins":{"hive@hive-local":[{"scope":"project"}]}}`,
		"unreadable":   `{broken`,
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := installFiles(dir, map[string]string{"plugins/installed_plugins.json": conflict}, false); err != nil {
				t.Fatal(err)
			}
			if _, err := inspectClaudePlugin(dir, "target"); err == nil {
				t.Fatal("expected conflicting installation to stop marketplace changes")
			}
		})
	}
}

func TestClaudePluginPreservesUserSettings(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".claude")
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	settings := fmt.Sprintf(`{"enabledPlugins":{"%s":false}}`, claudeID)
	if err := installFiles(dir, map[string]string{"settings.json": settings}, false); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	s := &setup{home: home, mode: "install", ctx: t.Context(), owned: map[string]string{claudeID: dir}, out: &out, dry: true}
	s.claudePlugin()
	if s.failed || !strings.Contains(out.String(), "disabled") {
		t.Fatalf("unexpected result: %s", out.String())
	}
	s.mode = "uninstall"
	delete(s.owned, claudeID)
	out.Reset()
	s.claudePlugin()
	if !strings.Contains(out.String(), "preserved") {
		t.Fatalf("unexpected result: %s", out.String())
	}
}

// Opt in on a machine with Claude Code installed. No login or model is used.
func TestClaudePluginCLI(t *testing.T) {
	if os.Getenv("HIVE_TEST_CLAUDE") != "1" {
		t.Skip("set HIVE_TEST_CLAUDE=1 to run Claude Code against an isolated home")
	}
	home := t.TempDir()
	config := filepath.Join(home, ".claude")
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CLAUDE_CONFIG_DIR", config)
	t.Setenv("CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC", "1")
	var out bytes.Buffer
	s := &setup{home: home, ctx: t.Context(), owned: map[string]string{}, out: &out}
	for _, step := range []struct{ mode, want string }{
		{"install", "changed"},
		{"install", "ok"},
		{"doctor", "ok"},
		{"uninstall", "changed"},
		{"uninstall", "skipped"},
	} {
		out.Reset()
		s.mode = step.mode
		s.claudePlugin()
		if s.failed || !strings.Contains(out.String(), step.want) {
			t.Fatalf("%s: %s", step.mode, out.String())
		}
	}
	if len(s.owned) != 0 {
		t.Fatalf("ownership after removal: %v", s.owned)
	}
}

func TestClaudePartialInstallCanBeRemoved(t *testing.T) {
	home := t.TempDir()
	config := filepath.Join(home, ".claude")
	t.Setenv("CLAUDE_CONFIG_DIR", config)
	t.Setenv("PATH", home) // fail once the installation attempt is recorded
	s := &setup{home: home, ctx: t.Context(), owned: map[string]string{}, mode: "install"}
	s.claudePlugin()
	if !s.failed || s.owned[claudeID] != config {
		t.Fatal("missing record for failed plugin install")
	}
	s.mode = "uninstall"
	s.failed = false
	s.claudePlugin()
	if s.failed || len(s.owned) != 0 {
		t.Fatalf("incomplete cleanup: %v", s.owned)
	}
}
