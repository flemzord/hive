package cli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flemzord/hive/internal/cli"
)

func TestInstallSkillPreservesLocalEdits(t *testing.T) {
	dir := t.TempDir()
	path, err := cli.InstallSkill(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	if path != filepath.Join(dir, "hive", "SKILL.md") {
		t.Fatalf("skill installed at an unexpected path %s", path)
	}
	original, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(original), "name: hive") || !strings.Contains(string(original), "hive inbox") {
		t.Fatalf("expected the skill to document Hive, got error %v", err)
	}
	if _, err := cli.InstallSkill(dir, false); err != nil {
		t.Fatalf("expected reinstalling the same skill to succeed, got %v", err)
	}
	edit := []byte("custom skill\n")
	if err := os.WriteFile(path, edit, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := cli.InstallSkill(dir, false); err == nil {
		t.Fatal("expected an error when installing over a customized skill without --force")
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != string(edit) {
		t.Fatalf("expected the customized skill to remain unchanged, got %q and %v", got, err)
	}
	if _, err := cli.InstallSkill(dir, true); err != nil {
		t.Fatal(err)
	}
	got, err = os.ReadFile(path)
	if err != nil || string(got) != string(original) {
		t.Fatalf("expected --force to restore the bundled skill, got error %v", err)
	}
}

func TestInstallSkillPreflightsReferences(t *testing.T) {
	dir := t.TempDir()
	path, err := cli.InstallSkill(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	refs := filepath.Join(filepath.Dir(path), "references")
	pi, local := filepath.Join(refs, "pi.md"), filepath.Join(refs, "custom.md")
	for _, name := range []string{pi, local} {
		if err := os.WriteFile(name, []byte("edited"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := cli.InstallSkill(dir, false); err == nil || !strings.Contains(err.Error(), "pi.md") {
		t.Fatalf("expected a conflict with the edited Pi reference, got %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("a reference conflict should prevent a partial install")
	}
	if data, err := os.ReadFile(pi); err != nil || string(data) != "edited" {
		t.Fatalf("local edit was lost: %q, %v", data, err)
	}
	if _, err := cli.InstallSkill(dir, true); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(pi); err != nil || !strings.Contains(string(data), "mcp_events_start") {
		t.Fatalf("force did not restore the Pi guide: %v", err)
	}
	if data, err := os.ReadFile(local); err != nil || string(data) != "edited" {
		t.Fatalf("custom guide was lost: %q, %v", data, err)
	}
}
