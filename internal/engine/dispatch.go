package engine

import (
	"context"

	"github.com/flemzord/hive/internal/api"
)

// Do applies one authenticated action. The transaction includes identity lookup,
// authorization, data changes and notification fanout; an error rolls all back.
func (e *Engine) Do(ctx context.Context, id api.Identity, r api.Request) (api.Result, error) {
	if err := e.mu.enter(ctx); err != nil {
		return api.Result{}, err
	}
	defer e.mu.Unlock()
	var result api.Result
	err := e.transaction(ctx, func(c *command) error {
		if err := c.maintainIfDue(); err != nil {
			return err
		}
		// Passive event delivery must not extend an idle session's lifetime.
		p, err := c.identify(id, r.Op != "events")
		if err != nil {
			return err
		}
		c.actor = p
		result, err = c.dispatch(r)
		return err
	})
	if err != nil {
		return api.Result{}, err
	}
	return result, nil
}
func (c *command) dispatch(r api.Request) (out api.Result, err error) {
	if r.ReplyTo != "" && r.Op != "send" {
		return out, invalid("reply_to is only valid when sending a message")
	}
	if (len(r.LabelFilters) > 0 && r.Op != "read" && !(r.Op == "events" && r.EventKind == "label_match")) ||
		(len(r.Labels) > 0 && r.Op != "send" && r.Op != "label") ||
		(len(r.IfLabels)+len(r.Unset)+len(r.IfUnset) > 0 && r.Op != "label") {
		return out, invalid("unexpected label fields for operation")
	}
	switch r.Op {
	case "state":
		p := c.present(c.actor)
		out.Me = &p
		if out.Participants, err = c.directory(); err != nil {
			return
		}
		if out.Channels, err = c.channels(); err != nil {
			return
		}
		if out.Notifications, err = c.inbox(r); err != nil {
			return
		}
		err = c.row("SELECT value FROM settings WHERE key='retention'").Scan(&out.RetentionDays)
		return
	case "events":
		return c.events(r)
	case "inbox":
		out.Notifications, err = c.inbox(r)
		return
	case "ack":
		err = c.ack(r)
		return
	case "rename", "status", "archive_agent":
		err = c.profile(r)
		return
	case "create":
		v, err := c.create(r)
		out.Channel = &v
		return out, err
	case "retention":
		c.next = c.now // Policy changes may make old messages expire immediately.
		if r.RetentionDays != nil && (*r.RetentionDays < 0 || *r.RetentionDays > 365000) {
			return out, invalid("retention_days must be between 0 and 365000")
		}
		if r.Channel == "" {
			if c.actor.owner != "" || !c.isAdmin(c.actor.login) {
				return out, forbidden()
			}
			if r.RetentionDays == nil {
				return out, invalid("global retention requires retention_days")
			}
			return out, c.exec("UPDATE settings SET value=? WHERE key='retention'", *r.RetentionDays)
		}
	case "invite", "remove", "archive", "role", "join", "leave", "subscribe", "send", "read", "label", "label_history", "mark", "seen", "mark_all":
	default:
		return out, invalid("unknown operation")
	}
	ch, err := c.conversation(r.Channel)
	if err != nil {
		return out, err
	}
	if !ch.readable(c.actor) && !c.admin(ch) {
		return out, missing()
	}
	switch r.Op {
	case "invite", "remove", "archive", "role", "join", "leave", "subscribe":
		err = c.membership(ch, r)
	case "retention":
		if !c.admin(ch) {
			return out, forbidden()
		}
		err = c.exec("UPDATE conversations SET retention=? WHERE id=?", r.RetentionDays, ch.v.ID)
	case "label", "label_history":
		return c.labelOperation(ch, r)
	case "send":
		var m api.Message
		m, err = c.send(ch, r)
		out.Message = &m
	case "read":
		if out.Messages, err = c.read(ch, r); err == nil {
			var v api.Channel
			v, err = c.view(ch)
			out.Channel = &v
		}
	case "seen", "mark_all":
		err = c.seen(ch, r)
	case "mark":
		err = c.mark(ch, r)
	}
	return
}
