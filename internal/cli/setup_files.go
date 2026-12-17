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
			// Windows sets the read-only attribute on directories such as
			// C:\Users without restricting writes inside them.
			readOnly := info.Mode().Perm()&0222 == 0 && (runtime.GOOS != "windows" || !info.IsDir())
			if info.Mode()&os.ModeSymlink != 0 || readOnly {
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

// Standalone installs have no integration record. Match each file against
// known Hive releases before replacing it. Keep old hashes for upgrades
// that skip versions and for validating backups on uninstall.
var skillDigests = map[string][]string{
	"hive/SKILL.md": {
		"30d79f2bd5162e6b0ed82b854ff53e06519bc4399ce628f1c08bb5f1cc14f193", // v0.1.0
		"e1d2b5f220b0de7fa063b8b1047ea8f21c791eec3841969fcd5518197df46803", // v0.1.2
		"e383ee4c33b88b9706b3cc2e7f0862c3962428ecb3c19a130915716c4893b643", // v0.3.0
		"13012000a64155fb9ce043a3feac4388893f800e352add63080d2e9df4ff3e05", // v0.4.0
		"97d3f1f7f301b2ab7dcd0100e420087c058f0296aa9986bfd8cd1427e2960fa8", // v0.5.0
		"5bc3953abce01065a8014806a01d13b2e9359b74c957a79279f4ce515ee0de0d", // 88c2813
		"cd63b8b73c970944bada7c83208547ff9c0843a9b30778466e9ee90b92a12f68", // v0.6.0
		"f0cbebf0f0d34677cd44391b689ed77960d43acc624cca130b00568dd1e9fc3e", // 1b3cc67
		"498b2c10fca4502162d7ba4752a57a67730beb3c1e4a27656a32e00c757b22a9", // 5b7c181
		"b68b7b6be83272552e5f246e640f7848d7f051a15f8987cd1c6622d38be5dad4", // v0.7.0
		"a979d695d1c1efc21c73a515d3799e5bcfb5412e36123ab93f16dfa0ad54abd7", // quoted replies
		"69a4626f30e0ddce3ec952c3d93a3ffa81c296286e5f6a2276790d73d62dcc1b", // mentions in code
	},
	"hive/references/claude.md": {
		"070f625d7607bec84bb384250308f972d81793023d0b1d0c48257ec263d28907", // v0.5.0
		"8f4bd40cfc9522c5c669ee9684c49da27740baab4f3ed7a0dd7ea4e2279b9847", // v0.7.0
		"0fa3026d2d1712be2c83f12f7d77adedfcab183bc46fe5701050f78ec00dc382", // quoted replies
	},
	"hive/references/cli.md": {
		"551182aae1b2c79dc3323d08312563c5df40232e09112781e97864e71b3ba0cc", // v0.5.0
		"6f57587073a4cd902d90b147befc062d3d0ff7ed23ca11d2728df3a53817e856", // 1b3cc67
		"0d73f3796b34cf9fdc108e2e5b8ee7d558e03ab561d5ee4be928acf9b3b66c1d", // 5b7c181
		"16d0fd93876250708bc5262a9a18be95dd5c5b2270117cd159f47f0ccaf883fb", // v0.7.0
		"16e399a286e3f535cbb5103b1216587e6c34b14ad22ee53fe56c84610e045f55", // quoted replies
	},
	"hive/references/codex.md": {
		"4308ab4dd937647a9ba6ce9fe83407420e65f4c3a3c22c6d3778fd49cc8c6564", // v0.5.0
		"2ce02363b02a571e544369ca699d53c02c3b3989e2c1f8429bdd74a287a8b804", // 88c2813
		"dff99b911c776778b2dae8db12aca370e43ab2cb86aa14507a663f36c322565f", // v0.6.0
		"ba59bccb097e14c69691e93e2ea020b38ac39775d26853b2b2cb984e82b061aa", // v0.7.0
		"9fed7da7a9f411eb2f2ce8e3d4e41b6ce6a7a0633466baca26ce2decc4f73a1a", // quoted replies
	},
	"hive/references/pi.md": {
		"7eb5c137f18cb5d1c4b47f2a6dacfafec6eaec21e61f96af4cab734e6436b2bc", // v0.5.0
		"5d32eef6055a192cd9c4d474d4dcfb023c1ab1bfea21c45eb93e251e1148af46", // v0.6.0
		"e91c6b786c33c4c7ed09221b69530898b2b7db024481ee67b545530d1da10534", // v0.7.0
		"818c6968893ec5f3d204405b5012a61768261fa1c1b5f57308d508cad773e8d1", // quoted replies
	},
}

func skillBackup(rel string) string {
	if filepath.ToSlash(rel) == "hive/SKILL.md" {
		return "original-skill" // Preserve the v0.4.0 migration record.
	}
	return "original-skill:" + filepath.ToSlash(rel)
}

func (s *setup) sharedSkill() {
	s.bundle("Skill", filepath.Join(s.home, ".agents", "skills"), skillFiles("hive"))
}

func (s *setup) bundle(label, root string, files map[string]string) bool {
	var pending []string
	originals := make(map[string]string)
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
			detail := "missing or outdated: " + path
			if s.agent == "shared" {
				detail += " (run hive install)"
			}
			s.report(label, "error", detail)
			return false
		}
		digest := fingerprint(data)
		if s.agent == "shared" {
			known := skillDigests[filepath.ToSlash(rel)]
			if original := s.owned[skillBackup(rel)]; s.mode == "uninstall" && original != "" {
				if !slices.Contains(known, fingerprint([]byte(original))) {
					s.report(label, "error", "invalid original skill record for "+path)
					return false
				}
				originals[rel] = original
			}
			if s.mode == "install" && !missing && slices.Contains(known, digest) {
				if hash == "" {
					originals[rel] = string(data)
				}
				hash = digest
			}
		}
		if !missing && digest != hash {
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
			var err error
			if original, restore := originals[rel]; restore {
				err = installFile(path, original, true)
				if err == nil {
					delete(s.owned, skillBackup(rel))
				}
			} else {
				err = os.Remove(path)
				if errors.Is(err, os.ErrNotExist) {
					err = nil
				}
			}
			if err != nil {
				s.save()
				s.report(label, "error", err.Error())
				return false
			}
			delete(s.owned, key)
		} else {
			original, adopting := originals[rel]
			if err := installFile(path, files[rel], adopting || s.owned[key] != ""); err != nil {
				s.save()
				s.report(label, "error", err.Error())
				return false
			}
			if adopting {
				s.owned[skillBackup(rel)] = original
			}
			s.owned[key] = fingerprint([]byte(files[rel]))
		}
	}
	s.report(label, "changed", root)
	return ok
}
