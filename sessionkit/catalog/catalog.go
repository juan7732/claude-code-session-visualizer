// Package catalog finds Claude Code's data on disk: the data directory, its
// projects and session files, subagent transcripts, live sessions and the
// retention setting. It reads only; nothing here ever writes under ~/.claude.
//
// Layout (see docs/where-sessions-live.md):
//
//	<claude>/projects/<slug>/<session-uuid>.jsonl
//	<claude>/projects/<slug>/<session-uuid>/subagents/agent-<id>.jsonl
//	<claude>/sessions/<pid>.json          one per running Claude Code process
//	<claude>/settings.json                cleanupPeriodDays
package catalog

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/juan7732/claude-code-session-visualizer/sessionkit/antigravity"
)

// DefaultCleanupPeriodDays is Claude Code's retention default when settings.json does not set it.
const DefaultCleanupPeriodDays = 30

// Report is what Inspect found.
type Report struct {
	ClaudeDir           string                   `json:"claude_dir"`
	Exists              bool                     `json:"exists"`
	AntigravityDir      string                   `json:"antigravity_dir,omitempty"`
	AntigravityExists   bool                     `json:"antigravity_exists,omitempty"`
	AntigravitySessions int                      `json:"antigravity_sessions_on_disk"`
	AntigravityDaemons  []antigravity.DaemonInfo `json:"antigravity_daemons,omitempty"`
	Retention           Retention                `json:"retention"`
	Projects            []Project                `json:"projects"`
	Live                []LiveSession            `json:"live"`
	Totals              Totals                   `json:"totals"`
	Warnings            []string                 `json:"warnings,omitempty"`

	Antigravity     *antigravity.Report `json:"-"`
	GeminiConfigDir string              `json:"-"`
}

// Without returns a shallow copy of r omitting any session (or live entry) whose
// canonical ID is in omit. Used so forgotten sessions stay invisible while the
// source harness still holds the transcript on disk (issue #14).
func (r *Report) Without(omit map[string]bool) *Report {
	if r == nil || len(omit) == 0 {
		return r
	}
	cp := *r
	cp.Projects = make([]Project, 0, len(r.Projects))
	cp.Totals = Totals{}
	cp.AntigravitySessions = 0
	for _, p := range r.Projects {
		var kept []SessionFile
		for _, sf := range p.Sessions {
			if omit[sf.ID] {
				continue
			}
			kept = append(kept, sf)
			cp.Totals.Sessions++
			cp.Totals.Subagents += sf.Subagents
			cp.Totals.Bytes += sf.Bytes + sf.SubagentBytes
			if sf.Harness == "antigravity" {
				cp.AntigravitySessions++
			}
		}
		if len(kept) > 0 {
			cp.Projects = append(cp.Projects, Project{Slug: p.Slug, Dir: p.Dir, Sessions: kept})
		}
	}
	if len(r.Live) > 0 {
		cp.Live = make([]LiveSession, 0, len(r.Live))
		for _, lv := range r.Live {
			if !omit[lv.SessionID] {
				cp.Live = append(cp.Live, lv)
			}
		}
	}
	return &cp
}

// Retention is the sweep setting: transcripts older than CleanupPeriodDays are deleted at startup.
type Retention struct {
	CleanupPeriodDays int    `json:"cleanup_period_days"`
	Source            string `json:"source"` // "default" or the settings file that set it
}

// Project is one <claude>/projects/<slug> directory: the directory Claude Code was started in.
type Project struct {
	Slug     string        `json:"slug"`
	Dir      string        `json:"dir"`
	Sessions []SessionFile `json:"sessions"`
}

// Bytes is the size of all session files in the project, subagents included.
func (p Project) Bytes() int64 {
	var n int64
	for _, s := range p.Sessions {
		n += s.Bytes + s.SubagentBytes
	}
	return n
}

// SessionFile is one transcript on disk.
type SessionFile struct {
	ID                    string         `json:"id"`
	Harness               string         `json:"harness,omitempty"`
	Path                  string         `json:"path"`
	Kind                  string         `json:"kind"` // main | orphaned | superseded
	Bytes                 int64          `json:"bytes"`
	ModTime               time.Time      `json:"mod_time"`
	Subagents             int            `json:"subagents"`
	SubagentBytes         int64          `json:"subagent_bytes"`
	Title                 string         `json:"title,omitempty"`
	Cwd                   string         `json:"cwd,omitempty"`
	Cwds                  []string       `json:"cwds,omitempty"`
	Version               string         `json:"version,omitempty"`
	Status                string         `json:"status,omitempty"`
	NotFullyIdle          bool           `json:"not_fully_idle,omitempty"`
	ProjectID             string         `json:"project_id,omitempty"`
	ProjectName           string         `json:"project_name,omitempty"`
	BattleID              string         `json:"battle_id,omitempty"`
	WinningConversationID string         `json:"winning_conversation_id,omitempty"`
	BrainDir              string         `json:"-"`
	MetaHash              string         `json:"-"`
	SubagentFiles         []SubagentFile `json:"-"`
}

// SubagentFile is an attached child conversation transcript on disk.
type SubagentFile struct {
	ID           string
	Path         string
	Title        string
	AgentName    string
	Status       string
	NestingDepth int
	Bytes        int64
	ModTime      time.Time
}

// LiveSession is a running Claude Code process, from <claude>/sessions/<pid>.json.
//
// Status is "busy", "idle" or "waiting"; WaitingFor says for what when Claude
// Code wrote it (a dialog, an answer it asked for). The times are Unix
// milliseconds, as Claude Code writes them.
type LiveSession struct {
	PID             int    `json:"pid"`
	SessionID       string `json:"session_id"`
	Cwd             string `json:"cwd"`
	Name            string `json:"name"`
	Status          string `json:"status"`
	Version         string `json:"version"`
	WaitingFor      string `json:"waiting_for,omitempty"`
	Kind            string `json:"kind,omitempty"`       // interactive, or a background kind
	Entrypoint      string `json:"entrypoint,omitempty"` // claude-vscode, cli…
	StartedAt       int64  `json:"started_at,omitempty"`
	UpdatedAt       int64  `json:"updated_at,omitempty"`
	StatusUpdatedAt int64  `json:"status_updated_at,omitempty"`
}

// UnmarshalJSON decodes both skit's snake_case JSON and Claude Code's camelCase
// <pid>.json files.
func (l *LiveSession) UnmarshalJSON(data []byte) error {
	type plain LiveSession
	var aux struct {
		plain
		CamelSessionID       string `json:"sessionId"`
		CamelWaitingFor      string `json:"waitingFor"`
		CamelStartedAt       int64  `json:"startedAt"`
		CamelUpdatedAt       int64  `json:"updatedAt"`
		CamelStatusUpdatedAt int64  `json:"statusUpdatedAt"`
	}
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	*l = LiveSession(aux.plain)
	if l.SessionID == "" {
		l.SessionID = aux.CamelSessionID
	}
	if l.WaitingFor == "" {
		l.WaitingFor = aux.CamelWaitingFor
	}
	if l.StartedAt == 0 {
		l.StartedAt = aux.CamelStartedAt
	}
	if l.UpdatedAt == 0 {
		l.UpdatedAt = aux.CamelUpdatedAt
	}
	if l.StatusUpdatedAt == 0 {
		l.StatusUpdatedAt = aux.CamelStatusUpdatedAt
	}
	return nil
}

// Totals summarises the report.
type Totals struct {
	Sessions   int   `json:"sessions"`
	Orphaned   int   `json:"orphaned"`
	Superseded int   `json:"superseded"`
	Subagents  int   `json:"subagents"`
	Bytes      int64 `json:"bytes"`
}

var (
	mainFile       = regexp.MustCompile(`^([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})\.jsonl$`)
	orphanedFile   = regexp.MustCompile(`^([0-9a-f-]{36})\.orphaned-.*\.jsonl$`)
	supersededFile = regexp.MustCompile(`^([0-9a-f-]{36})\.jsonl\.superseded-.*$`)
)

// Dir returns the Claude Code data directory: $CLAUDE_CONFIG_DIR, else ~/.claude.
func Dir() (string, error) {
	if d := os.Getenv("CLAUDE_CONFIG_DIR"); d != "" {
		return d, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("cannot find home directory: %w", err)
	}
	return filepath.Join(home, ".claude"), nil
}

// Dirs returns the active Claude Code, Antigravity appData, and Gemini config
// directories from the environment. When $CLAUDE_CONFIG_DIR is explicitly set
// to an isolated directory and neither $ANTIGRAVITY_APP_DATA_DIR nor
// $GEMINI_CONFIG_DIR is set, Antigravity directories are omitted so isolated
// Claude-only runs never read the host user's ~/.gemini.
func Dirs() (claudeDir, agAppDir, agCfgDir string, err error) {
	claudeDir, err = Dir()
	if err != nil {
		return "", "", "", err
	}
	if os.Getenv("CLAUDE_CONFIG_DIR") != "" && !antigravity.ExplicitEnv() {
		return claudeDir, "", "", nil
	}
	agAppDir, _ = antigravity.AppDataDir()
	agCfgDir, _ = antigravity.ConfigDir()
	return claudeDir, agAppDir, agCfgDir, nil
}

// Inspect reads the Claude Code and Antigravity data directories and reports
// what is there. A missing directory is not an error: the report says so.
func Inspect() (*Report, error) {
	dir, agDir, cfgDir, err := Dirs()
	if err != nil {
		return nil, err
	}
	return InspectAll(dir, agDir, cfgDir)
}

// InspectDir is Inspect for an explicit Claude Code directory only.
func InspectDir(dir string) (*Report, error) {
	return InspectAll(dir, "", "")
}

// InspectAll inspects explicit Claude Code, Antigravity appData, and Gemini config directories.
func InspectAll(dir, agAppDir, agConfigDir string) (*Report, error) {
	r := &Report{ClaudeDir: dir, Retention: Retention{CleanupPeriodDays: DefaultCleanupPeriodDays, Source: "default"}}
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		r.Warnings = append(r.Warnings, "no Claude Code data directory at "+dir)
	} else {
		r.Exists = true
		r.readRetention(filepath.Join(dir, "settings.json"))
		if err := r.readProjects(filepath.Join(dir, "projects")); err != nil {
			return nil, err
		}
		r.readLive(filepath.Join(dir, "sessions"))
	}
	if agAppDir != "" {
		if err := r.mergeAntigravity(agAppDir, agConfigDir); err != nil {
			return nil, err
		}
	}
	return r, nil
}

func (r *Report) readRetention(settings string) {
	b, err := os.ReadFile(settings)
	if err != nil {
		return
	}
	var s struct {
		CleanupPeriodDays *float64 `json:"cleanupPeriodDays"`
	}
	if err := json.Unmarshal(b, &s); err != nil {
		r.Warnings = append(r.Warnings, "settings.json is not valid JSON: "+err.Error())
		return
	}
	if s.CleanupPeriodDays != nil {
		r.Retention = Retention{CleanupPeriodDays: int(*s.CleanupPeriodDays), Source: settings}
	}
}

func (r *Report) readProjects(root string) error {
	entries, err := os.ReadDir(root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("reading %s: %w", root, err)
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		p, err := readProject(filepath.Join(root, e.Name()))
		if err != nil {
			return err
		}
		if len(p.Sessions) == 0 {
			continue
		}
		r.Projects = append(r.Projects, p)
		for _, s := range p.Sessions {
			switch s.Kind {
			case "main":
				r.Totals.Sessions++
			case "orphaned":
				r.Totals.Orphaned++
			case "superseded":
				r.Totals.Superseded++
			}
			r.Totals.Subagents += s.Subagents
			r.Totals.Bytes += s.Bytes + s.SubagentBytes
		}
	}
	sort.Slice(r.Projects, func(i, j int) bool { return r.Projects[i].Slug < r.Projects[j].Slug })
	return nil
}

func readProject(dir string) (Project, error) {
	p := Project{Slug: filepath.Base(dir), Dir: dir}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return p, fmt.Errorf("reading %s: %w", dir, err)
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		var id, kind string
		switch {
		case mainFile.MatchString(name):
			id, kind = mainFile.FindStringSubmatch(name)[1], "main"
		case orphanedFile.MatchString(name):
			id, kind = orphanedFile.FindStringSubmatch(name)[1], "orphaned"
		case supersededFile.MatchString(name):
			id, kind = supersededFile.FindStringSubmatch(name)[1], "superseded"
		default:
			continue
		}
		info, err := e.Info()
		if errors.Is(err, fs.ErrNotExist) {
			continue // removed since the directory was read (Claude Code's cleanup, a rename)
		}
		if err != nil {
			return p, err
		}
		s := SessionFile{ID: id, Harness: "claude", Path: filepath.Join(dir, name), Kind: kind, Bytes: info.Size(), ModTime: info.ModTime()}
		if kind == "main" {
			s.Subagents, s.SubagentBytes = countSubagents(filepath.Join(dir, id, "subagents"))
		}
		p.Sessions = append(p.Sessions, s)
	}
	sort.Slice(p.Sessions, func(i, j int) bool { return p.Sessions[i].ModTime.After(p.Sessions[j].ModTime) })
	return p, nil
}

func countSubagents(dir string) (int, int64) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0, 0
	}
	var n int
	var bytes int64
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".jsonl") {
			continue
		}
		if info, err := e.Info(); err == nil {
			n++
			bytes += info.Size()
		}
	}
	return n, bytes
}

func (r *Report) readLive(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		var l LiveSession
		if json.Unmarshal(b, &l) == nil && l.SessionID != "" {
			r.Live = append(r.Live, l)
		}
	}
	sort.Slice(r.Live, func(i, j int) bool { return r.Live[i].PID < r.Live[j].PID })
}
