package cli

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
)

func fingerprint(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }

// Refuse to replace declarative configuration, including a symlinked directory.
func unmanagedPath(path string) error {
	path, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	for p := path; ; p = filepath.Dir(p) {
		// macOS exposes temporary directories through these system aliases.
		if runtime.GOOS == "darwin" && (p == "/var" || p == "/tmp") {
			break
		}
		info, err := os.Lstat(p)
		if err == nil {
			if info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm()&0222 == 0 {
				return fmt.Errorf("externally managed path: %s", p)
			}
			if p != path && !info.IsDir() {
				return fmt.Errorf("not a directory: %s", p)
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if filepath.Dir(p) == p {
			break
		}
	}
	return nil
}

// Only the exact v0.4.0 bundle can be migrated without asking the owner
// to review local edits. Restore that entry point on a full uninstall.
const legacySkillSHA = "13012000a64155fb9ce043a3feac4388893f800e352add63080d2e9df4ff3e05"

func (s *setup) sharedSkill() {
	root := filepath.Join(s.home, ".agents", "skills")
	path := filepath.Join(root, "hive", "SKILL.md")
	key := "file:" + path
	const backup = "original-skill"
	if s.mode == "install" && s.owned[key] == "" {
		if data, err := os.ReadFile(path); err == nil && fingerprint(data) == legacySkillSHA && unmanagedPath(path) == nil {
			s.owned[key] = legacySkillSHA
			s.owned[backup] = string(data)
		}
	}
	if s.mode == "uninstall" && s.owned[backup] != "" {
		data, err := os.ReadFile(path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			s.report("Skill", "error", err.Error())
			return
		}
		if fingerprint([]byte(s.owned[backup])) != legacySkillSHA {
			s.report("Skill", "error", "invalid original skill record")
			return
		}
		if errors.Is(err, os.ErrNotExist) || fingerprint(data) == s.owned[key] {
			if err := unmanagedPath(path); err != nil {
				s.report("Skill", "warning", err.Error())
				return
			}
			if s.dry {
				s.report("Skill", "planned", "restore original skill at "+path)
			} else {
				if err := installFile(path, s.owned[backup], true); err != nil {
					s.report("Skill", "error", err.Error())
					return
				}
				delete(s.owned, backup)
				delete(s.owned, key)
				s.report("Skill", "changed", "restored original skill at "+path)
			}
		}
	}
	s.bundle("Skill", root, skillFiles("hive"))
}

func (s *setup) bundle(label, root string, files map[string]string) bool {
	var pending []string
	ok := true
	for _, rel := range slices.Sorted(maps.Keys(files)) {
		want := files[rel]
		path := filepath.Join(root, rel)
		key := "file:" + path
		hash := s.owned[key]
		if s.mode == "uninstall" && hash == "" {
			continue
		}
		data, err := os.ReadFile(path)
		missing := errors.Is(err, os.ErrNotExist)
		if err != nil && !missing {
			s.report(label, "error", err.Error())
			return false
		}
		if !missing && s.mode != "uninstall" && string(data) == want {
			continue
		}
		if s.mode == "doctor" {
			s.report(label, "error", "missing or outdated: "+path)
			return false
		}
		if !missing && fingerprint(data) != hash {
			if s.mode != "uninstall" {
				detail := "existing file differs, preserved " + path
				if s.agent == "shared" {
					detail += " (review edits before running hive skill install --force)"
				}
				s.report(label, "error", detail)
				return false
			}
			s.report(label, "warning", "kept edited file "+path)
			ok = false
			continue
		}
		if err := unmanagedPath(path); err != nil {
			s.report(label, "warning", err.Error())
			return false
		}
		pending = append(pending, rel)
	}
	if len(pending) == 0 {
		if ok {
			if s.mode == "uninstall" {
				s.report(label, "skipped", "no managed files")
			} else {
				s.report(label, "ok", root)
			}
		}
		return ok
	}
	if s.dry {
		s.report(label, "planned", s.mode+" files in "+root)
		return ok
	}
	for _, rel := range pending {
		path := filepath.Join(root, rel)
		key := "file:" + path
		if s.mode == "uninstall" {
			if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
				s.save()
				s.report(label, "error", err.Error())
				return false
			}
			delete(s.owned, key)
		} else {
			if err := installFile(path, files[rel], s.owned[key] != ""); err != nil {
				s.save()
				s.report(label, "error", err.Error())
				return false
			}
			s.owned[key] = fingerprint([]byte(files[rel]))
		}
	}
	s.report(label, "changed", root)
	return ok
}
