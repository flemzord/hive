package coord

import (
	"context"
	"database/sql"
	"time"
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

func scanTask(row scanner) (Task, error) {
	var t Task
	var expires, closed sql.NullInt64
	err := row.Scan(&t.ID, &t.ThreadID, &t.SourceEntryID, &t.Title, &t.Generation, &t.Holder, &expires, &closed)
	if expires.Valid {
		t.ExpiresAt = new(time.UnixMicro(expires.Int64).UTC())
	}
	if closed.Valid {
		t.ClosedAt = new(time.UnixMicro(closed.Int64).UTC())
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
	return transact(ctx, s, func(ctx context.Context, tx *transaction) (Page[Task], error) {
		sc, err := threadScope(ctx, tx, a, thread, false)
		if err != nil {
			return Page[Task]{}, err
		}
		rows, err := tx.QueryContext(ctx, "SELECT "+taskColumns+" FROM tasks WHERE thread_id=?1 AND task_id>?2 ORDER BY task_id LIMIT ?3", thread, after, limit+1)
		if err != nil {
			return Page[Task]{}, err
		}
		out, err := rowsPage(rows, limit, func(r scanner) (Task, error) {
			v, err := scanTask(r)
			v.State = v.effectiveState(tx.now)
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
	return transact(ctx, s, func(ctx context.Context, tx *transaction) (CreatedTask, error) {
		sc, err := threadScope(ctx, tx, a, thread, true)
		if err != nil {
			return CreatedTask{}, err
		}
		return mutate(ctx, tx, a, "create_task", thread, key, [2]string{title, source}, func() (CreatedTask, string, error) {
			var out CreatedTask
			if err := requireReference(ctx, tx, "SELECT exists(SELECT 1 FROM entries WHERE thread_id=?1 AND entry_id=?2)", thread, source); err != nil {
				return out, "", err
			}
			out.Task = Task{ID: newID(), ThreadID: thread, SourceEntryID: source, Title: title, State: "available"}
			_, err := tx.ExecContext(ctx, `INSERT INTO tasks(task_id,thread_id,source_entry_id,title) VALUES(?1,?2,?3,?4)`, out.Task.ID, thread, source, title)
			if err != nil {
				return out, "", err
			}
			out.Entry, err = appendEntry(ctx, tx, a, thread, "task_created", out.Task, "", "", out.Task.ID)
			if err != nil {
				return out, "", err
			}
			if err := audit(ctx, tx, a, sc.id, "create_task"); err != nil {
				return out, "", err
			}
			tx.wakeSpace = sc.id
			return out, out.Task.ID, nil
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
	return transact(ctx, s, func(ctx context.Context, tx *transaction) (Task, error) {
		sc, err := threadScope(ctx, tx, a, thread, true)
		if err != nil {
			return Task{}, err
		}
		if err := ensureAgent(a); err != nil {
			return Task{}, err
		}
		var taskID string
		if err := tx.QueryRowContext(ctx, "SELECT task_id FROM tasks WHERE thread_id=?1 AND task_id=?2", thread, id).Scan(&taskID); err != nil {
			return Task{}, notFound(err)
		}
		return mutate(ctx, tx, a, string(op)+"_task", scopeKey(thread, taskID), key, generation, func() (Task, string, error) {
			var out Task
			out, err := scanTask(tx.QueryRowContext(ctx, "SELECT "+taskColumns+" FROM tasks WHERE thread_id=?1 AND task_id=?2", thread, id))
			if err != nil {
				return out, "", notFound(err)
			}
			state := out.effectiveState(tx.now)
			var kind string
			switch op {
			case Claim:
				if state != "available" {
					return out, "", ErrTaskUnavailable
				}
				out.Generation++
				out.Holder = a.AgentID
				out.ExpiresAt = new(tx.now.Add(leaseDuration))
				kind = "task_claimed"
			case Renew, Close:
				if out.Generation != generation || out.Holder != a.AgentID || state == "closed" {
					return out, "", ErrReservationLost
				}
				if state == "available" {
					return out, "", ErrReservationExpired
				}
				if op == Renew {
					out.ExpiresAt = new(tx.now.Add(leaseDuration))
					kind = "task_renewed"
				} else {
					out.ClosedAt = &tx.now
					kind = "task_closed"
				}
			default:
				return out, "", ErrInvalidInput
			}
			out.State = out.effectiveState(tx.now)
			var closed any
			if out.ClosedAt != nil {
				closed = out.ClosedAt.UnixMicro()
			}
			_, err = tx.ExecContext(ctx, `UPDATE tasks SET generation=?2,holder_agent_id=?3,expires_at=?4,closed_at=?5 WHERE task_id=?1`,
				id, out.Generation, out.Holder, out.ExpiresAt.UnixMicro(), closed)
			if err != nil {
				return out, "", err
			}
			e, err := appendEntry(ctx, tx, a, thread, kind, out, "", "", id)
			if err != nil {
				return out, "", err
			}
			if err := audit(ctx, tx, a, sc.id, string(op)+"_task"); err != nil {
				return out, "", err
			}
			tx.wakeSpace = sc.id
			return out, e.ID, nil
		})
	})
}
