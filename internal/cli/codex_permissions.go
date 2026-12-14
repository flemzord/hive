package cli

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"
	"golang.org/x/term"
)

// Keep this list explicit. Neither new tools nor changes to the MCP entry
// inherit an old approval.
var codexMessagingTools = []string{"hive_state", "hive_join", "hive_listen", "hive_unlisten", "hive_inbox", "hive_read", "hive_send", "hive_reply", "hive_ack"}

func approvalKey(path string) string { return "codex-approvals:" + path }
func approvalHash(server string) string {
	return fingerprint([]byte(server + "\n" + strings.Join(codexMessagingTools, "\n")))
}

func (s *setup) revoking() bool { return s.approveCodex != nil && !*s.approveCodex }

func (s *setup) revokeCodex() {
	key := approvalKey(s.serverPath())
	if s.owned[key] == "" {
		return
	}
	if s.dry {
		s.report("Approvals", "planned", "remove Hive messaging approval for hive codex")
		return
	}
	delete(s.owned, key)
	s.report("Approvals", "changed", "removed Hive messaging approval for future hive codex sessions")
}

type codexPolicy struct {
	Approval any `toml:"approval_policy"`
	Servers  struct {
		Hive struct {
			Default  string   `toml:"default_tools_approval_mode"`
			Enabled  []string `toml:"enabled_tools"`
			Disabled []string `toml:"disabled_tools"`
			Tools    map[string]struct {
				Mode string `toml:"approval_mode"`
			} `toml:"tools"`
		} `toml:"hive"`
	} `toml:"mcp_servers"`
}

func (s *setup) codexPermissions() {
	const label = "Approvals"
	const hint = "hive install codex --approve-codex-tools"
	path := s.serverPath()
	if s.revoking() {
		return
	}
	hash, matched, err := readServer(path)
	if err != nil || !matched && (!s.dry || hash != "") {
		return
	}
	var policy codexPolicy
	if _, err := toml.DecodeFile(path, &policy); err != nil && !errors.Is(err, os.ErrNotExist) {
		s.report(label, "error", "cannot read Codex permissions in "+path)
		return
	}
	server := policy.Servers.Hive
	var disabled, pending []string
	for _, tool := range codexMessagingTools {
		if server.Enabled != nil && !slices.Contains(server.Enabled, tool) || slices.Contains(server.Disabled, tool) {
			disabled = append(disabled, tool)
			continue
		}
		if firstValue(server.Tools[tool].Mode, server.Default) != "approve" {
			pending = append(pending, tool)
		}
	}
	if len(disabled) > 0 {
		s.report("Tool filters", "warning", "Codex excludes "+strings.Join(disabled, ", ")+" in "+path+". Hive keeps these filters.")
	}
	key := approvalKey(path)
	grant := approvalHash(hash)
	if s.owned[key] == grant && matched {
		s.report(label, "ok", "Hive messaging approved in hive codex only. Revoke with "+hint+"=false")
		return
	}
	if s.owned[key] != "" {
		s.report(label, "warning", "Hive MCP entry or tool list changed. Previous approval is inactive.")
	}
	if len(pending) == 0 && len(disabled) == len(codexMessagingTools) {
		return
	}
	if len(pending) == 0 && s.approveCodex == nil {
		s.report(label, "ok", "enabled Hive messaging tools already approved in Codex")
		return
	}
	if len(pending) > 0 && s.approveCodex == nil {
		if policy.Approval == "never" {
			s.report(label, "warning", "approval_policy=never prevents prompts. Calls may be blocked: "+strings.Join(pending, ", ")+". Try hive codex -a on-request.")
		} else if settings, ok := policy.Approval.(map[string]any); ok {
			if granular, ok := settings["granular"].(map[string]any); ok && granular["mcp_elicitations"] == false {
				s.report(label, "warning", "Codex disables MCP elicitation prompts. Review approval_policy.granular.mcp_elicitations.")
			}
		}
	}

	detail := "Allow " + strings.Join(codexMessagingTools, ", ") + " without prompts in hive codex. This includes sending messages and starting paid turns."
	if s.approveCodex == nil {
		if s.mode != "install" || s.dry || !terminal(s.in) || !terminal(s.out) {
			s.report(label, "optional", detail+" Run "+hint)
			return
		}
		fmt.Fprint(s.out, detail+" Approve? [y/N] ")
		reply, err := bufio.NewReader(s.in).ReadString('\n')
		answer := strings.ToLower(strings.TrimSpace(reply))
		if err != nil || answer != "y" && answer != "yes" {
			s.report(label, "skipped", "Codex permissions unchanged")
			return
		}
	}
	if s.dry {
		s.report(label, "planned", detail)
		return
	}
	s.owned[key] = grant
	s.report(label, "changed", "approved Hive messaging only in hive codex. Revoke with "+hint+"=false")
}

func terminal(v any) bool {
	f, ok := v.(*os.File)
	return ok && term.IsTerminal(int(f.Fd()))
}

// Profiles and command-line overrides may replace the user MCP entry.
// The saved consent only covers the base configuration.
func codexConfigOverride(args []string) bool {
	for _, arg := range args {
		if arg == "--" {
			break
		}
		key, _, _ := strings.Cut(arg, "=")
		if key == "--profile" || key == "--config" || strings.HasPrefix(arg, "-p") || strings.HasPrefix(arg, "-c") {
			return true
		}
	}
	return false
}
