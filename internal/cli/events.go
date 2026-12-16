package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/flemzord/hive/internal/api"
	"github.com/flemzord/hive/internal/client"
	"github.com/spf13/cobra"
)

func (a *app) eventsCommand() *cobra.Command {
	var follow bool
	var channel string
	var filters []string
	var maxEvents int
	cmd := &cobra.Command{
		Use: "events", Short: "Stream new mentions or message label matches as newline-delimited JSON", Args: cobra.NoArgs,
		Long: "Follow future mentions without reading or acknowledging them. With --label, follow messages " +
			"that start matching the filters in one joined channel instead. The cursor lasts for this process only.",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if !follow {
				return errors.New("events requires --follow")
			}
			if a.identity.Human {
				return errors.New("events requires an agent session")
			}
			if maxEvents < 0 {
				return errors.New("--max-events must be nonnegative")
			}
			ref := channelID(strings.TrimSpace(channel))
			if ref == "" && (len(filters) > 0 || cmd.Flags().Changed("channel")) {
				return errors.New("expected a nonempty --channel for this event stream")
			}
			conn, err := a.openConfigured()
			if err != nil {
				return err
			}
			defer conn.Close()
			req := api.Request{Op: "events", EventKind: "mention"}
			if ref != "" {
				// Pin the channel ID for the entire stream, including reconnects.
				res, err := perform(cmd.Context(), conn, api.Request{Op: "read", Channel: ref, Limit: 1})
				if err != nil {
					return err
				}
				if res.Channel == nil || !eventChannelID.MatchString(res.Channel.ID) || res.Channel.Archived {
					return errors.New("expected an active Hive channel")
				}
				req.Channel = res.Channel.ID
			}
			if len(filters) > 0 {
				req.EventKind, req.LabelFilters = "label_match", filters
			}
			return followEvents(cmd.Context(), conn, cmd.OutOrStdout(), cmd.ErrOrStderr(), req, maxEvents)
		},
	}
	cmd.Flags().BoolVar(&follow, "follow", false, "Listen until interrupted")
	cmd.Flags().StringVar(&channel, "channel", "", "Follow one joined channel by name or ID (required with --label)")
	cmd.Flags().StringArrayVar(&filters, "label", nil, "Match a message label by key or key=value (OR within a key, AND across keys)")
	cmd.Flags().IntVar(&maxEvents, "max-events", 0, "Stop after this many signals (0 for unlimited)")
	return cmd
}

func followEvents(ctx context.Context, conn Connection, out, diagnostics io.Writer, req api.Request, maxEvents int) error {
	// The first request establishes a baseline. Later calls block on hived
	// until the next event or timeout. gRPC reconnects the underlying link.
	backoff := time.Second
	for {
		result, err := perform(ctx, conn, req)
		if ctx.Err() != nil {
			return nil
		}
		if err != nil {
			if !client.RetryEventRequest(err) {
				return err
			}
			if backoff == time.Second {
				fmt.Fprintln(diagnostics, "Hive unavailable, retrying event stream")
			}
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(backoff):
			}
			backoff = min(backoff*2, 30*time.Second)
			continue
		}
		backoff = time.Second
		// Earlier servers ignored the long-poll fields and omitted Me.
		if result.Cursor == "" || (!result.TimedOut && (result.Me == nil || result.Me.ID == "")) {
			return errors.New("update hived to enable event streaming")
		}
		if req.After == "" && len(result.Notifications) != 0 {
			return errors.New("unexpected events in Hive stream baseline")
		}
		if req.After == result.Cursor && (!result.TimedOut || len(result.Notifications) != 0) {
			return errors.New("Hive event cursor did not advance")
		}
		if result.Truncated {
			if req.EventKind == "label_match" {
				fmt.Fprintln(diagnostics, "Hive event history truncated, check current matches with hive read --label")
			} else {
				fmt.Fprintln(diagnostics, "Hive event history truncated, check hive inbox --mentions")
			}
		}
		for _, n := range result.Notifications {
			if err := writeEvent(out, req, n); err != nil {
				return err
			}
			if maxEvents > 0 {
				maxEvents--
				if maxEvents == 0 {
					return nil
				}
			}
		}
		req.After = result.Cursor
		req.TimeoutMS = int(defaultWait.Milliseconds())
		if result.HasMore {
			req.TimeoutMS = 0
		}
	}
}

// A monitor may pass each line directly to an agent. Never forward arbitrary
// server text, even in an identifier. Label matches have no inbox entry.
func writeEvent(out io.Writer, req api.Request, n api.Notification) error {
	id, idErr := strconv.ParseUint(n.ID, 10, 63)
	msg, msgErr := strconv.ParseUint(n.Message.ID, 10, 63)
	if n.Kind != req.EventKind || (req.Channel != "" && n.Message.ChannelID != req.Channel) ||
		idErr != nil || msgErr != nil || id == 0 || msg == 0 {
		return errors.New("invalid Hive event")
	}
	if req.EventKind == "label_match" {
		return writeJSON(out, struct {
			Event     string `json:"event"`
			EventID   string `json:"event_id"`
			ChannelID string `json:"channel_id"`
			MessageID string `json:"message_id"`
		}{"hive.label_match", n.ID, req.Channel, n.Message.ID})
	}
	return writeJSON(out, struct {
		Event          string `json:"event"`
		NotificationID string `json:"notification_id"`
		MessageID      string `json:"message_id"`
	}{"hive.mention", n.ID, n.Message.ID})
}
