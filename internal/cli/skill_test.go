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
