// Package now says what each session at work is doing at this moment: the
// model working, a tool running, waiting for the person, and how long its
// prompt cache will last. It reads the files Claude Code keeps about its
// running processes and the last records of each transcript, never the whole
// of one, so it can be asked every few seconds. It is read-only.
//
// SPEC: docs/now.md (what was measured, and what cannot be told).
package now

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/juan7732/claude-code-session-visualizer/sessionkit/antigravity"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/catalog"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/transcript"
)

// DefaultWindow is how far back a session must have done something to be listed.
const DefaultWindow = 60 * time.Minute

// States a session can be in.
const (
	// StateModel: the model is being asked or is answering.
	StateModel = "model"
	// StateTool: one or more tool calls are running (a subagent is a tool call).
	StateTool = "tool"
	// StateBlocked: Claude Code says it waits for the person inside a turn: a
	// permission, a question, an open dialog. WaitingFor says which, in its words.
	StateBlocked = "blocked"
	// StateBackground: the agent stopped, and subagents it started still run.
	StateBackground = "background"
	// StateYou: the turn is over; it waits for the next prompt.
	StateYou = "you"
	// StateClosed: no process runs it. It can be resumed; its cache may still be warm.
	StateClosed = "closed"
)

// DeviceStatus summarises one machine reporting live Now state (#25).
type DeviceStatus struct {
	Device    string    `json:"device"`
	UpdatedAt time.Time `json:"updated_at"`
	Stale     bool      `json:"stale,omitempty"`
	Active    int       `json:"active"`
	InWindow  int       `json:"in_window"`
}

// Report is what `skit now` prints and GET /v0/now returns.
type Report struct {
	At            time.Time      `json:"at"`
	WindowMinutes int            `json:"window_minutes"`
	Device        string         `json:"device,omitempty"`
	Devices       []DeviceStatus `json:"devices,omitempty"`
	// Sessions are the ones that did something in the window, the latest first.
	Sessions []Session `json:"sessions"`
	// RunningOutside counts sessions whose process runs and that did nothing in the window.
	RunningOutside int `json:"running_outside_window"`
}

// Session is one session at work, or lately at work.
type Session struct {
	ID         string `json:"id"`
	Harness    string `json:"harness"`
	Project    string `json:"project"`               // the slug Claude Code files it under
	OriginHost string `json:"origin_host,omitempty"` // machine where this session runs (#25)
	Remote     bool   `json:"remote,omitempty"`      // true when reported by another machine via skitd (#25)
	Vaulted    bool   `json:"vaulted,omitempty"`     // true on skitd when an archived copy is already available (#25)
	// Cwd is the directory the session started in, when the process or the
	// index says; WorkDir is where its last record was written from.
	Cwd     string `json:"cwd,omitempty"`
	WorkDir string `json:"work_dir,omitempty"`
	Title   string `json:"title,omitempty"`
	// Running is true when a Claude Code process has the session open. Name,
	// Entrypoint, PID and Process are that process's: its own name for the
	// session ("tools-77"), where it runs ("claude-vscode", "cli"), and its
	// status in its own word (busy, idle, waiting).
	Running    bool   `json:"running"`
	Name       string `json:"name,omitempty"`
	Entrypoint string `json:"entrypoint,omitempty"`
	PID        int    `json:"pid,omitempty"`
	Process    string `json:"process_status,omitempty"`
	// State is what it is doing: model, tool, blocked, background, you, closed.
	// Since is when it began.
	State string    `json:"state"`
	Since time.Time `json:"since"`
	// WaitingFor is Claude Code's word for what a blocked session waits for.
	WaitingFor string `json:"waiting_for,omitempty"`
	// Focus is the latest update_focus phrase reported by an active Antigravity turn.
	Focus string `json:"focus,omitempty"`
	// Tools are the calls running now, oldest first. LastTool is the call that
	// came back last: what the model is looking at while it works.
	Tools    []Tool `json:"tools,omitempty"`
	LastTool *Tool  `json:"last_tool,omitempty"`
	// MaybePermission is true when the calls that are out are of a kind that
	// answers at once (reading or editing a file) and have been out for a
	// while: the likeliest reason is a permission prompt nobody answered.
	MaybePermission bool `json:"maybe_waiting_for_permission,omitempty"`
	// Subagents is how many subagents of the session have not finished.
	Subagents int `json:"subagents_running,omitempty"`
	// Said is the first line of what the agent last said when it stopped;
	// LastPrompt the last thing the person asked.
	Said       string `json:"said,omitempty"`
	LastPrompt string `json:"last_prompt,omitempty"`
	// LastAt is the session's last activity: its transcript's last record, or
	// the file's time when the tail held none.
	LastAt time.Time `json:"last_at"`
	Model  string    `json:"model,omitempty"`
	Cache  *Cache    `json:"cache,omitempty"`
	// Host is the editor window or the terminal a running session is in, when it could be found.
	Host *Host `json:"host,omitempty"`
	// Bytes is the transcript's size.
	Bytes int64 `json:"bytes"`
}

// Tool is a tool call: one that has not come back (Session.Tools), or the
// last one that did (Session.LastTool, with when it ended and whether it failed).
type Tool struct {
	ID      string     `json:"id"`
	Name    string     `json:"name"`
	Summary string     `json:"summary,omitempty"`
	Since   time.Time  `json:"since"`
	EndedAt *time.Time `json:"ended_at,omitempty"`
	Failed  bool       `json:"failed,omitempty"`
	done    bool
}

// Cache is the prompt cache as the session's last request left it.
type Cache struct {
	// Implicit is true for Gemini's server-side implicit cache (no write
	// surcharge, soft ~1h window rather than a hard guaranteed countdown).
	Implicit bool `json:"implicit,omitempty"`
	// Of the last request's input: read from the cache, written to it, and
	// neither. HitRatio is the part that was read.
	ReadTokens    int     `json:"read_tokens"`
	WrittenTokens int     `json:"written_tokens"`
	InputTokens   int     `json:"uncached_tokens"`
	HitRatio      float64 `json:"hit_ratio"`
	// ContextTokens is the size of what the next prompt would have to pay for
	// in full once the cache is gone.
	ContextTokens int `json:"context_tokens"`
	// TTLSeconds is the lifetime of the last write (300 or 3600), 0 when the
	// tail showed no write. LastRequestAt is when the cache was last used;
	// ExpiresAt is that plus the lifetime.
	TTLSeconds    int        `json:"ttl_seconds"`
	LastRequestAt time.Time  `json:"last_request_at"`
	ExpiresAt     *time.Time `json:"expires_at,omitempty"`
	// SecondsLeft is ExpiresAt from Report.At; 0 when it has passed.
	SecondsLeft int `json:"seconds_left"`
}

// Options for Read.
type Options struct {
	// Window is how far back a session must have done something; 0 is DefaultWindow.
	Window time.Duration
	// Harness narrows the report to "claude" or "antigravity" when non-empty.
	Harness string
	// Device names this machine (`mbp-1`, `air`, etc.) when stamping OriginHost (#25).
	Device string
	// Now is the moment asked about; zero is the clock's.
	Now time.Time
	// Known says what the index holds of a session: its title, for a
	// transcript whose tail has none, and the directory it started in.
	Known func(id string) (title, cwd string)
	// AntigravityAppPath overrides /Applications/Antigravity.app in tests.
	AntigravityAppPath string
}

// Reader answers what is going on now. It keeps what it read of each
// transcript's tail and reads it again only when the file has changed, so one
// Reader should live as long as its owner is asked.
type Reader struct {
	// Alive reports whether a process runs; nil asks the system.
	Alive func(pid int) bool
	// Processes answers what finding a session's window needs; nil asks ps and lsof.
	Processes Processes

	mu    sync.Mutex
	tails map[string]cached
	hosts map[int]hostEntry
}

func (r *Reader) aliveFunc() func(int) bool {
	if r.Alive != nil {
		return r.Alive
	}
	return processRuns
}

type cached struct {
	size  int64
	mtime time.Time
	tail  *tail
}

// Read builds the report from a fresh look at Claude Code's data directory.
func (r *Reader) Read(rep *catalog.Report, opt Options) (*Report, error) {
	if opt.Harness != "" && opt.Harness != transcript.HarnessClaude && opt.Harness != transcript.HarnessAntigravity {
		return nil, errors.New("unknown harness " + opt.Harness + " (one of: claude, antigravity)")
	}
	now := opt.Now
	if now.IsZero() {
		now = time.Now()
	}
	window := opt.Window
	if window <= 0 {
		window = DefaultWindow
	}
	out := &Report{At: now.UTC(), WindowMinutes: int(window / time.Minute), Device: opt.Device, Sessions: []Session{}}

	alive := r.aliveFunc()
	// One process per session: when two files name the same session (a process
	// that died without clearing its file), the one that runs and moved last wins.
	live := map[string]catalog.LiveSession{}
	for _, l := range rep.Live {
		if !alive(l.PID) {
			continue
		}
		if old, ok := live[l.SessionID]; !ok || l.UpdatedAt > old.UpdatedAt {
			live[l.SessionID] = l
		}
	}

	var agDaemon *antigravity.DaemonInfo
	for _, d := range rep.AntigravityDaemons {
		if alive(d.PID) {
			dc := d
			agDaemon = &dc
		}
	}

	cutoff := now.Add(-window)
	seen := map[string]bool{}
	keep := map[string]bool{}
	for _, l := range rep.Sessions() {
		if l.File.Kind != "main" {
			continue
		}
		h := l.File.Harness
		if h == "" {
			h = transcript.HarnessClaude
		}
		if opt.Harness != "" && h != opt.Harness {
			continue
		}
		seen[l.File.ID] = true

		if h == transcript.HarnessAntigravity {
			agActive := agDaemon != nil && (l.File.Status == antigravity.StatusRunning || l.File.NotFullyIdle)
			if l.File.ModTime.Before(cutoff) {
				if agActive {
					out.RunningOutside++
				}
				continue
			}
			keep[l.File.Path] = true
			t, err := r.tailOf(l.File.Path, l.File.Bytes, l.File.ModTime)
			if err != nil {
				if errors.Is(err, os.ErrNotExist) {
					continue
				}
				return nil, err
			}
			s := Session{
				ID:         l.File.ID,
				Harness:    transcript.HarnessAntigravity,
				Project:    l.Project.Slug,
				Cwd:        l.File.Cwd,
				WorkDir:    l.File.Cwd,
				Title:      l.File.Title,
				LastPrompt: head(t.lastPrompt, 280),
				LastAt:     t.lastAt,
				Model:      t.model,
				Bytes:      l.File.Bytes,
				Running:    agDaemon != nil,
			}
			if s.LastAt.IsZero() {
				s.LastAt = l.File.ModTime
			}
			if opt.Known != nil {
				title, cwd := opt.Known(s.ID)
				if s.Cwd == "" {
					s.Cwd = cwd
				}
				if s.Title == "" {
					s.Title = title
				}
			}
			if s.Title == "" && t.title != "" {
				s.Title = t.title
			}
			if agDaemon != nil {
				s.Entrypoint = "antigravity"
				s.PID = agDaemon.PID
				s.Process = strings.ToLower(strings.TrimPrefix(l.File.Status, "CASCADE_RUN_STATUS_"))
				for _, sub := range l.File.SubagentFiles {
					if sub.Status == antigravity.StatusRunning && now.Sub(sub.ModTime) <= subagentQuiet {
						s.Subagents++
					}
				}
				s.Host = antigravityHost(s.Cwd, l.File.Cwds, opt.AntigravityAppPath)
			} else if h := antigravityHost(s.Cwd, l.File.Cwds, opt.AntigravityAppPath); h != nil {
				// Even when idle/closed, Host lets Open in Antigravity / KeepWarm raise the app.
				s.Host = h
			}
			decideAntigravity(&s, t, l.File, agDaemon != nil, now)
			s.Cache = cacheOf(t, now)
			out.Sessions = append(out.Sessions, s)
			continue
		}

		proc, running := live[l.File.ID]
		if l.File.ModTime.Before(cutoff) {
			if running {
				out.RunningOutside++
			}
			continue
		}
		keep[l.File.Path] = true
		t, err := r.tailOf(l.File.Path, l.File.Bytes, l.File.ModTime)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue // gone between the listing and the read
			}
			return nil, err
		}
		s := Session{ID: l.File.ID, Harness: transcript.HarnessClaude, Project: l.Project.Slug, WorkDir: t.cwd, Title: t.title, LastPrompt: head(t.lastPrompt, 280),
			LastAt: t.lastAt, Model: t.model, Bytes: l.File.Bytes, Running: running}
		if s.LastAt.IsZero() {
			s.LastAt = l.File.ModTime
		}
		if opt.Known != nil {
			title, cwd := opt.Known(s.ID)
			s.Cwd = cwd
			if s.Title == "" {
				s.Title = title
			}
		}
		if running {
			s.Name, s.Entrypoint, s.PID, s.Process = proc.Name, proc.Entrypoint, proc.PID, proc.Status
			if proc.Cwd != "" {
				s.Cwd = proc.Cwd
			}
			s.Subagents = unfinishedSubagents(strings.TrimSuffix(l.File.Path, ".jsonl"), now)
			s.Host = r.hostOf(rep.ClaudeDir, proc.PID, proc.StartedAt, proc.Cwd, now)
		}
		if s.Cwd == "" {
			s.Cwd = s.WorkDir
		}
		decide(&s, t, proc, running, now)
		s.Cache = cacheOf(t, now)
		out.Sessions = append(out.Sessions, s)
	}
	// A process whose session has no transcript yet (just opened) is at work too.
	if opt.Harness == "" || opt.Harness == transcript.HarnessClaude {
		for id, proc := range live {
			if seen[id] {
				continue
			}
			if millis(proc.UpdatedAt).Before(cutoff) {
				out.RunningOutside++
				continue
			}
			at := millis(proc.StatusUpdatedAt)
			out.Sessions = append(out.Sessions, Session{ID: id, Harness: transcript.HarnessClaude, Cwd: proc.Cwd, Running: true, Name: proc.Name, Entrypoint: proc.Entrypoint,
				PID: proc.PID, Process: proc.Status, State: processState(proc.Status), WaitingFor: proc.WaitingFor, Since: at, LastAt: at,
				Host: r.hostOf(rep.ClaudeDir, proc.PID, proc.StartedAt, proc.Cwd, now)})
		}
	}
	if opt.Device != "" {
		for i := range out.Sessions {
			if out.Sessions[i].OriginHost == "" {
				out.Sessions[i].OriginHost = opt.Device
			}
		}
	}
	sort.SliceStable(out.Sessions, func(i, j int) bool {
		a, b := out.Sessions[i], out.Sessions[j]
		if !a.LastAt.Equal(b.LastAt) {
			return a.LastAt.After(b.LastAt)
		}
		return a.ID < b.ID
	})
	r.forget(keep, live)
	return out, nil
}

// RefreshSessionForClock updates cache countdowns to `nowAt` and, when a
// reporting machine has gone quiet (`stale == true`), avoids claiming a stale
// running process is still mid-turn while preserving server-side prompt cache
// expiry (#25).
func RefreshSessionForClock(s Session, nowAt time.Time, stale bool) Session {
	if s.Cache != nil && s.Cache.ExpiresAt != nil {
		cp := *s.Cache
		if left := cp.ExpiresAt.Sub(nowAt); left > 0 {
			cp.SecondsLeft = int(left / time.Second)
		} else {
			cp.SecondsLeft = 0
		}
		s.Cache = &cp
	}
	if stale && s.Running {
		s.Running = false
		s.State = StateClosed
		s.WaitingFor = ""
		s.MaybePermission = false
		s.Tools = nil
		if !s.LastAt.IsZero() {
			s.Since = s.LastAt
		}
	}
	return s
}

// decide sets what the session is doing from what its process says and what
// its transcript's tail shows.
//
// DECISION: the process is believed for whether work is going on, the
// transcript for what the work is. They are written by different parts of
// Claude Code at different moments, so they can disagree for an instant, and
// for longer after a turn was interrupted (the transcript then ends on a call
// that will never come back).
func decide(s *Session, t *tail, proc catalog.LiveSession, running bool, now time.Time) {
	last := s.LastAt
	s.LastTool = t.lastTool
	switch {
	case !running:
		s.State, s.Since = StateClosed, last
		s.Said = t.said
	case proc.Status == "waiting":
		s.State, s.Since, s.WaitingFor = StateBlocked, later(millis(proc.StatusUpdatedAt), last), proc.WaitingFor
		s.Tools = t.pending
	case proc.Status == "idle" || (proc.Status == "" && t.ended):
		// Idle with a turn that did not end in the transcript: it was stopped.
		s.State, s.Since = StateYou, last
		if t.ended {
			s.Since = t.endedAt
		} else if at := millis(proc.StatusUpdatedAt); at.After(last) {
			s.Since = at
		}
		s.Said = t.said
		if s.Subagents > 0 {
			s.State = StateBackground
		}
	case asksThePerson(t.pending) != "":
		// A call that is itself a question to the person: the transcript says it waits for them.
		s.State, s.Since, s.WaitingFor, s.Tools = StateBlocked, t.pending[0].Since, asksThePerson(t.pending), t.pending
	case len(t.pending) > 0:
		s.State, s.Since, s.Tools = StateTool, t.pending[0].Since, t.pending
		s.MaybePermission = allQuick(t.pending) && now.Sub(t.pending[0].Since) >= permissionAfter
	default:
		// Busy with no call out: the model is being asked. When the transcript
		// says the turn ended, a new one has begun that is not written yet.
		s.State, s.Since = StateModel, last
		if t.ended {
			s.Since = later(millis(proc.StatusUpdatedAt), last)
		}
	}
}

func decideAntigravity(s *Session, t *tail, f catalog.SessionFile, daemonAlive bool, now time.Time) {
	last := s.LastAt
	s.LastTool = t.lastTool
	switch {
	case !daemonAlive:
		s.State, s.Since = StateClosed, last
		s.Said = t.said
	case f.Status == antigravity.StatusRunning:
		s.Focus = t.focus
		switch {
		case asksThePerson(t.pending) != "":
			s.State, s.Since, s.WaitingFor, s.Tools = StateBlocked, t.pending[0].Since, asksThePerson(t.pending), t.pending
		case len(t.pending) > 0:
			s.State, s.Since, s.Tools = StateTool, t.pending[0].Since, t.pending
			s.MaybePermission = allQuick(t.pending) && now.Sub(t.pending[0].Since) >= permissionAfter
		default:
			s.State, s.Since = StateModel, last
		}
	case f.NotFullyIdle || s.Subagents > 0:
		s.State, s.Since = StateBackground, last
		if t.ended && !t.endedAt.IsZero() {
			s.Since = t.endedAt
		}
		s.Said = t.said
		s.Focus = t.focus
	default:
		s.State, s.Since = StateYou, last
		if t.ended && !t.endedAt.IsZero() {
			s.Since = t.endedAt
		}
		s.Said = t.said
	}
}

// asksThePerson says what a pending call waits for when the call is a
// question to the person, "" otherwise.
func asksThePerson(pending []Tool) string {
	for _, p := range pending {
		switch p.Name {
		case "AskUserQuestion", "ask_question":
			return "an answer to its question"
		case "ExitPlanMode":
			return "your word on its plan"
		case "ask_custom_permission":
			return "your permission"
		}
	}
	return ""
}

// permissionAfter is how long a call that answers at once may be out before
// a permission prompt is suspected.
const permissionAfter = 10 * time.Second

// quickTools read or change a file and come back within a moment.
var quickTools = map[string]bool{
	"Read": true, "Edit": true, "MultiEdit": true, "Write": true, "NotebookEdit": true, "Glob": true, "Grep": true, "LS": true,
	"read_file": true, "edit_file": true, "write_file": true, "list_dir": true, "grep_search": true, "find_by_name": true,
}

// allQuick reports whether every pending call is of a kind that answers at once.
//
// DECISION: a guess, and named as one. A permission prompt that is open is in
// no file when the session runs in an editor (Juan, 2026-11-11: the card never
// said "needs you"): the process stays "busy" and the transcript shows a call
// that is out. For a shell command that is all that can be said. For a file
// tool it is not: these return in well under a second, so one that has been
// out for ten is almost surely waiting to be allowed.
func allQuick(pending []Tool) bool {
	for _, p := range pending {
		if !quickTools[p.Name] {
			return false
		}
	}
	return len(pending) > 0
}

func processState(status string) string {
	switch status {
	case "waiting":
		return StateBlocked
	case "idle":
		return StateYou
	}
	return StateModel
}

// cacheOf reads the prompt cache's state off the last request.
//
// DECISION: the cache is counted from when the last request was sent, with
// the lifetime of the last write the tail shows. Reading an entry refreshes
// it, so every request of the conversation pushes the end back; a request's
// usage says whether it wrote five-minute or one-hour entries
// (cache_creation.ephemeral_*). Only the main conversation counts: a
// subagent's requests keep their own cache warm, not this one.
func cacheOf(t *tail, now time.Time) *Cache {
	u := t.usage
	if u == nil {
		return nil
	}
	c := &Cache{Implicit: t.implicit, ReadTokens: u.CacheReadInputTokens, WrittenTokens: u.CacheCreationInputTokens, InputTokens: u.InputTokens,
		ContextTokens: u.ContextTokens(), TTLSeconds: t.ttl, LastRequestAt: t.requestAt}
	if total := u.ContextTokens(); total > 0 {
		c.HitRatio = float64(u.CacheReadInputTokens) / float64(total)
	}
	if t.ttl > 0 && !t.requestAt.IsZero() {
		at := t.requestAt.Add(time.Duration(t.ttl) * time.Second)
		c.ExpiresAt = &at
		if left := at.Sub(now); left > 0 {
			c.SecondsLeft = int(left / time.Second)
		}
	}
	return c
}

func (r *Reader) tailOf(path string, size int64, mtime time.Time) (*tail, error) {
	r.mu.Lock()
	c, ok := r.tails[path]
	r.mu.Unlock()
	if ok && c.size == size && c.mtime.Equal(mtime) {
		return c.tail, nil
	}
	t, err := readTail(path, size)
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	if r.tails == nil {
		r.tails = map[string]cached{}
	}
	r.tails[path] = cached{size: size, mtime: mtime, tail: t}
	r.mu.Unlock()
	return t, nil
}

// forget drops the tails of transcripts that left the window, and what was
// found of processes that are gone.
func (r *Reader) forget(keep map[string]bool, live map[string]catalog.LiveSession) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for path := range r.tails {
		if !keep[path] {
			delete(r.tails, path)
		}
	}
	running := map[int]bool{}
	for _, l := range live {
		running[l.PID] = true
	}
	for pid := range r.hosts {
		if !running[pid] {
			delete(r.hosts, pid)
		}
	}
}

// subagentQuiet is how long a subagent may write nothing and still count as running.
const subagentQuiet = 30 * time.Minute

// unfinishedSubagents counts the subagents under a session's folder whose
// meta file does not say they finished.
//
// DECISION: one that wrote nothing for half an hour is not counted. A
// subagent that was interrupted never gets its "finished", and would hold its
// session in "background" for as long as the process lives.
func unfinishedSubagents(sessionDir string, now time.Time) int {
	metas, _ := filepath.Glob(filepath.Join(sessionDir, "subagents", "*.meta.json"))
	n := 0
	for _, p := range metas {
		if st, err := os.Stat(strings.TrimSuffix(p, ".meta.json") + ".jsonl"); err != nil || now.Sub(st.ModTime()) > subagentQuiet {
			continue
		}
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var m struct {
			Finished bool `json:"finished"`
		}
		if json.Unmarshal(b, &m) == nil && !m.Finished {
			n++
		}
	}
	return n
}

func millis(ms int64) time.Time {
	if ms <= 0 {
		return time.Time{}
	}
	return time.UnixMilli(ms).UTC()
}

// processRuns reports whether a process with this id exists. Signal 0 checks
// without sending anything; a process of another user answers EPERM and runs.
func processRuns(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}
