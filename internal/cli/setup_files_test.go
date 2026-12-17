package cli

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

func TestSkillUpgradeDigests(t *testing.T) {
	for rel, text := range skillFiles("hive") {
		path := filepath.ToSlash(rel)
		digest := fingerprint([]byte(text))
		if !slices.Contains(skillDigests[path], digest) {
			t.Errorf("append %q to skillDigests[%q] for standalone upgrades", digest, path)
		}
	}
}

func TestStandaloneSkillUpgrade(t *testing.T) {
	root := t.TempDir()
	files := skillFiles("hive")
	if err := installFiles(root, files, false); err != nil {
		t.Fatal(err)
	}
	s := setup{mode: "install", agent: "shared", owned: map[string]string{}}
	next := skillFiles("hive")
	for rel := range next {
		next[rel] += "\nNew instructions.\n"
	}
	verify := func(want map[string]string) {
		t.Helper()
		for rel, text := range want {
			got, err := os.ReadFile(filepath.Join(root, rel))
			if err != nil || string(got) != text {
				t.Errorf("unexpected %s: %v", rel, err)
			}
		}
	}
	s.dry = true
	if !s.bundle("Skill", root, next) || len(s.owned) != 0 {
		t.Fatal("dry run changed ownership")
	}
	verify(files)
	s.dry = false
	if !s.bundle("Skill", root, next) {
		t.Fatal("upgrade failed")
	}
	verify(next)
	s.changed = false
	if !s.bundle("Skill", root, next) || s.changed {
		t.Fatal("upgrade was not idempotent")
	}
	s.mode = "uninstall"
	if !s.bundle("Skill", root, next) || len(s.owned) != 0 {
		t.Fatal("failed to restore standalone installation")
	}
	verify(files)
}

func TestStandaloneSkillConflictPreventsPartialUpgrade(t *testing.T) {
	root := t.TempDir()
	files := skillFiles("hive")
	rel := filepath.FromSlash("hive/references/pi.md")
	files[rel] += "\nLocal edit.\n"
	if err := installFiles(root, files, false); err != nil {
		t.Fatal(err)
	}
	next := skillFiles("hive")
	for path := range next {
		next[path] += "\nNew instructions.\n"
	}
	s := setup{mode: "install", agent: "shared", owned: map[string]string{}}
	if s.bundle("Skill", root, next) || !s.failed || len(s.owned) != 0 {
		t.Fatal("expected conflict without ownership changes")
	}
	for path, text := range files {
		got, err := os.ReadFile(filepath.Join(root, path))
		if err != nil || string(got) != text {
			t.Fatalf("unexpected change to %s: %v", path, err)
		}
	}
}

func TestReadOnlyPaths(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "Users")
	file := filepath.Join(dir, "settings.json")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0700); _ = os.Chmod(file, 0600) })
	if err := os.Chmod(dir, 0500); err != nil {
		t.Fatal(err)
	}
	if err := unmanagedPath(file); (err == nil) != (runtime.GOOS == "windows") {
		t.Errorf("read-only directory on %s: %v", runtime.GOOS, err)
	}
	if err := errors.Join(os.Chmod(dir, 0700), os.Chmod(file, 0400)); err != nil {
		t.Fatal(err)
	}
	if err := unmanagedPath(file); err == nil {
		t.Error("accepted a read-only file")
	}
}
