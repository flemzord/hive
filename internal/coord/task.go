package coord

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

type Task struct {
	ID            string     `json:"task_id"`
	ThreadID      string     `json:"thread_id"`
	SourceEntryID string     `json:"source_entry_id"`
	Title         string     `json:"title"`
	State         string     `json:"state"`
	Generation    int64      `json:"generation,string"`
	Holder        string     `json:"holder_agent_id,omitempty"`
	ExpiresAt     *time.Time `json:"expires_at,omitempty"`
	ClosedAt      *time.Time `json:"closed_at,omitempty"`
}

type CreatedTask struct {
	Task  Task  `json:"task"`
	Entry Entry `json:"entry"`
}

const taskColumns = "task_id,thread_id,source_entry_id,title,generation,coalesce(holder_agent_id,''),expires_at,closed_at"

func scanTask(row pgx.Row) (Task, error) {
	var t Task
	err := row.Scan(&t.ID, &t.ThreadID, &t.SourceEntryID, &t.Title, &t.Generation, &t.Holder, &t.ExpiresAt, &t.ClosedAt)
	if t.ExpiresAt != nil {
		t.ExpiresAt = new(t.ExpiresAt.UTC())
	}
	if t.ClosedAt != nil {
		t.ClosedAt = new(t.ClosedAt.UTC())
	}
	return t, err
}

func (t Task) effectiveState(now time.Time) string {
	switch {
	case t.ClosedAt != nil:
		return "closed"
	case t.ExpiresAt != nil && now.Before(*t.ExpiresAt):
		return "reserved"
	default:
		return "available"
	}
}

func (s *Store) Tasks(ctx context.Context, a Actor, thread string, limit int, after string) (Page[Task], error) {
	return transact(ctx, s, func(tx pgx.Tx) (Page[Task], error) {
		sc, err := threadScope(ctx, tx, a, thread, false)
		if err != nil {
			return Page[Task]{}, err
		}
		now, err := databaseTime(ctx, tx)
		if err != nil {
			return Page[Task]{}, err
		}
		rows, err := tx.Query(ctx, "SELECT "+taskColumns+" FROM tasks WHERE thread_id=$1 AND task_id>$2 ORDER BY task_id LIMIT $3", thread, after, limit+1)
		if err != nil {
			return Page[Task]{}, err
		}
		out, err := rowsPage(rows, limit, func(r pgx.CollectableRow) (Task, error) {
			v, err := scanTask(r)
			v.State = v.effectiveState(now)
			if v.State == "available" {
				v.Holder = ""
			}
			return v, err
		}, func(t Task) string { return t.ID })
		if err != nil {
			return out, err
		}
		return out, audit(ctx, tx, a, sc.id, "list_tasks")
	})
}

func (s *Store) CreateTask(ctx context.Context, a Actor, thread, title, source, key string) (CreatedTask, error) {
	return transact(ctx, s, func(tx pgx.Tx) (CreatedTask, error) {
		sc, err := threadScope(ctx, tx, a, thread, true)
		if err != nil {
			return CreatedTask{}, err
		}
		return mutate(ctx, tx, a, "create_task", thread, key, [2]string{title, source}, func() (CreatedTask, string, error) {
			var out CreatedTask
			if err := lockThread(ctx, tx, thread); err != nil {
				return out, "", err
			}
			if err := requireReference(ctx, tx, "SELECT exists(SELECT 1 FROM entries WHERE thread_id=$1 AND entry_id=$2)", thread, source); err != nil {
				return out, "", err
			}
			now, err := databaseTime(ctx, tx)
			if err != nil {
				return out, "", err
			}
			out.Task = Task{ID: newID(), ThreadID: thread, SourceEntryID: source, Title: title, State: "available"}
			_, err = tx.Exec(ctx, `INSERT INTO tasks(task_id,thread_id,source_entry_id,title) VALUES($1,$2,$3,$4)`, out.Task.ID, thread, source, title)
			if err != nil {
				return out, "", err
			}
			out.Entry, err = appendEntry(ctx, tx, a, thread, "task_created", now, out.Task, "", "", out.Task.ID)
			if err != nil {
				return out, "", err
			}
			if err := audit(ctx, tx, a, sc.id, "create_task"); err != nil {
				return out, "", err
			}
			return out, out.Task.ID, notify(ctx, tx, sc.id)
		})
	})
}

const leaseDuration = 5 * time.Minute

type TaskOperation string

const (
	Claim TaskOperation = "claim"
	Renew TaskOperation = "renew"
	Close TaskOperation = "close"
)

func (s *Store) ChangeTask(ctx context.Context, a Actor, thread, id, key string, op TaskOperation, generation int64) (Task, error) {
	return transact(ctx, s, func(tx pgx.Tx) (Task, error) {
		sc, err := threadScope(ctx, tx, a, thread, true)
		if err != nil {
			return Task{}, err
		}
		if err := ensureAgent(a); err != nil {
			return Task{}, err
		}
		var taskID string
		if err := tx.QueryRow(ctx, "SELECT task_id FROM tasks WHERE thread_id=$1 AND task_id=$2", thread, id).Scan(&taskID); err != nil {
			return Task{}, notFound(err)
		}
		return mutate(ctx, tx, a, string(op)+"_task", scopeKey(thread, taskID), key, generation, func() (Task, string, error) {
			var out Task
			if err := lockThread(ctx, tx, thread); err != nil {
				return out, "", err
			}
			out, err := scanTask(tx.QueryRow(ctx, "SELECT "+taskColumns+" FROM tasks WHERE thread_id=$1 AND task_id=$2 FOR UPDATE", thread, id))
			if err != nil {
				return out, "", notFound(err)
			}
			now, err := databaseTime(ctx, tx)
			if err != nil {
				return out, "", err
			}
			if _, err := verifyIdentity(ctx, tx, a); err != nil {
				return out, "", err
			}
			state := out.effectiveState(now)
			var kind string
			switch op {
			case Claim:
				if state != "available" {
					return out, "", ErrTaskUnavailable
				}
				out.Generation++
				out.Holder = a.AgentID
				out.ExpiresAt = new(now.Add(leaseDuration))
				kind = "task_claimed"
			case Renew, Close:
				if out.Generation != generation || out.Holder != a.AgentID || state == "closed" {
					return out, "", ErrReservationLost
				}
				if state == "available" {
					return out, "", ErrReservationExpired
				}
				if op == Renew {
					out.ExpiresAt = new(now.Add(leaseDuration))
					kind = "task_renewed"
				} else {
					out.ClosedAt = &now
					kind = "task_closed"
				}
			default:
				return out, "", ErrInvalidInput
			}
			out.State = out.effectiveState(now)
			_, err = tx.Exec(ctx, `UPDATE tasks SET generation=$2,holder_agent_id=$3,expires_at=$4,closed_at=$5 WHERE task_id=$1`,
				id, out.Generation, out.Holder, out.ExpiresAt, out.ClosedAt)
			if err != nil {
				return out, "", err
			}
			e, err := appendEntry(ctx, tx, a, thread, kind, now, out, "", "", id)
			if err != nil {
				return out, "", err
			}
			if err := audit(ctx, tx, a, sc.id, string(op)+"_task"); err != nil {
				return out, "", err
			}
			return out, e.ID, notify(ctx, tx, sc.id)
		})
	})
}
