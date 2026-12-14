package cli

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const (
	claudeMarket  = "hive-local"
	claudeID      = "hive@" + claudeMarket
	claudeCatalog = `{"name":"hive-local","owner":{"name":"Hive contributors"},"plugins":[{"name":"hive","source":"./plugins/hive","description":"Hive mention monitor"}]}`
)

// Claude caches installed plugins by version. Give even a skill-only change a
// new version so an upgrade cannot silently reuse the previous cached skill.
func claudeMarketplace() (map[string]string, string) {
	dir := filepath.Join("plugins", "hive")
	files := skillFiles(filepath.Join(dir, "skills", "hive"))
	digest := sha256.New()
	digest.Write([]byte(claudeManifest))
	for _, name := range slices.Sorted(maps.Keys(files)) {
		fmt.Fprintf(digest, "\x00%s\x00%s", filepath.ToSlash(name), files[name])
	}
	var manifest map[string]any
	if err := json.Unmarshal([]byte(claudeManifest), &manifest); err != nil {
		panic(err) // embedded plugin manifest
	}
	version := fmt.Sprintf("%s-hive.h%x", manifest["version"], digest.Sum(nil)[:8])
	manifest["version"] = version
	data, _ := json.MarshalIndent(manifest, "", "  ")
	files[filepath.Join(dir, ".claude-plugin", "plugin.json")] = string(data) + "\n"
	files[filepath.Join(".claude-plugin", "marketplace.json")] = claudeCatalog + "\n"
	return files, version
}

type claudeSource struct{ Source, Path string }
type claudeInstall struct{ Scope, Version, InstallPath string }
type claudePluginState struct {
	market, enabled, registered bool
	install                     claudeInstall
}

// Inspect user scope directly. Running even a read-only Claude command can
// change its config or refresh other marketplaces during a dry run.
func inspectClaudePlugin(config, root string) (claudePluginState, error) {
	var state claudePluginState
	var settings struct {
		EnabledPlugins         map[string]json.RawMessage
		ExtraKnownMarketplaces map[string]struct{ Source claudeSource }
	}
	var known map[string]struct{ Source claudeSource }
	var installed struct{ Plugins map[string][]claudeInstall }
	for path, dest := range map[string]any{
		"settings.json":                   &settings,
		"plugins/known_marketplaces.json": &known,
		"plugins/installed_plugins.json":  &installed,
	} {
		data, err := os.ReadFile(filepath.Join(config, path))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil || json.Unmarshal(data, dest) != nil {
			return state, fmt.Errorf("cannot read Claude Code %s", path)
		}
	}
	src := claudeSource{"directory", root}
	if entry, ok := settings.ExtraKnownMarketplaces[claudeMarket]; ok {
		if entry.Source != src {
			return state, errors.New("hive-local points to another marketplace")
		}
		state.market = true
	}
	if entry, ok := known[claudeMarket]; ok {
		if entry.Source != src {
			return state, errors.New("Claude Code cached another hive-local marketplace")
		}
		state.market = true
	}
	for id, records := range installed.Plugins {
		if !strings.HasSuffix(id, "@"+claudeMarket) && !strings.HasPrefix(id, "hive@") {
			continue
		}
		// Marketplace removal also uninstalls other plugins and scopes.
		if id != claudeID || len(records) != 1 || records[0].Scope != "user" {
			return state, errors.New("another installation uses hive or hive-local")
		}
		state.install = records[0]
	}
	raw, present := settings.EnabledPlugins[claudeID]
	state.registered = present
	state.enabled = string(raw) == "true"
	return state, nil
}

func (p claudePluginState) exists() bool {
	return p.market || p.registered || p.install.Scope != ""
}

func (s *setup) claudePlugin() {
	const label = "Mention monitor"
	config := os.Getenv("CLAUDE_CONFIG_DIR")
	if config == "" {
		config = filepath.Join(s.home, ".claude")
	}
	if !filepath.IsAbs(config) {
		s.report(label, "error", "CLAUDE_CONFIG_DIR must be absolute")
		return
	}
	root := filepath.Join(s.home, ".agents", "marketplaces", "hive")
	files, version := claudeMarketplace()
	state, err := inspectClaudePlugin(config, root)
	if err != nil {
		s.report(label, "error", err.Error())
		return
	}
	owned := s.owned[claudeID]
	if (owned != "" && owned != config) || (owned == "" && state.exists() && s.mode != "doctor") {
		s.report(label, "skipped", "preserved externally managed Claude Code plugin")
		return
	}
	remove := s.mode == "uninstall"
	if remove && !state.exists() {
		if owned != "" && !s.dry {
			delete(s.owned, claudeID)
			s.report(label, "changed", "already absent")
		}
		s.bundle("Plugin files", root, files)
		return
	}
	if s.mode != "doctor" {
		for _, path := range []string{
			s.serverPath(),
			filepath.Join(config, "settings.json"),
			filepath.Join(config, "plugins", "known_marketplaces.json"),
			filepath.Join(config, "plugins", "installed_plugins.json"),
			filepath.Join(config, "plugins", "cache", claudeMarket, "hive", version),
		} {
			if err := unmanagedPath(path); err != nil {
				s.report(label, "warning", err.Error())
				return
			}
		}
	}
	if !remove {
		if state.registered && !state.enabled {
			s.report(label, "warning", "plugin disabled in Claude Code settings")
			return
		}
		if !s.bundle("Plugin files", root, files) {
			return
		}
		if state.active(config, version) {
			s.report(label, "ok", "invoke /hive:hive in an interactive session")
			return
		}
		if s.mode == "doctor" {
			s.report(label, "error", "missing or outdated plugin, run hive install claude")
			return
		}
	}
	if s.dry {
		s.report(label, "planned", s.mode+" "+claudeID+" at user scope")
		if remove {
			s.bundle("Plugin files", root, files)
		}
		return
	}
	// Claude may persist the marketplace before the plugin installation
	// completes. Record the attempt so a retry can finish or undo it.
	if !remove && owned == "" {
		s.owned[claudeID] = config
		s.save()
	}
	run := func(args ...string) bool {
		if _, err := s.run("claude", append([]string{"plugin"}, args...)...); err != nil {
			s.report(label, "error", "claude plugin "+args[0]+" failed: "+err.Error())
			return false
		}
		return true
	}
	if remove {
		if (state.install.Scope != "" || state.registered) && !run("uninstall", claudeID, "--scope", "user", "--keep-data") {
			return
		}
		if state.market && !run("marketplace", "remove", claudeMarket) {
			return
		}
	} else if state.install.Scope != "" && state.enabled && state.market {
		if !run("update", claudeID, "--scope", "user") {
			return
		}
	} else if !run("install", "--marketplace", root, "hive", "--scope", "user") {
		return
	}
	state, err = inspectClaudePlugin(config, root)
	if err != nil || (remove && state.exists()) || (!remove && !state.active(config, version)) {
		s.report(label, "error", "could not verify Claude Code plugin changes")
		return
	}
	if remove {
		delete(s.owned, claudeID)
		s.report(label, "changed", "removed "+claudeID)
		s.bundle("Plugin files", root, files)
	} else {
		s.owned[claudeID] = config
		s.report(label, "changed", "restart Claude Code and invoke /hive:hive")
	}
}

func (p claudePluginState) active(config, version string) bool {
	cache := filepath.Join(config, "plugins", "cache", claudeMarket, "hive", version)
	if !p.market || !p.enabled || p.install.Version != version || p.install.InstallPath != cache {
		return false
	}
	_, err := os.Stat(filepath.Join(cache, ".claude-plugin", "plugin.json"))
	return err == nil
}
