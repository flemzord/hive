package coord

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"time"
)

type ResumePosition struct {
	PersonID   string `json:"person_id"`
	AgentID    string `json:"agent_id"`
	AckThrough int64  `json:"ack_through,string"`
}

func (s *Store) Entries(ctx context.Context, a Actor, id string, after int64, limit int, wait time.Duration) (EntryPage, error) {
	return waitFor(ctx, s, a, id, time.Now().Add(wait), func(ctx context.Context, tx *transaction, sc scope, final bool) (waitResult[EntryPage], error) {
		var last int64
		if err := tx.QueryRowContext(ctx, "SELECT last_seq FROM threads WHERE thread_id=?1", id).Scan(&last); err != nil {
			return waitResult[EntryPage]{}, notFound(err)
		}
		if after > last {
			return waitResult[EntryPage]{}, ErrInvalidCursor
		}
		out, err := entriesAfter(ctx, tx, id, after, limit)
		if err != nil {
			return waitResult[EntryPage]{}, err
		}
		ready := len(out.Entries) > 0 || final
		if ready {
			if err := audit(ctx, tx, a, sc.id, "list_entries"); err != nil {
				return waitResult[EntryPage]{}, err
			}
		}
		return waitResult[EntryPage]{out: out, ready: ready}, nil
	})
}

func currentPosition(ctx context.Context, tx *transaction, a Actor, thread string) (int64, int64, error) {
	var issued, ack int64
	err := tx.QueryRowContext(ctx, `SELECT issued_through,ack_through FROM read_positions
	  WHERE person_id=?1 AND agent_id=?2 AND thread_id=?3`, a.PersonID, a.AgentID, thread).Scan(&issued, &ack)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, 0, nil
	}
	return issued, ack, err
}

func (s *Store) Resume(ctx context.Context, a Actor, thread string, limit int, wait time.Duration) (EntryPage, error) {
	if err := ensureAgent(a); err != nil {
		return EntryPage{}, err
	}
	return waitFor(ctx, s, a, thread, time.Now().Add(wait), func(ctx context.Context, tx *transaction, sc scope, final bool) (waitResult[EntryPage], error) {
		issued, ack, err := currentPosition(ctx, tx, a, thread)
		if err != nil {
			return waitResult[EntryPage]{}, err
		}
		out, err := entriesAfter(ctx, tx, thread, ack, limit)
		if err != nil {
			return waitResult[EntryPage]{}, err
		}
		out.AckThrough = strconv.FormatInt(ack, 10)
		if n := len(out.Entries); n > 0 && out.Entries[n-1].Seq > issued {
			_, err = tx.ExecContext(ctx, `INSERT INTO read_positions(person_id,agent_id,thread_id,issued_through)
				VALUES(?1,?2,?3,?4) ON CONFLICT(person_id,agent_id,thread_id) DO UPDATE SET
				issued_through=excluded.issued_through`, a.PersonID, a.AgentID, thread, out.Entries[n-1].Seq)
			if err != nil {
				return waitResult[EntryPage]{}, err
			}
		}
		ready := len(out.Entries) > 0 || final
		if ready {
			if err := audit(ctx, tx, a, sc.id, "resume"); err != nil {
				return waitResult[EntryPage]{}, err
			}
		}
		return waitResult[EntryPage]{out: out, ready: ready}, nil
	})
}

func (s *Store) Ack(ctx context.Context, a Actor, thread string, through int64) (ResumePosition, error) {
	if err := ensureAgent(a); err != nil {
		return ResumePosition{}, err
	}
	return transact(ctx, s, func(ctx context.Context, tx *transaction) (ResumePosition, error) {
		sc, err := threadScope(ctx, tx, a, thread, false)
		if err != nil {
			return ResumePosition{}, err
		}
		issued, ack, err := currentPosition(ctx, tx, a, thread)
		if err != nil {
			return ResumePosition{}, err
		}
		if through > issued {
			return ResumePosition{}, ErrInvalidAck
		}
		out := ResumePosition{PersonID: a.PersonID, AgentID: a.AgentID, AckThrough: max(through, ack)}
		if through <= ack {
			return out, nil
		}
		_, err = tx.ExecContext(ctx, `UPDATE read_positions SET ack_through=?4 WHERE person_id=?1
			AND agent_id=?2 AND thread_id=?3`, a.PersonID, a.AgentID, thread, through)
		if err != nil {
			return out, err
		}
		if err := audit(ctx, tx, a, sc.id, "ack"); err != nil {
			return out, err
		}
		tx.wakeSpace = sc.id
		return out, nil
	})
}

func (s *Store) Positions(ctx context.Context, a Actor, thread string) (Page[ResumePosition], error) {
	return transact(ctx, s, func(ctx context.Context, tx *transaction) (Page[ResumePosition], error) {
		sc, err := threadScope(ctx, tx, a, thread, false)
		if err != nil {
			return Page[ResumePosition]{}, err
		}
		rows, err := tx.QueryContext(ctx, `SELECT person_id,agent_id,ack_through FROM read_positions
			WHERE thread_id=?1 ORDER BY person_id,agent_id`, thread)
		if err != nil {
			return Page[ResumePosition]{}, err
		}
		positions, err := collectRows(rows, func(row scanner) (ResumePosition, error) {
			var p ResumePosition
			err := row.Scan(&p.PersonID, &p.AgentID, &p.AckThrough)
			return p, err
		})
		if err != nil {
			return Page[ResumePosition]{}, err
		}
		return Page[ResumePosition]{Items: positions}, audit(ctx, tx, a, sc.id, "list_positions")
	})
}

func (s *Store) Mentions(ctx context.Context, a Actor, thread string, after int64, limit int) (EntryPage, error) {
	return transact(ctx, s, func(ctx context.Context, tx *transaction) (EntryPage, error) {
		sc, err := threadScope(ctx, tx, a, thread, false)
		if err != nil {
			return EntryPage{}, err
		}
		kind, id := "person", a.PersonID
		if a.AgentID != "" {
			kind, id = "agent", a.AgentID
		}
		rows, err := tx.QueryContext(ctx, entrySelect+`JOIN mentions m ON m.entry_id=e.entry_id
			WHERE e.thread_id=?1 AND e.seq>?2 AND m.recipient_kind=?3 AND m.recipient_id=?4
			ORDER BY e.seq LIMIT ?5`, thread, after, kind, id, limit+1)
		if err != nil {
			return EntryPage{}, err
		}
		out, err := collectEntries(rows, limit)
		if err != nil {
			return out, err
		}
		return out, audit(ctx, tx, a, sc.id, "list_mentions")
	})
}

type ReplyWait struct {
	Status string `json:"status"`
	Entry  *Entry `json:"entry,omitempty"`
}

func (s *Store) WaitReply(ctx context.Context, a Actor, thread, entry string, recipient Recipient, deadline time.Time) (ReplyWait, error) {
	if err := ensureAgent(a); err != nil {
		return ReplyWait{}, err
	}
	return waitFor(ctx, s, a, thread, deadline, func(ctx context.Context, tx *transaction, sc scope, final bool) (waitResult[ReplyWait], error) {
		// BEGIN IMMEDIATE waits behind a writer that may already have sampled
		// the acceptance time before the deadline.
		err := requireReference(ctx, tx, `SELECT exists(SELECT 1 FROM entries e JOIN mentions m ON m.entry_id=e.entry_id
			WHERE e.thread_id=?1 AND e.entry_id=?2 AND e.person_id=?3 AND e.agent_id=?4
			AND m.recipient_kind=?5 AND m.recipient_id=?6)`, thread, entry, a.PersonID, a.AgentID, recipient.Kind, recipient.ID)
		if err != nil {
			return waitResult[ReplyWait]{}, err
		}
		e, err := scanEntry(tx.QueryRowContext(ctx, entrySelect+`WHERE e.thread_id=?1 AND e.reply_to=?2 AND e.accepted_at<?3
			AND ((?4='person' AND e.agent_id IS NULL AND e.person_id=?5) OR (?4='agent' AND e.agent_id=?5))
			ORDER BY e.seq LIMIT 1`, thread, entry, deadlineMicrosecond(deadline), recipient.Kind, recipient.ID))
		var out waitResult[ReplyWait]
		switch {
		case err == nil:
			out.out = ReplyWait{Status: "reply", Entry: &e}
			out.ready = true
		case errors.Is(err, sql.ErrNoRows) && final:
			out.out = ReplyWait{Status: "deadline"}
			out.ready = true
		case !errors.Is(err, sql.ErrNoRows):
			return out, err
		}
		if out.ready {
			return out, audit(ctx, tx, a, sc.id, "wait_reply")
		}
		return out, nil
	})
}

// Round the bound up so an integer timestamp compares strictly against the
// original RFC 3339 deadline, including any fractional microsecond.
func deadlineMicrosecond(deadline time.Time) int64 {
	us := deadline.UnixMicro()
	if deadline.Nanosecond()%1000 != 0 {
		us++
	}
	return us
}
