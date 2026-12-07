package coord

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
)

type Recipient struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
}

type Publication struct {
	Kind     string      `json:"kind"`
	Body     string      `json:"body"`
	ReplyTo  string      `json:"reply_to,omitempty"`
	ActionID string      `json:"action_id,omitempty"`
	TaskID   string      `json:"task_id,omitempty"`
	Mentions []Recipient `json:"mentions,omitzero"`
}

type Entry struct {
	ID         string          `json:"entry_id"`
	ThreadID   string          `json:"thread_id"`
	Seq        int64           `json:"seq,string"`
	AcceptedAt time.Time       `json:"accepted_at"`
	Kind       string          `json:"kind"`
	Actor      EntityActor     `json:"actor"`
	Data       json.RawMessage `json:"data"`
}

type CreatedThread struct {
	Thread Thread `json:"thread"`
	Entry  Entry  `json:"entry"`
}

type EntryPage struct {
	Entries    []Entry `json:"entries"`
	Next       string  `json:"next,omitempty"`
	AckThrough string  `json:"ack_through,omitempty"`
}

func (s *Store) CreateThread(ctx context.Context, a Actor, space, title, key string) (CreatedThread, error) {
	return transact(ctx, s, func(ctx context.Context, tx *transaction) (CreatedThread, error) {
		sc, err := spaceScope(ctx, tx, a, space, false)
		if err != nil {
			return CreatedThread{}, err
		}
		if !sc.permission.Write {
			return CreatedThread{}, ErrWriteForbidden
		}
		return mutate(ctx, tx, a, "create_thread", space, key, title, func() (CreatedThread, string, error) {
			var out CreatedThread
			out.Thread = Thread{
				ID: newID(), SpaceID: space, Title: title, CreatedAt: tx.now, LastSeq: 1,
				CanWrite: true, CanManageAccess: sc.permission.ManageAccess,
			}
			_, err := tx.ExecContext(ctx, `INSERT INTO threads(thread_id,space_id,title,created_at)
				VALUES(?1,?2,?3,?4)`, out.Thread.ID, space, title, tx.now.UnixMicro())
			if err != nil {
				return out, "", err
			}
			out.Entry, err = appendEntry(ctx, tx, a, out.Thread.ID, "thread_created", map[string]string{"title": title}, "", "", "")
			if err != nil {
				return out, "", err
			}
			if err := audit(ctx, tx, a, space, "create_thread"); err != nil {
				return out, "", err
			}
			tx.wakeSpace = space
			return out, out.Thread.ID, nil
		})
	})
}

func (s *Store) Threads(ctx context.Context, a Actor, space string, limit int, after string) (Page[Thread], error) {
	return transact(ctx, s, func(ctx context.Context, tx *transaction) (Page[Thread], error) {
		sc, err := spaceScope(ctx, tx, a, space, false)
		if err != nil {
			return Page[Thread]{}, err
		}
		rows, err := tx.QueryContext(ctx, `SELECT thread_id,space_id,title,created_at,last_seq
				FROM threads WHERE space_id=?1 AND thread_id>?2 ORDER BY thread_id LIMIT ?3`, space, after, limit+1)
		if err != nil {
			return Page[Thread]{}, err
		}
		out, err := rowsPage(rows, limit, func(rows scanner) (Thread, error) {
			th, err := scanThread(rows)
			th.CanWrite = sc.permission.Write
			th.CanManageAccess = sc.permission.ManageAccess
			return th, err
		}, func(th Thread) string { return th.ID })
		if err != nil {
			return out, err
		}
		return out, audit(ctx, tx, a, space, "list_threads")
	})
}

func scanThread(row scanner) (Thread, error) {
	var th Thread
	var created int64
	err := row.Scan(&th.ID, &th.SpaceID, &th.Title, &created, &th.LastSeq)
	th.CreatedAt = time.UnixMicro(created).UTC()
	return th, err
}

func (s *Store) Thread(ctx context.Context, a Actor, id string) (Thread, error) {
	return transact(ctx, s, func(ctx context.Context, tx *transaction) (Thread, error) {
		sc, err := threadScope(ctx, tx, a, id, false)
		if err != nil {
			return Thread{}, err
		}
		out, err := scanThread(tx.QueryRowContext(ctx, "SELECT thread_id,space_id,title,created_at,last_seq FROM threads WHERE thread_id=?1", id))
		if err != nil {
			return out, notFound(err)
		}
		out.CanWrite = sc.permission.Write
		out.CanManageAccess = sc.permission.ManageAccess
		return out, audit(ctx, tx, a, sc.id, "get_thread")
	})
}

func appendEntry(ctx context.Context, tx *transaction, a Actor, thread, kind string, data any, reply, action, task string) (Entry, error) {
	out := Entry{ID: newID(), ThreadID: thread, AcceptedAt: tx.now, Kind: kind}
	seq, err := nextSequence(ctx, tx, thread)
	if err != nil {
		return out, err
	}
	out.Seq = seq
	out.Actor, err = displayActor(ctx, tx, a)
	if err != nil {
		return out, err
	}
	out.Data, err = json.Marshal(data)
	if err != nil {
		return out, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO entries(entry_id,thread_id,seq,accepted_at,kind,person_id,agent_id,payload,reply_to,action_id,task_id)
		VALUES(?1,?2,?3,?4,?5,?6,nullif(?7,''),?8,nullif(?9,''),nullif(?10,''),nullif(?11,''))`,
		out.ID, thread, seq, tx.now.UnixMicro(), kind, a.PersonID, a.AgentID, string(out.Data), reply, action, task)
	return out, err
}

func (s *Store) Publish(ctx context.Context, a Actor, thread string, p Publication, key string) (Entry, error) {
	return transact(ctx, s, func(ctx context.Context, tx *transaction) (Entry, error) {
		sc, err := threadScope(ctx, tx, a, thread, true)
		if err != nil {
			return Entry{}, err
		}
		return mutate(ctx, tx, a, "publish", thread, key, p, func() (Entry, string, error) {
			if err := validateReferences(ctx, tx, thread, sc.id, p); err != nil {
				return Entry{}, "", err
			}
			// Remove kind from the payload because it is already present in the envelope.
			data := struct {
				Body     string      `json:"body"`
				ReplyTo  string      `json:"reply_to,omitempty"`
				ActionID string      `json:"action_id,omitempty"`
				TaskID   string      `json:"task_id,omitempty"`
				Mentions []Recipient `json:"mentions,omitzero"`
			}{p.Body, p.ReplyTo, p.ActionID, p.TaskID, p.Mentions}
			out, err := appendEntry(ctx, tx, a, thread, p.Kind, data, p.ReplyTo, p.ActionID, p.TaskID)
			if err != nil {
				return out, "", err
			}
			for _, r := range p.Mentions {
				if _, err := tx.ExecContext(ctx, `INSERT INTO mentions(entry_id,recipient_kind,recipient_id)
						VALUES(?1,?2,?3)`, out.ID, r.Kind, r.ID); err != nil {
					return out, "", err
				}
			}
			if err := audit(ctx, tx, a, sc.id, "publish"); err != nil {
				return out, "", err
			}
			tx.wakeSpace = sc.id
			return out, out.ID, nil
		})
	})
}

func validateReferences(ctx context.Context, tx *transaction, thread, space string, p Publication) error {
	if p.ReplyTo != "" {
		if err := requireReference(ctx, tx, "SELECT exists(SELECT 1 FROM entries WHERE thread_id=?1 AND entry_id=?2)", thread, p.ReplyTo); err != nil {
			return err
		}
	}
	if p.ActionID != "" {
		if err := requireReference(ctx, tx, "SELECT exists(SELECT 1 FROM entries WHERE thread_id=?1 AND entry_id=?2 AND kind='action_started')", thread, p.ActionID); err != nil {
			return err
		}
	}
	if p.TaskID != "" {
		if err := requireReference(ctx, tx, "SELECT exists(SELECT 1 FROM tasks WHERE thread_id=?1 AND task_id=?2)", thread, p.TaskID); err != nil {
			return err
		}
	}
	seen := map[Recipient]bool{}
	for _, r := range p.Mentions {
		if seen[r] {
			return ErrInvalidInput
		}
		seen[r] = true
		query := "SELECT exists(SELECT 1 FROM memberships WHERE space_id=?1 AND person_id=?2 AND can_read)"
		if r.Kind == "agent" {
			query = `SELECT exists(
				SELECT 1 FROM memberships m JOIN grants g ON g.person_id=m.person_id AND g.space_id=m.space_id
				WHERE m.space_id=?1 AND g.agent_id=?2 AND m.can_read AND g.can_read
				AND g.revoked_at IS NULL AND g.expires_at>?3)`
		}
		args := []any{space, r.ID}
		if r.Kind == "agent" {
			args = append(args, tx.now.UnixMicro())
		}
		if err := requireReference(ctx, tx, query, args...); err != nil {
			return err
		}
	}
	return nil
}

func requireReference(ctx context.Context, tx *transaction, sql string, args ...any) error {
	var found bool
	if err := tx.QueryRowContext(ctx, sql, args...).Scan(&found); err != nil {
		return err
	}
	if !found {
		return ErrInvalidInput
	}
	return nil
}

const entrySelect = `SELECT e.entry_id,e.thread_id,e.seq,e.accepted_at,e.kind,
	e.person_id,p.display_name,coalesce(e.agent_id,''),coalesce(g.display_name,''),e.payload
	FROM entries e JOIN people p ON p.person_id=e.person_id LEFT JOIN agents g ON g.agent_id=e.agent_id `

func scanEntry(row scanner) (Entry, error) {
	var e Entry
	var accepted int64
	var data string
	err := row.Scan(&e.ID, &e.ThreadID, &e.Seq, &accepted, &e.Kind,
		&e.Actor.PersonID, &e.Actor.PersonName, &e.Actor.AgentID, &e.Actor.AgentName, &data)
	e.AcceptedAt = time.UnixMicro(accepted).UTC()
	e.Data = json.RawMessage(data)
	return e, err
}

func entriesAfter(ctx context.Context, tx *transaction, thread string, after int64, limit int) (EntryPage, error) {
	rows, err := tx.QueryContext(ctx, entrySelect+"WHERE e.thread_id=?1 AND e.seq>?2 ORDER BY e.seq LIMIT ?3", thread, after, limit+1)
	if err != nil {
		return EntryPage{}, err
	}
	return collectEntries(rows, limit)
}

func collectEntries(rows *sql.Rows, limit int) (EntryPage, error) {
	entries, err := collectRows(rows, func(row scanner) (Entry, error) { return scanEntry(row) })
	if err != nil {
		return EntryPage{}, err
	}
	out := EntryPage{Entries: entries}
	if len(entries) > limit {
		out.Entries = entries[:limit]
		out.Next = strconv.FormatInt(out.Entries[limit-1].Seq, 10)
	}
	return out, nil
}

type Timeline struct {
	Through int64  `json:"through,string"`
	Text    string `json:"text"`
}

func (s *Store) Timeline(ctx context.Context, a Actor, thread string) (Timeline, error) {
	type timelineSnapshot struct {
		Through int64
		Items   []Entry
	}

	snapshot, err := transact(ctx, s, func(ctx context.Context, tx *transaction) (timelineSnapshot, error) {
		sc, err := threadScope(ctx, tx, a, thread, false)
		if err != nil {
			return timelineSnapshot{}, err
		}
		var snapshot timelineSnapshot
		if err := tx.QueryRowContext(ctx, "SELECT last_seq FROM threads WHERE thread_id=?1", thread).Scan(&snapshot.Through); err != nil {
			return snapshot, notFound(err)
		}
		rows, err := tx.QueryContext(ctx, entrySelect+"WHERE e.thread_id=?1 AND e.seq<=?2 ORDER BY e.seq", thread, snapshot.Through)
		if err != nil {
			return snapshot, err
		}
		snapshot.Items, err = collectRows(rows, scanEntry)
		if err != nil {
			return snapshot, err
		}
		return snapshot, audit(ctx, tx, a, sc.id, "export_timeline")
	})
	if err != nil {
		return Timeline{}, err
	}
	out := Timeline{Through: snapshot.Through}
	var text strings.Builder
	fmt.Fprintf(&text, "Fil %s (jusqu’à %d)\n", thread, out.Through)
	unresolved := map[string]bool{}
	var actions []string
	for _, e := range snapshot.Items {
		author := fmt.Sprintf("%s [%s]", lineText(e.Actor.PersonName), e.Actor.PersonID)
		if e.Actor.AgentID != "" {
			author = fmt.Sprintf("%s [%s] pour %s", lineText(e.Actor.AgentName), e.Actor.AgentID, author)
		}
		if e.Kind == "action_started" {
			actions = append(actions, e.ID)
			unresolved[e.ID] = true
		}
		var data map[string]any
		if err := json.Unmarshal(e.Data, &data); err != nil {
			return out, err
		}
		if action, ok := data["action_id"].(string); ok {
			delete(unresolved, action)
		}
		fmt.Fprintf(&text, "\n%d. %s · %s · %s · %s\n", e.Seq, e.AcceptedAt.Format(time.RFC3339Nano), author, e.Kind, e.ID)
		for _, field := range []string{"title", "body", "reply_to", "action_id", "task_id", "source_entry_id", "expires_at", "generation", "state"} {
			if value, ok := data[field]; ok {
				raw := strings.ReplaceAll(fmt.Sprint(value), "\r\n", "\n")
				raw = strings.ReplaceAll(raw, "\r", "\n")
				fmt.Fprintf(&text, "  %s: %s\n", field, strings.ReplaceAll(raw, "\n", "\n    "))
			}
		}
		if mentions, ok := data["mentions"].([]any); ok {
			data, _ := json.Marshal(mentions)
			fmt.Fprintf(&text, "  mentions: %s\n", data)
		}
	}
	for _, id := range actions {
		if unresolved[id] {
			fmt.Fprintf(&text, "\nAction %s : résultat inconnu\n", id)
		}
	}
	out.Text = text.String()
	return out, nil
}

func lineText(s string) string {
	return strings.Join(strings.Fields(s), " ")
}
