package cli

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

//go:embed skills/hive/SKILL.md
var embeddedSkill []byte

// InstallSkill installs the embedded skill without replacing local edits unless forced.
func InstallSkill(root string, force bool) (string, error) {
	dir := filepath.Join(root, "hive")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("create Hive skill directory: %w", err)
	}
	path := filepath.Join(dir, "SKILL.md")
	if force {
		file, err := os.CreateTemp(dir, ".skill-*")
		if err != nil {
			return "", fmt.Errorf("create Hive skill: %w", err)
		}
		defer os.Remove(file.Name())
		if err := writeAndClose(file, embeddedSkill); err != nil {
			return "", fmt.Errorf("write Hive skill: %w", err)
		}
		if err := os.Rename(file.Name(), path); err != nil {
			return "", fmt.Errorf("replace Hive skill: %w", err)
		}
		return path, nil
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, os.ErrExist) {
		existing, err := os.ReadFile(path)
		if err != nil {
			return "", fmt.Errorf("read existing Hive skill: %w", err)
		}
		if bytes.Equal(existing, embeddedSkill) {
			return path, nil
		}
		return "", errors.New("Hive skill differs from the bundled version; use --force to replace it")
	}
	if err != nil {
		return "", fmt.Errorf("create Hive skill: %w", err)
	}
	if err := writeAndClose(file, embeddedSkill); err != nil {
		return "", fmt.Errorf("write Hive skill: %w", errors.Join(err, os.Remove(path)))
	}
	return path, nil
}

func writeAndClose(file *os.File, data []byte) error {
	_, err := file.Write(data)
	return errors.Join(err, file.Close())
}
