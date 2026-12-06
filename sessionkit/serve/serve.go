// Package serve exposes the engine over HTTP on a Unix domain socket. It is a
// thin face: every route calls the same functions the CLI calls and returns
// the same JSON shapes (`--json`). Routes live under /v0/ and only gain fields
// before 1.0 (docs/decisions/0004-json-shapes.md).
//
//	GET  /v0                          route list
//	GET  /v0/status                   version, Claude Code data dir, index counts, live sessions
//	GET  /v0/sessions?project=&limit= list rows (archive.ListRow)
//	GET  /v0/now?minutes=             sessions at work: what each is doing at this moment, and its prompt cache (now.Report)
//	GET  /v0/overview?project=&slug=  every session added up: totals, by project, by day, tools, models, time (stats.Overview)
//	GET  /v0/sessions/{id}            session document (archive.SessionDoc)
//	GET  /v0/sessions/{id}/stats      stats.Summary with the context curve
//	GET  /v0/sessions/{id}/turns/{n}  one agent turn: its actions, each with tool calls and results
//	GET  /v0/sessions/{id}/actions/{n} one action with its tool calls and results (?agent=<id>: of that subagent)
//	GET  /v0/sessions/{id}/actions/{n}/context  what the model received: system prompt, tools, messages, attachments (?full=1 for texts)
//	GET  /v0/sessions/{id}/compactions/{n}      before/after a compaction: summary sections, preserved messages, re-injected context
//	GET  /v0/sessions/{id}/relations            action spans, background tasks, hand-backs, retries, files, outside services, commits, events
//	GET  /v0/sessions/{id}/time?top=            where the wall time went: waiting, the model, tools, subagents; slowest calls, longest waits
//	GET  /v0/sessions/{id}/export?format=markdown&turn=&thinking=   the session or one turn as Markdown (text/markdown)
//	GET  /v0/file?path=&session=&text=0         a file some session touched, as it is now, and the sessions that touched it
//	GET  /v0/sessions/{id}/images               the session's images (no bytes); /images/{n} returns one image
//	GET  /v0/sessions/{id}/annotations          pin, tags and notes; PATCH the same path to change them
//	GET  /v0/annotations                        every annotated session
//	GET  /v0/claude?root=                       how Claude Code is configured: settings layers, experiments, flags (redacted)
//	GET  /v0/primitives?kind=&name=&days=&unused=1&root=  skills, agents, commands, connectors, hooks, plugins, memory: where each is defined and how much it is used
//	GET  /v0/search?q=&mode=&limit=&project=&session=&kind=&tools=&prefix=&all=&min_cosine=&min_z=
//	                                  mode: keyword (default) | meaning; kind: one or several, comma-separated;
//	                                  tools=0 leaves out tool calls and results; all=1 turns the meaning gate off
//	POST /v0/archive                  {"ids": [...], "project": "", "strip_requests": false} → archive results
//	GET  /v0/archive/verify?id=       every archived copy (or those ids) checked against the index
package serve

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/juan7732/claude-code-session-visualizer/sessionkit/archive"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/catalog"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/now"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/search"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/store"
)

// Server holds the engine handles. Requests run concurrently: the index is
// safe for that (database/sql over one connection), parsed sessions come from
// the archive's cache and are read-only, and an ingest takes the archive's own
// lock. Only annotation writes need a mutex here (read, change, write back).
type Server struct {
	Version string
	Archive *archive.Archive
	// Inspect finds Claude Code's data; defaults to catalog.Inspect.
	Inspect func() (*catalog.Report, error)
	Logf    func(format string, args ...any)
	// LogRequests logs one line per request. Off for the launchd agent, whose
	// log would otherwise grow with every click in the client.
	LogRequests bool
	// Embedder embeds queries for /v0/search?mode=meaning and hybrid, and the
	// archive's new text in the background (EmbedEvery). Nil means this server
	// cannot search by meaning.
	Embedder Embedder
	// Now reads what the sessions at work are doing; it keeps what it read of
	// each transcript's tail between requests.
	Now now.Reader
	// ManagedDir is the managed settings directory /v0/primitives also looks
	// in; "" for none.
	ManagedDir string

	vectors      search.Vectors // the index's vectors, held between meaning queries
	embedding    atomic.Bool    // a background pass is running
	swept        chan struct{}  // closed when the first sweep has finished
	sweptOnce    sync.Once
	lastEmbedErr string // the last background failure logged, so it is logged once

	syncMu      sync.Mutex
	lastSyncErr string

	nowSyncMu       sync.Mutex
	remoteNow       *now.Report
	remoteNowAt     time.Time
	remoteNowFailed time.Time
	lastNowPushAt   time.Time
	lastNowSig      string
	lastNowErr      string
	nowHTTP         *http.Client
	nowPushHTTP     *http.Client

	annMu   sync.Mutex
	started time.Time
}

// Embedder is what the server needs from package embed: vectors for queries
// and for the archive's text.
type Embedder interface {
	Source() string
	Query(ctx context.Context, text string) ([]float32, error)
	Documents(ctx context.Context, texts []string) ([][]float32, error)
}

// Status is GET /v0/status.
type Status struct {
	Version             string                `json:"version"`
	Uptime              string                `json:"uptime"`
	ClaudeDir           string                `json:"claude_dir"`
	AntigravityDir      string                `json:"antigravity_dir,omitempty"`
	SkitHome            string                `json:"skit_home"`
	Index               IndexCounts           `json:"index"`
	Live                []catalog.LiveSession `json:"live"`
	Sessions            int                   `json:"sessions_on_disk"`
	AntigravitySessions int                   `json:"antigravity_sessions_on_disk"`
	Cached              int                   `json:"cached_sessions"` // parsed sessions held in memory
	// Vectors says how much of the indexed text can be searched by meaning
	// and when it was last brought up to date.
	Vectors store.VectorCounts `json:"vectors"`
	// VectorsHeld is how many vectors are in memory right now.
	VectorsHeld int `json:"vectors_held"`
}

// IndexCounts mirrors store.Counts for JSON.
type IndexCounts struct {
	Sessions int   `json:"sessions"`
	Archived int   `json:"archived"`
	Segments int   `json:"segments"`
	Bytes    int64 `json:"bytes"`
}

// New makes a server over an open archive.
func New(version string, a *archive.Archive) *Server {
	a.EnableCache(archive.DefaultCacheBytes)
	return &Server{Version: version, Archive: a, Inspect: catalog.Inspect, Logf: func(string, ...any) {}, LogRequests: true, started: time.Now(), swept: make(chan struct{}), vectors: search.Vectors{Idle: cacheIdle}}
}

// Handler returns the HTTP handler (for a socket listener or for tests).
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v0", s.routes)
	mux.HandleFunc("GET /v0/{$}", s.routes)
	mux.HandleFunc("GET /v0/status", s.status)
	mux.HandleFunc("GET /v0/sessions", s.sessions)
	mux.HandleFunc("GET /v0/overview", s.overview)
	mux.HandleFunc("GET /v0/now", s.now)
	mux.HandleFunc("GET /v0/file", s.file)
	mux.HandleFunc("GET /v0/sessions/{id}", s.session)
	mux.HandleFunc("DELETE /v0/sessions/{id}", s.forgetSession)
	mux.HandleFunc("GET /v0/sessions/{id}/stats", s.sessionStats)
	mux.HandleFunc("GET /v0/sessions/{id}/turns/{n}", s.turn)
	mux.HandleFunc("GET /v0/sessions/{id}/actions/{n}", s.action)
	mux.HandleFunc("GET /v0/sessions/{id}/actions/{n}/context", s.actionContext)
	mux.HandleFunc("GET /v0/sessions/{id}/compactions/{n}", s.compaction)
	mux.HandleFunc("GET /v0/sessions/{id}/relations", s.relations)
	mux.HandleFunc("GET /v0/sessions/{id}/time", s.timeSplit)
	mux.HandleFunc("GET /v0/sessions/{id}/export", s.export)
	mux.HandleFunc("GET /v0/sessions/{id}/images", s.images)
	mux.HandleFunc("GET /v0/sessions/{id}/images/{n}", s.image)
	mux.HandleFunc("GET /v0/sessions/{id}/attachments", s.sessionAttachments)
	mux.HandleFunc("GET /v0/sessions/{id}/file", s.sessionFile)
	mux.HandleFunc("GET /v0/sessions/{id}/artifacts", s.sessionArtifacts)
	mux.HandleFunc("GET /v0/sessions/{id}/artifacts/{name}", s.artifact)
	mux.HandleFunc("GET /v0/artifacts", s.artifacts)
	mux.HandleFunc("GET /v0/sessions/{id}/annotations", s.annotation)
	mux.HandleFunc("PATCH /v0/sessions/{id}/annotations", s.annotate)
	mux.HandleFunc("GET /v0/annotations", s.annotations)
	mux.HandleFunc("GET /v0/claude", s.claude)
	mux.HandleFunc("GET /v0/antigravity", s.antigravityConfig)
	mux.HandleFunc("GET /v0/primitives", s.primitives)
	mux.HandleFunc("GET /v0/search", s.search)
	mux.HandleFunc("POST /v0/archive", s.archive)
	mux.HandleFunc("GET /v0/archive/verify", s.verify)
	mux.HandleFunc("GET /v0/sync", s.syncStatus)
	mux.HandleFunc("POST /v0/sync", s.syncControl)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, fmt.Sprintf("no route %s %s (see GET /v0)", r.Method, r.URL.Path))
	})
	if !s.LogRequests {
		return mux
	}
	return logging(s.Logf, mux)
}

// writeJSON sends v with its length.
//
// DECISION: encoded whole, then sent with Content-Length. The client speaks
// HTTP/1.0 and reads until the connection closes; without a length an answer
// cut short by a restart of the agent looks complete, and a Markdown export
// or an image was saved that way. Every route now says how long its body is.
func writeJSON(w http.ResponseWriter, code int, v any) {
	// Compact: the reader is a program. `skit <command> --json` prints the same
	// shapes indented for people.
	var body bytes.Buffer
	if err := json.NewEncoder(&body).Encode(v); err != nil {
		body.Reset()
		code = http.StatusInternalServerError
		_ = json.NewEncoder(&body).Encode(map[string]string{"error": "encoding the answer: " + err.Error()})
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Length", strconv.Itoa(body.Len()))
	w.WriteHeader(code)
	_, _ = w.Write(body.Bytes())
}

func writeError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

func logging(logf func(string, ...any), next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		next.ServeHTTP(w, r)
		logf("%s %s %s", r.Method, r.URL.RequestURI(), time.Since(start).Round(time.Millisecond))
	})
}
