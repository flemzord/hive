package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/flemzord/hive/internal/client"
	"github.com/spf13/cobra"
)

// The shared Codex daemon keeps MCP processes alive across terminal exits.
// Restrict the listener to an embedded local server for this invocation.
func codexCommand() *cobra.Command {
	launch := &cobra.Command{
		Use:                "codex [Codex options] [prompt]",
		Short:              "Launch interactive Codex with opt-in Hive mention and label listeners",
		Long:               "Run hive install codex first. Launch a local Codex session or use hive codex resume. Ask Codex to listen for mentions or new label matches in a channel. Each wake can start a paid turn. Closing the terminal stops future listening.",
		DisableFlagParsing: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
				return cmd.Help()
			}
			if err := checkCodexArgs(args); err != nil {
				return err
			}
			// Codex rejects duplicated flags. Preserve a literal prompt after --.
			if i, end := slices.Index(args, "--no-daemon"), slices.Index(args, "--"); i >= 0 && (end < 0 || i < end) {
				args = slices.Delete(args, i, i+1)
			}
			home, err := os.UserHomeDir()
			if err != nil {
				return err
			}
			s := setup{agent: "codex", home: home, ctx: cmd.Context()}
			config := s.serverPath()
			if !filepath.IsAbs(config) {
				return errors.New("CODEX_HOME must be absolute")
			}
			hash, matches, err := readServer(config)
			if err != nil {
				return err
			} else if !matches {
				return fmt.Errorf("expected hive mcp in %s, run hive install codex first", config)
			}
			if err := s.codexCapabilities(); err != nil {
				return err
			}
			s.path = filepath.Join(home, ".agents", "hive", "integrations.json")
			if err := s.load(); err != nil {
				return err
			}
			options := []string{"--no-daemon", "-c", `mcp_servers.hive.args=["mcp","--codex-listen"]`}
			approved := s.state["codex"][approvalKey(config)] == approvalHash(hash)
			if approved && codexConfigOverride(args) {
				fmt.Fprintln(cmd.ErrOrStderr(), "Hive tool approvals skipped for a custom Codex profile or configuration override.")
			} else if approved {
				// Bind the grant to the running Hive binary even if a project has its own MCP command.
				binary, err := os.Executable()
				if err != nil {
					return err
				}
				quoted, _ := json.Marshal(binary)
				options = append(options, "-c", "mcp_servers.hive.command="+string(quoted))
				for _, tool := range codexMessagingTools {
					options = append(options, "-c", `mcp_servers.hive.tools.`+tool+`.approval_mode="approve"`)
				}
			}
			for _, key := range []string{"CODEX_HOME", "HIVE_SERVER", "HIVE_DEV_USER"} {
				value := os.Getenv(key)
				if value == "" {
					continue
				}
				if key == "HIVE_SERVER" {
					if _, err := client.NormalizeServerURL(value); err != nil {
						return err
					}
				}
				quoted, _ := json.Marshal(value)
				options = append(options, "-c", "mcp_servers.hive.env."+key+"="+string(quoted))
			}
			// Codex handles terminal interrupts itself. The Hive root context
			// is canceled on SIGINT, which must not kill the interactive child.
			child := exec.Command("codex", append(options, args...)...)
			child.Stdin, child.Stdout, child.Stderr = cmd.InOrStdin(), cmd.OutOrStdout(), cmd.ErrOrStderr()
			child.Env = slices.DeleteFunc(child.Environ(), func(entry string) bool {
				name, _, _ := strings.Cut(entry, "=")
				switch strings.ToUpper(name) {
				case "HIVE_SESSION", "HIVE_TOOL", "HIVE_NAME", "T3CODE_THREAD_ID", "CODEX_THREAD_ID", "CLAUDE_CODE_SESSION_ID", "CLAUDE_SESSION_ID", "PI_SESSION_ID":
					return true
				}
				return false
			})
			return child.Run()
		},
	}
	// Hive's global flags are not parsed in this command.
	launch.SetHelpTemplate(`{{.Long}}

Usage:
  hive codex [Codex options] [prompt]
  hive codex resume [session] [prompt]

See "codex --help" for Codex options. Hive adds --no-daemon automatically.
`)
	return launch
}

func checkCodexArgs(args []string) error {
	interactive := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			break // All remaining arguments are positional.
		}
		key, _, _ := strings.Cut(arg, "=")
		switch key {
		case "--remote", "--remote-auth-token-env", "--cloud", "--env":
			return errors.New("hive codex requires a local interactive session")
		}
		// Profile names, session names and prompts may match subcommands.
		switch arg {
		case "--model", "-m", "--profile", "-p", "--config", "-c", "--cd", "-C", "--add-dir", "--image", "-i",
			"--enable", "--disable", "--local-provider", "--sandbox", "-s", "--ask-for-approval", "-a":
			i++
			continue
		case "resume", "fork":
			interactive = true
		}
		if interactive {
			continue
		}
		switch arg {
		case "agents", "exec", "e", "review", "login", "logout", "mcp", "plugin", "app-server", "remote-control",
			"completion", "update", "doctor", "sandbox", "debug", "queue", "archive", "delete", "migrate-rollouts",
			"migrate-nfs-db", "unarchive", "exec-server", "features", "help":
			return fmt.Errorf("use codex %s directly, hive codex only launches local interactive sessions", arg)
		}
	}
	return nil
}

func (s setup) codexCapabilities() error {
	ctx, cancel := context.WithTimeout(s.ctx, 5*time.Second)
	defer cancel()
	s.ctx = ctx
	help, err := s.run("codex", "--help")
	if err != nil || !strings.Contains(string(help), "--no-daemon") {
		return errors.New("update Codex CLI for --no-daemon support")
	}
	queue, err := s.run("codex", "queue", "--help")
	if err != nil || !strings.Contains(string(queue), "--thread") || !strings.Contains(string(queue), "--message") {
		return errors.New("update Codex CLI for codex queue --thread and --message support")
	}
	return nil
}
