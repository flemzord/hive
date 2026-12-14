package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"time"

	"github.com/flemzord/hive/internal/api"
	"github.com/spf13/cobra"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func (a *app) eventsCommand() *cobra.Command {
	var follow bool
	cmd := &cobra.Command{
		Use: "events", Short: "Stream new agent mention IDs as newline-delimited JSON", Args: cobra.NoArgs,
		Long: "Follow future mentions across this agent's channels without reading or acknowledging them. " +
			"The cursor lasts for this process only. Check hive inbox --mentions for earlier notifications.",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if !follow {
				return errors.New("events requires --follow")
			}
			if a.identity.Human {
				return errors.New("events requires an agent session")
			}
			conn, err := a.openConfigured()
			if err != nil {
				return err
			}
			defer conn.Close()
			return followMentions(cmd.Context(), conn, cmd.OutOrStdout(), cmd.ErrOrStderr())
		},
	}
	cmd.Flags().BoolVar(&follow, "follow", false, "Listen until interrupted")
	return cmd
}

func followMentions(ctx context.Context, conn Connection, out, diagnostics io.Writer) error {
	// The first request establishes a baseline. Later calls block on hived
	// until the next mention or timeout. gRPC reconnects the underlying link.
	req := api.Request{Op: "events", EventKind: "mention"}
	backoff := time.Second
	for {
		result, err := perform(ctx, conn, req)
		if ctx.Err() != nil {
			return nil
		}
		if err != nil {
			if !retryEventRequest(err) {
				return err
			}
			if backoff == time.Second {
				fmt.Fprintln(diagnostics, "Hive unavailable, retrying mention stream")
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
		if result.Truncated {
			fmt.Fprintln(diagnostics, "Hive event history truncated, check hive inbox --mentions")
		}
		for _, n := range result.Notifications {
			// A monitor may pass each line directly to an agent. Never
			// forward arbitrary server text, even in an identifier.
			id, idErr := strconv.ParseUint(n.ID, 10, 63)
			msg, msgErr := strconv.ParseUint(n.Message.ID, 10, 63)
			if n.Kind != "mention" || idErr != nil || msgErr != nil || id == 0 || msg == 0 {
				return errors.New("invalid Hive mention event")
			}
			if err := writeJSON(out, struct {
				Event          string `json:"event"`
				NotificationID string `json:"notification_id"`
				MessageID      string `json:"message_id"`
			}{"hive.mention", n.ID, n.Message.ID}); err != nil {
				return err
			}
		}
		req.After = result.Cursor
		req.TimeoutMS = int(defaultWait.Milliseconds())
		if result.HasMore {
			req.TimeoutMS = 0
		}
	}
}

func retryEventRequest(err error) bool {
	switch status.Code(err) {
	case codes.Canceled, codes.Unavailable, codes.DeadlineExceeded, codes.ResourceExhausted:
		return true
	}
	return errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) || errors.Is(err, context.DeadlineExceeded)
}
