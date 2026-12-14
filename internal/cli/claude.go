package cli

import (
	_ "embed"
	"path/filepath"
)

//go:embed claude/plugin.json
var claudeManifest string

func installClaudePlugin(root string, force bool) (string, error) {
	dir := filepath.Join(root, "hive")
	files := skillFiles(filepath.Join("skills", "hive"))
	files[filepath.Join(".claude-plugin", "plugin.json")] = claudeManifest
	if err := installFiles(dir, files, force); err != nil {
		return "", err
	}
	return dir, nil
}
