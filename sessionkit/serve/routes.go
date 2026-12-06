package serve

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/juan7732/claude-code-session-visualizer/sessionkit/annotate"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/antigravity"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/archive"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/catalog"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/claudeconfig"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/export"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/home"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/now"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/primitives"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/search"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/stats"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/store"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/transcript"
)

// maxBody is the most a request may send: a note or a list of ids, never more.
const maxBody = 1 << 20

func (s *Server) routes(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"version": s.Version,
		"routes": []string{
			"GET /v0/status", "GET /v0/sessions?project=&limit=&harness=", "GET /v0/now?minutes=&harness=", "GET /v0/overview?project=&slug=&harness=", "GET /v0/file?path=&session=&text=0", "GET /v0/sessions/{id}", "DELETE /v0/sessions/{id}", "GET /v0/sessions/{id}/stats",
			"GET /v0/sessions/{id}/turns/{n}", "GET /v0/sessions/{id}/actions/{n}?agent=", "GET /v0/sessions/{id}/actions/{n}/context?full=1", "GET /v0/sessions/{id}/compactions/{n}?full=1",
			"GET /v0/sessions/{id}/relations", "GET /v0/sessions/{id}/time?top=", "GET /v0/sessions/{id}/export?format=markdown&turn=&thinking=", "GET /v0/sessions/{id}/images", "GET /v0/sessions/{id}/images/{n}",
			"GET /v0/sessions/{id}/attachments", "GET /v0/sessions/{id}/file?path=&turn=",
			"GET /v0/sessions/{id}/artifacts", "GET /v0/sessions/{id}/artifacts/{name}?raw=1", "GET /v0/artifacts?session=&project=&kind=&q=",
			"GET /v0/sessions/{id}/annotations", "PATCH /v0/sessions/{id}/annotations", "GET /v0/annotations", "GET /v0/claude?root=", "GET /v0/antigravity?root=", "GET /v0/primitives?kind=&name=&days=&unused=1&root=",
			"GET /v0/search?q=&mode=&limit=&harness=&project=&session=&kind=&tools=&prefix=&all=&min_cosine=&min_z=", "POST /v0/archive", "GET /v0/archive/verify?id=",
			"GET /v0/sync", "POST /v0/sync",
		},
	})
}

func (s *Server) status(w http.ResponseWriter, _ *http.Request) {
	rep, err := s.Inspect()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	rep = s.Archive.FilterCatalog(rep)
	c, err := s.Archive.Store.Counts()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	live := rep.Live
	if live == nil {
		live = []catalog.LiveSession{}
	}
	vc, _ := s.Archive.Store.VectorCounts()
	writeJSON(w, http.StatusOK, Status{
		Version: s.Version, Uptime: stats.FormatDuration(time.Since(s.started)),
		ClaudeDir: rep.ClaudeDir, AntigravityDir: rep.AntigravityDir, SkitHome: s.Archive.Home,
		Index: IndexCounts(c), Live: live, Sessions: rep.Totals.Sessions, AntigravitySessions: rep.AntigravitySessions,
		Cached: s.Archive.CachedSessions(), Vectors: vc, VectorsHeld: s.vectors.Held(),
	})
}

func (s *Server) sessions(w http.ResponseWriter, r *http.Request) {
	harness := r.URL.Query().Get("harness")
	if !archive.ValidHarness(harness) {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("unknown harness %q (one of: claude, antigravity)", harness))
		return
	}
	rep, err := s.Inspect()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	rows, err := s.Archive.ListFiltered(rep, archive.ListOptions{
		Project:           r.URL.Query().Get("project"),
		Harness:           harness,
		Origin:            r.URL.Query().Get("origin"),
		IncludeSuperseded: r.URL.Query().Get("include_superseded") == "1",
		UseIndex:          true,
		Limit:             limit,
		Warn:              func(err error) { s.Logf("list: %v", err) },
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, rows)
}

// now says what the sessions at work are doing: `skit now`. It is asked every
// few seconds while a client shows it, and reads only what changed.
func (s *Server) now(w http.ResponseWriter, r *http.Request) {
	harness := r.URL.Query().Get("harness")
	if !archive.ValidHarness(harness) {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("unknown harness %q (one of: claude, antigravity)", harness))
		return
	}
	dev := s.localDeviceName()
	opt := now.Options{Known: s.Archive.Known, Harness: harness, Device: dev}
	if m := r.URL.Query().Get("minutes"); m != "" {
		minutes, err := strconv.Atoi(m)
		if err != nil || minutes <= 0 {
			writeError(w, http.StatusBadRequest, "minutes is a number of minutes")
			return
		}
		opt.Window = time.Duration(minutes) * time.Minute
	}
	rep, err := s.Inspect()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	rep = s.Archive.FilterCatalog(rep)
	out, err := s.Now.Read(rep, opt)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if r.URL.Query().Get("local") != "1" {
		out = s.mergedNow(r.Context(), out, opt.Window, harness, r.URL.Query().Get("origin"))
	}
	writeJSON(w, http.StatusOK, out)
}

// overview adds every session up: `skit overview`.
func (s *Server) overview(w http.ResponseWriter, r *http.Request) {
	harness := r.URL.Query().Get("harness")
	if !archive.ValidHarness(harness) {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("unknown harness %q (one of: claude, antigravity)", harness))
		return
	}
	rep, err := s.Inspect()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	rows, err := s.Archive.ListWithHarness(rep, r.URL.Query().Get("project"), harness, true, 0, func(err error) { s.Logf("overview: %v", err) })
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	// slug narrows to one project exactly, where project= matches any slug that contains the text.
	slug := r.URL.Query().Get("slug")
	sums := make([]stats.Summary, 0, len(rows))
	for _, row := range rows {
		if slug == "" || row.Project == slug {
			sums = append(sums, row.Summary)
		}
	}
	writeJSON(w, http.StatusOK, stats.Overall(sums, home.LocalZone()))
}

// file says what a touched file is now and who touched it: `skit file`.
func (s *Server) file(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	path := q.Get("path")
	if path == "" {
		writeError(w, http.StatusBadRequest, "path is required")
		return
	}
	id := ""
	if q.Get("session") != "" {
		res, ok := s.resolve(w, q.Get("session"))
		if !ok {
			return
		}
		id = res.Session.ID
	}
	v, err := s.Archive.FileNow(path, id, q.Get("text") != "0")
	if errors.Is(err, archive.ErrUntouched) {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) resolve(w http.ResponseWriter, id string) (archive.Resolved, bool) {
	rep, err := s.Inspect()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return archive.Resolved{}, false
	}
	res, err := s.Archive.Resolve(rep, id)
	if err != nil {
		var nf *archive.NotFoundError
		if errors.As(err, &nf) {
			writeError(w, http.StatusNotFound, err.Error())
		} else {
			writeError(w, http.StatusBadRequest, err.Error())
		}
		return archive.Resolved{}, false
	}
	return res, true
}

func (s *Server) session(w http.ResponseWriter, r *http.Request) {
	res, ok := s.resolve(w, r.PathValue("id"))
	if !ok {
		return
	}
	// The document is megabytes: encoded once per parsed session, then served from memory.
	body, err := res.DocumentJSON()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

func (s *Server) sessionStats(w http.ResponseWriter, r *http.Request) {
	res, ok := s.resolve(w, r.PathValue("id"))
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, stats.Compute(res.Session, res.Project, stats.Options{Context: true, Pricing: res.Pricing}))
}

// ActionDoc is one action with its tool calls and their results.
type ActionDoc struct {
	*transcript.Action
	Thinking  string           `json:"thinking,omitempty"`
	ToolCalls []ActionToolCall `json:"tool_calls"`
}

// ActionToolCall is a tool call with its result text.
type ActionToolCall struct {
	*transcript.ToolCall
	Result       string `json:"result,omitempty"`
	ResultSource string `json:"result_source,omitempty"` // "transcript" or the spilled file path
	// ResultTruncated is true when the spilled file is longer than what is returned (transcript.MaxSpilledBytes).
	ResultTruncated bool `json:"result_truncated,omitempty"`
}

// TurnDoc is GET /v0/sessions/{id}/turns/{n}: one agent turn with every action.
type TurnDoc struct {
	*transcript.Turn
	Actions []ActionDoc `json:"actions"`
}

func actionDoc(sess *transcript.Session, a *transcript.Action) ActionDoc {
	doc := ActionDoc{Action: a, Thinking: a.Thinking(), ToolCalls: []ActionToolCall{}}
	for _, c := range a.ToolCalls {
		tc := ActionToolCall{ToolCall: c}
		if c.Paired {
			tc.Result, tc.ResultSource = c.ResultText(), "transcript"
			if full, p, cut, ok := sess.SpilledText(c); ok {
				tc.Result, tc.ResultSource, tc.ResultTruncated = full, p, cut
			}
		}
		doc.ToolCalls = append(doc.ToolCalls, tc)
	}
	return doc
}

func (s *Server) turn(w http.ResponseWriter, r *http.Request) {
	res, ok := s.resolve(w, r.PathValue("id"))
	if !ok {
		return
	}
	n, err := strconv.Atoi(r.PathValue("n"))
	if err != nil || n < 0 || n >= len(res.Session.Turns) {
		writeError(w, http.StatusNotFound, fmt.Sprintf("turn %q out of range (session has %d turns)", r.PathValue("n"), len(res.Session.Turns)))
		return
	}
	t := res.Session.Turns[n]
	doc := TurnDoc{Turn: t, Actions: []ActionDoc{}}
	for _, a := range t.Actions {
		doc.Actions = append(doc.Actions, actionDoc(res.Session, a))
	}
	writeJSON(w, http.StatusOK, doc)
}

func (s *Server) action(w http.ResponseWriter, r *http.Request) {
	res, ok := s.resolve(w, r.PathValue("id"))
	if !ok {
		return
	}
	// ?agent=<id>: action n of that subagent's own transcript.
	sess := res.Session
	if agent := r.URL.Query().Get("agent"); agent != "" {
		if sess = res.Session.SubagentSession(agent); sess == nil {
			writeError(w, http.StatusNotFound, fmt.Sprintf("no subagent %q in this session", agent))
			return
		}
	}
	n, err := strconv.Atoi(r.PathValue("n"))
	if err != nil || n < 0 || n >= len(sess.Actions) {
		writeError(w, http.StatusNotFound, fmt.Sprintf("action %q out of range (%d actions)", r.PathValue("n"), len(sess.Actions)))
		return
	}
	writeJSON(w, http.StatusOK, actionDoc(sess, sess.Actions[n]))
}

// export writes the session, or one turn of it, as Markdown: `skit export`.
func (s *Server) export(w http.ResponseWriter, r *http.Request) {
	res, ok := s.resolve(w, r.PathValue("id"))
	if !ok {
		return
	}
	q := r.URL.Query()
	if f := q.Get("format"); f != "" && f != "markdown" {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("unknown format %q: markdown is the one there is", f))
		return
	}
	opt := export.Options{Thinking: q.Get("thinking") == "1" || q.Get("thinking") == "true"}
	if t := q.Get("turn"); t != "" {
		n, err := strconv.Atoi(t)
		if err != nil {
			writeError(w, http.StatusBadRequest, "turn must be a number")
			return
		}
		opt.Turn = &n
	}
	var text bytes.Buffer
	if err := export.Markdown(&text, res.Session, opt); err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(text.Len()))
	_, _ = w.Write(text.Bytes())
}

func (s *Server) actionContext(w http.ResponseWriter, r *http.Request) {
	res, ok := s.resolve(w, r.PathValue("id"))
	if !ok {
		return
	}
	n, err := strconv.Atoi(r.PathValue("n"))
	if err != nil {
		writeError(w, http.StatusNotFound, "action must be a number")
		return
	}
	full := r.URL.Query().Get("full") == "1" || r.URL.Query().Get("full") == "true"
	cb, err := res.Session.ContextOf(n, full)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, cb)
}

func (s *Server) compaction(w http.ResponseWriter, r *http.Request) {
	res, ok := s.resolve(w, r.PathValue("id"))
	if !ok {
		return
	}
	n, err := strconv.Atoi(r.PathValue("n"))
	if err != nil {
		writeError(w, http.StatusNotFound, "compaction must be a number")
		return
	}
	full := r.URL.Query().Get("full") == "1" || r.URL.Query().Get("full") == "true"
	d, err := res.Session.CompactionOf(n, full)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, d)
}

func (s *Server) relations(w http.ResponseWriter, r *http.Request) {
	res, ok := s.resolve(w, r.PathValue("id"))
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, res.Relations())
}

// timeSplit says where the session's wall time went: `skit time`.
func (s *Server) timeSplit(w http.ResponseWriter, r *http.Request) {
	res, ok := s.resolve(w, r.PathValue("id"))
	if !ok {
		return
	}
	top := 0
	if v := r.URL.Query().Get("top"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			writeError(w, http.StatusBadRequest, "top must be a positive number")
			return
		}
		top = n
	}
	writeJSON(w, http.StatusOK, stats.TimeOf(res.Session, res.Relations(), top))
}

func (s *Server) images(w http.ResponseWriter, r *http.Request) {
	res, ok := s.resolve(w, r.PathValue("id"))
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, res.Session.Images())
}

func (s *Server) sessionAttachments(w http.ResponseWriter, r *http.Request) {
	res, ok := s.resolve(w, r.PathValue("id"))
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, res.Session.Attachments())
}

func (s *Server) sessionFile(w http.ResponseWriter, r *http.Request) {
	res, ok := s.resolve(w, r.PathValue("id"))
	if !ok {
		return
	}
	q := r.URL.Query()
	path := q.Get("path")
	if path == "" {
		writeError(w, http.StatusBadRequest, "path is required")
		return
	}
	var turnPtr *int
	if tStr := q.Get("turn"); tStr != "" {
		n, err := strconv.Atoi(tStr)
		if err != nil || n < 0 {
			writeError(w, http.StatusBadRequest, "turn must be a non-negative number")
			return
		}
		turnPtr = &n
	}
	v, err := s.Archive.SessionFile(res, path, turnPtr)
	if errors.Is(err, archive.ErrUntouchedInSession) {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// image returns one image's bytes with its media type. The only /v0 route
// that is not JSON.
func (s *Server) image(w http.ResponseWriter, r *http.Request) {
	res, ok := s.resolve(w, r.PathValue("id"))
	if !ok {
		return
	}
	n, err := strconv.Atoi(r.PathValue("n"))
	if err != nil {
		writeError(w, http.StatusNotFound, "image must be a number")
		return
	}
	mt, b64, err := res.Session.ImageData(n)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "image payload is not base64: "+err.Error())
		return
	}
	w.Header().Set("Content-Type", mt)
	w.Header().Set("Content-Length", strconv.Itoa(len(raw)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(raw)
}

func (s *Server) annotation(w http.ResponseWriter, r *http.Request) {
	res, ok := s.resolve(w, r.PathValue("id"))
	if !ok {
		return
	}
	a, err := annotate.Get(s.Archive.Home, res.Session.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, a)
}

func (s *Server) annotate(w http.ResponseWriter, r *http.Request) {
	res, ok := s.resolve(w, r.PathValue("id"))
	if !ok {
		return
	}
	var p annotate.Patch
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody)).Decode(&p); err != nil {
		writeError(w, http.StatusBadRequest, "body must be JSON: "+err.Error())
		return
	}
	s.annMu.Lock()
	defer s.annMu.Unlock()
	a, err := annotate.Apply(s.Archive.Home, res.Session.ID, p)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, a)
}

func (s *Server) annotations(w http.ResponseWriter, _ *http.Request) {
	all, err := annotate.All(s.Archive.Home)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, all)
}

func (s *Server) artifacts(w http.ResponseWriter, r *http.Request) {
	rep, err := s.Inspect()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	q := r.URL.Query()
	items, err := s.Archive.Artifacts(rep, store.ArtifactFilter{
		Session: q.Get("session"),
		Project: q.Get("project"),
		Kind:    q.Get("kind"),
		Query:   q.Get("q"),
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, items)
}

func (s *Server) sessionArtifacts(w http.ResponseWriter, r *http.Request) {
	res, ok := s.resolve(w, r.PathValue("id"))
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, s.Archive.SessionArtifacts(res))
}

func (s *Server) artifact(w http.ResponseWriter, r *http.Request) {
	res, ok := s.resolve(w, r.PathValue("id"))
	if !ok {
		return
	}
	doc, raw, err := s.Archive.ReadArtifact(res, r.PathValue("name"))
	if err != nil {
		if errors.Is(err, archive.ErrInvalidArtifactName) {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	if r.URL.Query().Get("raw") == "1" || r.URL.Query().Get("raw") == "true" {
		if !doc.Exists {
			writeError(w, http.StatusNotFound, "artifact is no longer on disk")
			return
		}
		ct := doc.MediaType
		if ct == "" {
			ct = "application/octet-stream"
		}
		w.Header().Set("Content-Type", ct)
		w.Header().Set("Content-Length", strconv.Itoa(len(raw)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(raw)
		return
	}
	writeJSON(w, http.StatusOK, doc)
}

func (s *Server) claude(w http.ResponseWriter, r *http.Request) {
	rep, err := s.Inspect()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	snap, err := claudeconfig.Read(rep.ClaudeDir, r.URL.Query()["root"])
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, snap)
}

func (s *Server) antigravityConfig(w http.ResponseWriter, r *http.Request) {
	rep, err := s.Inspect()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	snap, err := antigravity.ReadConfig(rep.AntigravityDir, rep.GeminiConfigDir, r.URL.Query()["root"])
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, snap)
}

// primitives lists what Claude Code is extended with and its use: `skit primitives`.
func (s *Server) primitives(w http.ResponseWriter, r *http.Request) {
	rep, err := s.Inspect()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	q := r.URL.Query()
	opt := primitives.Options{Kind: q.Get("kind"), Name: q.Get("name"), Unused: q.Get("unused") == "1" || q.Get("unused") == "true"}
	if opt.Kind != "" && !slices.Contains(primitives.Kinds, opt.Kind) {
		writeError(w, http.StatusBadRequest, "unknown kind "+strconv.Quote(opt.Kind)+": one of "+strings.Join(primitives.Kinds, ", "))
		return
	}
	if opt.Name != "" && opt.Kind == "" {
		writeError(w, http.StatusBadRequest, "name needs a kind")
		return
	}
	if d := q.Get("days"); d != "" {
		days, err := strconv.Atoi(d)
		if err != nil || days < 0 {
			writeError(w, http.StatusBadRequest, "days is a number of days")
			return
		}
		if days > 0 {
			opt.Since = time.Now().AddDate(0, 0, -days)
		}
	}
	out, err := primitives.Read(s.Archive.Store, primitives.Places{
		ClaudeDir: rep.ClaudeDir, GeminiConfigDir: rep.GeminiConfigDir, AntigravityDir: rep.AntigravityDir, Managed: s.ManagedDir, Dirs: q["root"],
	}, opt)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if opt.Name != "" && len(out.Items) == 0 {
		writeError(w, http.StatusNotFound, "no "+opt.Kind+" named "+strconv.Quote(opt.Name)+" is installed, on offer or used in an archived session")
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) search(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	on := func(name string) bool { return q.Get(name) == "1" || q.Get(name) == "true" }
	opt := search.Options{Mode: q.Get("mode"), Limit: limit, Harness: q.Get("harness"), Project: q.Get("project"), Session: q.Get("session"),
		PrefixLast: on("prefix"), NoGate: on("all"), NoTools: q.Get("tools") == "0" || q.Get("tools") == "false"}
	if k := q.Get("kind"); k != "" {
		opt.Kinds = strings.Split(k, ",")
	}
	opt.MinCosine, _ = strconv.ParseFloat(q.Get("min_cosine"), 64)
	opt.MinZ, _ = strconv.ParseFloat(q.Get("min_z"), 64)
	opt.Vectors = &s.vectors
	hits, err := search.Search(r.Context(), s.Archive.Store, s.queryEmbedder(), q.Get("q"), opt)
	switch {
	case err == nil:
	case errors.Is(err, search.ErrNoEmbedder), errors.Is(err, search.ErrNoVectors), errors.Is(err, search.ErrStaleVectors):
		// The request is fine; the index is not ready for it. `skit embed` is.
		writeError(w, http.StatusConflict, err.Error()+": run `skit embed`")
		return
	case errors.Is(err, search.ErrEmptyQuery), errors.Is(err, search.ErrUnknownMode), errors.Is(err, search.ErrUnknownKind), errors.Is(err, search.ErrUnknownHarness):
		writeError(w, http.StatusBadRequest, err.Error())
		return
	default:
		// Meaning search can fail for reasons that are not the caller's: the
		// model is missing, llama-server did not start.
		if m := q.Get("mode"); m == search.ModeMeaning || m == search.ModeHybrid {
			writeError(w, http.StatusServiceUnavailable, err.Error())
			return
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if hits == nil {
		hits = []search.Hit{}
	}
	writeJSON(w, http.StatusOK, hits)
}

// queryEmbedder hands the embedder to search, keeping "none" a nil interface.
func (s *Server) queryEmbedder() search.QueryEmbedder {
	if s.Embedder == nil {
		return nil
	}
	return s.Embedder
}

// ArchiveRequest is the body of POST /v0/archive.
type ArchiveRequest struct {
	IDs           []string `json:"ids"`
	Project       string   `json:"project"`
	StripRequests bool     `json:"strip_requests"` // drop api-request* from the copy (smaller, loses `context`)
	Unforget      bool     `json:"unforget,omitempty"`
}

func (s *Server) forgetSession(w http.ResponseWriter, r *http.Request) {
	rep, err := s.Inspect()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	res, err := s.Archive.Forget(rep, r.PathValue("id"))
	if err != nil {
		var nf *archive.NotFoundError
		if errors.As(err, &nf) {
			writeError(w, http.StatusNotFound, err.Error())
			return
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) archive(w http.ResponseWriter, r *http.Request) {
	var req ArchiveRequest
	if r.Body != nil && r.ContentLength != 0 {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody)).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "body must be JSON: "+err.Error())
			return
		}
	}
	rep, err := s.Inspect()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	results, err := s.ingest(rep, req)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, results)
}

// verify is GET /v0/archive/verify: what `skit archive --verify --json` prints.
func (s *Server) verify(w http.ResponseWriter, r *http.Request) {
	checks, err := s.Archive.Verify(r.URL.Query()["id"])
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, checks)
}

// ingest archives the requested sessions (all matching when IDs is empty).
func (s *Server) ingest(rep *catalog.Report, req ArchiveRequest) ([]archive.Result, error) {
	var targets []catalog.Located
	if len(req.IDs) > 0 {
		for _, id := range req.IDs {
			l, err := rep.Find(id)
			if err != nil {
				return nil, err
			}
			targets = append(targets, l)
		}
	} else {
		rep = s.Archive.FilterCatalog(rep)
		for _, l := range rep.Sessions() {
			if l.File.Kind == "main" && (req.Project == "" || strings.Contains(strings.ToLower(l.Project.Slug), strings.ToLower(req.Project))) {
				targets = append(targets, l)
			}
		}
	}
	results := []archive.Result{}
	for _, l := range targets {
		res, err := s.Archive.Ingest(l, archive.Options{StripRequests: req.StripRequests, Unforget: req.Unforget})
		if err != nil {
			s.Logf("archive %s: %v", l.File.ID, err)
			res.Action, res.Error = "failed", err.Error()
			if res.ID == "" {
				res.ID, res.Project = l.File.ID, l.Project.Slug
			}
		}
		results = append(results, res)
	}
	return results, nil
}
