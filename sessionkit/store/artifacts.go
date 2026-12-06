package store

import (
	"database/sql"
	"strings"
	"time"
)

// ArtifactRow is one Antigravity deliverable stored in the index for a session.
type ArtifactRow struct {
	Name            string
	Kind            string // markdown | image | html | data | other
	MediaType       string
	SourcePath      string
	ArchivePath     string
	Bytes           int64
	Summary         string
	UserFacing      bool
	RequestFeedback bool
	HasMermaid      bool
	Writes          int
	FirstTurn       int
	LastTurn        int
	LastAction      int
	UpdatedAt       time.Time
}

// ArtifactItem is one deliverable returned by `skit artifacts` or `/v0/artifacts`,
// joined with its session's metadata.
type ArtifactItem struct {
	Session         string    `json:"session"`
	Harness         string    `json:"harness,omitempty"`
	Project         string    `json:"project"`
	SessionTitle    string    `json:"session_title"`
	Name            string    `json:"name"`
	Kind            string    `json:"kind"`
	MediaType       string    `json:"media_type,omitempty"`
	SourcePath      string    `json:"source_path,omitempty"`
	ArchivePath     string    `json:"archive_path,omitempty"`
	Bytes           int64     `json:"bytes"`
	Summary         string    `json:"summary,omitempty"`
	UserFacing      bool      `json:"user_facing"`
	RequestFeedback bool      `json:"request_feedback,omitempty"`
	HasMermaid      bool      `json:"has_mermaid,omitempty"`
	Writes          int       `json:"writes"`
	FirstTurn       int       `json:"first_turn"`
	LastTurn        int       `json:"last_turn"`
	LastAction      int       `json:"last_action"`
	UpdatedAt       time.Time `json:"updated_at"`
}

// ArtifactFilter narrows `Store.Artifacts`.
type ArtifactFilter struct {
	Session string
	Project string
	Kind    string
	Query   string
}

// ReplaceArtifacts swaps a session's indexed deliverables in one transaction.
func (s *Store) ReplaceArtifacts(session string, rows []ArtifactRow) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM artifacts WHERE session = ?`, session); err != nil {
		return err
	}
	if len(rows) > 0 {
		ins, err := tx.Prepare(`INSERT INTO artifacts(
			session, name, kind, media_type, source_path, archive_path, bytes, summary,
			user_facing, request_feedback, has_mermaid, writes, first_turn, last_turn, last_action, updated_at
		) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`)
		if err != nil {
			return err
		}
		defer ins.Close()
		for _, r := range rows {
			if _, err := ins.Exec(
				session, r.Name, r.Kind, r.MediaType, r.SourcePath, r.ArchivePath, r.Bytes, r.Summary,
				boolInt(r.UserFacing), boolInt(r.RequestFeedback), boolInt(r.HasMermaid),
				r.Writes, r.FirstTurn, r.LastTurn, r.LastAction, timeText(r.UpdatedAt),
			); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

// Artifacts lists indexed deliverables across archived sessions, newest first.
func (s *Store) Artifacts(f ArtifactFilter) ([]ArtifactItem, error) {
	var conds []string
	var args []any
	if f.Session != "" {
		conds = append(conds, "(a.session = ? OR a.session LIKE ?)")
		args = append(args, f.Session, escapeLike(f.Session)+"%")
	}
	if f.Project != "" {
		conds = append(conds, "instr(lower(s.project), lower(?)) > 0")
		args = append(args, f.Project)
	}
	if f.Kind != "" {
		conds = append(conds, "a.kind = ?")
		args = append(args, f.Kind)
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		conds = append(conds, "(instr(lower(a.name), lower(?)) > 0 OR instr(lower(a.summary), lower(?)) > 0 OR instr(lower(s.title), lower(?)) > 0)")
		args = append(args, q, q, q)
	}
	where := ""
	if len(conds) > 0 {
		where = " WHERE " + strings.Join(conds, " AND ")
	}
	rows, err := s.db.Query(`
SELECT a.session, s.harness, s.project, s.title, a.name, a.kind, a.media_type,
       a.source_path, a.archive_path, a.bytes, a.summary, a.user_facing, a.request_feedback,
       a.has_mermaid, a.writes, a.first_turn, a.last_turn, a.last_action, a.updated_at
FROM artifacts a
JOIN sessions s ON s.id = a.session`+where+`
ORDER BY coalesce(a.updated_at, s.last_at) DESC, a.session, a.name`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ArtifactItem{}
	for rows.Next() {
		var it ArtifactItem
		var userFacing, reqFeedback, hasMermaid int
		var updated sql.NullString
		if err := rows.Scan(
			&it.Session, &it.Harness, &it.Project, &it.SessionTitle, &it.Name, &it.Kind, &it.MediaType,
			&it.SourcePath, &it.ArchivePath, &it.Bytes, &it.Summary, &userFacing, &reqFeedback,
			&hasMermaid, &it.Writes, &it.FirstTurn, &it.LastTurn, &it.LastAction, &updated,
		); err != nil {
			return nil, err
		}
		it.UserFacing = userFacing != 0
		it.RequestFeedback = reqFeedback != 0
		it.HasMermaid = hasMermaid != 0
		it.UpdatedAt = parseTime(updated)
		out = append(out, it)
	}
	return out, rows.Err()
}
