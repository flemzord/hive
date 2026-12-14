package engine

import (
	"encoding/base64"
	"strings"

	"github.com/flemzord/hive/internal/api"
)

// Events replay notification IDs independently of inbox acknowledgments and
// channel read positions. Only the client stores a subscription's cursor.
func (c *command) events(r api.Request) (out api.Result, err error) {
	switch r.EventKind {
	case "mention", "reply", "message":
	case "label_match":
		if r.Channel == "" || len(r.LabelFilters) == 0 {
			return out, invalid("label matches require a channel ID and label filters")
		}
	default:
		return out, invalid("invalid event kind")
	}
	limit, err := page(r.Limit)
	if err != nil {
		return out, err
	}
	if r.MaxAgeMS != nil && *r.MaxAgeMS < 0 {
		return out, invalid("max_age_ms must be nonnegative")
	}

	// A cursor is a position, not a credential. Scope it to the authenticated
	// participant, type and optional channel to keep subscriptions independent.
	scope := c.actor.id + "/" + r.EventKind + "/"
	source := visibleNotifications + " AND n.reason=?"
	args := []any{c.actor.id, c.actor.owner, c.actor.owner, r.EventKind}
	gap := "SELECT last_deleted FROM event_gaps WHERE participant=?1 AND reason=?4"
	if r.Channel != "" {
		// Check membership even during quiet periods. A revoked subscriber
		// must stop waiting without having to receive another event.
		var member bool
		err := c.row(`SELECT EXISTS(SELECT 1 FROM members b
 JOIN conversations ch ON ch.id=b.conversation
 WHERE b.conversation=? AND b.participant=? AND ch.archived=0
 AND `+notificationAccess+`)`,
			r.Channel, c.actor.id, c.actor.owner, c.actor.owner).Scan(&member)
		if err != nil {
			return out, err
		}
		if !member {
			return out, forbidden()
		}
		scope += r.Channel + "/"
		source += " AND m.conversation=?"
		args = append(args, r.Channel)
		gap = "SELECT last_deleted FROM channel_event_gaps WHERE participant=?1 AND reason=?4 AND conversation=?5"
	}
	if r.EventKind == "label_match" {
		if len(r.LabelFilters) > maxLabels {
			return out, invalid("expected at most 16 label filters")
		}
		scope += filterScope(r.LabelFilters) + "/"
	}
	cursor := func(pos int64) string {
		return base64.RawURLEncoding.EncodeToString([]byte(scope + number(pos)))
	}
	var after int64
	if r.After != "" {
		data, decodeErr := base64.RawURLEncoding.DecodeString(r.After)
		num, ok := strings.CutPrefix(string(data), scope)
		after, err = bound(num)
		if decodeErr != nil || !ok || err != nil {
			return out, invalid("invalid event cursor")
		}
	}

	if r.EventKind == "label_match" {
		return c.labelEvents(r, after, limit, cursor)
	}
	// Never use a workspace-wide sequence as a watermark. Activity belonging
	// to other participants must not change this cursor.
	var latest, deleted int64
	err = c.row("SELECT COALESCE((SELECT MAX(n.id)"+source+"),0), COALESCE(("+gap+"),0)", args...).Scan(&latest, &deleted)
	if err != nil {
		return out, err
	}
	head := max(latest, deleted)
	out.Me = &api.Participant{ID: c.actor.id}
	out.Cursor = cursor(head)
	if r.After == "" || after >= head {
		out.Truncated = after > head // The database may have been restored.
		return out, nil
	}
	out.Truncated = after < deleted

	// Bound the work inside the SQLite transaction even if maxAgeMs filters
	// an entire backlog. Clients drain partial pages by following hasMore.
	const scanLimit = 500
	rows, err := c.rows("SELECT n.id,m.id,m.conversation,m.author,m.parent,m.created"+source+
		" AND n.id>? ORDER BY n.id LIMIT ?", append(args, after, scanLimit+1)...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for scanned := 0; rows.Next(); scanned++ {
		if len(out.Notifications) == limit || scanned == scanLimit {
			out.HasMore = true
			out.Cursor = cursor(after)
			break
		}
		var n int64
		var m storedMessage
		if err := rows.Scan(&n, &m.id, &m.ChannelID, &m.AuthorID, &m.parent, &m.created); err != nil {
			return out, err
		}
		after = n
		if r.MaxAgeMS != nil && c.now.UnixMilli()-m.created > *r.MaxAgeMS {
			out.Truncated = true
			continue
		}
		out.Notifications = append(out.Notifications, api.Notification{ID: number(n), Kind: r.EventKind, Message: m.value()})
	}
	return out, rows.Err()
}
