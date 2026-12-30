package engine

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/flemzord/hive/internal/api"
)

type person struct {
	id, login, owner, name, handle, tool, status, detail string
	seen                                                 int64
	archived                                             bool
}

const personColumns = "id,login,COALESCE(owner,''),name,handle,tool,status,detail,last_seen,archived"

type scanner interface{ Scan(...any) error }

func (p *person) scan(s scanner) error {
	return s.Scan(&p.id, &p.login, &p.owner, &p.name, &p.handle, &p.tool, &p.status, &p.detail, &p.seen, &p.archived)
}
func fail(code, msg string) error { return &api.Error{Code: code, Message: msg} }
func forbidden() error            { return fail("forbidden", "operation not permitted") }
func missing() error              { return fail("not_found", "participant or conversation not found") }
func invalid(msg string) error    { return fail("invalid", msg) }
func conflict(msg string) error   { return fail("conflict", msg) }
func identifier(prefix string) string {
	var b [12]byte
	rand.Read(b[:])
	return prefix + hex.EncodeToString(b[:])
}
func validLabel(s string, max int) bool {
	return strings.TrimSpace(s) != "" && utf8.ValidString(s) && len(s) <= max && strings.IndexFunc(s, unicode.IsControl) < 0
}

var notHandle = regexp.MustCompile(`[^a-z0-9._-]+`)

func handleBase(s string) string {
	s = strings.Trim(notHandle.ReplaceAllString(strings.ToLower(s), "-"), "-._")
	if len(s) > 40 {
		s = strings.TrimRight(s[:40], "-._")
	}
	if s == "" || s == "channel" || s == "here" {
		s = "participant"
	}
	return s
}

func (c *command) lookup(target string) (person, error) {
	var p person
	err := p.scan(c.row("SELECT "+personColumns+" FROM participants WHERE id=? OR handle=? ORDER BY id=? DESC LIMIT 1", target, strings.TrimPrefix(target, "@"), target))
	if errors.Is(err, sql.ErrNoRows) {
		return p, missing()
	}
	return p, err
}

func (c *command) upsert(login, owner, session, name, tool, base string, touch bool) (person, error) {
	var p person
	err := p.scan(c.row("SELECT "+personColumns+" FROM participants WHERE login=? AND session=?", login, session))
	if errors.Is(err, sql.ErrNoRows) {
		if session != "" {
			c.schedule(c.now.Add(c.opts.ArchiveAfter))
		}
		p = person{id: identifier("p:"), login: login, owner: owner, name: name, tool: tool, seen: c.now.UnixMilli(), handle: handleBase(base)}
		var used int
		if err = c.row("SELECT COUNT(*) FROM participants WHERE handle=?", p.handle).Scan(&used); err != nil {
			return p, err
		}
		if used != 0 {
			p.handle += "-" + p.id[2:]
		}
		err = c.exec("INSERT INTO participants(id,login,owner,session,name,handle,tool,last_seen) VALUES(?,?,NULLIF(?,''),?,?,?,?,?)", p.id, login, owner, session, name, p.handle, tool, p.seen)
	} else if err == nil {
		if p.archived {
			if !touch {
				return p, conflict("session archived; resume with an interactive command")
			}
			// Only the same authenticated login and session can reach this point.
			// Never infer an automatic archive from its age or restore memberships.
			var automatic bool
			if err := c.row("SELECT EXISTS(SELECT 1 FROM agent_activity WHERE participant=? AND automatic=1)", p.id).Scan(&automatic); err != nil {
				return p, err
			}
			if !automatic {
				return p, conflict("session archived; start a new session")
			}
			if err := c.exec("DELETE FROM agent_activity WHERE participant=?", p.id); err != nil {
				return p, err
			}
			p.archived, p.seen, p.status, p.detail = false, c.now.UnixMilli(), "", ""
			c.schedule(c.now.Add(c.opts.ArchiveAfter))
			err = c.exec("UPDATE participants SET archived=0,last_seen=?,status='',detail='' WHERE id=?", p.seen, p.id)
			return p, err
		}
		if touch && p.seen != c.now.UnixMilli() {
			p.seen = c.now.UnixMilli()
			err = c.exec("UPDATE participants SET last_seen=? WHERE id=?", p.seen, p.id)
		}
	}
	return p, err
}
func (c *command) identify(id api.Identity, touch bool) (person, error) {
	login := strings.ToLower(strings.TrimSpace(id.Login))
	if !validLabel(login, 320) {
		return person{}, fail("unauthenticated", "a verified personal identity is required")
	}
	name := strings.TrimSpace(id.Name)
	if name == "" {
		name = login
	}
	if !validLabel(name, 320) {
		return person{}, invalid("invalid human display name")
	}
	s := id.Session
	if s.ID == "" && (s.Tool != "" || s.Name != "") {
		return person{}, invalid("missing session id")
	}
	base := id.Handle
	if base == "" {
		base = strings.Split(login, "@")[0]
	}
	human, err := c.upsert(login, "", "", name, "", base, touch && s.ID == "")
	if err != nil || s.ID == "" {
		return human, err
	}
	if !validLabel(s.ID, 512) || (s.Tool != "" && !validLabel(s.Tool, 128)) || (s.Name != "" && !validLabel(s.Name, 128)) {
		return person{}, invalid("invalid agent session")
	}
	name = strings.TrimSpace(s.Name)
	if name == "" {
		name = s.Tool
	}
	if name == "" {
		name = "agent"
	}
	return c.upsert(login, human.id, s.ID, name, s.Tool, name, touch)
}
func (c *command) present(p person) api.Participant {
	role := "member"
	if isIntegration(p.id) {
		role = "integration"
	} else if p.owner != "" {
		role = "agent"
	} else if c.isAdmin(p.login) {
		role = "admin"
	}
	presence := "offline"
	if p.archived {
		presence = "archived"
	} else if p.status != "offline" && (c.live[p.id] > 0 || c.now.Sub(time.UnixMilli(p.seen)) < c.opts.OnlineFor) {
		presence = "online"
	}
	return api.Participant{ID: p.id, Name: p.name, Handle: p.handle, OwnerID: p.owner, Tool: p.tool, Status: p.status, Detail: p.detail, LastSeen: time.UnixMilli(p.seen).UTC().Format(time.RFC3339Nano), Presence: presence, Role: role}
}
func (c *command) directory() ([]api.Participant, error) {
	rows, err := c.rows("SELECT " + personColumns + " FROM participants ORDER BY handle")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []api.Participant
	for rows.Next() {
		var p person
		if err = p.scan(rows); err != nil {
			return nil, err
		}
		out = append(out, c.present(p))
	}
	return out, rows.Err()
}
func (c *command) profile(r api.Request) error {
	p := c.actor
	if r.Target != "" {
		var err error
		p, err = c.lookup(r.Target)
		if err != nil {
			return err
		}
	}
	switch r.Op {
	case "status":
		if p.id != c.actor.id {
			return forbidden()
		}
		switch r.Status {
		case "available", "working", "busy", "offline":
		default:
			return invalid("unknown status")
		}
		if r.Text != "" && !validLabel(r.Text, 512) {
			return invalid("invalid status detail")
		}
		return c.exec("UPDATE participants SET status=?,detail=? WHERE id=?", r.Status, r.Text, p.id)
	case "rename":
		if p.id != c.actor.id && !(c.actor.owner == "" && p.owner == c.actor.id) {
			return forbidden()
		}
		if !validLabel(r.Name, 128) {
			return invalid("invalid participant name")
		}
		return c.exec("UPDATE participants SET name=? WHERE id=?", strings.TrimSpace(r.Name), p.id)
	case "archive_agent":
		if p.owner == "" || c.actor.owner != "" || (p.owner != c.actor.id && !c.isAdmin(c.actor.login)) {
			return forbidden()
		}
		if err := c.exec("DELETE FROM agent_activity WHERE participant=?", p.id); err != nil {
			return err
		}
		return c.exec("UPDATE participants SET archived=1 WHERE id=?", p.id)
	}
	return invalid("unknown profile command")
}
