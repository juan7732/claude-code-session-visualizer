package store

// DeleteSession removes one session and every row that hangs off it (segments,
// FTS5 postings, chunks, files, primitive uses/offered, artifacts), prunes
// orphaned vectors, rebuilds the FTS5 inverted index so deleted tokens do not
// linger in shadow b-trees, VACUUMs the SQLite file to reclaim freed pages, and
// truncates the WAL file so `strings` over skit.sqlite* finds nothing of the
// deleted session (issue #14).
func (s *Store) DeleteSession(id string) (deleted bool, prunedVectors int, err error) {
	tx, err := s.db.Begin()
	if err != nil {
		return false, 0, err
	}
	defer tx.Rollback()

	res, err := tx.Exec(`DELETE FROM sessions WHERE id = ?`, id)
	if err != nil {
		return false, 0, err
	}
	n, _ := res.RowsAffected()
	deleted = n > 0
	if deleted {
		if _, err := tx.Exec(`INSERT INTO fts(fts) VALUES('rebuild')`); err != nil {
			return false, 0, err
		}
		vres, err := tx.Exec(`DELETE FROM vectors WHERE NOT EXISTS (SELECT 1 FROM chunks c WHERE c.hash = vectors.hash)`)
		if err != nil {
			return false, 0, err
		}
		vn, _ := vres.RowsAffected()
		prunedVectors = int(vn)
		if err := bumpVectorGeneration(tx); err != nil {
			return false, 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return false, 0, err
	}
	if !deleted {
		return false, 0, nil
	}
	// Scrub freed database pages and truncate the WAL file so deleted text
	// cannot be recovered from freelist pages or lingering WAL frames.
	_, _ = s.db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`)
	if _, err := s.db.Exec(`VACUUM`); err != nil {
		return deleted, prunedVectors, err
	}
	_, _ = s.db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`)
	s.private()
	return deleted, prunedVectors, nil
}
