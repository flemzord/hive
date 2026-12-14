package engine

import (
	"database/sql"
	"errors"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/flemzord/hive/internal/api"
)

type membership struct {
	person
	admin bool
	level string
}
type conversation struct {
	v      api.Channel
	roster map[string]membership
}

func (c *command) conversation(ref string) (conversation, error) {
	var ch conversation
	var retention sql.NullInt64
	err := c.row("SELECT id,name,kind,archived,retention FROM conversations WHERE id=? OR (kind!='dm' AND name=? COLLATE NOCASE) ORDER BY id=? DESC LIMIT 1", ref, strings.TrimPrefix(ref, "#"), ref).Scan(&ch.v.ID, &ch.v.Name, &ch.v.Kind, &ch.v.Archived, &retention)
	if errors.Is(err, sql.ErrNoRows) {
		return ch, missing()
	}
	if err != nil {
		return ch, err
	}
	if retention.Valid {
		i := int(retention.Int64)
		ch.v.RetentionDays = &i
	}
	rows, err := c.rows("SELECT m.participant,COALESCE(p.owner,''),m.admin,m.preference,p.handle,p.last_seen,p.archived,p.status FROM members m JOIN participants p ON p.id=m.participant WHERE m.conversation=? ORDER BY m.participant", ch.v.ID)
	if err != nil {
		return ch, err
	}
	defer rows.Close()
	ch.roster = map[string]membership{}
	for rows.Next() {
		var m membership
		if err = rows.Scan(&m.id, &m.owner, &m.admin, &m.level, &m.handle, &m.seen, &m.archived, &m.status); err != nil {
			return ch, err
		}
		ch.roster[m.id] = m
		ch.v.Members = append(ch.v.Members, m.id)
		if m.admin {
			ch.v.Admins = append(ch.v.Admins, m.id)
		}
	}
	if err = rows.Err(); err != nil {
		return ch, err
	}
	if ch.v.Kind == "dm" {
		for _, m := range ch.roster {
			if m.owner != "" {
				if _, member := ch.roster[m.owner]; !member && !slices.Contains(ch.v.Observers, m.owner) {
					ch.v.Observers = append(ch.v.Observers, m.owner)
				}
			}
		}
		sort.Strings(ch.v.Observers)
	}
	return ch, nil
}
func (ch conversation) member(p person) bool {
	if _, ok := ch.roster[p.id]; !ok {
		return false
	}
	if ch.v.Kind == "private" && p.owner != "" {
		_, ok := ch.roster[p.owner]
		return ok
	}
	return true
}
func (ch conversation) readable(p person) bool {
	return ch.v.Kind == "public" || ch.member(p) || (ch.v.Kind == "dm" && slices.Contains(ch.v.Observers, p.id))
}
func (c *command) admin(ch conversation) bool {
	return c.actor.owner == "" && ch.v.Kind != "dm" && (ch.roster[c.actor.id].admin || c.isAdmin(c.actor.login))
}
func (c *command) view(ch conversation) (api.Channel, error) {
	v := ch.v
	var pos int64
	if err := c.row("SELECT COALESCE((SELECT position FROM cursors WHERE participant=? AND conversation=?),0)", c.actor.id, v.ID).Scan(&pos); err != nil {
		return v, err
	}
	v.ReadUntil = number(pos)
	v.Level = "default"
	if m, ok := ch.roster[c.actor.id]; ok {
		v.Level = m.level
	}
	if ch.member(c.actor) || slices.Contains(v.Observers, c.actor.id) {
		if err := c.row("SELECT COUNT(*) FROM messages WHERE conversation=? AND id>? AND author!=?", v.ID, pos, c.actor.id).Scan(&v.Unread); err != nil {
			return v, err
		}
	}
	return v, nil
}
func (c *command) channels() ([]api.Channel, error) {
	rows, err := c.rows(`SELECT c.id FROM conversations c WHERE c.kind='public' OR EXISTS (SELECT 1 FROM members m WHERE m.conversation=c.id AND m.participant=?) OR (c.kind='dm' AND EXISTS (SELECT 1 FROM participants p JOIN members m ON m.participant=p.id WHERE p.owner=? AND m.conversation=c.id)) ORDER BY c.name,c.id`, c.actor.id, c.actor.id)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	var out []api.Channel
	for _, id := range ids {
		ch, err := c.conversation(id)
		if err != nil {
			return nil, err
		}
		if ch.readable(c.actor) {
			v, err := c.view(ch)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
	}
	return out, nil
}

var channelName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,79}$`)

func (c *command) add(conversation, participant string, admin bool) error {
	return c.exec("INSERT OR IGNORE INTO members(conversation,participant,admin) VALUES(?,?,?)", conversation, participant, admin)
}
func (c *command) create(r api.Request) (api.Channel, error) {
	var v api.Channel
	adminID := c.actor.id
	if c.actor.owner != "" {
		if r.Private {
			return v, fail("forbidden", "only humans can create private channels")
		}
		adminID = c.actor.owner
	}
	name := strings.TrimPrefix(strings.TrimSpace(r.Name), "#")
	if !channelName.MatchString(name) {
		return v, invalid("channel name must contain 1–80 letters, digits, hyphens or underscores")
	}
	var n int
	if err := c.row("SELECT COUNT(*) FROM conversations WHERE kind!='dm' AND name=? COLLATE NOCASE", name).Scan(&n); err != nil {
		return v, err
	}
	if n != 0 {
		return v, conflict("channel name already in use")
	}
	kind := "public"
	if r.Private {
		kind = "private"
	}
	id := identifier("c:")
	if err := c.exec("INSERT INTO conversations(id,kind,name,creator) VALUES(?,?,?,?)", id, kind, name, c.actor.id); err != nil {
		return v, err
	}
	if err := c.add(id, adminID, true); err != nil {
		return v, err
	}
	if c.actor.owner != "" {
		if err := c.add(id, c.actor.id, false); err != nil {
			return v, err
		}
	}
	ch, err := c.conversation(id)
	if err != nil {
		return v, err
	}
	return c.view(ch)
}
func (c *command) dm(r api.Request) (api.Channel, error) {
	var v api.Channel
	if len(r.Targets) == 0 || len(r.Targets) > 63 {
		return v, invalid("specify 1–63 other participants")
	}
	party := map[string]person{c.actor.id: c.actor}
	for _, t := range r.Targets {
		p, err := c.lookup(t)
		if err != nil {
			return v, err
		}
		if p.archived {
			return v, conflict("participant archived")
		}
		party[p.id] = p
	}
	if len(party) < 2 {
		return v, invalid("DM requires another participant")
	}
	var ids, names []string
	for id, p := range party {
		ids = append(ids, id)
		names = append(names, p.name)
	}
	sort.Strings(ids)
	sort.Strings(names)
	// An exact, immutable participant set identifies a DM. Its observers are
	// computed from agent ownership, never accepted from the request.
	key := strings.Join(ids, ",")
	var id string
	err := c.row("SELECT id FROM conversations WHERE dm_key=?", key).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		id = identifier("d:")
		err = c.exec("INSERT INTO conversations(id,kind,name,creator,dm_key) VALUES(?,'dm',?,?,?)", id, strings.Join(names, ", "), c.actor.id, key)
		if err == nil {
			for _, p := range ids {
				if err = c.add(id, p, false); err != nil {
					break
				}
			}
		}
	}
	if err != nil {
		return v, err
	}
	ch, err := c.conversation(id)
	if err != nil {
		return v, err
	}
	return c.view(ch)
}
func (c *command) membership(ch conversation, r api.Request) error {
	if ch.v.Archived {
		return conflict("channel archived")
	}
	p := c.actor
	switch r.Op {
	case "join":
		if ch.v.Kind != "public" {
			return forbidden()
		}
		return c.add(ch.v.ID, p.id, false)
	case "subscribe":
		if !ch.member(p) {
			return forbidden()
		}
		switch r.Level {
		case "all", "default", "mentions", "none":
		default:
			return invalid("unknown notification level")
		}
		return c.exec("UPDATE members SET preference=? WHERE conversation=? AND participant=?", r.Level, ch.v.ID, p.id)
	case "leave":
		if ch.v.Kind == "dm" || !ch.member(p) {
			return forbidden()
		}
	default:
		if !c.admin(ch) {
			return forbidden()
		}
		if r.Op == "archive" {
			return c.exec("UPDATE conversations SET archived=1 WHERE id=?", ch.v.ID)
		}
		var err error
		p, err = c.lookup(r.Target)
		if err != nil {
			return err
		}
	}
	_, member := ch.roster[p.id]
	switch r.Op {
	case "invite":
		if p.archived {
			return conflict("participant archived")
		}
		if ch.v.Kind == "private" && p.owner != "" {
			if _, allowed := ch.roster[p.owner]; !allowed {
				return conflict("invite the owner first")
			}
		}
		return c.add(ch.v.ID, p.id, false)
	case "role":
		if !member || p.owner != "" {
			return invalid("channel roles require a human member")
		}
		if r.Role != "admin" && r.Role != "member" {
			return invalid("unknown role")
		}
		if r.Role == "member" && ch.roster[p.id].admin && len(ch.v.Admins) == 1 {
			return conflict("channel requires an administrator")
		}
		return c.exec("UPDATE members SET admin=? WHERE conversation=? AND participant=?", r.Role == "admin", ch.v.ID, p.id)
	case "leave", "remove":
		if !member {
			return missing()
		}
		if ch.roster[p.id].admin && len(ch.v.Admins) == 1 {
			return conflict("transfer channel administration first")
		}
		if err := c.removeMember(ch, p.id); err != nil {
			return err
		}
		if ch.v.Kind == "private" && p.owner == "" {
			for id, m := range ch.roster {
				if m.owner == p.id {
					if err := c.removeMember(ch, id); err != nil {
						return err
					}
				}
			}
		}
		return nil
	}
	return invalid("unknown membership command")
}
func (c *command) removeMember(ch conversation, id string) error {
	if err := c.exec("DELETE FROM notifications WHERE participant=? AND message IN (SELECT id FROM messages WHERE conversation=?)", id, ch.v.ID); err != nil {
		return err
	}
	return c.exec("DELETE FROM members WHERE conversation=? AND participant=?", ch.v.ID, id)
}
