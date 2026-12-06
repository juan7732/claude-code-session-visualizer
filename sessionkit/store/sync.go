package store

import (
	"database/sql"
	"encoding/json"
	"errors"
)

// VectorPair is a content-addressed float16 embedding row from `vectors`.
type VectorPair struct {
	Hash []byte `json:"hash"`
	Vec  []byte `json:"vec"`
}

// SetSuperseded updates `superseded_by` on indexed sessions whose canonical
// replacement changed, keeping both the SQL column and the embedded `summary`
// JSON in step (#15).
func (s *Store) SetSuperseded(byID map[string]string) error {
	if len(byID) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for id, sup := range byID {
		var curSup, rawSummary string
		err := tx.QueryRow(`SELECT superseded_by, summary FROM sessions WHERE id = ?`, id).Scan(&curSup, &rawSummary)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		if curSup == sup {
			continue
		}
		var doc map[string]any
		if json.Unmarshal([]byte(rawSummary), &doc) == nil {
			if sup == "" {
				delete(doc, "superseded_by")
			} else {
				doc["superseded_by"] = sup
			}
			if b, mErr := json.Marshal(doc); mErr == nil {
				rawSummary = string(b)
			}
		}
		if _, err := tx.Exec(`UPDATE sessions SET superseded_by = ?, summary = ? WHERE id = ?`, sup, rawSummary, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// SessionVectors returns the active `vector_source` and every distinct
// `(hash, vec)` pair referenced by `session`'s chunks, so synced archives carry
// their embeddings to `skitd` and peer Macs without re-running `llama-server`.
func (s *Store) SessionVectors(session string) (string, []VectorPair, error) {
	src, err := s.VectorSource()
	if err != nil || src == "" {
		return "", nil, err
	}
	rows, err := s.db.Query(`
SELECT DISTINCT v.hash, v.vec
FROM chunks c
JOIN segments g ON g.id = c.segment
JOIN vectors v ON v.hash = c.hash
WHERE g.session = ?`, session)
	if err != nil {
		return "", nil, err
	}
	defer rows.Close()
	var out []VectorPair
	for rows.Next() {
		var h, v []byte
		if err := rows.Scan(&h, &v); err != nil {
			return "", nil, err
		}
		out = append(out, VectorPair{Hash: append([]byte(nil), h...), Vec: append([]byte(nil), v...)})
	}
	return src, out, rows.Err()
}

// PutSyncedVectors imports content-addressed vectors from a peer when this
// store either has no `vector_source` yet (adopting `source`) or uses the same
// `vector_source`. Mismatched model sources are ignored rather than wiping
// local embeddings.
func (s *Store) PutSyncedVectors(source string, pairs []VectorPair) (int, error) {
	if source == "" || len(pairs) == 0 {
		return 0, nil
	}
	cur, err := s.VectorSource()
	if err != nil {
		return 0, err
	}
	if cur != "" && cur != source {
		return 0, nil
	}
	if cur == "" {
		if _, err := s.UseVectorSource(source); err != nil {
			return 0, err
		}
	}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	stmt, err := tx.Prepare(`INSERT OR IGNORE INTO vectors(hash, vec) VALUES(?, ?)`)
	if err != nil {
		return 0, err
	}
	defer stmt.Close()
	added := 0
	for _, p := range pairs {
		if len(p.Hash) != HashLen || len(p.Vec) == 0 {
			continue
		}
		res, err := stmt.Exec(p.Hash, p.Vec)
		if err != nil {
			return 0, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			added++
		}
	}
	if added > 0 {
		if err := bumpVectorGeneration(tx); err != nil {
			return 0, err
		}
	}
	return added, tx.Commit()
}
