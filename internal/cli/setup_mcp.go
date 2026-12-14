package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/BurntSushi/toml"
)

func (s *setup) serverPath() string {
	if s.agent == "codex" {
		return filepath.Join(firstValue(os.Getenv("CODEX_HOME"), filepath.Join(s.home, ".codex")), "config.toml")
	}
	return filepath.Join(firstValue(os.Getenv("CLAUDE_CONFIG_DIR"), s.home), ".claude.json")
}

// Only inspect the user entry. Listing servers through the hosts can start
// unrelated servers, and the host commands may write even during a dry run.
func readServer(path string) (string, bool, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	var config struct {
		Servers map[string]any `json:"mcpServers" toml:"mcp_servers"`
	}
	if filepath.Ext(path) == ".toml" {
		err = toml.Unmarshal(data, &config)
	} else {
		err = json.Unmarshal(data, &config)
	}
	if err != nil {
		return "", false, fmt.Errorf("cannot parse %s", path)
	}
	hive, exists := config.Servers["hive"]
	if !exists {
		return "", false, nil
	}
	entry, ok := hive.(map[string]any)
	if !ok {
		return "", false, errors.New("invalid hive MCP server entry")
	}
	raw, _ := json.Marshal(entry)
	args, _ := json.Marshal(entry["args"])
	matches := entry["command"] == "hive" && string(args) == `["mcp"]` && entry["enabled"] != false && (entry["type"] == nil || entry["type"] == "stdio") && entry["url"] == nil
	return fingerprint(raw), matches, nil
}

func (s *setup) mcpServer() {
	const label = "MCP server"
	path := s.serverPath()
	if !filepath.IsAbs(path) {
		s.report(label, "error", "agent configuration directory must be absolute")
		return
	}
	key := "mcp:" + path
	hash, matches, err := readServer(path)
	if err != nil {
		s.report(label, "error", err.Error())
		return
	}
	remove := s.mode == "uninstall"
	if remove {
		if s.owned[key] == "" {
			s.report(label, "skipped", "no managed server")
			return
		}
		if hash == "" {
			delete(s.owned, key)
			s.report(label, "changed", "already absent")
			return
		}
		if hash != s.owned[key] {
			s.report(label, "warning", "kept edited hive entry in "+path)
			return
		}
	} else {
		if matches {
			s.report(label, "ok", "hive mcp")
			return
		}
		if hash != "" {
			s.report(label, "error", "different hive entry preserved in "+path)
			return
		}
		if s.mode == "doctor" {
			s.report(label, "error", "missing in "+path)
			return
		}
	}
	if err := unmanagedPath(path); err != nil {
		s.report(label, "warning", err.Error())
		return
	}
	verb := "add"
	if remove {
		verb = "remove"
	}
	args := []string{"mcp", verb}
	if s.agent == "claude" {
		args = append(args, "--scope", "user")
	}
	args = append(args, "hive")
	if !remove {
		args = append(args, "--", "hive", "mcp")
	}
	if s.dry {
		s.report(label, "planned", verb+" hive in "+path)
		return
	}
	if _, err := s.run(s.agent, args...); err != nil {
		s.report(label, "error", err.Error())
		return
	}
	hash, matches, err = readServer(path)
	if err != nil || (remove && hash != "") || (!remove && !matches) {
		s.report(label, "error", "could not verify "+path)
		return
	}
	if remove {
		delete(s.owned, key)
	} else {
		s.owned[key] = hash
	}
	s.report(label, "changed", path)
}
