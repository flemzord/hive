package engine

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/flemzord/hive/internal/api"
)

const labelReplayWindow = 1000
const maxAgentChain = 10

func canonicalFilters(filters []string) []string {
	sorted := slices.Clone(filters)
	slices.Sort(sorted)
	return slices.Compact(sorted)
}

func filterScope(filters []string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(canonicalFilters(filters), "\x00"))))
}

func (c *command) recordLabelTransition(msg *api.Message, id int64, before map[string]string) error {
	old, err := json.Marshal(before)
	if err != nil {
		return err
	}
	next, err := json.Marshal(msg.Labels)
	if err != nil {
		return err
	}
	// Limit autonomous handoffs across all hosts. A human edit or a quiet
	// interval starts a fresh chain. Keep edits and history even when muted.
	chain := 0
	if c.actor.owner != "" {
		if err = c.row(`SELECT 1+COALESCE((SELECT agent_chain FROM label_events
 WHERE root=? AND created>? ORDER BY id DESC LIMIT 1),0)`, id, c.now.Add(-10*time.Minute).UnixMilli()).Scan(&chain); err != nil {
			return err
		}
	}
	if err = c.exec(`INSERT INTO label_events(conversation,root,actor,agent_chain,previous,current_labels,created)
 VALUES(?,?,?,?,?,?,?)`, msg.ChannelID, id, c.actor.id, chain, string(old), string(next), c.now.UnixMilli()); err != nil {
		return err
	}
	return c.exec(`DELETE FROM label_events WHERE conversation=? AND id <= (
 SELECT id FROM label_events WHERE conversation=? ORDER BY id DESC LIMIT 1 OFFSET ?)`, msg.ChannelID, msg.ChannelID, labelReplayWindow)
}

func matchesLabels(labels map[string]string, groups map[string][]string) bool {
	for k, values := range groups {
		value, ok := labels[k]
		if !ok || (!slices.Contains(values, "") && !slices.Contains(values, value)) {
			return false
		}
	}
	return true
}

// Only transitions into the filter trigger a signal. Recheck the live message
// before delivery, so an offline listener skips work that has since moved on.
func (c *command) labelEvents(r api.Request, after int64, limit int, cursor func(int64) string) (out api.Result, err error) {
	groups, err := filterGroups(r.LabelFilters)
	if err != nil {
		return out, err
	}
	var latest, deleted int64
	if err = c.row(`SELECT COALESCE(MAX(id),0),COALESCE((SELECT last_deleted FROM label_event_gaps WHERE conversation=?),0)
 FROM label_events WHERE conversation=?`, r.Channel, r.Channel).Scan(&latest, &deleted); err != nil {
		return out, err
	}
	head := max(latest, deleted)
	out.Me = &api.Participant{ID: c.actor.id}
	out.Cursor = cursor(head)
	if r.After == "" || after >= head {
		out.Truncated = after > head
		return out, nil
	}
	out.Truncated = after < deleted
	filter, args := labelFilterSQL(groups)
	rows, err := c.rows(`SELECT e.id,e.root,e.created,e.previous,e.current_labels
 FROM label_events e JOIN messages m ON m.id=e.root
 WHERE e.conversation=? AND e.id>? AND e.actor<>? AND e.agent_chain<=?`+filter+` ORDER BY e.id LIMIT 101`, append([]any{r.Channel, after, c.actor.id, maxAgentChain}, args...)...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for i := 0; rows.Next(); i++ {
		if i == 100 || len(out.Notifications) == limit {
			out.Cursor = cursor(after)
			out.HasMore = true
			break
		}
		var m storedMessage
		var before, now storedLabels
		if err = rows.Scan(&after, &m.id, &m.created, &before, &now); err != nil {
			return out, err
		}
		if matchesLabels(before, groups) || !matchesLabels(now, groups) {
			continue
		}
		if r.MaxAgeMS != nil && c.now.UnixMilli()-m.created > *r.MaxAgeMS {
			out.Truncated = true
			continue
		}
		m.ChannelID = r.Channel
		out.Notifications = append(out.Notifications, api.Notification{ID: number(after), Kind: r.EventKind, Message: m.value()})
	}
	return out, rows.Err()
}
