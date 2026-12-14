package engine

import (
	"database/sql"
	"time"
)

const recordListening = `INSERT INTO agent_activity(participant,last_listened) VALUES(?,?)
 ON CONFLICT(participant) DO UPDATE SET last_listened=excluded.last_listened`

// A successful transaction publishes its next deadline. A rolled-back write
// never postpones maintenance. Idle reads normally only compare timestamps.
func (c *command) schedule(t time.Time) {
	if c.next.IsZero() || t.Before(c.next) {
		c.next = t
	}
}
func (c *command) maintainIfDue() error {
	if c.now.Before(c.next) {
		return nil
	}
	return c.maintain()
}
func (c *command) maintain() error {
	now := c.now.UnixMilli()
	for id := range c.live {
		if err := c.exec("UPDATE participants SET last_seen=? WHERE id=? AND archived=0", now, id); err != nil {
			return err
		}
	}
	seen := make(map[string]bool)
	for key := range c.listeners {
		if !seen[key.participant] {
			if err := c.exec(recordListening, key.participant, now); err != nil {
				return err
			}
			seen[key.participant] = true
		}
	}
	cutoff := c.now.Add(-c.opts.ArchiveAfter).UnixMilli()
	if err := c.exec(`INSERT INTO agent_activity(participant,automatic)
 SELECT p.id,1 FROM participants p LEFT JOIN agent_activity a ON a.participant=p.id
 WHERE p.owner IS NOT NULL AND p.archived=0 AND p.last_seen<=? AND COALESCE(a.last_listened,0)<=?
 ON CONFLICT(participant) DO UPDATE SET automatic=1`, cutoff, cutoff); err != nil {
		return err
	}
	if err := c.exec(`UPDATE participants SET archived=1 WHERE owner IS NOT NULL AND archived=0 AND last_seen<=?
 AND id IN (SELECT participant FROM agent_activity WHERE automatic=1)`, cutoff); err != nil {
		return err
	}

	// Use the time index to probe each conversation once. Unlimited channels
	// never scan their history, even on a forced maintenance run.
	const expiry = `SELECT c.id, COALESCE(c.retention,s.value), (SELECT MIN(created) FROM messages WHERE conversation=c.id)
 FROM conversations c JOIN settings s ON s.key='retention' WHERE COALESCE(c.retention,s.value)>0`
	rows, err := c.rows(expiry)
	if err != nil {
		return err
	}
	type policy struct {
		id     string
		days   int64
		oldest sql.NullInt64
	}
	var due []policy
	c.next = c.now.Add(24 * time.Hour)
	for rows.Next() {
		var p policy
		if err = rows.Scan(&p.id, &p.days, &p.oldest); err != nil {
			rows.Close()
			return err
		}
		if !p.oldest.Valid {
			continue
		}
		deadline := time.UnixMilli(p.oldest.Int64 + p.days*86400000)
		if deadline.After(c.now) {
			c.schedule(deadline)
		} else {
			due = append(due, p)
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, p := range due {
		cutoff := now - p.days*86400000
		// Materialize the replacement mapping before rewriting parents. Each
		// surviving thread remains visible as a root without preserving expired text.
		if err = c.exec(`WITH replacements AS MATERIALIZED (
 SELECT old.id AS old_root, MIN(reply.id) AS new_root
 FROM messages old JOIN messages reply ON reply.parent=old.id AND reply.conversation=old.conversation
 WHERE old.conversation=? AND old.parent=0 AND old.created<=? AND reply.created>?
 GROUP BY old.id)
 UPDATE messages AS m SET parent=CASE WHEN m.id=r.new_root THEN 0 ELSE r.new_root END
 FROM replacements r WHERE m.conversation=? AND m.parent=r.old_root AND m.created>?`, p.id, cutoff, cutoff, p.id, cutoff); err != nil {
			return err
		}
		if err = c.exec("DELETE FROM messages WHERE conversation=? AND created<=?", p.id, cutoff); err != nil {
			return err
		}
		var oldest sql.NullInt64
		if err = c.row("SELECT MIN(created) FROM messages WHERE conversation=?", p.id).Scan(&oldest); err != nil {
			return err
		}
		if oldest.Valid {
			c.schedule(time.UnixMilli(oldest.Int64 + p.days*86400000))
		}
	}
	var oldest sql.NullInt64
	if err = c.row(`SELECT MIN(MAX(p.last_seen,COALESCE(a.last_listened,0))) FROM participants p
 LEFT JOIN agent_activity a ON a.participant=p.id WHERE p.owner IS NOT NULL AND p.archived=0`).Scan(&oldest); err != nil {
		return err
	}
	if oldest.Valid {
		c.schedule(time.UnixMilli(oldest.Int64).Add(c.opts.ArchiveAfter))
	}
	return nil
}
