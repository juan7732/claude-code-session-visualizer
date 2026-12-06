// Package mcp serves SessionKit over the Model Context Protocol (JSON-RPC 2.0
// over stdio) together with an interactive single-file MCP App resource
// (`ui://skit/app.html`, MIME `text/html;profile=mcp-app`) exposing both
// `aux_pane` and `global` sidebar entrypoints in Antigravity (#21).
package mcp

import (
	"bufio"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/juan7732/claude-code-session-visualizer/sessionkit/archive"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/catalog"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/home"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/now"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/search"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/stats"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/store"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/transcript"
)

// AppResourceURI is the MCP App UI resource identifier.
const AppResourceURI = "ui://skit/app.html"

// AppResourceMIME is the SEP-1865 MCP App resource MIME type.
const AppResourceMIME = "text/html;profile=mcp-app"

//go:embed app.html
var embeddedAppHTML string

// Server serves JSON-RPC 2.0 MCP requests over stdio.
type Server struct {
	Version  string
	Archive  *archive.Archive
	Inspect  func() (*catalog.Report, error)
	Embedder search.QueryEmbedder
	Logf     func(format string, args ...any)

	nowReader now.Reader
	vectors   search.Vectors
	writeMu   sync.Mutex
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// Serve processes newline-delimited JSON-RPC 2.0 messages from r and writes
// responses to w until EOF or ctx cancellation.
func (s *Server) Serve(ctx context.Context, r io.Reader, w io.Writer) error {
	if s.Inspect == nil {
		s.Inspect = catalog.Inspect
	}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 16<<20)
	for sc.Scan() {
		if err := ctx.Err(); err != nil {
			return err
		}
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var req rpcRequest
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			s.write(w, rpcResponse{
				JSONRPC: "2.0",
				ID:      json.RawMessage("null"),
				Error:   &rpcError{Code: -32700, Message: "parse error: " + err.Error()},
			})
			continue
		}
		// Notifications have no id and expect no response.
		if len(req.ID) == 0 {
			continue
		}
		res, rpcErr := s.dispatch(ctx, req.Method, req.Params)
		resp := rpcResponse{JSONRPC: "2.0", ID: req.ID}
		if rpcErr != nil {
			resp.Error = rpcErr
		} else {
			resp.Result = res
		}
		s.write(w, resp)
	}
	return sc.Err()
}

func (s *Server) write(w io.Writer, resp rpcResponse) {
	b, err := json.Marshal(resp)
	if err != nil {
		return
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, _ = w.Write(append(b, '\n'))
}

func (s *Server) dispatch(ctx context.Context, method string, raw json.RawMessage) (any, *rpcError) {
	switch method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(raw, &p)
		proto := "2025-03-26"
		switch p.ProtocolVersion {
		case "2025-06-18", "2025-03-26", "2024-11-05":
			proto = p.ProtocolVersion
		}
		ver := s.Version
		if ver == "" {
			ver = "0.6.1"
		}
		return map[string]any{
			"protocolVersion": proto,
			"capabilities": map[string]any{
				"tools":     map[string]any{"listChanged": false},
				"resources": map[string]any{"subscribe": false, "listChanged": false},
			},
			"serverInfo": map[string]any{
				"name":    "skit",
				"version": ver,
			},
		}, nil

	case "ping":
		return map[string]any{}, nil

	case "resources/list":
		return map[string]any{
			"resources": []map[string]any{
				{
					"uri":         AppResourceURI,
					"name":        "SessionKit Explorer",
					"description": "Interactive SessionKit explorer for Claude Code and Antigravity sessions, live activity, meaning search, chapters, and deliverables.",
					"mimeType":    AppResourceMIME,
					"_meta": map[string]any{
						"ui": map[string]any{"prefersBorder": false},
					},
				},
			},
		}, nil

	case "resources/templates/list":
		return map[string]any{"resourceTemplates": []any{}}, nil

	case "resources/read":
		var p struct {
			URI string `json:"uri"`
		}
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, &rpcError{Code: -32602, Message: "invalid params: " + err.Error()}
		}
		if p.URI != AppResourceURI {
			return nil, &rpcError{Code: -32602, Message: fmt.Sprintf("unknown resource URI %q", p.URI)}
		}
		html := embeddedAppHTML
		if override := os.Getenv("SKIT_MCP_APP_HTML"); override != "" {
			if b, err := os.ReadFile(override); err == nil && len(b) > 0 {
				html = string(b)
			}
		}
		return map[string]any{
			"contents": []map[string]any{
				{
					"uri":      AppResourceURI,
					"mimeType": AppResourceMIME,
					"text":     html,
					"_meta": map[string]any{
						"ui": map[string]any{"prefersBorder": false},
					},
				},
			},
		}, nil

	case "tools/list":
		return map[string]any{"tools": toolCatalog()}, nil

	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, &rpcError{Code: -32602, Message: "invalid tool call params: " + err.Error()}
		}
		res, err := s.callTool(ctx, p.Name, p.Arguments)
		if err != nil {
			if errors.Is(err, errUnknownTool) {
				return nil, &rpcError{Code: -32602, Message: err.Error()}
			}
			return map[string]any{
				"isError": true,
				"content": []map[string]any{
					{"type": "text", "text": err.Error()},
				},
			}, nil
		}
		return res, nil

	default:
		return nil, &rpcError{Code: -32601, Message: "method not found: " + method}
	}
}

var errUnknownTool = errors.New("unknown tool")

func toolCatalog() []map[string]any {
	uiMeta := map[string]any{
		"ui": map[string]any{"resourceUri": AppResourceURI},
	}
	entryMeta := map[string]any{
		"ui": map[string]any{"resourceUri": AppResourceURI},
		"com.google.antigravity/ui": map[string]any{
			"entrypoints": []map[string]any{
				{"type": "aux_pane", "title": "SessionKit"},
				{"type": "global", "title": "SessionKit"},
			},
		},
	}
	appOnlyMeta := map[string]any{
		"ui": map[string]any{"visibility": []string{"app"}},
	}

	return []map[string]any{
		{
			"name":        "open_skit",
			"description": "Open the interactive SessionKit explorer (inline, side pane, or full-page) to browse Claude Code and Antigravity sessions, live activity, meaning search, chapters, and artifacts.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"tab": map[string]any{
						"type":        "string",
						"enum":        []string{"sessions", "now", "search", "artifacts", "stats"},
						"description": "Initial tab to display.",
					},
					"session": map[string]any{
						"type":        "string",
						"description": "Optional session ID or prefix to open directly.",
					},
					"query": map[string]any{
						"type":        "string",
						"description": "Optional search query to run immediately.",
					},
				},
			},
			"_meta": entryMeta,
		},
		{
			"name":        "search_sessions",
			"description": "Search archived Claude Code and Antigravity sessions by keyword, meaning, or hybrid search.",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"query"},
				"properties": map[string]any{
					"query":   map[string]any{"type": "string", "description": "Words or natural-language question to search for."},
					"mode":    map[string]any{"type": "string", "enum": []string{"hybrid", "meaning", "keyword"}, "description": "Search mode (default: hybrid when vectors exist, else keyword)."},
					"harness": map[string]any{"type": "string", "enum": []string{"claude", "antigravity"}, "description": "Optional harness filter."},
					"project": map[string]any{"type": "string", "description": "Optional project substring filter."},
					"kind":    map[string]any{"type": "string", "description": "Optional segment kind filter (prompt, assistant, thinking, tool_result, file, summary)."},
					"limit":   map[string]any{"type": "integer", "description": "Maximum hits to return (default 15, max 40)."},
				},
			},
			"_meta": uiMeta,
		},
		{
			"name":        "session_summary",
			"description": "Inspect one Claude Code or Antigravity session's summary, chapters, recent turns, touched files, and artifacts (defaults to the latest session when id is omitted).",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"id":      map[string]any{"type": "string", "description": "Session ID or unique prefix (optional; defaults to latest session)."},
					"harness": map[string]any{"type": "string", "enum": []string{"claude", "antigravity"}},
				},
			},
			"_meta": uiMeta,
		},
		{
			"name":        "list_artifacts",
			"description": "List deliverable artifacts (plans, walkthroughs, Mermaid diagrams, HTML previews, images) across Antigravity and Claude Code sessions.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"session": map[string]any{"type": "string", "description": "Optional session ID or prefix."},
					"kind":    map[string]any{"type": "string", "description": "Optional artifact kind (markdown, html, image, data, other)."},
					"query":   map[string]any{"type": "string", "description": "Optional filename or summary filter."},
					"limit":   map[string]any{"type": "integer", "description": "Maximum artifacts to return (default 30)."},
				},
			},
			"_meta": uiMeta,
		},
		{
			"name":        "app_dashboard",
			"description": "App-only: load dashboard sessions, active now state, overview totals, and recent artifacts.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"harness": map[string]any{"type": "string"},
				},
			},
			"_meta": appOnlyMeta,
		},
		{
			"name":        "app_session_detail",
			"description": "App-only: load session detail, chapters, turns, files, and artifacts.",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"id"},
				"properties": map[string]any{
					"id": map[string]any{"type": "string"},
				},
			},
			"_meta": appOnlyMeta,
		},
		{
			"name":        "app_search",
			"description": "App-only: search archived sessions from the UI.",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"query"},
				"properties": map[string]any{
					"query":   map[string]any{"type": "string"},
					"mode":    map[string]any{"type": "string"},
					"harness": map[string]any{"type": "string"},
					"limit":   map[string]any{"type": "integer"},
				},
			},
			"_meta": appOnlyMeta,
		},
		{
			"name":        "app_read_artifact",
			"description": "App-only: read one artifact's text preview.",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"session", "path"},
				"properties": map[string]any{
					"session": map[string]any{"type": "string"},
					"path":    map[string]any{"type": "string"},
				},
			},
			"_meta": appOnlyMeta,
		},
	}
}

func (s *Server) callTool(ctx context.Context, name string, rawArgs json.RawMessage) (map[string]any, error) {
	if len(rawArgs) == 0 {
		rawArgs = []byte("{}")
	}
	switch name {
	case "open_skit":
		var args struct {
			Tab     string `json:"tab"`
			Session string `json:"session"`
			Query   string `json:"query"`
		}
		_ = json.Unmarshal(rawArgs, &args)
		dash, err := s.buildDashboard("")
		if err != nil {
			return nil, err
		}
		sc := map[string]any{
			"view":      "dashboard",
			"tab":       defaultStr(args.Tab, "sessions"),
			"dashboard": dash,
		}
		summaryLine := fmt.Sprintf("SessionKit ready: %d sessions indexed.", dash.Overview.Sessions)
		if args.Session != "" {
			if det, derr := s.buildSessionDetail(args.Session); derr == nil {
				sc["detail"] = det
				summaryLine = fmt.Sprintf("Opened session %s (%s).", det.Summary.ID[:min(8, len(det.Summary.ID))], det.Summary.Title)
			}
		} else if args.Query != "" {
			hits, modeUsed, note, serr := s.executeSearch(ctx, args.Query, "hybrid", "", "", "", 20)
			if serr == nil {
				sc["tab"] = "search"
				sc["query"] = args.Query
				sc["mode"] = modeUsed
				sc["hits"] = hits
				sc["note"] = note
				summaryLine = fmt.Sprintf("Found %d hits for %q (%s).", len(hits), args.Query, modeUsed)
			}
		}
		return toolResult(summaryLine, sc), nil

	case "search_sessions":
		var args struct {
			Query   string `json:"query"`
			Mode    string `json:"mode"`
			Harness string `json:"harness"`
			Project string `json:"project"`
			Kind    string `json:"kind"`
			Limit   int    `json:"limit"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return nil, err
		}
		if strings.TrimSpace(args.Query) == "" {
			return nil, errors.New("query is required")
		}
		limit := clamp(args.Limit, 15, 1, 40)
		hits, modeUsed, note, err := s.executeSearch(ctx, args.Query, defaultStr(args.Mode, "hybrid"), args.Harness, args.Project, args.Kind, limit)
		if err != nil {
			return nil, err
		}
		var sb strings.Builder
		fmt.Fprintf(&sb, "Found %d hit(s) for %q (mode: %s)", len(hits), args.Query, modeUsed)
		if note != "" {
			fmt.Fprintf(&sb, " [%s]", note)
		}
		sb.WriteString(":\n")
		for i, h := range hits {
			if i >= 10 {
				fmt.Fprintf(&sb, "… and %d more in SessionKit UI\n", len(hits)-10)
				break
			}
			fmt.Fprintf(&sb, "- [%s · %s · turn %d · %s] %s — %s\n",
				shortID(h.Session), h.Harness, h.Turn, h.Kind, h.Title, clipRunes(h.Snippet, 140))
		}
		return toolResult(strings.TrimSpace(sb.String()), map[string]any{
			"view":  "search",
			"query": args.Query,
			"mode":  modeUsed,
			"note":  note,
			"hits":  hits,
		}), nil

	case "session_summary":
		var args struct {
			ID      string `json:"id"`
			Harness string `json:"harness"`
		}
		_ = json.Unmarshal(rawArgs, &args)
		target := strings.TrimSpace(args.ID)
		if target == "" {
			rep, err := s.Inspect()
			if err != nil {
				return nil, err
			}
			rows, err := s.Archive.ListWithHarness(rep, "", args.Harness, true, 1, nil)
			if err != nil {
				return nil, err
			}
			if len(rows) == 0 {
				return nil, errors.New("no sessions found")
			}
			target = rows[0].ID
		}
		det, err := s.buildSessionDetail(target)
		if err != nil {
			return nil, err
		}
		text := fmt.Sprintf("Session %s (%s, %s): %d turns, %d actions, %d tool calls, active %s, %d chapters, %d artifacts.",
			shortID(det.Summary.ID), det.Summary.Harness, det.Summary.Title,
			det.Summary.Turns, det.Summary.Requests, det.Summary.ToolCalls,
			defaultStr(det.Summary.InTurns, det.Summary.Duration),
			len(det.Chapters), len(det.Artifacts))
		return toolResult(text, map[string]any{
			"view":   "session_detail",
			"detail": det,
		}), nil

	case "list_artifacts":
		var args struct {
			Session string `json:"session"`
			Kind    string `json:"kind"`
			Query   string `json:"query"`
			Limit   int    `json:"limit"`
		}
		_ = json.Unmarshal(rawArgs, &args)
		rep, err := s.Inspect()
		if err != nil {
			return nil, err
		}
		items, err := s.Archive.Artifacts(rep, store.ArtifactFilter{
			Session: args.Session,
			Kind:    args.Kind,
			Query:   args.Query,
		})
		if err != nil {
			return nil, err
		}
		limit := clamp(args.Limit, 30, 1, 100)
		if len(items) > limit {
			items = items[:limit]
		}
		var sb strings.Builder
		fmt.Fprintf(&sb, "%d artifact(s):\n", len(items))
		for i, it := range items {
			if i >= 15 {
				fmt.Fprintf(&sb, "… and %d more\n", len(items)-15)
				break
			}
			fmt.Fprintf(&sb, "- %s (%s, session %s: %s)\n", it.Name, it.Kind, shortID(it.Session), it.SessionTitle)
		}
		return toolResult(strings.TrimSpace(sb.String()), map[string]any{
			"view":      "artifacts",
			"artifacts": items,
		}), nil

	case "app_dashboard":
		var args struct {
			Harness string `json:"harness"`
		}
		_ = json.Unmarshal(rawArgs, &args)
		dash, err := s.buildDashboard(args.Harness)
		if err != nil {
			return nil, err
		}
		return toolResult("ok", dash), nil

	case "app_session_detail":
		var args struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil || strings.TrimSpace(args.ID) == "" {
			return nil, errors.New("id is required")
		}
		det, err := s.buildSessionDetail(args.ID)
		if err != nil {
			return nil, err
		}
		return toolResult("ok", det), nil

	case "app_search":
		var args struct {
			Query   string `json:"query"`
			Mode    string `json:"mode"`
			Harness string `json:"harness"`
			Limit   int    `json:"limit"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return nil, err
		}
		limit := clamp(args.Limit, 25, 1, 50)
		hits, modeUsed, note, err := s.executeSearch(ctx, args.Query, defaultStr(args.Mode, "hybrid"), args.Harness, "", "", limit)
		if err != nil {
			return nil, err
		}
		return toolResult("ok", map[string]any{
			"mode": modeUsed,
			"note": note,
			"hits": hits,
		}), nil

	case "app_read_artifact":
		var args struct {
			Session string `json:"session"`
			Path    string `json:"path"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return nil, err
		}
		rep, err := s.Inspect()
		if err != nil {
			return nil, err
		}
		resolved, err := s.Archive.Resolve(rep, args.Session)
		if err != nil {
			return nil, err
		}
		art, _, err := s.Archive.ReadArtifact(resolved, args.Path)
		if err != nil {
			return nil, err
		}
		// Keep MCP tool results well below the 1 MiB trajectory cap.
		if len(art.Text) > 128<<10 {
			art.Text = clipBytesUTF8(art.Text, 128<<10)
			art.Truncated = true
		}
		diskPath := ""
		for _, it := range s.Archive.SessionArtifacts(resolved) {
			if it.Name == args.Path {
				if it.SourcePath != "" {
					if _, serr := os.Stat(it.SourcePath); serr == nil {
						diskPath = it.SourcePath
					}
				}
				if diskPath == "" && it.ArchivePath != "" {
					if _, serr := os.Stat(it.ArchivePath); serr == nil {
						diskPath = it.ArchivePath
					}
				}
				break
			}
		}
		return toolResult("ok", map[string]any{
			"session":   art.Session,
			"name":      art.Name,
			"kind":      art.Kind,
			"summary":   art.Summary,
			"bytes":     art.Bytes,
			"exists":    art.Exists,
			"reason":    art.Reason,
			"truncated": art.Truncated,
			"text":      art.Text,
			"disk_path": diskPath,
		}), nil

	default:
		return nil, fmt.Errorf("%w: %s", errUnknownTool, name)
	}
}

type dashboardPayload struct {
	Sessions  []compactSession     `json:"sessions"`
	Now       now.Report           `json:"now"`
	Overview  compactOverview      `json:"overview"`
	Artifacts []store.ArtifactItem `json:"artifacts"`
}

type compactSession struct {
	ID        string   `json:"id"`
	Harness   string   `json:"harness"`
	Project   string   `json:"project"`
	Cwd       string   `json:"cwd,omitempty"`
	Title     string   `json:"title"`
	LastAt    string   `json:"last_at"`
	Duration  string   `json:"duration"`
	InTurns   string   `json:"in_turns,omitempty"`
	Turns     int      `json:"turns"`
	Requests  int      `json:"requests"`
	ToolCalls int      `json:"tool_calls"`
	CostUSD   *float64 `json:"cost_usd,omitempty"`
}

type compactOverview struct {
	Sessions int                 `json:"sessions"`
	Timezone string              `json:"timezone"`
	Totals   stats.Totals        `json:"totals"`
	Time     stats.TimeTotals    `json:"time"`
	Days     []stats.DayActivity `json:"days"`
}

func (s *Server) buildDashboard(harness string) (*dashboardPayload, error) {
	rep, err := s.Inspect()
	if err != nil {
		return nil, err
	}
	rows, err := s.Archive.ListWithHarness(rep, "", harness, true, 0, nil)
	if err != nil {
		return nil, err
	}
	sums := make([]stats.Summary, len(rows))
	for i, r := range rows {
		sums[i] = r.Summary
	}
	ov := stats.Overall(sums, home.LocalZone())
	days := ov.Days
	if len(days) > 30 {
		days = days[len(days)-30:]
	}

	limit := min(40, len(rows))
	sessions := make([]compactSession, 0, limit)
	for i := 0; i < limit; i++ {
		r := rows[i]
		sessions = append(sessions, compactSession{
			ID:        r.ID,
			Harness:   r.Harness,
			Project:   r.Project,
			Cwd:       r.Cwd,
			Title:     r.Title,
			LastAt:    r.LastAt.UTC().Format(time.RFC3339),
			Duration:  r.Duration,
			InTurns:   r.InTurns,
			Turns:     r.Turns,
			Requests:  r.Requests,
			ToolCalls: r.ToolCalls,
			CostUSD:   r.CostUSD,
		})
	}

	filteredRep := s.Archive.FilterCatalog(rep)
	var nowOut now.Report
	if nowRep, nerr := s.nowReader.Read(filteredRep, now.Options{
		Window:  2 * time.Hour,
		Harness: harness,
		Known:   func(id string) (string, string) { return s.Archive.Known(id) },
	}); nerr == nil && nowRep != nil {
		nowOut = *nowRep
		if len(nowOut.Sessions) > 20 {
			nowOut.Sessions = nowOut.Sessions[:20]
		}
	}

	arts, _ := s.Archive.Artifacts(rep, store.ArtifactFilter{})
	if len(arts) > 30 {
		arts = arts[:30]
	}

	return &dashboardPayload{
		Sessions: sessions,
		Now:      nowOut,
		Overview: compactOverview{
			Sessions: ov.Sessions,
			Timezone: ov.Timezone,
			Totals:   ov.Totals,
			Time:     ov.Time,
			Days:     days,
		},
		Artifacts: arts,
	}, nil
}

type sessionDetailPayload struct {
	Summary   compactSession           `json:"summary"`
	Chapters  []transcript.Chapter     `json:"chapters"`
	Turns     []compactTurn            `json:"turns"`
	Files     []transcript.FileTouched `json:"files"`
	Artifacts []store.ArtifactItem     `json:"artifacts"`
}

type compactTurn struct {
	Index     int    `json:"index"`
	Actions   int    `json:"actions"`
	ToolCalls int    `json:"tool_calls"`
	Prompt    string `json:"prompt,omitempty"`
	Reply     string `json:"reply,omitempty"`
}

func (s *Server) buildSessionDetail(query string) (*sessionDetailPayload, error) {
	rep, err := s.Inspect()
	if err != nil {
		return nil, err
	}
	resolved, err := s.Archive.Resolve(rep, query)
	if err != nil {
		return nil, err
	}
	rel := resolved.Relations()
	sum := stats.Compute(resolved.Session, resolved.Project, stats.Options{Relations: rel})

	turns := make([]compactTurn, 0, min(25, len(resolved.Session.Turns)))
	start := max(0, len(resolved.Session.Turns)-25)
	for _, t := range resolved.Session.Turns[start:] {
		var promptTxt, replyTxt string
		if t.Prompt != nil {
			promptTxt = clipRunes(strings.TrimSpace(t.Prompt.Text), 220)
		}
		for i := len(t.Actions) - 1; i >= 0; i-- {
			if txt := strings.TrimSpace(t.Actions[i].Text()); txt != "" {
				replyTxt = clipRunes(txt, 240)
				break
			}
		}
		turns = append(turns, compactTurn{
			Index:     t.Index,
			Actions:   len(t.Actions),
			ToolCalls: t.ToolCalls,
			Prompt:    promptTxt,
			Reply:     replyTxt,
		})
	}

	files := rel.Files
	if len(files) > 25 {
		files = files[:25]
	}
	arts := s.Archive.SessionArtifacts(resolved)
	if len(arts) > 25 {
		arts = arts[:25]
	}
	chapters := rel.Chapters
	if chapters == nil {
		chapters = []transcript.Chapter{}
	}

	return &sessionDetailPayload{
		Summary: compactSession{
			ID:        sum.ID,
			Harness:   sum.Harness,
			Project:   sum.Project,
			Cwd:       sum.Cwd,
			Title:     sum.Title,
			LastAt:    sum.LastAt.UTC().Format(time.RFC3339),
			Duration:  sum.Duration,
			InTurns:   sum.InTurns,
			Turns:     sum.Turns,
			Requests:  sum.Requests,
			ToolCalls: sum.ToolCalls,
			CostUSD:   sum.CostUSD,
		},
		Chapters:  chapters,
		Turns:     turns,
		Files:     files,
		Artifacts: arts,
	}, nil
}

func (s *Server) executeSearch(ctx context.Context, query, mode, harness, project, kind string, limit int) ([]search.Hit, string, string, error) {
	opt := search.Options{
		Mode:    mode,
		Harness: harness,
		Project: project,
		Kind:    kind,
		Limit:   limit,
		Vectors: &s.vectors,
	}
	if (mode == search.ModeMeaning || mode == search.ModeHybrid) && s.Embedder != nil {
		hits, err := search.Search(ctx, s.Archive.Store, s.Embedder, query, opt)
		if err == nil {
			return hits, mode, "", nil
		}
		// Fall back cleanly to keyword search when vectors or llama-server are unavailable.
		opt.Mode = search.ModeKeyword
		kwHits, kwErr := search.Run(s.Archive.Store, query, opt)
		if kwErr != nil {
			return nil, mode, "", err
		}
		return kwHits, search.ModeKeyword, "fell back to keyword search (" + err.Error() + ")", nil
	}
	opt.Mode = search.ModeKeyword
	hits, err := search.Run(s.Archive.Store, query, opt)
	if err != nil {
		return nil, search.ModeKeyword, "", err
	}
	note := ""
	if mode != search.ModeKeyword && s.Embedder == nil {
		note = "keyword mode (embedding sidecar not configured)"
	}
	return hits, search.ModeKeyword, note, nil
}

func toolResult(text string, structured any) map[string]any {
	return map[string]any{
		"content": []map[string]any{
			{"type": "text", "text": text},
		},
		"structuredContent": structured,
	}
}

func defaultStr(s, fallback string) string {
	if strings.TrimSpace(s) == "" {
		return fallback
	}
	return s
}

func clamp(v, def, lo, hi int) int {
	if v <= 0 {
		return def
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func shortID(id string) string {
	if len(id) <= 8 {
		return id
	}
	return id[:8]
}

func clipRunes(s string, maxRunes int) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	r := []rune(s)
	return string(r[:maxRunes]) + "…"
}

func clipBytesUTF8(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && s[cut]&0xC0 == 0x80 {
		cut--
	}
	return s[:cut]
}
