package transcript

import (
	"sort"
	"strings"

	"github.com/juan7732/claude-code-session-visualizer/sessionkit/pricing"
)

// Build assembles a Session from records in file order.
func Build(recs []*Record) *Session {
	if isAntigravityRecords(recs) {
		return BuildAntigravity(recs)
	}
	s := &Session{
		Harness:      HarnessClaude,
		Records:      recs,
		byUUID:       make(map[string]*Record, len(recs)),
		UnknownTypes: map[string]int{},
	}
	s.Totals.Models = map[string]int{}
	s.Totals.Tools = map[string]int{}
	s.Totals.Types = map[string]int{}
	versions, entrypoints, seenCwd := map[string]bool{}, map[string]bool{}, map[string]bool{}
	seenSessionID := map[string]bool{}
	calls := map[string]*ToolCall{}
	actionsByReq := map[string]*Action{}
	var leaf string
	var pendingCompaction *Compaction
	for _, r := range recs {
		if r.Type == "teleported-from" {
			s.Recovered = true
			break
		}
	}

	for _, r := range recs {
		s.Totals.Records++
		s.Totals.Types[r.Type]++
		if r.UUID != "" {
			s.byUUID[r.UUID] = r
		}
		if r.SessionID != "" && !seenSessionID[r.SessionID] {
			seenSessionID[r.SessionID] = true
			s.sessionIDsSeen = append(s.sessionIDsSeen, r.SessionID)
		}
		if s.explicitParentID == "" {
			switch {
			case r.ForkedFrom != nil && r.ForkedFrom.SessionID != "":
				s.explicitParentID = r.ForkedFrom.SessionID
			case r.ParentSessionID != "":
				s.explicitParentID = r.ParentSessionID
			case r.ResumedFromID != "":
				s.explicitParentID = r.ResumedFromID
			}
		}
		if !r.Timestamp.IsZero() {
			if s.FirstAt.IsZero() || r.Timestamp.Before(s.FirstAt) {
				s.FirstAt = r.Timestamp
			}
			if r.Timestamp.After(s.LastAt) {
				s.LastAt = r.Timestamp
			}
		}
		if r.Cwd != "" {
			if s.Cwd == "" {
				s.Cwd = r.Cwd
			}
			if !seenCwd[r.Cwd] {
				seenCwd[r.Cwd] = true
				s.Cwds = append(s.Cwds, r.Cwd)
			}
		}
		if r.GitBranch != "" {
			s.GitBranch = r.GitBranch
		}
		if r.Slug != "" {
			s.Slug = r.Slug
		}
		if r.Version != "" {
			versions[r.Version] = true
		}
		if r.Entrypoint != "" {
			entrypoints[r.Entrypoint] = true
		}

		if r.Mismatch != nil {
			s.Totals.Mismatched++
		}
		switch r.Type {
		case MalformedType:
			s.Totals.Malformed++
		case "user":
			s.Totals.UserRecords++
			s.addUser(r, calls, pendingCompaction)
			if pendingCompaction != nil && r.IsCompactSummary {
				pendingCompaction = nil
			}
		case "assistant":
			s.Totals.AssistantRecords++
			s.addAssistant(r, actionsByReq, calls)
		case "system":
			switch r.Subtype {
			case "api_error":
				s.Totals.APIErrors++
			case "compact_boundary":
				c := &Compaction{At: r.Timestamp, Metadata: r.CompactMetadata, Boundary: r}
				s.Compactions = append(s.Compactions, c)
				s.Totals.Compactions++
				pendingCompaction = c
			}
		case "attachment":
			s.Totals.Attachments++
		case "ai-title":
			if r.AITitle != "" {
				s.Title = r.AITitle
			}
		case "last-prompt":
			if r.LeafUUID != "" {
				leaf = r.LeafUUID
			}
		case "cost-state":
			var c CostState
			if r.Decode(&c) == nil {
				s.Cost = &c
			}
		case "pr-link":
			var p PRLink
			if r.Decode(&p) == nil && p.URL != "" {
				s.PRLinks = append(s.PRLinks, p)
			}
		case "api-request", "api-request-blob", "api-request-shape":
			s.Totals.APIRequests++
		case "session-owner":
			var o struct {
				Account string `json:"accountUuid"`
				Org     string `json:"organizationUuid"`
			}
			if r.Decode(&o) == nil {
				s.OwnerAccount, s.OwnerOrg = o.Account, o.Org
			}
		case "teleported-from":
			s.Recovered = true
		case "queue-operation", "bridge-session", "atis-latch", "mode", "permission-mode",
			"tools-used", "file-history-snapshot", "file-history-delta":
			// known, not modelled yet
		default:
			s.UnknownTypes[r.Type]++
		}
	}

	for _, c := range s.ToolCalls {
		if !c.Paired {
			s.Totals.UnpairedToolUses++
		}
	}
	if len(s.sessionIDsSeen) > 0 {
		s.SetCanonicalID(s.sessionIDsSeen[len(s.sessionIDsSeen)-1])
	} else if s.explicitParentID != "" {
		s.ParentSessionID = s.explicitParentID
	}
	s.Versions = sortedKeys(versions)
	s.Entrypoints = sortedKeys(entrypoints)
	s.buildChain(leaf)
	s.markRewound()
	s.groupTurns(actionsByReq)
	if s.Recovered {
		s.inferTeleportedOrigin()
	}
	s.ApplyPricing(pricing.Starter())
	s.noNullLists()
	return s
}

func (s *Session) addUser(r *Record, calls map[string]*ToolCall, pending *Compaction) {
	if r.Message == nil {
		return
	}
	if r.IsCompactSummary && pending != nil {
		pending.Summary = r
		pending.SummaryTxt = contentText(r.Message.Content)
	}
	images := 0
	hasToolResult := false
	for i, b := range r.Message.Content {
		switch b.Type {
		case "image":
			images++
		case "tool_result":
			hasToolResult = true
			s.Totals.ToolResults++
			for _, inner := range b.Content {
				if inner.Type == "image" {
					images++
				}
			}
			if c, ok := calls[b.ToolUseID]; ok {
				c.Result, c.ResultIdx, c.Paired, c.EndedAt, c.IsError = r, i, true, r.Timestamp, b.IsError
				text := b.PlainText()
				c.Spilled = spilledPath(r.ToolUseResult, text)
				c.ResultHead, c.ResultBytes = headLine(text, maxResultHead), len(text)
				if b.IsError {
					s.Totals.ToolErrors++
				}
			}
		}
	}
	s.Totals.Images += images
	if r.TurnStarter() == "human" && !hasToolResult && !r.IsCompactSummary && !r.IsMeta {
		text, injected := splitPrompt(r.Message.Content)
		p := &Prompt{Index: len(s.Prompts), UUID: r.UUID, At: r.Timestamp, Text: text, Images: images, Context: injected, Record: r}
		s.Prompts = append(s.Prompts, p)
		s.Totals.Prompts++
		s.Totals.InjectedBlocks += len(injected)
	}
}

func (s *Session) addAssistant(r *Record, actions map[string]*Action, calls map[string]*ToolCall) {
	if r.Message == nil {
		return
	}
	key := s.actionKey(r)
	t, ok := actions[key]
	if !ok {
		t = &Action{Index: len(s.Actions), RequestID: r.RequestID, MessageID: r.Message.ID, Model: r.Message.Model, At: r.Timestamp, Cwd: r.Cwd,
			Synthetic: r.Message.Model == SyntheticModel}
		if r.Message.Usage != nil {
			t.Usage = *r.Message.Usage
			s.Totals.Usage.Add(t.Usage)
		}
		actions[key] = t
		s.Actions = append(s.Actions, t)
		if t.Synthetic {
			t.SyntheticKind = syntheticKind(r)
			s.Totals.Synthetic++
			if t.SyntheticKind == "api_error" {
				s.Totals.SyntheticErrors++
			}
		} else {
			s.Totals.Requests++
			s.Totals.Models[r.Message.Model]++
		}
	}
	if r.Message.StopReason != "" {
		t.StopReason = r.Message.StopReason
	}
	t.Records = append(t.Records, r)
	for _, b := range r.Message.Content {
		if b.Type == "tool_use" {
			c := &ToolCall{ID: b.ID, Name: b.Name, Input: b.Input, At: r.Timestamp, Use: r}
			calls[b.ID] = c
			s.ToolCalls = append(s.ToolCalls, c)
			t.ToolCalls = append(t.ToolCalls, c)
			s.Totals.ToolCalls++
			s.Totals.Tools[b.Name]++
		}
	}
	// Blocks arrive one record per block, in apiBlockIndex order; keep file order
	// but sort by index when it is present and disagrees.
	t.Blocks = append(t.Blocks, r.Message.Content...)
	if len(t.Records) > 1 && r.APIBlockIndex < t.Records[len(t.Records)-2].APIBlockIndex {
		sort.SliceStable(t.Records, func(i, j int) bool { return t.Records[i].APIBlockIndex < t.Records[j].APIBlockIndex })
		t.Blocks = t.Blocks[:0]
		for _, rec := range t.Records {
			t.Blocks = append(t.Blocks, rec.Message.Content...)
		}
	}
}

// noNullLists makes every list in the session document a list. A nil slice is
// `null` in JSON, and a client should not have to tell "none" from "absent":
// a session with no prompts has an empty list of prompts.
func (s *Session) noNullLists() {
	if s.Prompts == nil {
		s.Prompts = []*Prompt{}
	}
	if s.Turns == nil {
		s.Turns = []*Turn{}
	}
	if s.Actions == nil {
		s.Actions = []*Action{}
	}
	if s.ToolCalls == nil {
		s.ToolCalls = []*ToolCall{}
	}
	if s.Compactions == nil {
		s.Compactions = []*Compaction{}
	}
	for _, t := range s.Turns {
		if t.Actions == nil {
			t.Actions = []*Action{}
		}
	}
	for _, a := range s.Actions {
		if a.Blocks == nil {
			a.Blocks = []Block{}
		}
	}
}

// maxResultHead caps ToolCall.ResultHead, in runes.
const maxResultHead = 200

// headLine is the first non-empty line of text with its whitespace collapsed,
// cut to max runes with an ellipsis.
func headLine(text string, max int) string {
	for _, line := range strings.Split(text, "\n") {
		line = strings.Join(strings.Fields(line), " ")
		if line == "" {
			continue
		}
		if r := []rune(line); len(r) > max {
			return string(r[:max-1]) + "…"
		}
		return line
	}
	return ""
}

// injectedPrefixes mark text blocks the IDE or Claude Code added to a human
// prompt (open file, selection, system reminders). They stay in the record but
// are left out of the prompt's display text.
var injectedPrefixes = []string{
	"<ide_opened_file>",
	"<ide_selection>",
	"<system-reminder>",
	"<ide_diagnostics>",
	"<ADDITIONAL_METADATA>",
	"<USER_SETTINGS_CHANGE>",
	"<CONTEXT_SUMMARY>",
	"<EPHEMERAL_MESSAGE>",
	"<BROWSER_HOST_FACTS>",
}

func isInjected(text string) bool {
	t := strings.TrimSpace(text)
	for _, p := range injectedPrefixes {
		if strings.HasPrefix(t, p) {
			return true
		}
	}
	return false
}

// syntheticKind classifies a synthetic assistant message.
func syntheticKind(r *Record) string {
	if r.IsAPIErrorMessage {
		return "api_error"
	}
	text := strings.TrimSpace(contentText(r.Message.Content))
	switch {
	case strings.HasPrefix(text, "API Error"):
		return "api_error"
	case text == "No response requested.":
		return "no_response"
	}
	return "other"
}

// InjectedKind names an injected block by its leading tag: "ide_opened_file",
// "ide_selection", "system-reminder"…; "" when the block is not injected.
func InjectedKind(text string) string {
	t := strings.TrimSpace(text)
	for _, p := range injectedPrefixes {
		if strings.HasPrefix(t, p) {
			return strings.Trim(p, "<>")
		}
	}
	return ""
}

// splitPrompt separates a human prompt into its own text and the blocks that
// were injected around it.
func splitPrompt(blocks Blocks) (string, []Block) {
	var sb strings.Builder
	var injected []Block
	for _, b := range blocks {
		if b.Type != "text" {
			continue
		}
		if isInjected(b.Text) {
			injected = append(injected, b)
			continue
		}
		if sb.Len() > 0 {
			sb.WriteString("\n")
		}
		sb.WriteString(b.Text)
	}
	return sb.String(), injected
}

func contentText(blocks Blocks) string {
	var sb strings.Builder
	for _, b := range blocks {
		if b.Type == "text" && !isInjected(b.Text) {
			if sb.Len() > 0 {
				sb.WriteString("\n")
			}
			sb.WriteString(b.Text)
		}
	}
	return sb.String()
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
