// Package skill provides the same bundled instructions to the CLI and MCP server.
package skill

import _ "embed"

//go:embed hive/SKILL.md
var Markdown string
