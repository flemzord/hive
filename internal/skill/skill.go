// Package skill provides the same bundled instructions to the CLI and MCP server.
package skill

import "embed"

//go:embed hive/SKILL.md
var Markdown string

//go:embed hive/references/*.md
var references embed.FS

type File struct {
	Path string // Slash-separated, relative to the skill directory.
	Text string
}

// Files returns the entry point followed by its references in name order.
func Files() []File {
	files := []File{{Path: "SKILL.md", Text: Markdown}}
	const dir = "hive/references"
	entries, err := references.ReadDir(dir)
	if err != nil {
		panic(err) // The embed pattern requires this directory at build time.
	}
	for _, entry := range entries {
		data, err := references.ReadFile(dir + "/" + entry.Name())
		if err != nil {
			panic(err)
		}
		files = append(files, File{Path: "references/" + entry.Name(), Text: string(data)})
	}
	return files
}
