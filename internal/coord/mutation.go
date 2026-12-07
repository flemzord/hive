package coord

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

func mutate[T any](ctx context.Context, tx *transaction, a Actor, op, scopeID, key string, payload any, apply func() (T, string, error)) (T, error) {
	var zero T
	if key == "" {
		return zero, ErrInvalidInput
	}
	canonical, err := json.Marshal(payload)
	if err != nil {
		return zero, err
	}
	digest := sha256.Sum256(canonical)
	var previousHash []byte
	var response []byte
	err = tx.QueryRowContext(ctx, `SELECT request_digest,result FROM confirmed_mutations
	  WHERE operation=?1 AND scope_id=?2 AND person_id=?3 AND agent_key=?4 AND key=?5`,
		op, scopeID, a.PersonID, a.AgentID, key).Scan(&previousHash, &response)
	if err == nil {
		if !bytes.Equal(previousHash, digest[:]) {
			return zero, ErrIdempotencyConflict
		}
		err = json.Unmarshal(response, &zero)
		return zero, err
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return zero, err
	}
	out, ref, err := apply()
	if err != nil {
		return zero, err
	}
	response, err = json.Marshal(out)
	if err != nil {
		return zero, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO confirmed_mutations(operation,scope_id,person_id,agent_key,key,request_digest,result_ref,result)
	  VALUES(?1,?2,?3,?4,?5,?6,?7,?8)`, op, scopeID, a.PersonID, a.AgentID, key, digest[:], ref, string(response))
	return out, err
}

func nextSequence(ctx context.Context, tx *transaction, thread string) (int64, error) {
	var seq int64
	err := tx.QueryRowContext(ctx, "UPDATE threads SET last_seq=last_seq+1 WHERE thread_id=?1 RETURNING last_seq", thread).Scan(&seq)
	return seq, err
}

func displayActor(ctx context.Context, tx *transaction, a Actor) (EntityActor, error) {
	out := EntityActor{PersonID: a.PersonID, AgentID: a.AgentID}
	err := tx.QueryRowContext(ctx, `SELECT p.display_name,coalesce(g.display_name,'') FROM people p
		LEFT JOIN agents g ON g.person_id=p.person_id AND g.agent_id=?2
		WHERE p.person_id=?1`, a.PersonID, a.AgentID).Scan(&out.PersonName, &out.AgentName)
	if err != nil {
		return out, fmt.Errorf("actor: %w", err)
	}
	return out, nil
}
