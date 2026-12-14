package cli_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/flemzord/hive/internal/skill"
)

func TestClaudePluginInstall(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	args := []string{"skill", "install", "--claude-plugin"}
	out, err := execute(t, nil, args...)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(home, ".agents", "plugins", "hive")
	var result struct{ Path string }
	if err := json.Unmarshal([]byte(out), &result); err != nil || result.Path != dir {
		t.Fatalf("unexpected plugin path: %s", out)
	}
	for _, file := range skill.Files() {
		got, err := os.ReadFile(filepath.Join(dir, "skills", "hive", file.Path))
		if err != nil || string(got) != file.Text {
			t.Fatalf("wrong plugin skill file %s: %v", file.Path, err)
		}
	}
	path := filepath.Join(dir, ".claude-plugin", "plugin.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var plugin struct {
		Name         string
		Experimental struct {
			Monitors []struct{ Name, Description, Command, When string }
		}
	}
	if err := json.Unmarshal(data, &plugin); err != nil {
		t.Fatal(err)
	}
	if plugin.Name != "hive" || len(plugin.Experimental.Monitors) != 1 {
		t.Fatalf("invalid plugin: %s", data)
	}
	m := plugin.Experimental.Monitors[0]
	if m.Name == "" || m.Description == "" || m.Command != "hive events --follow" || m.When != "on-skill-invoke:hive:hive" {
		t.Fatalf("unexpected monitor: %+v", m)
	}
	if err := os.WriteFile(path, []byte("local"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := execute(t, nil, args...); err == nil {
		t.Fatal("expected a conflict with the edited plugin manifest")
	}
	if _, err := execute(t, nil, append(args, "--force")...); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != string(data) {
		t.Fatalf("failed to restore the plugin manifest: %v", err)
	}
}
