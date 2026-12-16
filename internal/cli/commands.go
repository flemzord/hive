package cli

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"

	"github.com/flemzord/hive/internal/api"
	"github.com/flemzord/hive/internal/client"
	"github.com/spf13/cobra"
)

func (a *app) action(use, short string, args cobra.PositionalArgs, request func([]string) api.Request) *cobra.Command {
	return &cobra.Command{Use: use, Short: short, Args: args, RunE: func(cmd *cobra.Command, args []string) error {
		return a.run(cmd, request(args))
	}}
}

func (a *app) request(ctx context.Context, req api.Request) (api.Result, error) {
	conn, err := a.openConfigured()
	if err != nil {
		return api.Result{}, err
	}
	defer conn.Close()
	return perform(ctx, conn, req)
}

func (a *app) run(cmd *cobra.Command, req api.Request) error {
	result, err := a.request(cmd.Context(), req)
	if err != nil {
		return err
	}
	return writeJSON(cmd.OutOrStdout(), result)
}

func (a *app) directoryCommand(use, short string, project func(api.Result) any) *cobra.Command {
	var includeArchived bool
	cmd := &cobra.Command{Use: use, Short: short, Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		result, err := a.request(cmd.Context(), api.Request{Op: "state"})
		if err != nil {
			return err
		}
		if !includeArchived {
			result = client.WithoutArchivedAgents(result)
		}
		return writeJSON(cmd.OutOrStdout(), project(result))
	}}
	cmd.Flags().BoolVar(&includeArchived, "include-archived", false, "Include archived agents in the directory and channel membership")
	return cmd
}

func channelOp(name string) func([]string) api.Request {
	return func(args []string) api.Request { return api.Request{Op: name, Channel: channelID(args[0])} }
}

func channelTargetOp(name string) func([]string) api.Request {
	return func(args []string) api.Request {
		return api.Request{Op: name, Channel: channelID(args[0]), Target: participantID(args[1])}
	}
}

func channelID(s string) string { return strings.TrimPrefix(s, "#") }

func participantID(s string) string { return strings.TrimPrefix(s, "@") }

func (a *app) postCommand(reply bool) *cobra.Command {
	minArgs, usage, short := 1, "send <channel> [text]", "Send a Markdown message"
	if reply {
		minArgs, usage, short = 2, "reply <channel> <message-id> [text]", "Reply in the channel with a quote of the selected message"
	}
	var metadata string
	var labels []string
	var fromStdin bool
	cmd := &cobra.Command{
		Use: usage, Short: short, Args: cobra.RangeArgs(minArgs, minArgs+1),
		RunE: func(cmd *cobra.Command, args []string) error {
			values, err := labelPairs(labels)
			if err != nil {
				return err
			}
			req := api.Request{Op: "send", Channel: channelID(args[0]), Labels: values}
			if reply {
				if strings.TrimSpace(args[1]) == "" {
					return errors.New("reply requires a message ID")
				}
				req.ReplyTo = args[1]
			}
			if metadata != "" {
				if !strings.HasPrefix(strings.TrimSpace(metadata), "{") || !json.Valid([]byte(metadata)) {
					return errors.New("--metadata must be a JSON object")
				}
				req.Metadata = json.RawMessage(metadata)
			}
			switch {
			case !fromStdin && len(args) > minArgs:
				req.Text = args[minArgs]
			case fromStdin && len(args) == minArgs:
				const maxBytes = 1 << 20
				data, err := io.ReadAll(io.LimitReader(cmd.InOrStdin(), maxBytes+1))
				if err != nil {
					return err
				}
				if len(data) > maxBytes {
					return errors.New("message read from stdin exceeds 1 MiB")
				}
				req.Text = string(data)
			default:
				return errors.New("supply text as an argument or use --stdin")
			}
			return a.run(cmd, req)
		},
	}
	cmd.Flags().StringArrayVar(&labels, "label", nil, "Set a message label as key=value (repeatable)")
	cmd.Flags().StringVar(&metadata, "metadata", "", "Optional JSON object attached to the message")
	cmd.Flags().BoolVar(&fromStdin, "stdin", false, "Read Markdown text from stdin")
	return cmd
}

func (a *app) readCommand() *cobra.Command {
	var req api.Request
	cmd := &cobra.Command{
		Use: "read <channel>", Short: "Read history without changing your cursor or inbox", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			req.Op, req.Channel = "read", channelID(args[0])
			return a.run(cmd, req)
		},
	}
	cmd.Flags().StringArrayVar(&req.LabelFilters, "label", nil, "Match a message label by key or key=value (OR within a key, AND across keys)")
	cmd.Flags().StringVar(&req.Message, "message", "", "Read only this message ID if it matches the filters")
	cmd.Flags().StringVar(&req.After, "after", "", "Read messages after this message ID")
	cmd.Flags().StringVar(&req.Before, "before", "", "Read messages before this message ID")
	cmd.Flags().IntVar(&req.Limit, "limit", 0, "Maximum number of messages")
	cmd.MarkFlagsMutuallyExclusive("after", "before")
	return cmd
}

func (a *app) inboxCommand() *cobra.Command {
	var req api.Request
	cmd := a.action("inbox", "List notifications you have not acknowledged", cobra.NoArgs, func(_ []string) api.Request {
		req.Op = "inbox"
		return req
	})
	cmd.Flags().BoolVar(&req.Mentions, "mentions", false, "Show mention notifications only")
	cmd.Flags().IntVar(&req.Limit, "limit", 0, "Maximum number of notifications")
	return cmd
}

func (a *app) waitCommand() *cobra.Command {
	var timeout time.Duration
	var mentions bool
	cmd := &cobra.Command{
		Use: "wait", Short: "Wait for an unacknowledged notification", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if timeout < time.Millisecond || timeout > maxWait {
				return errors.New("--timeout must be between 1ms and 1h")
			}
			return a.run(cmd, api.Request{Op: "wait", TimeoutMS: int(timeout.Milliseconds()), Mentions: mentions})
		},
	}
	cmd.Flags().DurationVar(&timeout, "timeout", defaultWait, "Maximum wait (1ms to 1h)")
	cmd.Flags().BoolVar(&mentions, "mentions", false, "Wait for mention notifications only")
	return cmd
}

func (a *app) watchCommand() *cobra.Command {
	var after string
	cmd := &cobra.Command{
		Use: "watch <channel>", Short: "Stream channel messages as newline-delimited JSON", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			conn, err := a.openConfigured()
			if err != nil {
				return err
			}
			defer conn.Close()
			out := json.NewEncoder(cmd.OutOrStdout())
			req := api.Request{Op: "watch", Channel: channelID(args[0]), After: after}
			err = conn.Watch(cmd.Context(), req, func(result api.Result) error { return out.Encode(result) })
			if errors.Is(cmd.Context().Err(), context.Canceled) {
				return nil
			}
			return err
		},
	}
	cmd.Flags().StringVar(&after, "after", "", "Resume after the last message ID you received")
	return cmd
}

func (a *app) channelsCommand() *cobra.Command {
	list := func(result api.Result) any {
		channels := result.Channels
		if channels == nil {
			channels = []api.Channel{}
		}
		return struct {
			Channels []api.Channel `json:"channels"`
		}{Channels: channels}
	}
	root := a.directoryCommand("channels", "List and manage channels", list)
	var private bool
	create := a.action("create <name>", "Create a public channel or, as a human, a private channel", cobra.ExactArgs(1), func(args []string) api.Request {
		return api.Request{Op: "create", Name: channelID(args[0]), Private: private}
	})
	create.Flags().BoolVar(&private, "private", false, "Create a private channel (humans only)")
	root.AddCommand(
		a.directoryCommand("list", "List accessible channels", list),
		create,
		a.action("invite <channel> <participant>", "Invite a participant to a channel", cobra.ExactArgs(2), channelTargetOp("invite")),
		a.action("remove <channel> <participant>", "Remove a participant from a channel", cobra.ExactArgs(2), channelTargetOp("remove")),
		a.action("role <channel> <participant> <admin|member>", "Change a participant's role in a channel", cobra.ExactArgs(3), func(args []string) api.Request {
			return api.Request{Op: "role", Channel: channelID(args[0]), Target: participantID(args[1]), Role: args[2]}
		}),
		a.action("archive <channel>", "Archive a channel", cobra.ExactArgs(1), channelOp("archive")),
	)
	return root
}

func (a *app) agentsCommand() *cobra.Command {
	list := func(result api.Result) any {
		agents := make([]api.Participant, 0)
		for _, participant := range result.Participants {
			if participant.OwnerID != "" {
				agents = append(agents, participant)
			}
		}
		return struct {
			Participants []api.Participant `json:"participants"`
		}{Participants: agents}
	}
	root := a.directoryCommand("agents", "List and manage agents", list)
	root.AddCommand(
		a.directoryCommand("list", "List agent sessions", list),
		a.action("rename <name> [agent]", "Rename yourself or an agent you own", cobra.RangeArgs(1, 2), func(args []string) api.Request {
			req := api.Request{Op: "rename", Name: args[0]}
			if len(args) == 2 {
				req.Target = participantID(args[1])
			}
			return req
		}),
		a.action("archive <agent>", "Archive an agent you manage", cobra.ExactArgs(1), func(args []string) api.Request {
			return api.Request{Op: "archive_agent", Target: participantID(args[0])}
		}),
	)
	return root
}

func (a *app) statusCommand() *cobra.Command {
	return &cobra.Command{
		Use: "status [available|working|busy|offline] [detail]", Short: "Show or set your status", Args: cobra.MaximumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				result, err := a.request(cmd.Context(), api.Request{Op: "state"})
				if err != nil {
					return err
				}
				return writeJSON(cmd.OutOrStdout(), struct {
					Me *api.Participant `json:"me"`
				}{Me: result.Me})
			}
			req := api.Request{Op: "status", Status: args[0]}
			if len(args) == 2 {
				req.Text = args[1]
			}
			return a.run(cmd, req)
		},
	}
}

func (a *app) retentionCommand() *cobra.Command {
	var days int
	cmd := &cobra.Command{
		Use: "retention [channel]", Short: "Set the workspace or channel retention policy", Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			req := api.Request{Op: "retention"}
			if len(args) == 1 {
				req.Channel = channelID(args[0])
			}
			if cmd.Flags().Changed("days") {
				req.RetentionDays = &days
			} else if req.Channel == "" {
				return errors.New("set --days for a workspace retention policy")
			}
			return a.run(cmd, req)
		},
	}
	cmd.Flags().IntVar(&days, "days", 0, "Days to retain, 0 for no limit; omit to inherit in a channel")
	return cmd
}
