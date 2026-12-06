// Package antigravity discovers Antigravity conversations, workspace mappings,
// user annotations, and live language-server daemons on disk.
//
// Everything here is strictly read-only: it never creates, modifies, or writes
// any file (including SQLite -wal or -shm sidecars) under ~/.gemini.
package antigravity

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	_ "modernc.org/sqlite"
)

// Run status constants recorded in conversation_summaries.db.
const (
	StatusRunning = "CASCADE_RUN_STATUS_RUNNING"
	StatusIdle    = "CASCADE_RUN_STATUS_IDLE"
)

// isAmbientAgentDefault reports whether d is the host user's default
// ~/.gemini/antigravity directory exported automatically by an Antigravity
// agent shell ($ANTIGRAVITY_AGENT=1), rather than an explicit override.
func isAmbientAgentDefault(d string) bool {
	if d == "" || os.Getenv("ANTIGRAVITY_AGENT") == "" {
		return false
	}
	u := os.Getenv("USER")
	if u == "" {
		return false
	}
	clean := filepath.Clean(d)
	return clean == filepath.Join("/Users", u, ".gemini", "antigravity") ||
		clean == filepath.Join("/home", u, ".gemini", "antigravity")
}

// ExplicitEnv reports whether $ANTIGRAVITY_APP_DATA_DIR or $GEMINI_CONFIG_DIR
// was explicitly configured by the caller (ignoring the ambient default set by
// $ANTIGRAVITY_AGENT=1).
func ExplicitEnv() bool {
	if os.Getenv("GEMINI_CONFIG_DIR") != "" {
		return true
	}
	d := os.Getenv("ANTIGRAVITY_APP_DATA_DIR")
	return d != "" && !isAmbientAgentDefault(d)
}

// AppDataDir returns Antigravity's application data directory:
// $ANTIGRAVITY_APP_DATA_DIR when set (unless it is only the ambient agent
// default while $HOME was overridden), else ~/.gemini/antigravity.
func AppDataDir() (string, error) {
	if d := os.Getenv("ANTIGRAVITY_APP_DATA_DIR"); d != "" && !isAmbientAgentDefault(d) {
		return d, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("cannot find home directory: %w", err)
	}
	return filepath.Join(home, ".gemini", "antigravity"), nil
}

// ConfigDir returns Gemini/Antigravity's configuration directory:
// $GEMINI_CONFIG_DIR when set, else ~/.gemini/config.
func ConfigDir() (string, error) {
	if d := os.Getenv("GEMINI_CONFIG_DIR"); d != "" {
		return d, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("cannot find home directory: %w", err)
	}
	return filepath.Join(home, ".gemini", "config"), nil
}

// DaemonInfo describes one hub_<port>.json language-server entry.
//
// SPEC: csrfToken is intentionally omitted so credentials never enter memory
// structures, logs, or JSON responses.
type DaemonInfo struct {
	PID       int    `json:"pid"`
	HTTPPort  int    `json:"http_port,omitempty"`
	HTTPSPort int    `json:"https_port,omitempty"`
	LSVersion string `json:"ls_version,omitempty"`
	Alive     bool   `json:"alive"`
}

// ProjectInfo is one ~/.gemini/config/projects/<uuid>.json entry.
type ProjectInfo struct {
	ID      string   `json:"id"`
	Name    string   `json:"name,omitempty"`
	Folders []string `json:"folders,omitempty"`
}

// ConversationMeta holds the read-only metadata joined from
// conversation_summaries.db and annotations/<uuid>.pbtxt.
type ConversationMeta struct {
	ID                    string   `json:"id"`
	Title                 string   `json:"title,omitempty"`
	AnnotationTitle       string   `json:"annotation_title,omitempty"`
	Archived              bool     `json:"archived,omitempty"`
	WorkspaceURIs         []string `json:"workspace_uris,omitempty"`
	Workspaces            []string `json:"workspaces,omitempty"`
	Status                string   `json:"status,omitempty"`
	NotFullyIdle          bool     `json:"not_fully_idle,omitempty"`
	ProjectID             string   `json:"project_id,omitempty"`
	AgentName             string   `json:"agent_name,omitempty"`
	ParentConversationID  string   `json:"parent_conversation_id,omitempty"`
	NestingDepth          int      `json:"nesting_depth,omitempty"`
	BattleID              string   `json:"battle_id,omitempty"`
	WinningConversationID string   `json:"winning_conversation_id,omitempty"`
}

// EffectiveTitle returns the user-set annotation title when present, else the
// auto-generated summary title.
func (m ConversationMeta) EffectiveTitle() string {
	if m.AnnotationTitle != "" {
		return m.AnnotationTitle
	}
	return m.Title
}

// Running reports whether Antigravity marked this conversation as actively running.
func (m ConversationMeta) Running() bool {
	return m.Status == StatusRunning
}

// ConversationFile is a discovered Antigravity conversation transcript on disk.
type ConversationFile struct {
	ID       string             `json:"id"`
	Path     string             `json:"path"`
	BrainDir string             `json:"brain_dir"`
	Bytes    int64              `json:"bytes"`
	ModTime  time.Time          `json:"mod_time"`
	Meta     ConversationMeta   `json:"meta"`
	Project  *ProjectInfo       `json:"project,omitempty"`
	Cwd      string             `json:"cwd,omitempty"`
	Cwds     []string           `json:"cwds,omitempty"`
	Slug     string             `json:"slug"`
	IsChild  bool               `json:"is_child,omitempty"`
	Children []ConversationFile `json:"children,omitempty"`
}

// SubagentBytes returns the total size of attached child conversation transcripts.
func (c ConversationFile) SubagentBytes() int64 {
	var n int64
	for _, ch := range c.Children {
		n += ch.Bytes
	}
	return n
}

// Report summarises what Inspect found under Antigravity's directories.
type Report struct {
	AppDataDir    string                      `json:"app_data_dir"`
	ConfigDir     string                      `json:"config_dir"`
	Exists        bool                        `json:"exists"`
	Daemons       []DaemonInfo                `json:"daemons,omitempty"`
	Projects      map[string]ProjectInfo      `json:"projects,omitempty"`
	Summaries     map[string]ConversationMeta `json:"-"`
	Conversations []ConversationFile          `json:"conversations,omitempty"`
	Warnings      []string                    `json:"warnings,omitempty"`
}

// HasLiveDaemon reports whether at least one discovered Antigravity daemon PID is alive.
func (r *Report) HasLiveDaemon() bool {
	if r == nil {
		return false
	}
	for _, d := range r.Daemons {
		if d.Alive {
			return true
		}
	}
	return false
}

// LiveLSVersion returns the first live daemon's lsVersion, or the first recorded version.
func (r *Report) LiveLSVersion() string {
	if r == nil {
		return ""
	}
	for _, d := range r.Daemons {
		if d.Alive && d.LSVersion != "" {
			return d.LSVersion
		}
	}
	for _, d := range r.Daemons {
		if d.LSVersion != "" {
			return d.LSVersion
		}
	}
	return ""
}

var (
	convUUIDRe = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	nonSlugRe  = regexp.MustCompile(`[^a-zA-Z0-9-]+`)
)

// SlugForPath derives Claude Code's lossy directory slug convention
// (e.g. "/Users/me/ws/tools" -> "-Users-me-ws-tools") so sessions from both
// harnesses in the same workspace merge under one project.
func SlugForPath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return "-antigravity"
	}
	clean := filepath.Clean(p)
	slug := nonSlugRe.ReplaceAllString(clean, "-")
	if slug == "" || slug == "-" {
		return "-antigravity"
	}
	return slug
}

// FileURIToPath converts a file:// URI (or plain path) into a clean filesystem path.
func FileURIToPath(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if strings.HasPrefix(raw, "file://") {
		u, err := url.Parse(raw)
		if err != nil {
			p := strings.TrimPrefix(raw, "file://")
			if p == "" {
				return ""
			}
			return filepath.Clean(p)
		}
		if u.Host != "" && u.Host != "localhost" {
			return ""
		}
		if u.Path == "" {
			return ""
		}
		return filepath.Clean(u.Path)
	}
	if filepath.IsAbs(raw) {
		return filepath.Clean(raw)
	}
	return ""
}

// Inspect reads Antigravity's default directories ($ANTIGRAVITY_APP_DATA_DIR and $GEMINI_CONFIG_DIR).
func Inspect() (*Report, error) {
	appDir, err := AppDataDir()
	if err != nil {
		return nil, err
	}
	cfgDir, err := ConfigDir()
	if err != nil {
		return nil, err
	}
	return InspectDirs(appDir, cfgDir)
}

// InspectDirs inspects explicit Antigravity appData and Gemini config directories.
func InspectDirs(appDir, cfgDir string) (*Report, error) {
	rep := &Report{
		AppDataDir: appDir,
		ConfigDir:  cfgDir,
		Projects:   map[string]ProjectInfo{},
		Summaries:  map[string]ConversationMeta{},
	}
	if cfgDir != "" {
		rep.Projects = ReadProjects(filepath.Join(cfgDir, "projects"))
	}
	if appDir == "" {
		return rep, nil
	}
	st, err := os.Stat(appDir)
	if err != nil || !st.IsDir() {
		return rep, nil
	}
	rep.Exists = true
	rep.Daemons = ReadDaemons(filepath.Join(appDir, "daemon"))

	dbPath := filepath.Join(appDir, "conversation_summaries.db")
	if summaries, err := ReadSummaries(dbPath); err != nil {
		rep.Warnings = append(rep.Warnings, fmt.Sprintf("conversation_summaries.db: %v", err))
	} else {
		rep.Summaries = summaries
	}

	annDir := filepath.Join(appDir, "annotations")
	brainRoot := filepath.Join(appDir, "brain")
	entries, err := os.ReadDir(brainRoot)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			rep.Warnings = append(rep.Warnings, fmt.Sprintf("reading %s: %v", brainRoot, err))
		}
		return rep, nil
	}

	byID := map[string]*ConversationFile{}
	var order []string
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		id := strings.ToLower(e.Name())
		if !convUUIDRe.MatchString(e.Name()) {
			continue
		}
		bDir := filepath.Join(brainRoot, e.Name())
		logPath, info, ok := findTranscriptLog(bDir)
		if !ok {
			continue
		}
		meta := rep.Summaries[id]
		if meta.ID == "" {
			meta = rep.Summaries[e.Name()]
		}
		meta.ID = id
		if annBytes, err := os.ReadFile(filepath.Join(annDir, e.Name()+".pbtxt")); err == nil {
			title, archived := ParseAnnotationPbtxt(annBytes)
			if title != "" {
				meta.AnnotationTitle = title
			}
			if archived {
				meta.Archived = true
			}
			if annInfo, statErr := os.Stat(filepath.Join(annDir, e.Name()+".pbtxt")); statErr == nil && annInfo.ModTime().After(info.ModTime()) {
				// Keep file's own ModTime for chronological ordering unless needed;
				// fingerprint changes are handled on ConversationFile.
				_ = annInfo
			}
		}
		rep.Summaries[id] = meta

		cf := &ConversationFile{
			ID:       id,
			Path:     logPath,
			BrainDir: bDir,
			Bytes:    info.Size(),
			ModTime:  info.ModTime(),
			Meta:     meta,
			IsChild:  meta.ParentConversationID != "",
		}
		if meta.ProjectID != "" {
			if proj, ok := rep.Projects[meta.ProjectID]; ok {
				p := proj
				cf.Project = &p
			}
		}
		cf.Cwds = resolveWorkspaces(meta, cf.Project)
		if len(cf.Cwds) > 0 {
			cf.Cwd = cf.Cwds[0]
			cf.Slug = SlugForPath(cf.Cwd)
		} else if cf.Project != nil && cf.Project.Name != "" {
			cf.Slug = SlugForPath(cf.Project.Name)
		} else {
			cf.Slug = "-antigravity"
		}
		byID[id] = cf
		order = append(order, id)
	}

	// Resolve root ancestor for any child/grandchild conversation and attach it
	// onto its top-level parent conversation when present on disk.
	rootOf := func(startID string) string {
		cur := strings.ToLower(startID)
		seen := map[string]bool{cur: true}
		for {
			parent := ""
			if cf, ok := byID[cur]; ok && cf.Meta.ParentConversationID != "" {
				parent = strings.ToLower(cf.Meta.ParentConversationID)
			} else if m, ok := rep.Summaries[cur]; ok && m.ParentConversationID != "" {
				parent = strings.ToLower(m.ParentConversationID)
			}
			if parent == "" || seen[parent] {
				return cur
			}
			seen[parent] = true
			cur = parent
		}
	}

	for _, id := range order {
		cf := byID[id]
		if !cf.IsChild {
			continue
		}
		root := rootOf(id)
		if root != id {
			if parent, ok := byID[root]; ok && !parent.IsChild {
				if len(cf.Cwds) == 0 && len(parent.Cwds) > 0 {
					cf.Cwds = parent.Cwds
					cf.Cwd = parent.Cwd
					cf.Slug = parent.Slug
				}
				parent.Children = append(parent.Children, *cf)
			}
		}
	}

	for _, id := range order {
		cf := byID[id]
		if cf.IsChild {
			continue
		}
		sort.Slice(cf.Children, func(i, j int) bool {
			return cf.Children[i].ID < cf.Children[j].ID
		})
		rep.Conversations = append(rep.Conversations, *cf)
	}
	sort.Slice(rep.Conversations, func(i, j int) bool {
		return rep.Conversations[i].ModTime.After(rep.Conversations[j].ModTime)
	})
	return rep, nil
}

func findTranscriptLog(brainDir string) (string, fs.FileInfo, bool) {
	logsDir := filepath.Join(brainDir, ".system_generated", "logs")
	full := filepath.Join(logsDir, "transcript_full.jsonl")
	if st, err := os.Lstat(full); err == nil && st.Mode().IsRegular() {
		return full, st, true
	}
	compact := filepath.Join(logsDir, "transcript.jsonl")
	if st, err := os.Lstat(compact); err == nil && st.Mode().IsRegular() {
		return compact, st, true
	}
	return "", nil, false
}

func resolveWorkspaces(meta ConversationMeta, proj *ProjectInfo) []string {
	seen := map[string]bool{}
	var out []string
	add := func(raw string) {
		p := FileURIToPath(raw)
		if p != "" && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	for _, u := range meta.Workspaces {
		add(u)
	}
	for _, u := range meta.WorkspaceURIs {
		add(u)
	}
	if proj != nil {
		for _, f := range proj.Folders {
			add(f)
		}
	}
	return out
}

// ReadProjects reads ~/.gemini/config/projects/<uuid>.json files.
func ReadProjects(projectsDir string) map[string]ProjectInfo {
	out := map[string]ProjectInfo{}
	entries, err := os.ReadDir(projectsDir)
	if err != nil {
		return out
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(projectsDir, e.Name()))
		if err != nil {
			continue
		}
		var raw struct {
			ID               string `json:"id"`
			Name             string `json:"name"`
			ProjectResources struct {
				Resources []struct {
					FolderURI string `json:"folderUri"`
				} `json:"resources"`
			} `json:"projectResources"`
			Folders []string `json:"folders"`
		}
		if json.Unmarshal(b, &raw) != nil {
			continue
		}
		id := raw.ID
		if id == "" {
			id = strings.TrimSuffix(e.Name(), ".json")
		}
		info := ProjectInfo{ID: id, Name: raw.Name}
		seen := map[string]bool{}
		for _, res := range raw.ProjectResources.Resources {
			if p := FileURIToPath(res.FolderURI); p != "" && !seen[p] {
				seen[p] = true
				info.Folders = append(info.Folders, p)
			}
		}
		for _, f := range raw.Folders {
			if p := FileURIToPath(f); p != "" && !seen[p] {
				seen[p] = true
				info.Folders = append(info.Folders, p)
			}
		}
		out[id] = info
	}
	return out
}

// ReadDaemons reads hub_*.json files under <appData>/daemon/ and checks PID liveness
// via signal 0. csrfToken is never decoded or retained.
func ReadDaemons(daemonDir string) []DaemonInfo {
	entries, err := os.ReadDir(daemonDir)
	if err != nil {
		return nil
	}
	var out []DaemonInfo
	for _, e := range entries {
		if e.IsDir() || !strings.HasPrefix(e.Name(), "hub_") || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(daemonDir, e.Name()))
		if err != nil {
			continue
		}
		var raw struct {
			PID       int    `json:"pid"`
			HTTPPort  int    `json:"httpPort"`
			HTTPSPort int    `json:"httpsPort"`
			LSVersion string `json:"lsVersion"`
		}
		if json.Unmarshal(b, &raw) != nil || raw.PID <= 0 {
			continue
		}
		d := DaemonInfo{
			PID:       raw.PID,
			HTTPPort:  raw.HTTPPort,
			HTTPSPort: raw.HTTPSPort,
			LSVersion: raw.LSVersion,
			Alive:     pidAlive(raw.PID),
		}
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].PID < out[j].PID })
	return out
}

func pidAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// ReadSummaries opens conversation_summaries.db strictly read-only without
// creating any -wal, -shm, or -journal sidecar files, and returns metadata
// keyed by lowercase conversation UUID.
func ReadSummaries(dbPath string) (map[string]ConversationMeta, error) {
	st, err := os.Stat(dbPath)
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]ConversationMeta{}, nil
	}
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return map[string]ConversationMeta{}, nil
	}

	// DECISION: SQLite WAL databases whose -shm file is absent on disk will try
	// to create <db>-shm on a non-immutable open if the directory is writable,
	// or fail to open if the directory is 0555. Check header byte 18 (WAL == 2)
	// and <db>-shm existence first so we go straight to immutable=1 whenever
	// opening without it could create a sidecar file, and fall back to
	// immutable=1 whenever mode=ro fails.
	forceImmutable := isWALWithoutShm(dbPath)
	if !forceImmutable {
		out, err := querySummariesDSN(sqliteReadOnlyDSN(dbPath, false))
		if err == nil {
			return out, nil
		}
	}
	return querySummariesDSN(sqliteReadOnlyDSN(dbPath, true))
}

func isWALWithoutShm(dbPath string) bool {
	f, err := os.Open(dbPath)
	if err != nil {
		return true
	}
	var hdr [20]byte
	n, rerr := io.ReadFull(f, hdr[:])
	f.Close()
	if rerr != nil || n < 20 {
		return true
	}
	if hdr[18] == 2 {
		if _, serr := os.Stat(dbPath + "-shm"); serr != nil {
			return true
		}
		// Even when -shm exists, if the parent directory is not writable or -shm is
		// not readable/writable, SQLite's unixShmMap can fail without immutable=1.
		if shmF, oerr := os.Open(dbPath + "-shm"); oerr != nil {
			return true
		} else {
			shmF.Close()
		}
	}
	return false
}

func sqliteReadOnlyDSN(dbPath string, immutable bool) string {
	u := url.URL{Scheme: "file", Path: dbPath}
	q := "mode=ro&_pragma=query_only(1)"
	if immutable {
		q = "mode=ro&immutable=1&_pragma=query_only(1)"
	}
	return u.String() + "?" + q
}

func querySummariesDSN(dsn string) (map[string]ConversationMeta, error) {
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)

	cols, err := tableColumns(db, "conversation_summaries")
	if err != nil {
		return nil, err
	}
	out := map[string]ConversationMeta{}
	if len(cols) == 0 {
		return out, nil
	}

	pickCol := func(candidates ...string) string {
		for _, c := range candidates {
			if cols[c] {
				return c
			}
		}
		return ""
	}
	idCol := pickCol("conversation_id", "cascade_id", "id")
	if idCol == "" {
		return out, nil
	}

	type fieldSpec struct {
		col string
		set func(*ConversationMeta, sql.NullString)
	}
	specs := []fieldSpec{
		{pickCol("title", "summary"), func(m *ConversationMeta, v sql.NullString) {
			if v.Valid {
				m.Title = strings.TrimSpace(v.String)
			}
		}},
		{pickCol("workspace_uris"), func(m *ConversationMeta, v sql.NullString) {
			if v.Valid {
				m.WorkspaceURIs = parseWorkspaceURIs(v.String)
				for _, u := range m.WorkspaceURIs {
					if p := FileURIToPath(u); p != "" {
						m.Workspaces = append(m.Workspaces, p)
					}
				}
			}
		}},
		{pickCol("status"), func(m *ConversationMeta, v sql.NullString) {
			if v.Valid {
				m.Status = strings.TrimSpace(v.String)
			}
		}},
		{pickCol("not_fully_idle"), func(m *ConversationMeta, v sql.NullString) {
			if v.Valid {
				s := strings.TrimSpace(strings.ToLower(v.String))
				m.NotFullyIdle = s == "1" || s == "true"
			}
		}},
		{pickCol("project_id"), func(m *ConversationMeta, v sql.NullString) {
			if v.Valid {
				m.ProjectID = strings.TrimSpace(v.String)
			}
		}},
		{pickCol("agent_name"), func(m *ConversationMeta, v sql.NullString) {
			if v.Valid {
				m.AgentName = strings.TrimSpace(v.String)
			}
		}},
		{pickCol("parent_conversation_id"), func(m *ConversationMeta, v sql.NullString) {
			if v.Valid {
				m.ParentConversationID = strings.ToLower(strings.TrimSpace(v.String))
			}
		}},
		{pickCol("nesting_depth"), func(m *ConversationMeta, v sql.NullString) {
			if v.Valid {
				if n, err := strconv.Atoi(strings.TrimSpace(v.String)); err == nil {
					m.NestingDepth = n
				}
			}
		}},
		{pickCol("battle_id"), func(m *ConversationMeta, v sql.NullString) {
			if v.Valid {
				m.BattleID = strings.TrimSpace(v.String)
			}
		}},
		{pickCol("winning_conversation_id"), func(m *ConversationMeta, v sql.NullString) {
			if v.Valid {
				m.WinningConversationID = strings.ToLower(strings.TrimSpace(v.String))
			}
		}},
	}

	selectCols := []string{quoteIdent(idCol)}
	var activeSpecs []fieldSpec
	for _, sp := range specs {
		if sp.col != "" {
			selectCols = append(selectCols, fmt.Sprintf("CAST(%s AS TEXT)", quoteIdent(sp.col)))
			activeSpecs = append(activeSpecs, sp)
		}
	}

	rows, err := db.Query("SELECT " + strings.Join(selectCols, ", ") + " FROM conversation_summaries")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var id sql.NullString
		vals := make([]sql.NullString, len(activeSpecs))
		dest := make([]any, 1+len(activeSpecs))
		dest[0] = &id
		for i := range vals {
			dest[i+1] = &vals[i]
		}
		if err := rows.Scan(dest...); err != nil {
			return nil, err
		}
		if !id.Valid || strings.TrimSpace(id.String) == "" {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(id.String))
		meta := ConversationMeta{ID: key}
		for i, sp := range activeSpecs {
			sp.set(&meta, vals[i])
		}
		out[key] = meta
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// Optional conversation_parents fallback when parent_conversation_id was absent on the row.
	if pCols, err := tableColumns(db, "conversation_parents"); err == nil && pCols["conversation_id"] && pCols["parent_conversation_id"] {
		pRows, err := db.Query("SELECT conversation_id, parent_conversation_id FROM conversation_parents")
		if err == nil {
			defer pRows.Close()
			for pRows.Next() {
				var cid, pid sql.NullString
				if pRows.Scan(&cid, &pid) == nil && cid.Valid && pid.Valid {
					ck := strings.ToLower(strings.TrimSpace(cid.String))
					pk := strings.ToLower(strings.TrimSpace(pid.String))
					if ck != "" && pk != "" {
						m := out[ck]
						if m.ID == "" {
							m.ID = ck
						}
						if m.ParentConversationID == "" {
							m.ParentConversationID = pk
						}
						out[ck] = m
					}
				}
			}
		}
	}
	return out, nil
}

func tableColumns(db *sql.DB, table string) (map[string]bool, error) {
	rows, err := db.Query("PRAGMA table_info(" + quoteIdent(table) + ")")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cols := map[string]bool{}
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull int
		var dflt sql.NullString
		var pk int
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			return nil, err
		}
		cols[name] = true
	}
	return cols, rows.Err()
}

func quoteIdent(s string) string {
	return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
}

func parseWorkspaceURIs(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	if strings.HasPrefix(raw, "[") {
		var arr []string
		if json.Unmarshal([]byte(raw), &arr) == nil {
			var out []string
			for _, s := range arr {
				if t := strings.TrimSpace(s); t != "" {
					out = append(out, t)
				}
			}
			return out
		}
	}
	var out []string
	for _, part := range strings.Split(raw, ",") {
		if t := strings.Trim(strings.TrimSpace(part), `"`); t != "" {
			out = append(out, t)
		}
	}
	return out
}

// ParseAnnotationPbtxt extracts top-level `title: "..."` and `archived: true`
// fields from an annotations/<conv-uuid>.pbtxt text-protobuf file.
func ParseAnnotationPbtxt(data []byte) (title string, archived bool) {
	depth := 0
	lines := bytes.Split(data, []byte{'\n'})
	for _, rawLine := range lines {
		line := strings.TrimSpace(string(rawLine))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if depth == 0 {
			if rest, ok := trimPbtxtKey(line, "title"); ok {
				if s, ok := unquotePbtxtString(rest); ok {
					title = s
				}
			} else if rest, ok := trimPbtxtKey(line, "archived"); ok {
				val := strings.TrimSpace(rest)
				archived = val == "true" || val == "1"
			}
		}
		depth += countBracesOutsideQuotes(line)
		if depth < 0 {
			depth = 0
		}
	}
	return title, archived
}

func trimPbtxtKey(line, key string) (string, bool) {
	if !strings.HasPrefix(line, key) {
		return "", false
	}
	rest := strings.TrimSpace(line[len(key):])
	if !strings.HasPrefix(rest, ":") {
		return "", false
	}
	return strings.TrimSpace(rest[1:]), true
}

func countBracesOutsideQuotes(s string) int {
	delta := 0
	var quote byte
	escaped := false
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if quote != 0 {
			if escaped {
				escaped = false
				continue
			}
			if ch == '\\' {
				escaped = true
				continue
			}
			if ch == quote {
				quote = 0
			}
			continue
		}
		switch ch {
		case '"', '\'':
			quote = ch
		case '{':
			delta++
		case '}':
			delta--
		case '#':
			return delta
		}
	}
	return delta
}

func unquotePbtxtString(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if len(s) < 2 || (s[0] != '"' && s[0] != '\'') {
		return "", false
	}
	quote := s[0]
	var out []byte
	for i := 1; i < len(s); i++ {
		ch := s[i]
		if ch == quote {
			return string(out), true
		}
		if ch != '\\' {
			out = append(out, ch)
			continue
		}
		i++
		if i >= len(s) {
			break
		}
		esc := s[i]
		switch esc {
		case 'n':
			out = append(out, '\n')
		case 'r':
			out = append(out, '\r')
		case 't':
			out = append(out, '\t')
		case '\\', '"', '\'':
			out = append(out, esc)
		case 'x', 'X':
			if i+2 < len(s) {
				if v, err := strconv.ParseUint(s[i+1:i+3], 16, 8); err == nil {
					out = append(out, byte(v))
					i += 2
					continue
				}
			}
			out = append(out, esc)
		default:
			if esc >= '0' && esc <= '7' {
				end := i + 1
				for end < len(s) && end < i+3 && s[end] >= '0' && s[end] <= '7' {
					end++
				}
				if v, err := strconv.ParseUint(s[i:end], 8, 8); err == nil {
					out = append(out, byte(v))
					i = end - 1
					continue
				}
			}
			out = append(out, esc)
		}
	}
	return "", false
}
