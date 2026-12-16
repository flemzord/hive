package cli

import (
	"errors"
	"fmt"
	"strings"

	"github.com/flemzord/hive/internal/api"
	"github.com/spf13/cobra"
)

func labelPairs(pairs []string) (map[string]string, error) {
	if len(pairs) == 0 {
		return nil, nil
	}
	values := make(map[string]string, len(pairs))
	for _, pair := range pairs {
		key, value, ok := strings.Cut(pair, "=")
		if !ok || key == "" || strings.TrimSpace(value) == "" {
			return nil, errors.New("expected a label in key=value form")
		}
		if _, exists := values[key]; exists {
			return nil, fmt.Errorf("duplicate label key %q", key)
		}
		values[key] = value
	}
	return values, nil
}

func (a *app) labelCommand() *cobra.Command {
	var history bool
	var unset, conditions, ifUnset []string
	cmd := &cobra.Command{
		Use:   "label <channel> <message-id> [key=value ...]",
		Short: "Change message labels atomically or inspect their history",
		Args:  cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			req := api.Request{Op: "label", Channel: channelID(args[0]), Message: args[1]}
			if history {
				if len(args) > 2 || len(unset)+len(conditions)+len(ifUnset) > 0 {
					return errors.New("--history cannot be combined with edits or conditions")
				}
				req.Op = "label_history"
				return a.run(cmd, req)
			}
			if len(args) == 2 && len(unset) == 0 {
				return errors.New("supply key=value, --unset <key> or --history")
			}
			var err error
			if req.Labels, err = labelPairs(args[2:]); err != nil {
				return err
			}
			if req.IfLabels, err = labelPairs(conditions); err != nil {
				return fmt.Errorf("--if: %w", err)
			}
			req.Unset, req.IfUnset = unset, ifUnset
			return a.run(cmd, req)
		},
	}
	cmd.Flags().StringArrayVar(&unset, "unset", nil, "Remove a label by key (repeatable)")
	cmd.Flags().StringArrayVar(&conditions, "if", nil, "Require key=value before editing (repeatable)")
	cmd.Flags().StringArrayVar(&ifUnset, "if-unset", nil, "Require an absent key before editing (repeatable)")
	cmd.Flags().BoolVar(&history, "history", false, "Show the last 100 label changes, newest first")
	return cmd
}
