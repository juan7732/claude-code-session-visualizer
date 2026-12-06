package transcript

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/juan7732/claude-code-session-visualizer/sessionkit/pricing"
)

// HarnessClaude and HarnessAntigravity identify the harness that produced a session.
const (
	HarnessClaude      = "claude"
	HarnessAntigravity = "antigravity"
)

// SyntheticModel is the model name Claude Code uses for messages it generates
// itself (no API request behind them).
const SyntheticModel = "<synthetic>"

// Session is a parsed transcript: the records, the uuid tree, and the
// structures assembled from them.
type Session struct {
	ID      string `json:"id"`
	Harness string `json:"harness"`
	Path    string `json:"path,omitempty"`

	Title       string    `json:"title,omitempty"`
	Slug        string    `json:"slug,omitempty"`
	Cwd         string    `json:"cwd,omitempty"`  // first working directory
	Cwds        []string  `json:"cwds,omitempty"` // every distinct working directory, in order of first appearance
	GitBranch   string    `json:"git_branch,omitempty"`
	Versions    []string  `json:"versions,omitempty"`
	Entrypoints []string  `json:"entrypoints,omitempty"`
	FirstAt     time.Time `json:"first_at"`
	LastAt      time.Time `json:"last_at"`

	Records []*Record `json:"-"`
	Prompts []*Prompt `json:"prompts"`
	// Turns are the conversation's turns: a human turn is a prompt, and the agent
	// turn that answers it holds every Action the agent took until it stopped.
	Turns []*Turn `json:"turns"`
	// Actions are the agent's individual steps: one per API request, in order.
	Actions     []*Action     `json:"actions"`
	ToolCalls   []*ToolCall   `json:"tool_calls"`
	Compactions []*Compaction `json:"compactions"`
	Subagents   []*Subagent   `json:"subagents,omitempty"`
	PRLinks     []PRLink      `json:"pr_links,omitempty"`
	Cost        *CostState    `json:"cost,omitempty"`
	// OwnerAccount and OwnerOrg come from the session-owner record.
	OwnerAccount          string `json:"owner_account,omitempty"`
	OwnerOrg              string `json:"owner_org,omitempty"`
	BattleID              string `json:"battle_id,omitempty"`
	WinningConversationID string `json:"winning_conversation_id,omitempty"`
	// ParentSessionID is the session this transcript resumed or forked from;
	// ChildSessionIDs are sessions that resumed or forked from this one (#6).
	ParentSessionID string   `json:"parent_session_id,omitempty"`
	ChildSessionIDs []string `json:"child_session_ids,omitempty"`
	// Recovered is true when the transcript was reconstructed from a server pull
	// (e.g. a `teleported-from` record, #15). OriginHost names the machine where
	// it ran when inferred or imported from another host.
	Recovered         bool            `json:"recovered,omitempty"`
	OriginHost        string          `json:"origin_host,omitempty"`
	InferredCwd       string          `json:"inferred_cwd,omitempty"`
	TeleportedIntoCwd string          `json:"teleported_into_cwd,omitempty"`
	BrainDir          string          `json:"-"`
	SwarmPlanRaw      json.RawMessage `json:"-"`

	sessionIDsSeen   []string `json:"-"`
	explicitParentID string   `json:"-"`

	// Chain is the main line of the conversation, root to tip, as uuids.
	Chain []string `json:"-"`
	// Branches counts parents with more than one child (rewinds, forks).
	Branches int `json:"branches"`
	// UnknownTypes counts record types this parser does not model.
	UnknownTypes map[string]int `json:"unknown_types,omitempty"`
	// Partial is true when the file ended mid-line (still being written).
	Partial bool `json:"partial,omitempty"`

	Totals Totals `json:"totals"`

	byUUID map[string]*Record

	// Built on first use and kept (a parsed session is shared and read-only):
	// where each record is in Records, and which records hold the requests.
	positionsOnce sync.Once
	positions     map[*Record]int
	requestsOnce  sync.Once
	requests      requestRecords
}

// Record returns the record with the given uuid.
func (s *Session) Record(uuid string) *Record { return s.byUUID[uuid] }

// Duration is wall time from first to last record.
func (s *Session) Duration() time.Duration { return s.LastAt.Sub(s.FirstAt) }

// Prompt is one human message.
type Prompt struct {
	Index  int       `json:"index"`
	UUID   string    `json:"uuid"`
	At     time.Time `json:"at"`
	Text   string    `json:"text"`
	Images int       `json:"images"`
	// Context holds the text blocks the IDE or Claude Code injected into the
	// prompt (<ide_opened_file>, <ide_selection>, <system-reminder>…). They are
	// not the human's words, but they shaped what the model saw.
	Context []Block `json:"context,omitempty"`
	// Rewound is true when the prompt sits on a branch the conversation left
	// (a /rewind): it happened, but what came later does not follow from it.
	Rewound bool    `json:"rewound,omitempty"`
	Record  *Record `json:"-"`
}

// Action is one step of an agent turn: one API request, i.e. the assistant
// records sharing a requestId, with their blocks (thinking, text, tool_use) in
// order and usage counted once. Its tool calls run before the next action.
type Action struct {
	Index      int       `json:"index"`
	Turn       int       `json:"turn"` // index of the enclosing agent turn in Session.Turns
	RequestID  string    `json:"request_id"`
	MessageID  string    `json:"message_id,omitempty"`
	Model      string    `json:"model"`
	At         time.Time `json:"at"`
	StopReason string    `json:"stop_reason,omitempty"`
	// Cwd is the working directory recorded on the action's first record.
	Cwd string `json:"cwd,omitempty"`
	// Synthetic is true for messages Claude Code wrote itself (model "<synthetic>"):
	// shown on the timeline, not counted as requests. SyntheticKind says which:
	// "api_error" (the API could not be reached), "no_response" (a prompt that
	// needed no model reply), or "other".
	Synthetic     bool   `json:"synthetic,omitempty"`
	SyntheticKind string `json:"synthetic_kind,omitempty"`
	// Rewound is true when the action sits on a branch the conversation left.
	// Its usage was still spent and is still counted.
	Rewound       bool        `json:"rewound,omitempty"`
	Usage         Usage       `json:"usage"`
	CostUSD       *float64    `json:"cost_usd,omitempty"`
	CacheSavedUSD *float64    `json:"cache_saved_usd,omitempty"`
	Blocks        []Block     `json:"blocks"`
	Records       []*Record   `json:"-"`
	ToolCalls     []*ToolCall `json:"-"`
}

// Text returns the action's visible text blocks joined.
func (t *Action) Text() string {
	var sb strings.Builder
	for _, b := range t.Blocks {
		if b.Type == "text" {
			if sb.Len() > 0 {
				sb.WriteString("\n")
			}
			sb.WriteString(b.Text)
		}
	}
	return sb.String()
}

// Thinking returns the action's thinking blocks joined (empty when none).
func (t *Action) Thinking() string {
	var sb strings.Builder
	for _, b := range t.Blocks {
		if b.Type == "thinking" && b.Thinking != "" {
			if sb.Len() > 0 {
				sb.WriteString("\n\n")
			}
			sb.WriteString(b.Thinking)
		}
	}
	return sb.String()
}

// Turn is one turn of the conversation as a chat: the human's prompt (Origin
// "human") or a system-initiated message such as a task notification (Origin
// is then that origin), followed by every Action the agent took until it
// stopped. Compactions and errors that happened during the turn are attached.
type Turn struct {
	Index         int           `json:"index"`
	Origin        string        `json:"origin"`
	Prompt        *Prompt       `json:"prompt,omitempty"`
	StartAt       time.Time     `json:"start_at"`
	EndAt         time.Time     `json:"end_at"`
	Actions       []*Action     `json:"actions"`
	ToolCalls     int           `json:"tool_calls"`
	Usage         Usage         `json:"usage"`
	CostUSD       *float64      `json:"cost_usd,omitempty"`
	CacheSavedUSD *float64      `json:"cache_saved_usd,omitempty"`
	Compactions   []*Compaction `json:"compactions,omitempty"`
	APIErrors     int           `json:"api_errors,omitempty"`
	// Rewound is true when the whole turn sits on a branch the conversation
	// left: its prompt was rewound, or (with no prompt) every action was.
	Rewound bool `json:"rewound,omitempty"`
	// Inferred is true when the turn opened before any prompt in this file (a
	// resumed session whose earlier prompts live in an earlier transcript), cut
	// from missing-parent links, end_turn stops, or idle gaps (#6).
	Inferred bool `json:"inferred,omitempty"`
}

// Duration is the agent turn's wall time: from the prompt to the last action or tool result.
func (t *Turn) Duration() time.Duration {
	if t.EndAt.IsZero() || t.StartAt.IsZero() {
		return 0
	}
	return t.EndAt.Sub(t.StartAt)
}

// FinalText is the text of the turn's last non-synthetic action: what the agent said when it stopped.
func (t *Turn) FinalText() string {
	for i := len(t.Actions) - 1; i >= 0; i-- {
		if !t.Actions[i].Synthetic {
			if txt := t.Actions[i].Text(); txt != "" {
				return txt
			}
		}
	}
	return ""
}

// ToolCall pairs a tool_use block with the tool_result that answered it.
type ToolCall struct {
	ID      string          `json:"id"`
	Name    string          `json:"name"`
	Input   json.RawMessage `json:"input,omitempty"`
	At      time.Time       `json:"at"`
	EndedAt time.Time       `json:"ended_at,omitempty"`
	IsError bool            `json:"is_error,omitempty"`
	Paired  bool            `json:"paired"`
	Turn    int             `json:"turn"`   // enclosing agent turn
	Action  int             `json:"action"` // the action whose tool_use this is
	// Spilled is the path Claude Code recorded for a tool output too large for
	// the transcript (<session>/tool-results/<id>.txt). Resolve it with
	// Session.SpilledPath, since the recorded path is from the original machine.
	Spilled string `json:"spilled,omitempty"`
	// ResultHead is the first line of what came back, shortened: enough for a
	// transcript row to say what shaped the next step without fetching the
	// result. ResultBytes is the result's full size as text.
	ResultHead  string    `json:"result_head,omitempty"`
	ResultBytes int       `json:"result_bytes,omitempty"`
	Use         *Record   `json:"-"`
	Result      *Record   `json:"-"`
	ResultIdx   int       `json:"-"` // index of the tool_result block in Result.Message.Content
	Subagent    *Subagent `json:"-"`
}

// Result text, when paired.
func (c *ToolCall) ResultText() string {
	if c.Result == nil || c.Result.Message == nil || c.ResultIdx >= len(c.Result.Message.Content) {
		return ""
	}
	return c.Result.Message.Content[c.ResultIdx].PlainText()
}

// Compaction is a compact_boundary system record (or Antigravity CHECKPOINT)
// with the summary that followed it.
type Compaction struct {
	At            time.Time        `json:"at"`
	Metadata      *CompactMetadata `json:"metadata,omitempty"`
	Boundary      *Record          `json:"-"`
	Summary       *Record          `json:"-"`
	SummaryTxt    string           `json:"summary,omitempty"`
	Usage         *Usage           `json:"usage,omitempty"`
	Model         string           `json:"model,omitempty"`
	CostUSD       *float64         `json:"cost_usd,omitempty"`
	CacheSavedUSD *float64         `json:"cache_saved_usd,omitempty"`
}

// Subagent is a transcript under <session>/subagents/.
type Subagent struct {
	AgentID   string        `json:"agent_id"`
	Path      string        `json:"path"`
	ToolUseID string        `json:"tool_use_id,omitempty"`
	Meta      *SubagentMeta `json:"meta,omitempty"`
	Session   *Session      `json:"session"`
}

// SubagentMeta is agent-<id>.meta.json.
type SubagentMeta struct {
	AgentType   string `json:"agent_type"`
	Description string `json:"description"`
	ToolUseID   string `json:"tool_use_id"`
	SpawnDepth  int    `json:"spawn_depth"`
	Model       string `json:"model"`
	Finished    bool   `json:"finished"`
}

func (m *SubagentMeta) UnmarshalJSON(data []byte) error {
	type plain SubagentMeta
	var aux struct {
		plain
		CamelAgentType  string `json:"agentType"`
		CamelToolUseID  string `json:"toolUseId"`
		CamelSpawnDepth int    `json:"spawnDepth"`
	}
	if err := lenient(json.Unmarshal(data, &aux)); err != nil {
		return err
	}
	*m = SubagentMeta(aux.plain)
	if m.AgentType == "" {
		m.AgentType = aux.CamelAgentType
	}
	if m.ToolUseID == "" {
		m.ToolUseID = aux.CamelToolUseID
	}
	if m.SpawnDepth == 0 {
		m.SpawnDepth = aux.CamelSpawnDepth
	}
	return nil
}

// Totals are the exact counts the parser eval pins.
type Totals struct {
	Records          int `json:"records"`
	Malformed        int `json:"malformed"`
	Mismatched       int `json:"mismatched,omitempty"` // records kept with a field of an unexpected type left out
	Prompts          int `json:"prompts"`
	Requests         int `json:"requests"`
	AssistantRecords int `json:"assistant_records"`
	UserRecords      int `json:"user_records"`
	Attachments      int `json:"attachments"`
	ToolCalls        int `json:"tool_calls"`
	ToolResults      int `json:"tool_results"`
	UnpairedToolUses int `json:"unpaired_tool_uses"`
	ToolErrors       int `json:"tool_errors"`
	Images           int `json:"images"`
	Compactions      int `json:"compactions"`
	APIErrors        int `json:"api_errors"`
	Turns            int `json:"turns"`                    // agent turns answering a human prompt
	SystemTurns      int `json:"system_turns"`             // agent turns started by something else (task notifications…)
	InferredTurns    int `json:"inferred_turns,omitempty"` // of SystemTurns, pre-resume turns inferred without an explicit prompt record
	// Rewound turns and actions sit on branches the conversation left. Every
	// other count and Usage include them: the work was done and paid for.
	RewoundTurns    int            `json:"rewound_turns"`
	RewoundActions  int            `json:"rewound_actions"`
	RewoundUsage    Usage          `json:"rewound_usage"`
	Synthetic       int            `json:"synthetic_messages"`
	SyntheticErrors int            `json:"synthetic_api_errors"`
	InjectedBlocks  int            `json:"injected_blocks"`
	APIRequests     int            `json:"api_request_records"`
	Subagents       int            `json:"subagents"`
	Usage           Usage          `json:"usage"`
	Models          map[string]int `json:"models"`
	Tools           map[string]int `json:"tools"`
	Types           map[string]int `json:"types"`
}

// Parse reads a transcript stream and builds the session. Subagents are not
// loaded; use Load for a file on disk.
func Parse(r io.Reader) (*Session, error) {
	recs, err := ReadAll(r)
	partial := errors.Is(err, ErrPartialLine)
	if err != nil && !partial {
		return nil, err
	}
	s := Build(recs)
	s.Partial = partial
	return s, nil
}

// Load parses the file at path and its subagents directory
// (<dir>/<session-id>/subagents/agent-*.jsonl).
//
// DECISION (issue #11): the file's canonical session ID is always authoritative.
// Forked, copied or resumed transcripts can carry an earlier sessionId on some
// records; letting s.ID take that value disagreed with catalog/store IDs and
// broke foreign-key references on segments.
func Load(path string) (*Session, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var s *Session
	if isAntigravityPath(path) {
		s, err = ParseAntigravity(f)
	} else {
		s, err = Parse(f)
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	s.Path = path
	if id := fileSessionID(path); id != "" {
		s.SetCanonicalID(id)
	}
	if s.Harness != HarnessAntigravity {
		if err := s.loadSubagents(filepath.Join(filepath.Dir(path), s.ID, "subagents")); err != nil {
			return nil, err
		}
	}
	return s, nil
}

// SetCanonicalID sets s.ID from its authoritative filename or catalog entry and
// updates ParentSessionID from any earlier sessionId recorded inside the file (#6, #11).
func (s *Session) SetCanonicalID(id string) {
	if id == "" {
		return
	}
	s.ID = id
	if s.explicitParentID != "" && s.explicitParentID != id {
		s.ParentSessionID = s.explicitParentID
		return
	}
	s.ParentSessionID = ""
	for _, seen := range s.sessionIDsSeen {
		if seen != "" && seen != id {
			s.ParentSessionID = seen
		}
	}
}

// fileSessionID extracts the canonical session ID from a transcript file path,
// matching catalog's main, orphaned, superseded, and Antigravity brain naming rules.
func fileSessionID(path string) string {
	clean := filepath.Clean(path)
	logsDir := filepath.Dir(clean)
	sysDir := filepath.Dir(logsDir)
	if filepath.Base(logsDir) == "logs" && filepath.Base(sysDir) == ".system_generated" {
		return strings.ToLower(filepath.Base(filepath.Dir(sysDir)))
	}
	base := filepath.Base(clean)
	if strings.HasSuffix(base, ".jsonl.zst") {
		return strings.TrimSuffix(base, ".jsonl.zst")
	}
	if i := strings.Index(base, ".orphaned-"); i > 0 && strings.HasSuffix(base, ".jsonl") {
		return base[:i]
	}
	if i := strings.Index(base, ".jsonl.superseded-"); i > 0 {
		return base[:i]
	}
	return strings.TrimSuffix(base, ".jsonl")
}

func (s *Session) loadSubagents(dir string) error {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".jsonl") {
			continue
		}
		p := filepath.Join(dir, name)
		f, err := os.Open(p)
		if err != nil {
			return err
		}
		sub, err := Parse(f)
		f.Close()
		if err != nil {
			return fmt.Errorf("%s: %w", p, err)
		}
		sub.Path = p
		sa := &Subagent{Path: p, Session: sub, AgentID: strings.TrimSuffix(strings.TrimPrefix(name, "agent-"), ".jsonl")}
		if len(sub.Records) > 0 && sub.Records[0].AgentID != "" {
			sa.AgentID = sub.Records[0].AgentID
		}
		if b, err := os.ReadFile(strings.TrimSuffix(p, ".jsonl") + ".meta.json"); err == nil {
			var m SubagentMeta
			if json.Unmarshal(b, &m) == nil {
				sa.Meta = &m
				sa.ToolUseID = m.ToolUseID
			}
		}
		s.AttachSubagent(sa)
	}
	return nil
}

// AttachSubagent links a subagent to the tool call that spawned it (by
// ToolUseID) and adds it to the session. Used by Load and by the archive.
func (s *Session) AttachSubagent(sa *Subagent) {
	for _, c := range s.ToolCalls {
		if sa.ToolUseID != "" && c.ID == sa.ToolUseID {
			c.Subagent = sa
			break
		}
	}
	s.Subagents = append(s.Subagents, sa)
	sort.Slice(s.Subagents, func(i, j int) bool { return s.Subagents[i].AgentID < s.Subagents[j].AgentID })
	s.Totals.Subagents = len(s.Subagents)
}

// ApplyPricing computes API-equivalent USD costs and prompt-cache savings on
// every action, turn, and subagent session using tb (or pricing.Starter() when nil).
func (s *Session) ApplyPricing(tb *pricing.Table) {
	if tb == nil {
		tb = pricing.Starter()
	}
	for _, a := range s.Actions {
		model := a.Model
		if a.Synthetic {
			model = SyntheticModel
		}
		if cost, saved, ok := tb.Compute(model, a.Usage.PricingTokens()); ok {
			c, sv := cost, saved
			a.CostUSD, a.CacheSavedUSD = &c, &sv
		} else {
			a.CostUSD, a.CacheSavedUSD = nil, nil
		}
	}
	for _, c := range s.Compactions {
		if c.Usage == nil {
			c.CostUSD, c.CacheSavedUSD = nil, nil
			continue
		}
		if cost, saved, ok := tb.Compute(c.Model, c.Usage.PricingTokens()); ok {
			co, sv := cost, saved
			c.CostUSD, c.CacheSavedUSD = &co, &sv
		} else {
			c.CostUSD, c.CacheSavedUSD = nil, nil
		}
	}
	for _, t := range s.Turns {
		hasCompactionUsage := false
		for _, c := range t.Compactions {
			if c.Usage != nil {
				hasCompactionUsage = true
				break
			}
		}
		if len(t.Actions) == 0 && !hasCompactionUsage {
			t.CostUSD, t.CacheSavedUSD = nil, nil
			continue
		}
		var cost, saved float64
		known := true
		for _, a := range t.Actions {
			if a.CostUSD == nil || a.CacheSavedUSD == nil {
				known = false
				break
			}
			cost += *a.CostUSD
			saved += *a.CacheSavedUSD
		}
		if known {
			for _, c := range t.Compactions {
				if c.Usage == nil {
					continue
				}
				if c.CostUSD == nil || c.CacheSavedUSD == nil {
					known = false
					break
				}
				cost += *c.CostUSD
				saved += *c.CacheSavedUSD
			}
		}
		if known {
			t.CostUSD, t.CacheSavedUSD = &cost, &saved
		} else {
			t.CostUSD, t.CacheSavedUSD = nil, nil
		}
	}
	for _, sa := range s.Subagents {
		if sa.Session != nil {
			sa.Session.ApplyPricing(tb)
		}
	}
}
