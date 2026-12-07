package coord

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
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
	return transact(ctx, s, func(tx pgx.Tx) (CreatedThread, error) {
		sc, err := lockSpace(ctx, tx, a, space, false)
		if err != nil {
			return CreatedThread{}, err
		}
		if !sc.permission.Write {
			return CreatedThread{}, ErrWriteForbidden
		}
		return mutate(ctx, tx, a, "create_thread", space, key, title, func() (CreatedThread, string, error) {
			var out CreatedThread
			now, err := databaseTime(ctx, tx)
			if err != nil {
				return out, "", err
			}
			out.Thread = Thread{
				ID: newID(), SpaceID: space, Title: title, CreatedAt: now, LastSeq: 1,
				CanWrite: true, CanManageAccess: sc.permission.ManageAccess,
			}
			_, err = tx.Exec(ctx, `INSERT INTO threads(thread_id,space_id,title,created_at)
				VALUES($1,$2,$3,$4)`, out.Thread.ID, space, title, now)
			if err != nil {
				return out, "", err
			}
			out.Entry, err = appendEntry(ctx, tx, a, out.Thread.ID, "thread_created", now, map[string]string{"title": title}, "", "", "")
			if err != nil {
				return out, "", err
			}
			if err := audit(ctx, tx, a, space, "create_thread"); err != nil {
				return out, "", err
			}
			return out, out.Thread.ID, notify(ctx, tx, space)
		})
	})
}

func (s *Store) Threads(ctx context.Context, a Actor, space string, limit int, after string) (Page[Thread], error) {
	return transact(ctx, s, func(tx pgx.Tx) (Page[Thread], error) {
		sc, err := lockSpace(ctx, tx, a, space, false)
		if err != nil {
			return Page[Thread]{}, err
		}
		rows, err := tx.Query(ctx, `SELECT thread_id,space_id,title,created_at,last_seq
				FROM threads WHERE space_id=$1 AND thread_id>$2 ORDER BY thread_id LIMIT $3`, space, after, limit+1)
		if err != nil {
			return Page[Thread]{}, err
		}
		out, err := rowsPage(rows, limit, func(rows pgx.CollectableRow) (Thread, error) {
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

func scanThread(row pgx.Row) (Thread, error) {
	var th Thread
	err := row.Scan(&th.ID, &th.SpaceID, &th.Title, &th.CreatedAt, &th.LastSeq)
	th.CreatedAt = th.CreatedAt.UTC()
	return th, err
}

func (s *Store) Thread(ctx context.Context, a Actor, id string) (Thread, error) {
	return transact(ctx, s, func(tx pgx.Tx) (Thread, error) {
		sc, err := threadScope(ctx, tx, a, id, false)
		if err != nil {
			return Thread{}, err
		}
		out, err := scanThread(tx.QueryRow(ctx, "SELECT thread_id,space_id,title,created_at,last_seq FROM threads WHERE thread_id=$1", id))
		if err != nil {
			return out, notFound(err)
		}
		out.CanWrite = sc.permission.Write
		out.CanManageAccess = sc.permission.ManageAccess
		return out, audit(ctx, tx, a, sc.id, "get_thread")
	})
}

func appendEntry(ctx context.Context, tx pgx.Tx, a Actor, thread, kind string, now time.Time, data any, reply, action, task string) (Entry, error) {
	out := Entry{ID: newID(), ThreadID: thread, AcceptedAt: now.UTC(), Kind: kind}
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
	_, err = tx.Exec(ctx, `INSERT INTO entries(entry_id,thread_id,seq,accepted_at,kind,person_id,agent_id,payload,reply_to,action_id,task_id)
		VALUES($1,$2,$3,$4,$5,$6,nullif($7,''),$8,nullif($9,''),nullif($10,''),nullif($11,''))`,
		out.ID, thread, seq, now, kind, a.PersonID, a.AgentID, []byte(out.Data), reply, action, task)
	return out, err
}

func (s *Store) Publish(ctx context.Context, a Actor, thread string, p Publication, key string) (Entry, error) {
	return transact(ctx, s, func(tx pgx.Tx) (Entry, error) {
		sc, err := threadScope(ctx, tx, a, thread, true)
		if err != nil {
			return Entry{}, err
		}
		return mutate(ctx, tx, a, "publish", thread, key, p, func() (Entry, string, error) {
			var out Entry
			if err := lockThread(ctx, tx, thread); err != nil {
				return out, "", err
			}
			if err := validateReferences(ctx, tx, thread, sc.id, p); err != nil {
				return out, "", err
			}
			now, err := databaseTime(ctx, tx)
			if err != nil {
				return out, "", err
			}
			// Remove kind from the payload because it is already present in the envelope.
			data := struct {
				Body     string      `json:"body"`
				ReplyTo  string      `json:"reply_to,omitempty"`
				ActionID string      `json:"action_id,omitempty"`
				TaskID   string      `json:"task_id,omitempty"`
				Mentions []Recipient `json:"mentions,omitzero"`
			}{p.Body, p.ReplyTo, p.ActionID, p.TaskID, p.Mentions}
			out, err = appendEntry(ctx, tx, a, thread, p.Kind, now, data, p.ReplyTo, p.ActionID, p.TaskID)
			if err != nil {
				return out, "", err
			}
			for _, r := range p.Mentions {
				if _, err := tx.Exec(ctx, `INSERT INTO mentions(entry_id,recipient_kind,recipient_id)
						VALUES($1,$2,$3)`, out.ID, r.Kind, r.ID); err != nil {
					return out, "", err
				}
			}
			if err := audit(ctx, tx, a, sc.id, "publish"); err != nil {
				return out, "", err
			}
			return out, out.ID, notify(ctx, tx, sc.id)
		})
	})
}

func validateReferences(ctx context.Context, tx pgx.Tx, thread, space string, p Publication) error {
	if p.ReplyTo != "" {
		if err := requireReference(ctx, tx, "SELECT exists(SELECT 1 FROM entries WHERE thread_id=$1 AND entry_id=$2)", thread, p.ReplyTo); err != nil {
			return err
		}
	}
	if p.ActionID != "" {
		if err := requireReference(ctx, tx, "SELECT exists(SELECT 1 FROM entries WHERE thread_id=$1 AND entry_id=$2 AND kind='action_started')", thread, p.ActionID); err != nil {
			return err
		}
	}
	if p.TaskID != "" {
		if err := requireReference(ctx, tx, "SELECT exists(SELECT 1 FROM tasks WHERE thread_id=$1 AND task_id=$2)", thread, p.TaskID); err != nil {
			return err
		}
	}
	seen := map[Recipient]bool{}
	for _, r := range p.Mentions {
		if seen[r] {
			return ErrInvalidInput
		}
		seen[r] = true
		query := "SELECT exists(SELECT 1 FROM memberships WHERE space_id=$1 AND person_id=$2 AND can_read)"
		if r.Kind == "agent" {
			query = `SELECT exists(
				SELECT 1 FROM memberships m JOIN grants g ON g.person_id=m.person_id AND g.space_id=m.space_id
				WHERE m.space_id=$1 AND g.agent_id=$2 AND m.can_read AND g.can_read
				AND g.revoked_at IS NULL AND g.expires_at>clock_timestamp())`
		}
		if err := requireReference(ctx, tx, query, space, r.ID); err != nil {
			return err
		}
	}
	return nil
}

func requireReference(ctx context.Context, tx pgx.Tx, sql string, args ...any) error {
	var found bool
	if err := tx.QueryRow(ctx, sql, args...).Scan(&found); err != nil {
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

func scanEntry(row pgx.Row) (Entry, error) {
	var e Entry
	err := row.Scan(&e.ID, &e.ThreadID, &e.Seq, &e.AcceptedAt, &e.Kind,
		&e.Actor.PersonID, &e.Actor.PersonName, &e.Actor.AgentID, &e.Actor.AgentName, &e.Data)
	e.AcceptedAt = e.AcceptedAt.UTC()
	return e, err
}

func entriesAfter(ctx context.Context, tx pgx.Tx, thread string, after int64, limit int) (EntryPage, error) {
	rows, err := tx.Query(ctx, entrySelect+"WHERE e.thread_id=$1 AND e.seq>$2 ORDER BY e.seq LIMIT $3", thread, after, limit+1)
	if err != nil {
		return EntryPage{}, err
	}
	return collectEntries(rows, limit)
}

func collectEntries(rows pgx.Rows, limit int) (EntryPage, error) {
	entries, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Entry, error) { return scanEntry(row) })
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
	return transact(ctx, s, func(tx pgx.Tx) (Timeline, error) {
		sc, err := threadScope(ctx, tx, a, thread, false)
		if err != nil {
			return Timeline{}, err
		}
		var out Timeline
		if err := tx.QueryRow(ctx, "SELECT last_seq FROM threads WHERE thread_id=$1", thread).Scan(&out.Through); err != nil {
			return out, notFound(err)
		}
		rows, err := tx.Query(ctx, entrySelect+"WHERE e.thread_id=$1 AND e.seq<=$2 ORDER BY e.seq", thread, out.Through)
		if err != nil {
			return out, err
		}
		defer rows.Close()
		var text strings.Builder
		fmt.Fprintf(&text, "Fil %s (jusqu’à %d)\n", thread, out.Through)
		unresolved := map[string]bool{}
		var actions []string
		for rows.Next() {
			e, err := scanEntry(rows)
			if err != nil {
				return out, err
			}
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
		if err := rows.Err(); err != nil {
			return out, err
		}
		for _, id := range actions {
			if unresolved[id] {
				fmt.Fprintf(&text, "\nAction %s : résultat inconnu\n", id)
			}
		}
		out.Text = text.String()
		return out, audit(ctx, tx, a, sc.id, "export_timeline")
	})
}

func lineText(s string) string {
	return strings.Join(strings.Fields(s), " ")
}
