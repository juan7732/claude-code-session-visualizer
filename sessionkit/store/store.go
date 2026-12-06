// Package store is skit's index: one SQLite file holding every session's
// summary and source fingerprint, one segment per content block, and an FTS5
// table over segment text, and the vectors for meaning search (vectors.go).
// The raw transcripts live beside it as files (see package archive); the index
// can always be rebuilt from them.
package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite" // pure-Go SQLite with FTS5
)

// SchemaVersion is bumped with every migration.
const SchemaVersion = 11

// IndexedVersion is bumped whenever what a session's summary or segments hold
// changes: by a schema that gives them new columns, or by the parser reading
// the same transcript differently. A session row records the one it was
// indexed at, and a row from an earlier one is re-indexed by the next
// `archive` or `list`.
//
// DECISION: kept apart from SchemaVersion so that a migration which only adds
// tables (schema 5: chunks and vectors) does not make every session be parsed
// again for nothing. It is a counter of its own and may run ahead of
// SchemaVersion: 9 is the parser reading prompts from origin.kind where
// turnOrigin is absent, and counting malformed and mismatched records in the
// summary, with no change to the tables (2026-11-11); 10 adds harness,
// snake_case summary fields, and pricing-table API-equivalent costs (2026-12-05);
// 11 adds Antigravity discovery, CHECKPOINT compaction pricing, and normalized
// Antigravity tool relations and primitives; 12 adds Antigravity brain
// artifacts, ArtifactMetadata summaries, and Battle Mode metadata (2026-12-05);
// 13 adds inferred resumed-session turn boundaries, parent/child session
// lineage (#6), and file-touch segment search (#5); 14 adds per-hour active
// time splits for day-by-day and hourly cadence (#24) and external Antigravity
// image resolution (#22); 15 adds teleported-from action coalescing by
// message.id, inferred project/origin_host, and subset pull deduplication (#15).
const IndexedVersion = 15

// Store is an open index.
type Store struct {
	db   *sql.DB
	Path string
}

// Open opens (and creates or migrates) the index at path.
func Open(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	// DECISION: _txlock=immediate. Every transaction here ends in a write, and
	// several read first (ReplaceSegments, UseVectorSource). SQLite does not
	// wait for the lock when a transaction that began by reading turns to
	// writing: it fails at once with "database is locked", whatever
	// busy_timeout says. With `skit serve` archiving beside a CLI `skit embed`
	// that lost an ingest now and then. Taking the write lock at BEGIN makes
	// the second writer wait its five seconds like any other.
	db, err := sql.Open("sqlite", path+"?_txlock=immediate&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(ON)&_pragma=synchronous(NORMAL)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1) // one writer, no lock dance
	s := &Store{db: db, Path: path}
	// The first statement opens the connection, which switches a new file to
	// WAL. SQLite does not wait for that switch when another process is doing
	// the same: it answers "busy" at once, timeout or not. So the wait is here.
	err = s.migrate()
	for wait := 10 * time.Millisecond; err != nil && isBusy(err) && wait < 3*time.Second; wait *= 2 {
		time.Sleep(wait)
		err = s.migrate()
	}
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("index %s: %w", path, err)
	}
	s.private()
	return s, nil
}

// private makes the index readable by its owner alone. SQLite creates the file
// 0644 and gives the WAL and shared-memory files the same mode.
//
// SPEC: docs/design-principles.md: the archive inherits the transcripts'
// sensitivity and gets the same file permissions. The index holds every
// prompt and tool result as text. The 0700 home kept others out only when skit
// had made that directory itself; a SKIT_HOME on a directory that was already
// there did not.
func (s *Store) private() {
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if st, err := os.Stat(s.Path + suffix); err == nil && st.Mode().Perm()&0o077 != 0 {
			_ = os.Chmod(s.Path+suffix, 0o600)
		}
	}
}

// isBusy reports whether err is SQLite saying another connection holds the lock.
func isBusy(err error) bool {
	var coded interface{ Code() int }
	if errors.As(err, &coded) {
		return coded.Code()&0xff == 5 // SQLITE_BUSY and its extended codes
	}
	return false
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// DB exposes the connection for read-only queries (search).
func (s *Store) DB() *sql.DB { return s.db }

func (s *Store) migrate() error {
	var version int
	if err := s.db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		return err
	}
	if version > SchemaVersion {
		return fmt.Errorf("made by a newer skit (schema %d, this skit knows %d)", version, SchemaVersion)
	}
	if version == SchemaVersion {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Read again under the write lock: another skit (the agent restarting
	// beside the app, after an upgrade) may have migrated between the look
	// above and the lock, and running the same step twice fails ("table uses
	// already exists").
	if err := tx.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		return err
	}
	if version > SchemaVersion {
		return fmt.Errorf("made by a newer skit (schema %d, this skit knows %d)", version, SchemaVersion)
	}
	if version == SchemaVersion {
		return nil
	}
	if version == 0 {
		// A new index is created at the latest schema directly.
		if _, err := tx.Exec(schemaLatest); err != nil {
			return err
		}
		version = SchemaVersion
	}
	if version == 1 {
		// v2: segments carry the agent turn and the action; sessions record the
		// schema that indexed them so stale rows are re-indexed by `archive`.
		// Old segment rows had the action index in `turn`; drop them, the
		// archive re-creates them.
		if _, err := tx.Exec(`ALTER TABLE segments ADD COLUMN action INTEGER NOT NULL DEFAULT -1;
			ALTER TABLE sessions ADD COLUMN schema INTEGER NOT NULL DEFAULT 1;
			DELETE FROM segments;`); err != nil {
			return err
		}
		version = 2
	}
	if version == 2 {
		// v3: what the archive needs to never lose lines (ADR 0008): the raw
		// copy's size on disk, a hash of the source bytes just before the append
		// offset, and the source fingerprint the copy was made from. Rows from v2
		// have none of them, so their next ingest rewrites the copy with checks.
		if _, err := tx.Exec(`ALTER TABLE sessions ADD COLUMN archive_size INTEGER NOT NULL DEFAULT 0;
			ALTER TABLE sessions ADD COLUMN archive_tail TEXT NOT NULL DEFAULT '';
			ALTER TABLE sessions ADD COLUMN archived_fp TEXT NOT NULL DEFAULT '';`); err != nil {
			return err
		}
		version = 3
	}
	if version == 3 {
		// v4: no new columns. Summaries gained the rewound counts, and a row's
		// `schema` says which version wrote its summary, so rows from v3 are
		// re-indexed by the next `archive` or `list` instead of reporting zeros.
		version = 4
	}
	if version == 4 {
		// v5: meaning search. A segment is cut into chunks, each chunk names
		// its text by hash, and a vector is stored once per hash. Nothing is
		// filled in here: `skit embed` chunks and embeds what is there.
		if _, err := tx.Exec(`ALTER TABLE segments ADD COLUMN chunked INTEGER NOT NULL DEFAULT 0;` + schemaVectors); err != nil {
			return err
		}
		version = 5
	}
	if version == 5 {
		// v6: no new columns. Summaries gained what `skit overview` adds up
		// across sessions (activity by hour, actions per prompt, the time
		// split), so rows from before are re-indexed by the next `archive` or
		// `list`. Vectors are keyed by the text's hash and are not made again.
		version = 6
	}
	if version == 6 {
		// v7: which sessions touched which file, so a file can be asked for its
		// history across sessions. Filled when a session is archived, so rows
		// from before are indexed again.
		if _, err := tx.Exec(schemaFiles); err != nil {
			return err
		}
		version = 7
	}
	if version == 7 {
		// v8: what each session was offered and used of the things Claude Code is
		// extended with (skills, agents, commands, connectors, hooks, memory
		// files), so their use can be added up across sessions. Filled when a
		// session is archived, so rows from before are indexed again.
		if _, err := tx.Exec(schemaPrimitives); err != nil {
			return err
		}
		version = 8
	}
	if version == 8 {
		// v9: multi-harness namespace (claude, antigravity). Existing rows are
		// Claude Code sessions.
		if _, err := tx.Exec(`ALTER TABLE sessions ADD COLUMN harness TEXT NOT NULL DEFAULT 'claude';`); err != nil {
			return err
		}
		version = 9
	}
	if version == 9 {
		// v10: Antigravity brain/<id>/* deliverables index (issue #19).
		if _, err := tx.Exec(schemaArtifacts); err != nil {
			return err
		}
		version = 10
	}
	if version == 10 {
		// v11: multi-machine origin attribution, recovered flag, and duplicate
		// teleport pull superseding (issue #15).
		if _, err := tx.Exec(`ALTER TABLE sessions ADD COLUMN origin_host TEXT NOT NULL DEFAULT '';
			ALTER TABLE sessions ADD COLUMN recovered INTEGER NOT NULL DEFAULT 0;
			ALTER TABLE sessions ADD COLUMN superseded_by TEXT NOT NULL DEFAULT '';`); err != nil {
			return err
		}
		version = 11
	}
	if _, err := tx.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, SchemaVersion)); err != nil {
		return err
	}
	return tx.Commit()
}

// schemaLatest is the DDL for a brand-new index (schema SchemaVersion).
// Existing indexes reach it through the migrations in migrate().
const schemaLatest = `
CREATE TABLE meta(key TEXT PRIMARY KEY, value TEXT NOT NULL);
CREATE TABLE sessions(
  id             TEXT PRIMARY KEY,
  harness        TEXT NOT NULL DEFAULT 'claude',
  project        TEXT NOT NULL,
  source_path    TEXT NOT NULL,
  source_size    INTEGER NOT NULL,
  source_mtime   INTEGER NOT NULL,          -- unix nanoseconds
  source_sub     TEXT NOT NULL DEFAULT '',  -- "<subagent files>:<subagent bytes>"
  records        INTEGER NOT NULL DEFAULT 0,
  first_at       TEXT,
  last_at        TEXT,
  title          TEXT NOT NULL DEFAULT '',
  owner_account  TEXT NOT NULL DEFAULT '',
  owner_org      TEXT NOT NULL DEFAULT '',
  summary        TEXT NOT NULL,             -- stats.Summary JSON
  indexed_at     TEXT NOT NULL,
  archive_path   TEXT NOT NULL DEFAULT '',  -- raw copy; '' when only the summary is indexed
  archived_bytes INTEGER NOT NULL DEFAULT 0, -- source bytes copied so far (append offset)
  debug          INTEGER NOT NULL DEFAULT 0, -- api-request* records kept in the raw copy (name is historical)
  archived_at    TEXT,
  schema         INTEGER NOT NULL DEFAULT 1, -- IndexedVersion that produced the summary and segments
  archive_size   INTEGER NOT NULL DEFAULT 0, -- size of the raw copy on disk after the last write (0: unknown)
  archive_tail   TEXT NOT NULL DEFAULT '',   -- sha256 of the source bytes just before archived_bytes
  archived_fp    TEXT NOT NULL DEFAULT '',   -- source fingerprint the raw copy was made from
  origin_host    TEXT NOT NULL DEFAULT '',   -- machine where the session originated (mbp-1, air, joseph...)
  recovered      INTEGER NOT NULL DEFAULT 0, -- 1 when reconstructed from a server pull (teleported-from)
  superseded_by  TEXT NOT NULL DEFAULT ''    -- canonical session id when this row is an earlier/duplicate pull
);
CREATE INDEX sessions_last_at ON sessions(last_at);
CREATE TABLE segments(
  id      INTEGER PRIMARY KEY,
  session TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
  agent   TEXT NOT NULL DEFAULT '',   -- '' for the main transcript, else the subagent id
  turn    INTEGER NOT NULL DEFAULT -1,
  uuid    TEXT NOT NULL DEFAULT '',
  action  INTEGER NOT NULL DEFAULT -1,
  kind    TEXT NOT NULL,              -- prompt | context | assistant | thinking | tool_use | tool_result | summary
  tool    TEXT NOT NULL DEFAULT '',
  at      TEXT,
  text    TEXT NOT NULL,
  chunked INTEGER NOT NULL DEFAULT 0  -- 1 once its chunks are written (possibly none: nothing worth a vector)
);
CREATE INDEX segments_session ON segments(session);
CREATE VIRTUAL TABLE fts USING fts5(text, content='segments', content_rowid='id', tokenize="porter unicode61 remove_diacritics 2");
CREATE TRIGGER segments_ai AFTER INSERT ON segments BEGIN
  INSERT INTO fts(rowid, text) VALUES (new.id, new.text);
END;
CREATE TRIGGER segments_ad AFTER DELETE ON segments BEGIN
  INSERT INTO fts(fts, rowid, text) VALUES ('delete', old.id, old.text);
END;
` + schemaVectors + schemaFiles + schemaPrimitives + schemaArtifacts

// schemaVectors is what schema 5 added, shared by a new index and the migration.
const schemaVectors = `
CREATE TABLE chunks(
  segment INTEGER NOT NULL REFERENCES segments(id) ON DELETE CASCADE,
  ord     INTEGER NOT NULL,  -- position among the segment's chunks
  start   INTEGER NOT NULL,  -- byte offset into segments.text
  len     INTEGER NOT NULL,  -- bytes
  hash    BLOB NOT NULL,     -- first 16 bytes of sha256(chunk text): the key into vectors
  PRIMARY KEY(segment, ord)
) WITHOUT ROWID;
CREATE INDEX chunks_hash ON chunks(hash);
CREATE TABLE vectors(
  hash BLOB PRIMARY KEY,
  vec  BLOB NOT NULL         -- little-endian float16, L2-normalised; made by meta.vector_source
) WITHOUT ROWID;
`

// schemaFiles is what schema 7 added: one row per session and file it touched.
const schemaFiles = `
CREATE TABLE files(
  session  TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
  path     TEXT NOT NULL,              -- where the file is on disk, as the engine resolved it
  raw      TEXT NOT NULL,              -- the path as the session wrote it
  reads    INTEGER NOT NULL DEFAULT 0,
  writes   INTEGER NOT NULL DEFAULT 0,
  first_at TEXT,
  last_at  TEXT,
  PRIMARY KEY(session, path)
) WITHOUT ROWID;
CREATE INDEX files_path ON files(path);
`

// schemaPrimitives is what schema 8 added: a row per session, primitive and
// day it was used on, and a row per session and primitive it had on offer.
const schemaPrimitives = `
CREATE TABLE uses(
  session  TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
  kind     TEXT NOT NULL,              -- skill | agent | command | connector | hook | instructions | memory
  name     TEXT NOT NULL,
  day      TEXT NOT NULL,              -- UTC date of the uses counted in this row
  calls    INTEGER NOT NULL DEFAULT 0,
  errors   INTEGER NOT NULL DEFAULT 0,
  by_user  INTEGER NOT NULL DEFAULT 0, -- of calls, the ones the person typed
  seconds  REAL NOT NULL DEFAULT 0,
  tokens   INTEGER NOT NULL DEFAULT 0, -- output tokens (subagents)
  first_at TEXT,
  last_at  TEXT,
  turn     INTEGER NOT NULL DEFAULT -1, -- turn of the first use that day
  path     TEXT NOT NULL DEFAULT '',   -- where the session found it, when it said
  PRIMARY KEY(session, kind, name, day)
) WITHOUT ROWID;
CREATE INDEX uses_name ON uses(kind, name);
CREATE TABLE offered(
  session TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
  kind    TEXT NOT NULL,
  name    TEXT NOT NULL,
  builtin INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY(session, kind, name)
) WITHOUT ROWID;
CREATE INDEX offered_name ON offered(kind, name);
`

// schemaArtifacts is what schema 10 added: one row per Antigravity deliverable
// under brain/<id>/* (mirrored to archive/antigravity/<project>/<id>/artifacts/*).
const schemaArtifacts = `
CREATE TABLE artifacts(
  session          TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
  name             TEXT NOT NULL,              -- basename inside brain/<id>/
  kind             TEXT NOT NULL,              -- markdown | image | html | data | other
  media_type       TEXT NOT NULL DEFAULT '',
  source_path      TEXT NOT NULL DEFAULT '',
  archive_path     TEXT NOT NULL DEFAULT '',
  bytes            INTEGER NOT NULL DEFAULT 0,
  summary          TEXT NOT NULL DEFAULT '',   -- ArtifactMetadata.Summary when recorded
  user_facing      INTEGER NOT NULL DEFAULT 1,
  request_feedback INTEGER NOT NULL DEFAULT 0,
  has_mermaid      INTEGER NOT NULL DEFAULT 0,
  writes           INTEGER NOT NULL DEFAULT 0,
  first_turn       INTEGER NOT NULL DEFAULT -1,
  last_turn        INTEGER NOT NULL DEFAULT -1,
  last_action      INTEGER NOT NULL DEFAULT -1,
  updated_at       TEXT,
  PRIMARY KEY(session, name)
) WITHOUT ROWID;
CREATE INDEX artifacts_updated_at ON artifacts(updated_at);
`

// SessionRow is one indexed session.
type SessionRow struct {
	ID            string
	Harness       string
	Project       string
	SourcePath    string
	SourceSize    int64
	SourceMtime   int64
	SourceSub     string
	Records       int
	FirstAt       time.Time
	LastAt        time.Time
	Title         string
	OwnerAccount  string
	OwnerOrg      string
	Summary       json.RawMessage
	IndexedAt     time.Time
	ArchivePath   string
	ArchivedBytes int64
	KeepsRequests bool // api-request* records are in the raw copy (column `debug`, kept for schema stability)
	ArchivedAt    time.Time
	Schema        int
	// ArchiveSize is the raw copy's size on disk after the last successful
	// write: an append truncates to it first, so a torn write never stays.
	ArchiveSize int64
	// ArchiveTail is a hash of the source bytes just before ArchivedBytes; an
	// append is only safe while the source still has them.
	ArchiveTail string
	// ArchivedFP is the source fingerprint the raw copy was made from. The
	// source_* columns are refreshed by list's cache too, so they cannot say
	// whether the copy is current; this can.
	ArchivedFP   string
	OriginHost   string
	Recovered    bool
	SupersededBy string
}

// Archived reports whether a raw copy exists for the row.
func (r SessionRow) Archived() bool { return r.ArchivePath != "" }

// Fingerprint identifies the state of a transcript's subagent files.
func Fingerprint(subFiles int, subBytes int64) string {
	return fmt.Sprintf("%d:%d", subFiles, subBytes)
}

// SourceFingerprint identifies a source transcript's whole state: its size,
// its modification time and its subagent files.
func SourceFingerprint(size, mtimeNanos int64, subFiles int, subBytes int64) string {
	return fmt.Sprintf("%d:%d:%s", size, mtimeNanos, Fingerprint(subFiles, subBytes))
}

// UpsertSummary writes the indexed summary and source fingerprint, leaving the
// archive columns alone. Used by list as its cache and by archive before it
// copies the raw lines.
//
// The row is stamped with IndexedVersion, unless r.Schema names an earlier
// one: a caller that wrote the summary and not what else a session's row
// stands for says so, and the row stays due for indexing.
func (s *Store) UpsertSummary(r SessionRow) error {
	schema := IndexedVersion
	if r.Schema > 0 && r.Schema < IndexedVersion {
		schema = r.Schema
	}
	harness := r.Harness
	if harness == "" {
		harness = "claude"
	}
	_, err := s.db.Exec(`
INSERT INTO sessions(id, harness, project, source_path, source_size, source_mtime, source_sub, records, first_at, last_at, title,
                     owner_account, owner_org, summary, indexed_at, schema, origin_host, recovered, superseded_by)
VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
ON CONFLICT(id) DO UPDATE SET harness=excluded.harness, project=excluded.project, source_path=excluded.source_path, source_size=excluded.source_size,
  source_mtime=excluded.source_mtime, source_sub=excluded.source_sub, records=excluded.records, first_at=excluded.first_at,
  last_at=excluded.last_at, title=excluded.title, owner_account=excluded.owner_account, owner_org=excluded.owner_org,
  summary=excluded.summary, indexed_at=excluded.indexed_at, schema=excluded.schema,
  origin_host=CASE WHEN excluded.origin_host <> '' THEN excluded.origin_host ELSE sessions.origin_host END,
  recovered=CASE WHEN excluded.recovered <> 0 THEN excluded.recovered ELSE sessions.recovered END,
  superseded_by=excluded.superseded_by`,
		r.ID, harness, r.Project, r.SourcePath, r.SourceSize, r.SourceMtime, r.SourceSub, r.Records, timeText(r.FirstAt), timeText(r.LastAt),
		r.Title, r.OwnerAccount, r.OwnerOrg, string(r.Summary), time.Now().UTC().Format(time.RFC3339Nano), schema,
		r.OriginHost, boolInt(r.Recovered), r.SupersededBy)
	return err
}

// UsePricingDigest records the active pricing table's digest in meta. When a
// user edits pricing.json and the digest changes, indexed session rows at the
// current IndexedVersion are stepped back so their cached summaries recompute.
func (s *Store) UsePricingDigest(digest string) error {
	if digest == "" {
		return nil
	}
	var prev string
	err := s.db.QueryRow(`SELECT value FROM meta WHERE key = 'pricing_digest'`).Scan(&prev)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if prev == digest {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if prev != "" {
		if _, err := tx.Exec(`UPDATE sessions SET schema = ? WHERE schema >= ?`, IndexedVersion-1, IndexedVersion); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`INSERT INTO meta(key, value) VALUES('pricing_digest', ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, digest); err != nil {
		return err
	}
	return tx.Commit()
}

// ArchiveState is what the index records about a session's raw copy.
type ArchiveState struct {
	Path          string // the raw copy
	Bytes         int64  // source bytes covered (the append offset)
	Size          int64  // the copy's size on disk
	Tail          string // hash of the source bytes just before Bytes
	Fingerprint   string // source fingerprint the copy was made from
	KeepsRequests bool
}

// SetArchive records the raw copy's state for a session.
func (s *Store) SetArchive(id string, a ArchiveState) error {
	res, err := s.db.Exec(`UPDATE sessions SET archive_path=?, archived_bytes=?, debug=?, archived_at=?, archive_size=?, archive_tail=?, archived_fp=? WHERE id=?`,
		a.Path, a.Bytes, boolInt(a.KeepsRequests), time.Now().UTC().Format(time.RFC3339Nano), a.Size, a.Tail, a.Fingerprint, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("session %s is not indexed", id)
	}
	return nil
}

const sessionCols = `id, harness, project, source_path, source_size, source_mtime, source_sub, records, first_at, last_at, title,
 owner_account, owner_org, summary, indexed_at, archive_path, archived_bytes, debug, archived_at, schema,
 archive_size, archive_tail, archived_fp, origin_host, recovered, superseded_by`

func scanSession(sc interface{ Scan(...any) error }) (SessionRow, error) {
	var r SessionRow
	var first, last, indexed, archived sql.NullString
	var summary string
	var debug, recovered int
	err := sc.Scan(&r.ID, &r.Harness, &r.Project, &r.SourcePath, &r.SourceSize, &r.SourceMtime, &r.SourceSub, &r.Records, &first, &last, &r.Title,
		&r.OwnerAccount, &r.OwnerOrg, &summary, &indexed, &r.ArchivePath, &r.ArchivedBytes, &debug, &archived, &r.Schema,
		&r.ArchiveSize, &r.ArchiveTail, &r.ArchivedFP, &r.OriginHost, &recovered, &r.SupersededBy)
	if err != nil {
		return r, err
	}
	r.Summary = json.RawMessage(summary)
	r.FirstAt, r.LastAt, r.IndexedAt, r.ArchivedAt = parseTime(first), parseTime(last), parseTime(indexed), parseTime(archived)
	r.KeepsRequests = debug != 0
	r.Recovered = recovered != 0
	return r, nil
}

// Session returns one row, or nil when the id is unknown.
func (s *Store) Session(id string) (*SessionRow, error) {
	r, err := scanSession(s.db.QueryRow(`SELECT `+sessionCols+` FROM sessions WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// Sessions returns every indexed session, most recent activity first.
func (s *Store) Sessions() ([]SessionRow, error) {
	rows, err := s.db.Query(`SELECT ` + sessionCols + ` FROM sessions ORDER BY last_at DESC, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SessionRow
	for rows.Next() {
		r, err := scanSession(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// SessionsByPrefix returns rows whose id starts with prefix.
func (s *Store) SessionsByPrefix(prefix string) ([]SessionRow, error) {
	rows, err := s.db.Query(`SELECT `+sessionCols+` FROM sessions WHERE id LIKE ? ORDER BY id`, escapeLike(prefix)+"%")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SessionRow
	for rows.Next() {
		r, err := scanSession(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Segment is one searchable piece of a session.
type Segment struct {
	Session string
	Agent   string
	Turn    int // agent turn index, -1 for session-level pieces
	Action  int // action index within the session, -1 for prompts and summaries
	UUID    string
	Kind    string
	Tool    string
	At      time.Time
	Text    string
}

// ReplaceSegments swaps a session's segments in one transaction.
func (s *Store) ReplaceSegments(session string, segs []Segment) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Deleting segments takes their chunks along. If there were any, whoever
	// holds the vectors in memory has to look again.
	var hadChunks bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM chunks c JOIN segments g ON g.id = c.segment WHERE g.session = ?)`, session).Scan(&hadChunks); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM segments WHERE session = ?`, session); err != nil {
		return err
	}
	if hadChunks {
		if err := bumpVectorGeneration(tx); err != nil {
			return err
		}
	}
	stmt, err := tx.Prepare(`INSERT INTO segments(session, agent, turn, action, uuid, kind, tool, at, text) VALUES(?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, g := range segs {
		if _, err := stmt.Exec(session, g.Agent, g.Turn, g.Action, g.UUID, g.Kind, g.Tool, timeText(g.At), g.Text); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Counts summarises the index.
type Counts struct {
	Sessions int
	Archived int
	Segments int
	Bytes    int64
}

// Counts reports index size.
func (s *Store) Counts() (Counts, error) {
	var c Counts
	if err := s.db.QueryRow(`SELECT count(*), coalesce(sum(archive_path <> ''),0) FROM sessions`).Scan(&c.Sessions, &c.Archived); err != nil {
		return c, err
	}
	if err := s.db.QueryRow(`SELECT count(*) FROM segments`).Scan(&c.Segments); err != nil {
		return c, err
	}
	for _, suffix := range []string{"", "-wal"} {
		if st, err := os.Stat(s.Path + suffix); err == nil {
			c.Bytes += st.Size()
		}
	}
	return c, nil
}

func timeText(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t.UTC().Format(time.RFC3339Nano)
}

func parseTime(ns sql.NullString) time.Time {
	if !ns.Valid || ns.String == "" {
		return time.Time{}
	}
	t, _ := time.Parse(time.RFC3339Nano, ns.String)
	return t
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// FileRow is one file a session touched.
type FileRow struct {
	Path    string // resolved, absolute
	Raw     string // as the session wrote it
	Reads   int
	Writes  int
	FirstAt time.Time
	LastAt  time.Time
}

// ReplaceFiles swaps the files a session touched.
func (s *Store) ReplaceFiles(session string, files []FileRow) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM files WHERE session = ?`, session); err != nil {
		return err
	}
	stmt, err := tx.Prepare(`INSERT INTO files(session, path, raw, reads, writes, first_at, last_at) VALUES(?,?,?,?,?,?,?)
		ON CONFLICT(session, path) DO UPDATE SET reads = reads + excluded.reads, writes = writes + excluded.writes,
		first_at = min(first_at, excluded.first_at), last_at = max(last_at, excluded.last_at)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, f := range files {
		if _, err := stmt.Exec(session, f.Path, f.Raw, f.Reads, f.Writes, timeText(f.FirstAt), timeText(f.LastAt)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// FilePath is where the file a session wrote as raw is on disk; "" when the
// session has no such file.
func (s *Store) FilePath(session, raw string) (string, error) {
	var path string
	err := s.db.QueryRow(`SELECT path FROM files WHERE session = ? AND raw = ?`, session, raw).Scan(&path)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return path, err
}

// FileSession is a session that touched a file.
type FileSession struct {
	Session string
	Title   string
	Project string
	FileRow
}

// FileSessions lists the sessions that touched the file at path, the latest touch first.
func (s *Store) FileSessions(path string) ([]FileSession, error) {
	rows, err := s.db.Query(`SELECT f.session, s.title, s.project, f.raw, f.reads, f.writes, f.first_at, f.last_at
		FROM files f JOIN sessions s ON s.id = f.session WHERE f.path = ? ORDER BY f.last_at DESC, f.session`, path)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []FileSession{}
	for rows.Next() {
		fs := FileSession{}
		fs.Path = path
		var first, last sql.NullString
		if err := rows.Scan(&fs.Session, &fs.Title, &fs.Project, &fs.Raw, &fs.Reads, &fs.Writes, &first, &last); err != nil {
			return nil, err
		}
		fs.FirstAt, fs.LastAt = parseTime(first), parseTime(last)
		out = append(out, fs)
	}
	return out, rows.Err()
}
