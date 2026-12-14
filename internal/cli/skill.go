package cli

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/flemzord/hive/internal/skill"
)

// InstallSkill installs the embedded skill without replacing local edits unless forced.
func InstallSkill(root string, force bool) (string, error) {
	if err := installFiles(root, skillFiles("hive"), force); err != nil {
		return "", err
	}
	return filepath.Join(root, "hive", "SKILL.md"), nil
}

func skillFiles(dir string) map[string]string {
	files := make(map[string]string)
	for _, f := range skill.Files() {
		files[filepath.Join(dir, filepath.FromSlash(f.Path))] = f.Text
	}
	return files
}

// Check the whole bundle before installing any missing files. Keep unrelated
// user files, including custom references, even on a forced upgrade.
func installFiles(root string, files map[string]string, force bool) error {
	var pending []string
	for _, name := range slices.Sorted(maps.Keys(files)) {
		data, err := os.ReadFile(filepath.Join(root, name))
		switch {
		case errors.Is(err, os.ErrNotExist):
		case err != nil:
			return fmt.Errorf("read existing Hive file: %w", err)
		case string(data) == files[name]:
			continue
		case !force:
			return fmt.Errorf("%s differs from the bundled version; use --force to replace it", name)
		}
		pending = append(pending, name)
	}
	for _, name := range pending {
		if err := installFile(filepath.Join(root, name), files[name], force); err != nil {
			return fmt.Errorf("install %s: %w", name, err)
		}
	}
	return nil
}

func installFile(path, data string, force bool) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if force {
		file, err := os.CreateTemp(dir, ".skill-*")
		if err != nil {
			return err
		}
		defer os.Remove(file.Name())
		if err := writeAndClose(file, data); err != nil {
			return err
		}
		return os.Rename(file.Name(), path)
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if err := writeAndClose(file, data); err != nil {
		return errors.Join(err, os.Remove(path))
	}
	return nil
}

func writeAndClose(file *os.File, data string) error {
	_, err := file.WriteString(data)
	return errors.Join(err, file.Close())
}
