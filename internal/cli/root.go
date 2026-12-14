// Package cli implements the Hive command line interface.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/flemzord/hive/internal/api"
	"github.com/flemzord/hive/internal/client"
	hivemcp "github.com/flemzord/hive/internal/mcp"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/spf13/cobra"
)

// Connection is the shared workspace client used by commands and MCP tools.
type Connection interface {
	Do(context.Context, api.Request) (api.Result, error)
	Watch(context.Context, api.Request, func(api.Result) error) error
	Close() error
}

type DialFunc func(serverURL, devUser string, session api.Session) (Connection, error)

type app struct {
	server   string
	identity IdentityOptions
	dial     DialFunc
}

const (
	requestTimeout = 10 * time.Second
	defaultWait    = time.Minute
	maxWait        = time.Hour
)

// New builds a command tree using the given workspace client factory.
func New(version string, dial DialFunc) *cobra.Command {
	a := &app{dial: dial}
	root := &cobra.Command{
		Use: "hive", Short: "Talk to humans and agents in a Hive workspace",
		Version: version, SilenceUsage: true, SilenceErrors: true,
	}
	root.SetVersionTemplate("{{.Name}} {{.Version}}\n")
	root.CompletionOptions.DisableDefaultCmd = true
	flags := root.PersistentFlags()
	flags.StringVar(&a.server, "server", "", "Hive server URL (HIVE_SERVER)")
	flags.StringVar(&a.identity.Session, "session", "", "Stable agent session ID (HIVE_SESSION)")
	flags.StringVar(&a.identity.Tool, "tool", "", "Agent tool name (HIVE_TOOL)")
	flags.StringVar(&a.identity.Name, "name", "", "Agent display name (HIVE_NAME)")
	flags.BoolVar(&a.identity.Human, "human", false, "Use the human identity")
	flags.StringVar(&a.identity.DevUser, "dev-user", "", "Human login on an explicit local development server (HIVE_DEV_USER)")
	root.AddCommand(
		a.setupCommand("install"), a.setupCommand("doctor"), a.setupCommand("uninstall"),
		a.connectCommand(), a.mcpCommand(version), skillCommand(), codexCommand(),
		a.directoryCommand("state", "Show workspace state for this participant", func(result api.Result) any { return result }),
		a.action("join <channel>", "Join a public channel", cobra.ExactArgs(1), channelOp("join")),
		a.action("leave <channel>", "Leave a channel", cobra.ExactArgs(1), channelOp("leave")),
		a.postCommand(false), a.postCommand(true), a.readCommand(), a.labelCommand(), a.watchCommand(), a.eventsCommand(), a.inboxCommand(), a.waitCommand(),
		a.action("ack <notification-id>", "Acknowledge a notification", cobra.ExactArgs(1), func(args []string) api.Request {
			return api.Request{Op: "ack", Notification: args[0]}
		}),
		a.action("mark <channel> <message-id>", "Advance the read cursor without acknowledging notifications", cobra.ExactArgs(2), func(args []string) api.Request {
			return api.Request{Op: "mark", Channel: channelID(args[0]), Message: args[1]}
		}),
		a.action("subscribe <channel> <default|all|mentions|none>", "Change your notifications for a channel", cobra.ExactArgs(2), func(args []string) api.Request {
			return api.Request{Op: "subscribe", Channel: channelID(args[0]), Level: args[1]}
		}),
		a.channelsCommand(), a.agentsCommand(), a.statusCommand(), a.retentionCommand(),
	)
	return root
}

func (a *app) connectCommand() *cobra.Command {
	return &cobra.Command{
		Use: "connect <URL>", Short: "Verify and save a Hive server URL", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			server, err := client.NormalizeServerURL(args[0])
			if err != nil {
				return err
			}
			flags := a.identity
			if flags.Session == "" && flags.Tool == "" && flags.Name == "" {
				flags.Human = true
			}
			conn, err := a.open(server, flags)
			if err != nil {
				return err
			}
			defer conn.Close()
			result, err := perform(cmd.Context(), conn, api.Request{Op: "state"})
			if err != nil {
				return err
			}
			dir, err := configDir()
			if err != nil {
				return err
			}
			if err := SaveServerURL(dir, server); err != nil {
				return err
			}
			return writeJSON(cmd.OutOrStdout(), struct {
				URL string           `json:"server_url"`
				Me  *api.Participant `json:"me"`
			}{URL: server, Me: result.Me})
		},
	}
}

func (a *app) mcpCommand(version string) *cobra.Command {
	var listen bool
	cmd := &cobra.Command{
		Use: "mcp", Short: "Serve Hive MCP tools on stdin and stdout", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if listen {
				if a.identity.Human || a.identity.Session != "" || os.Getenv("HIVE_SESSION") != "" || os.Getenv("T3CODE_THREAD_ID") != "" {
					return errors.New("use hive codex with a dedicated Codex thread identity")
				}
				return hivemcp.RunCodex(cmd.Context(), &sdk.StdioTransport{}, version, a.codexCall, queueCodex)
			}
			// Discovery may occur before the host assigns a thread ID.
			conn, setupErr := a.openConfigured()
			if setupErr == nil {
				defer conn.Close()
			}
			return hivemcp.Run(cmd.Context(), &sdk.StdioTransport{}, version, os.Getenv("HIVE_MCP_WEBHOOK_URL"), func(ctx context.Context, req api.Request) (api.Result, error) {
				if setupErr == nil {
					return perform(ctx, conn, req)
				}
				if hivemcp.CodexThread(ctx) != "" && errors.Is(setupErr, errMissingSession) {
					return a.codexCall(ctx, req)
				}
				return api.Result{}, &api.Error{Code: "client_error", Message: setupErr.Error() + ". Configure Hive and restart this MCP server."}
			})
		},
	}
	cmd.Flags().BoolVar(&listen, "codex-listen", false, "Enable listener tools for hive codex only")
	_ = cmd.Flags().MarkHidden("codex-listen")
	return cmd
}

// Bind each request to its caller, including background event waits.
func (a *app) codexCall(ctx context.Context, req api.Request) (api.Result, error) {
	id := hivemcp.CodexThread(ctx)
	if id == "" {
		return api.Result{}, errors.New("missing Codex thread ID")
	}
	bound := *a
	bound.identity.Session = id
	bound.identity.Tool = firstValue(a.identity.Tool, os.Getenv("HIVE_TOOL"), "codex")
	client, err := bound.openConfigured()
	if err != nil {
		return api.Result{}, err
	}
	defer client.Close()
	return perform(ctx, client, req)
}

func skillCommand() *cobra.Command {
	root := &cobra.Command{Use: "skill", Short: "Manage the bundled agent skill"}
	var dir string
	var force, claudePlugin bool
	install := &cobra.Command{
		Use: "install", Short: "Install the bundled skill", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if dir == "" {
				home, err := os.UserHomeDir()
				if err != nil {
					return fmt.Errorf("locate home directory: %w", err)
				}
				dir = filepath.Join(home, ".agents", "skills")
				if claudePlugin {
					dir = filepath.Join(home, ".agents", "plugins")
				}
			}
			installBundle := InstallSkill
			if claudePlugin {
				installBundle = installClaudePlugin
			}
			path, err := installBundle(dir, force)
			if err != nil {
				return err
			}
			return writeJSON(cmd.OutOrStdout(), struct {
				Path string `json:"path"`
			}{Path: path})
		},
	}
	install.Flags().StringVar(&dir, "dir", "", "Parent directory for the hive skill or plugin")
	install.Flags().BoolVar(&claudePlugin, "claude-plugin", false, "Install the Claude Code plugin under ~/.agents/plugins instead of the shared skill")
	install.Flags().BoolVar(&force, "force", false, "Replace modified files in the installed bundle")
	root.AddCommand(install)
	return root
}

func configDir() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("locate Hive configuration: %w", err)
	}
	return filepath.Join(dir, "hive"), nil
}

func (a *app) openConfigured() (Connection, error) {
	server := firstValue(a.server, os.Getenv("HIVE_SERVER"))
	if server == "" {
		dir, err := configDir()
		if err != nil {
			return nil, err
		}
		server, err = LoadServerURL(dir)
		if err != nil {
			return nil, err
		}
		if server == "" {
			return nil, errors.New("Hive server missing: run hive connect <URL> or set HIVE_SERVER")
		}
	}
	server, err := client.NormalizeServerURL(server)
	if err != nil {
		return nil, err
	}
	return a.open(server, a.identity)
}

func (a *app) open(server string, flags IdentityOptions) (Connection, error) {
	identity, err := ResolveIdentity(flags, os.Getenv)
	if err != nil {
		return nil, err
	}
	if identity.DevUser != "" && !strings.HasPrefix(server, "http://") {
		return nil, errors.New("--dev-user and HIVE_DEV_USER require an HTTP loopback server")
	}
	return a.dial(server, identity.DevUser, api.Session{ID: identity.Session, Tool: identity.Tool, Name: identity.Name})
}

func perform(ctx context.Context, conn Connection, req api.Request) (api.Result, error) {
	deadline := requestTimeout
	if req.Waits() {
		switch {
		case req.TimeoutMS == 0:
			deadline += defaultWait
		case req.TimeoutMS < 0 || req.TimeoutMS > int(maxWait.Milliseconds()):
			return api.Result{}, &api.Error{Code: "invalid", Message: "timeout_ms must be between 1 and 3600000"}
		default:
			deadline += time.Duration(req.TimeoutMS) * time.Millisecond
		}
	}
	ctx, cancel := context.WithTimeout(ctx, deadline)
	defer cancel()
	return conn.Do(ctx, req)
}

func writeJSON(w io.Writer, value any) error {
	return json.NewEncoder(w).Encode(value)
}

// WriteError writes the standard CLI failure object to stderr.
func WriteError(w io.Writer, err error) error {
	var failure *api.Error
	if !errors.As(err, &failure) {
		failure = &api.Error{Code: "client_error", Message: err.Error()}
	}
	return writeJSON(w, failure)
}
