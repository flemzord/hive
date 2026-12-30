package engine

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/flemzord/hive/internal/api"
)

func number(v int64) string { return strconv.FormatInt(v, 10) }
func bound(s string) (int64, error) {
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil || v < 0 || number(v) != s {
		return 0, invalid("invalid numeric cursor or message id")
	}
	return v, nil
}
func page(n int) (int, error) {
	if n < 0 || n > 500 {
		return 0, invalid("limit must be between 1 and 500")
	}
	if n == 0 {
		n = 100
	}
	return n, nil
}

// Keep only the target ID in storage. A quote is available even when the
// target is outside the current page, and disappears when it expires.
const quoteColumns = "q.author,substr(q.body,1,240)"
const quoteJoin = " LEFT JOIN messages q ON q.id=m.parent AND q.conversation=m.conversation"
const messageColumns = `m.id,m.conversation,m.author,m.parent,m.body,m.metadata,m.created,
 (SELECT json_group_object(key,value) FROM thread_labels WHERE root=m.id),` + quoteColumns
const selectMessages = "SELECT " + messageColumns + " FROM messages m" + quoteJoin

type storedLabels map[string]string

func (l *storedLabels) Scan(value any) error {
	text, ok := value.(string)
	if !ok {
		return errors.New("expected JSON labels")
	}
	if text == "{}" {
		*l = nil
		return nil
	}
	return json.Unmarshal([]byte(text), l)
}

type storedMessage struct {
	api.Message
	id, parent, created    int64
	metadata               []byte
	quoteAuthor, quoteText sql.NullString
}

func (m *storedMessage) columns() []any {
	return []any{&m.id, &m.ChannelID, &m.AuthorID, &m.parent, &m.Text, &m.metadata, &m.created, (*storedLabels)(&m.Labels), &m.quoteAuthor, &m.quoteText}
}
func (m storedMessage) value() api.Message {
	v := m.Message
	v.ID = number(m.id)
	if m.parent != 0 {
		v.ReplyTo = number(m.parent)
		if m.quoteAuthor.Valid {
			v.Quote = &api.Quote{AuthorID: m.quoteAuthor.String, Text: m.quoteText.String}
		}
	}
	v.CreatedAt = time.UnixMilli(m.created).UTC().Format(time.RFC3339Nano)
	v.Metadata = json.RawMessage(m.metadata)
	return v
}

func (c *command) read(ch conversation, r api.Request) ([]api.Message, error) {
	if !ch.readable(c.actor) {
		return nil, missing()
	}
	n, err := page(r.Limit)
	if err != nil {
		return nil, err
	}
	q := selectMessages + " WHERE m.conversation=?"
	args := []any{ch.v.ID}
	if len(r.LabelFilters) > 0 {
		filter, params, err := labelFilter(r.LabelFilters)
		if err != nil {
			return nil, err
		}
		q += filter
		args = append(args, params...)
	}
	for _, filter := range []struct{ s, sql string }{{r.Message, " AND m.id=?"}, {r.After, " AND m.id>?"}, {r.Before, " AND m.id<?"}} {
		if filter.s != "" {
			id, err := bound(filter.s)
			if err != nil {
				return nil, err
			}
			q += filter.sql
			args = append(args, id)
		}
	}
	if r.After != "" {
		q += " ORDER BY m.id ASC"
	} else {
		q += " ORDER BY m.id DESC"
	}
	q += " LIMIT ?"
	args = append(args, n)
	rows, err := c.rows(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []api.Message
	for rows.Next() {
		var m storedMessage
		if err = rows.Scan(m.columns()...); err != nil {
			return nil, err
		}
		out = append(out, m.value())
	}
	if r.After == "" {
		slices.Reverse(out)
	}
	return out, rows.Err()
}
func (c *command) mark(ch conversation, r api.Request) error {
	if !ch.readable(c.actor) {
		return missing()
	}
	id, err := bound(r.Message)
	if err != nil {
		return err
	}
	var n int
	if err = c.row("SELECT COUNT(*) FROM messages WHERE id=? AND conversation=?", id, ch.v.ID).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return fail("not_found", "message not found")
	}
	return c.exec("INSERT INTO cursors(participant,conversation,position) VALUES(?,?,?) ON CONFLICT(participant,conversation) DO UPDATE SET position=MAX(position,excluded.position)", c.actor.id, ch.v.ID, id)
}

var mentionWord = regexp.MustCompile(`@[A-Za-z0-9][A-Za-z0-9._-]*`)

// Handles and package names inside Markdown code notify nobody.
func mentions(text string) map[string]bool {
	text = withoutCode(text)
	out := map[string]bool{}
	for _, p := range mentionWord.FindAllStringIndex(text, -1) {
		if p[0] > 0 {
			before, _ := utf8.DecodeLastRuneInString(text[:p[0]])
			if unicode.IsLetter(before) || unicode.IsDigit(before) || before == '_' || before == '@' {
				continue
			}
		}
		out[strings.TrimRight(strings.ToLower(text[p[0]+1:p[1]]), ".")] = true
	}
	return out
}
func (c *command) send(ch conversation, r api.Request) (api.Message, error) {
	var zero api.Message
	if !isIntegration(c.actor.id) && !ch.member(c.actor) {
		return zero, forbidden()
	}
	if ch.v.Archived {
		return zero, conflict("channel archived")
	}
	if strings.TrimSpace(r.Text) == "" || len(r.Text) > 65536 || !utf8.ValidString(r.Text) || strings.IndexByte(r.Text, 0) >= 0 {
		return zero, invalid("message text must contain 1–65536 UTF-8 bytes")
	}
	metadata := bytes.TrimSpace(r.Metadata)
	if len(metadata) > 0 && (len(metadata) > 65536 || metadata[0] != '{' || !utf8.Valid(metadata) || !json.Valid(metadata)) {
		return zero, invalid("metadata must be a UTF-8 JSON object of at most 65536 bytes")
	}
	var parent int64
	var err error
	var quote *api.Quote
	if r.ReplyTo != "" {
		parent, err = bound(r.ReplyTo)
		if err != nil || parent == 0 {
			return zero, invalid("invalid reply target")
		}
		quote = &api.Quote{}
		err = c.row("SELECT "+quoteColumns+" FROM messages q WHERE q.conversation=? AND q.id=?", ch.v.ID, parent).Scan(&quote.AuthorID, &quote.Text)
		if errors.Is(err, sql.ErrNoRows) {
			return zero, fail("not_found", "reply target not found")
		}
		if err != nil {
			return zero, err
		}
	}
	result, err := c.tx.ExecContext(c.ctx, "INSERT INTO messages(conversation,parent,author,body,metadata,created) VALUES(?,?,?,?,?,?)", ch.v.ID, parent, c.actor.id, r.Text, []byte(metadata), c.now.UnixMilli())
	if err != nil {
		return zero, err
	}
	id, err := result.LastInsertId()
	if err != nil {
		return zero, err
	}
	msg := api.Message{ID: number(id), ChannelID: ch.v.ID, AuthorID: c.actor.id, ReplyTo: r.ReplyTo, Quote: quote, Text: r.Text, Metadata: metadata, CreatedAt: c.now.Truncate(time.Millisecond).Format(time.RFC3339Nano)}
	var days int
	if ch.v.RetentionDays != nil {
		days = *ch.v.RetentionDays
	} else if err = c.row("SELECT value FROM settings WHERE key='retention'").Scan(&days); err != nil {
		return zero, err
	}
	if days > 0 {
		c.schedule(time.UnixMilli(c.now.UnixMilli() + int64(days)*86400000))
	}
	if len(r.Labels) > 0 {
		if err = c.applyLabels(&msg, id, r); err != nil {
			return zero, err
		}
	}
	if err = c.notify(ch, msg, id); err != nil {
		return zero, err
	}
	return msg, nil
}
func (c *command) notify(ch conversation, msg api.Message, id int64) error {
	var tagged map[string]bool
	if !isIntegration(msg.AuthorID) {
		tagged = mentions(msg.Text)
	}
	for pid, m := range ch.roster {
		if pid == c.actor.id || m.level == "none" {
			continue
		}
		p := m.person
		if p.archived || !ch.member(p) {
			continue
		}
		kind := ""
		switch {
		case tagged[p.handle] || tagged["channel"] || (tagged["here"] && c.present(p).Presence == "online"):
			kind = "mention"
		case m.level == "mentions":
			continue
		case msg.Quote != nil && msg.Quote.AuthorID == pid:
			kind = "reply"
		case m.level == "all":
			kind = "message"
		default:
			continue
		}
		if err := c.exec("INSERT INTO notifications(participant,message,reason) VALUES(?,?,?)", pid, id, kind); err != nil {
			return err
		}
	}
	return nil
}

// Membership removal deletes notifications transactionally. Both inbox and
// replay also check current membership and private-channel owner access.
const notificationAccess = `(ch.kind='public' OR (ch.kind='private' AND (?='' OR EXISTS(
   SELECT 1 FROM members own WHERE own.conversation=ch.id AND own.participant=?))))`

const visibleNotifications = ` FROM notifications n
 JOIN messages m ON m.id=n.message` + quoteJoin + `
 JOIN members b ON b.participant=n.participant AND b.conversation=m.conversation
 JOIN conversations ch ON ch.id=m.conversation
 WHERE n.participant=? AND ` + notificationAccess

func (c *command) inbox(r api.Request) ([]api.Notification, error) {
	n, err := page(r.Limit)
	if err != nil {
		return nil, err
	}
	q := "SELECT n.id,n.reason," + messageColumns + visibleNotifications + " AND n.acknowledged=0"
	if r.Mentions {
		q += " AND n.reason='mention'"
	}
	rows, err := c.rows(q+" ORDER BY n.id LIMIT ?", c.actor.id, c.actor.owner, c.actor.owner, n)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []api.Notification
	for rows.Next() {
		var m storedMessage
		var id int64
		var kind string
		dest := append([]any{&id, &kind}, m.columns()...)
		if err = rows.Scan(dest...); err != nil {
			return nil, err
		}
		out = append(out, api.Notification{ID: number(id), Kind: kind, Message: m.value()})
	}
	return out, rows.Err()
}
func (c *command) ack(r api.Request) error {
	id, err := bound(r.Notification)
	if err != nil {
		return err
	}
	res, err := c.tx.ExecContext(c.ctx, "UPDATE notifications SET acknowledged=1 WHERE id IN (SELECT n.id"+visibleNotifications+" AND n.id=?)", c.actor.id, c.actor.owner, c.actor.owner, id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n == 0 {
		return fail("not_found", "notification not found")
	}
	return err
}

// A human can acknowledge the messages shown in the browser independently
// of the oldest page of their inbox. Agents must explicitly acknowledge work.
func (c *command) seen(ch conversation, r api.Request) error {
	if c.actor.owner != "" || !ch.readable(c.actor) {
		return forbidden()
	}
	if r.Op == "mark_all" || r.Message != "" {
		if err := c.mark(ch, r); err != nil {
			return err
		}
	}
	const update = `UPDATE notifications SET acknowledged=1
 WHERE participant=? AND acknowledged=0 AND message IN (
 SELECT id FROM messages WHERE conversation=? AND `
	if r.Op == "mark_all" {
		return c.exec(update+"id<=?)", c.actor.id, ch.v.ID, r.Message)
	}
	if len(r.MessageIDs) == 0 || len(r.MessageIDs) > 500 {
		return invalid("expected 1 to 500 visible message IDs")
	}
	args := []any{c.actor.id, ch.v.ID}
	for _, raw := range r.MessageIDs {
		id, err := bound(raw)
		if err != nil || id == 0 {
			return invalid("invalid visible message ID")
		}
		args = append(args, id)
	}
	return c.exec(update+"id IN (?"+strings.Repeat(",?", len(r.MessageIDs)-1)+"))", args...)
}
