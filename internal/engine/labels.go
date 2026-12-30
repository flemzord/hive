package engine

import (
	"database/sql"
	"errors"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/flemzord/hive/internal/api"
)

const maxLabels = 16
const maxLabelHistory = 100

var labelName = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]{0,63}$`)

func validLabelKey(k string) bool {
	return labelName.MatchString(k) && !strings.HasPrefix(k, "hive.")
}
func validLabelValue(v string) bool {
	return len(v) <= 256 && utf8.ValidString(v) && strings.TrimSpace(v) != "" && strings.IndexFunc(v, unicode.IsControl) < 0
}

// Conditions and mutations each form a set of distinct keys.
func checkLabels(values map[string]string, absent []string) error {
	if len(values) > maxLabels || len(absent) > maxLabels {
		return invalid("expected at most 16 labels")
	}
	for k, v := range values {
		if !validLabelKey(k) || !validLabelValue(v) {
			return invalid("invalid label key or value")
		}
	}
	seen := make(map[string]bool, len(absent))
	for _, k := range absent {
		if !validLabelKey(k) || seen[k] || values[k] != "" {
			return invalid("invalid or duplicate label key")
		}
		seen[k] = true
	}
	return nil
}

// Match on each message before applying the message cursor and page limit.
// Repeated values for a key are alternatives. A bare key accepts any value.
func filterGroups(filters []string) (map[string][]string, error) {
	if len(filters) > maxLabels {
		return nil, invalid("expected at most 16 label filters")
	}
	values := map[string][]string{}
	for _, f := range filters {
		k, v, eq := strings.Cut(f, "=")
		if !validLabelKey(k) || (eq && !validLabelValue(v)) {
			return nil, invalid("invalid label filter")
		}
		values[k] = append(values[k], v)
	}
	return values, nil
}
func labelFilter(filters []string) (string, []any, error) {
	values, err := filterGroups(filters)
	if err != nil {
		return "", nil, err
	}
	query, args := labelFilterSQL(values)
	return query, args, nil
}
func labelFilterSQL(values map[string][]string) (string, []any) {
	var query strings.Builder
	var args []any
	for _, k := range slices.Sorted(maps.Keys(values)) {
		query.WriteString(" AND EXISTS (SELECT 1 FROM thread_labels l WHERE l.root=m.id AND l.key=?")
		args = append(args, k)
		if vs := values[k]; !slices.Contains(vs, "") {
			query.WriteString(" AND l.value IN (?" + strings.Repeat(",?", len(vs)-1) + ")")
			for _, v := range vs {
				args = append(args, v)
			}
			// Members could set this label before the integration existed.
			// Require the corresponding author for each reserved source.
			if k == "source" {
				for _, v := range vs {
					if isIntegration("i:" + v) {
						query.WriteString(" AND (l.value!=? OR m.author=?)")
						args = append(args, v, "i:"+v)
					}
				}
			}
		}
		query.WriteString(")")
	}
	return query.String(), args
}

func (c *command) labelOperation(ch conversation, r api.Request) (api.Result, error) {
	var out api.Result
	if !ch.readable(c.actor) {
		return out, missing()
	}
	if r.Op == "label" {
		if !ch.member(c.actor) {
			return out, forbidden()
		}
		if ch.v.Archived {
			return out, conflict("channel archived")
		}
	}
	id, err := bound(r.Message)
	if err != nil || id == 0 {
		return out, invalid("expected a message ID")
	}
	var m storedMessage
	err = c.row(selectMessages+" WHERE m.conversation=? AND m.id=?", ch.v.ID, id).Scan(m.columns()...)
	if errors.Is(err, sql.ErrNoRows) {
		return out, missing()
	}
	if err != nil {
		return out, err
	}
	if r.Op == "label_history" {
		rows, err := c.rows("SELECT id,actor,key,old_value,new_value,created FROM label_history WHERE root=? ORDER BY id DESC LIMIT ?", id, maxLabelHistory)
		if err != nil {
			return out, err
		}
		defer rows.Close()
		for rows.Next() {
			var change api.LabelChange
			var seq, created int64
			if err = rows.Scan(&seq, &change.ActorID, &change.Key, &change.Before, &change.After, &created); err != nil {
				return out, err
			}
			change.ID = number(seq)
			change.CreatedAt = time.UnixMilli(created).UTC().Format(time.RFC3339Nano)
			out.LabelHistory = append(out.LabelHistory, change)
		}
		return out, rows.Err()
	}
	if len(r.Labels)+len(r.Unset) == 0 {
		return out, invalid("expected labels to set or unset")
	}
	msg := m.value()
	if err = c.applyLabels(&msg, id, r); err != nil {
		return out, err
	}
	out.Message = &msg
	return out, nil
}

// The engine gate and SQLite transaction cover both the preconditions
// and every change, including the initial labels of a newly sent message.
func (c *command) applyLabels(msg *api.Message, id int64, r api.Request) error {
	if !isIntegration(c.actor.id) && (isIntegration(msg.AuthorID) || isIntegration("i:"+r.Labels["source"])) {
		return fail("forbidden", "Webhook event labels are reserved for the integration")
	}
	if err := checkLabels(r.Labels, r.Unset); err != nil {
		return err
	}
	if err := checkLabels(r.IfLabels, r.IfUnset); err != nil {
		return err
	}
	for k, v := range r.IfLabels {
		if msg.Labels[k] != v {
			return fail("label_conflict", "label changed: "+k)
		}
	}
	for _, k := range r.IfUnset {
		if msg.Labels[k] != "" {
			return fail("label_conflict", "label already set: "+k)
		}
	}
	if msg.Labels == nil {
		msg.Labels = map[string]string{}
	}
	before := maps.Clone(msg.Labels)
	keys := append(slices.Sorted(maps.Keys(r.Labels)), r.Unset...)
	for _, k := range keys {
		old, next := msg.Labels[k], r.Labels[k]
		if old == next {
			continue
		}
		var err error
		if next == "" {
			err = c.exec("DELETE FROM thread_labels WHERE root=? AND key=?", id, k)
			delete(msg.Labels, k)
		} else {
			err = c.exec("INSERT INTO thread_labels(root,key,value) VALUES(?,?,?) ON CONFLICT(root,key) DO UPDATE SET value=excluded.value", id, k, next)
			msg.Labels[k] = next
		}
		if err != nil {
			return err
		}
		if err = c.exec("INSERT INTO label_history(root,actor,key,old_value,new_value,created) VALUES(?,?,?,?,?,?)", id, c.actor.id, k, old, next, c.now.UnixMilli()); err != nil {
			return err
		}
	}
	if len(msg.Labels) > maxLabels {
		return invalid("expected at most 16 labels")
	}
	if !maps.Equal(before, msg.Labels) {
		if err := c.recordLabelTransition(msg, id, before); err != nil {
			return err
		}
	}
	// Bound the audit trail even in channels with unlimited retention.
	if r.Op == "label" {
		return c.exec(`DELETE FROM label_history WHERE root=? AND id < (
 SELECT id FROM label_history WHERE root=? ORDER BY id DESC LIMIT 1 OFFSET ?)`, id, id, maxLabelHistory-1)
	}
	return nil
}
