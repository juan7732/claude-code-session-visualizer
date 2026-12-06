package transcript

import (
	"encoding/json"
	"math"
	"strings"
	"time"
)

// Chapter is one explicit phase of a session's work, extracted from Antigravity's
// `update_steps` / `update_focus` calls (or Claude Code's `TodoWrite` checklist)
// with exact action boundaries, active duration, token usage, and API-equivalent
// USD value over `[StartAction .. EndAction]`. Pending chapters not yet started
// have StartAction = -1 and EndAction = -1.
type Chapter struct {
	Index           int       `json:"index"`
	Kind            string    `json:"kind"` // "step" or "focus"
	Title           string    `json:"title"`
	Status          string    `json:"status"` // "done", "in_progress", "pending", "skipped", "failed"
	StartTurn       int       `json:"start_turn"`
	EndTurn         int       `json:"end_turn"`
	StartAction     int       `json:"start_action"`
	EndAction       int       `json:"end_action"`
	StartAt         time.Time `json:"start_at,omitempty"`
	EndAt           time.Time `json:"end_at,omitempty"`
	Seconds         float64   `json:"seconds"`
	Actions         int       `json:"actions"`
	ToolCalls       int       `json:"tool_calls"`
	ToolErrors      int       `json:"tool_errors,omitempty"`
	InputTokens     int       `json:"input_tokens"`
	OutputTokens    int       `json:"output_tokens"`
	CacheReadTokens int       `json:"cache_read_tokens"`
	CostUSD         *float64  `json:"cost_usd,omitempty"`
	Focus           []string  `json:"focus,omitempty"`
}

// FocusEvent is one live status phrase set via `update_focus`.
type FocusEvent struct {
	Action int       `json:"action"`
	Turn   int       `json:"turn"`
	At     time.Time `json:"at"`
	Focus  string    `json:"focus"`
}

type stepEntry struct {
	title  string
	status string
}

type trackedStep struct {
	title       string
	norm        string
	status      string
	startAction int
	endAction   int
	closed      bool
}

func normalizeStepStatus(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "done", "completed", "complete":
		return "done"
	case "in_progress", "in-progress", "active", "running":
		return "in_progress"
	case "skipped", "cancelled", "canceled":
		return "skipped"
	case "failed", "error":
		return "failed"
	default:
		return "pending"
	}
}

func isTerminalStepStatus(st string) bool {
	return st == "done" || st == "skipped" || st == "failed"
}

func parseStepCall(name string, raw json.RawMessage) ([]stepEntry, bool) {
	switch name {
	case "update_steps":
		var in struct {
			Steps []struct {
				Title  string `json:"title"`
				Status string `json:"status"`
			} `json:"steps"`
		}
		if json.Unmarshal(raw, &in) != nil || len(in.Steps) == 0 {
			return nil, false
		}
		out := make([]stepEntry, 0, len(in.Steps))
		for _, s := range in.Steps {
			t := strings.TrimSpace(s.Title)
			if t == "" {
				continue
			}
			out = append(out, stepEntry{title: t, status: normalizeStepStatus(s.Status)})
		}
		return out, len(out) > 0
	case "TodoWrite":
		var in struct {
			Todos []struct {
				Content string `json:"content"`
				Title   string `json:"title"`
				Status  string `json:"status"`
			} `json:"todos"`
		}
		if json.Unmarshal(raw, &in) != nil || len(in.Todos) == 0 {
			return nil, false
		}
		out := make([]stepEntry, 0, len(in.Todos))
		for _, td := range in.Todos {
			t := strings.TrimSpace(firstNonEmpty(td.Content, td.Title))
			if t == "" {
				continue
			}
			out = append(out, stepEntry{title: t, status: normalizeStepStatus(td.Status)})
		}
		return out, len(out) > 0
	default:
		return nil, false
	}
}

func parseFocusCall(name string, raw json.RawMessage) (string, bool) {
	if name != "update_focus" {
		return "", false
	}
	var in struct {
		Focus string `json:"focus"`
	}
	if json.Unmarshal(raw, &in) != nil {
		return "", false
	}
	f := strings.TrimSpace(in.Focus)
	return f, f != ""
}

func deriveChapters(s *Session, spans []ActionSpan) ([]Chapter, []FocusEvent) {
	var focusEvents []FocusEvent
	var archived []*trackedStep
	var active []*trackedStep
	prevCallAction := 0
	lastClosedEnd := -1

	flushActive := func(beforeAction int) {
		for _, st := range active {
			if st.startAction >= 0 && !st.closed {
				st.endAction = max(st.startAction, beforeAction)
				st.closed = true
			}
			// Keep every step that actually started (or finished); drop unstarted
			// pending steps from a superseded checklist when a new checklist replaces it.
			if st.startAction >= 0 || isTerminalStepStatus(st.status) {
				if st.startAction < 0 {
					st.startAction = max(0, beforeAction)
					st.endAction = st.startAction
				}
				lastClosedEnd = max(lastClosedEnd, st.endAction)
				archived = append(archived, st)
			}
		}
		active = nil
	}

	for _, c := range s.ToolCalls {
		if c.IsError || c.Action < 0 || c.Action >= len(s.Actions) {
			continue
		}
		if f, ok := parseFocusCall(c.Name, c.Input); ok {
			if len(focusEvents) == 0 || focusEvents[len(focusEvents)-1].Focus != f {
				focusEvents = append(focusEvents, FocusEvent{Action: c.Action, Turn: c.Turn, At: c.At, Focus: f})
			}
			continue
		}
		entries, ok := parseStepCall(c.Name, c.Input)
		if !ok {
			continue
		}

		// Check whether this call updates the current checklist or starts a fresh one
		// (e.g. a later user request in the same conversation).
		if len(active) > 0 {
			overlap := false
			byNorm := map[string]bool{}
			for _, st := range active {
				byNorm[st.norm] = true
			}
			for _, e := range entries {
				if byNorm[strings.ToLower(e.title)] {
					overlap = true
					break
				}
			}
			if !overlap {
				flushActive(max(0, c.Action-1))
			}
		}

		anyStarting := false
		for _, e := range entries {
			if e.status == "in_progress" {
				anyStarting = true
				break
			}
		}

		used := make([]bool, len(active))
		nextActive := make([]*trackedStep, 0, len(entries))
		for _, e := range entries {
			norm := strings.ToLower(e.title)
			matchIdx := -1
			for idx, old := range active {
				if !used[idx] && old.norm == norm {
					matchIdx = idx
					break
				}
			}
			var st *trackedStep
			if matchIdx >= 0 {
				used[matchIdx] = true
				st = active[matchIdx]
				st.title = e.title
			} else {
				st = &trackedStep{title: e.title, norm: norm, status: "pending", startAction: -1, endAction: -1}
			}

			switch {
			case e.status == "in_progress":
				if st.startAction < 0 {
					st.startAction = c.Action
				}
				st.closed = false
				st.endAction = -1
				st.status = "in_progress"
			case isTerminalStepStatus(e.status):
				st.status = e.status
				if !st.closed {
					if st.startAction < 0 {
						st.startAction = max(lastClosedEnd+1, prevCallAction)
						if st.startAction > c.Action {
							st.startAction = c.Action
						}
					}
					endAt := c.Action
					if anyStarting && c.Action > st.startAction {
						endAt = c.Action - 1
					}
					st.endAction = max(st.startAction, endAt)
					st.closed = true
					lastClosedEnd = max(lastClosedEnd, st.endAction)
				}
			default:
				st.status = "pending"
			}
			nextActive = append(nextActive, st)
		}
		// Preserve any previously started/completed step that was dropped on a re-plan.
		for idx, old := range active {
			if !used[idx] && (old.startAction >= 0 || isTerminalStepStatus(old.status)) {
				if !old.closed && old.startAction >= 0 {
					old.endAction = max(old.startAction, c.Action-1)
					old.closed = true
				}
				archived = append(archived, old)
			}
		}
		active = nextActive
		prevCallAction = c.Action
	}

	allSteps := make([]*trackedStep, 0, len(archived)+len(active))
	allSteps = append(allSteps, archived...)
	for _, st := range active {
		if st.startAction >= 0 && !st.closed {
			st.endAction = max(st.startAction, len(s.Actions)-1)
		}
		allSteps = append(allSteps, st)
	}

	spanByAction := make(map[int]ActionSpan, len(spans))
	for _, sp := range spans {
		spanByAction[sp.Action] = sp
	}

	buildChapter := func(idx int, kind, title, status string, startAct, endAct int) Chapter {
		ch := Chapter{
			Index:       idx,
			Kind:        kind,
			Title:       title,
			Status:      status,
			StartTurn:   -1,
			EndTurn:     -1,
			StartAction: startAct,
			EndAction:   endAct,
		}
		if startAct < 0 || endAct < startAct || len(s.Actions) == 0 {
			return ch
		}
		startAct = min(startAct, len(s.Actions)-1)
		endAct = min(endAct, len(s.Actions)-1)
		ch.StartAction = startAct
		ch.EndAction = endAct
		ch.StartTurn = s.Actions[startAct].Turn
		ch.EndTurn = s.Actions[endAct].Turn

		var activeDur time.Duration
		var costSum float64
		hasPriced := false
		missingCost := false

		for aIdx := startAct; aIdx <= endAct; aIdx++ {
			a := s.Actions[aIdx]
			if a.Synthetic {
				continue
			}
			ch.Actions++
			ch.ToolCalls += len(a.ToolCalls)
			for _, tc := range a.ToolCalls {
				if tc.IsError {
					ch.ToolErrors++
				}
			}
			ch.InputTokens += a.Usage.InputTokens
			ch.OutputTokens += a.Usage.OutputTokens
			ch.CacheReadTokens += a.Usage.CacheReadInputTokens
			if a.CostUSD != nil {
				costSum += *a.CostUSD
				hasPriced = true
			} else if a.Model != "" && a.Model != SyntheticModel {
				missingCost = true
			}

			if sp, ok := spanByAction[aIdx]; ok {
				if ch.StartAt.IsZero() || (!sp.Start.IsZero() && sp.Start.Before(ch.StartAt)) {
					ch.StartAt = sp.Start
				}
				endCandidate := sp.ToolsEnd
				if sp.At.After(endCandidate) {
					endCandidate = sp.At
				}
				if endCandidate.After(ch.EndAt) {
					ch.EndAt = endCandidate
				}
				if sp.GenEnd.After(sp.Start) {
					activeDur += sp.GenEnd.Sub(sp.Start)
				}
				if sp.ToolsEnd.After(sp.GenEnd) {
					activeDur += sp.ToolsEnd.Sub(sp.GenEnd)
				}
			} else {
				if ch.StartAt.IsZero() || (!a.At.IsZero() && a.At.Before(ch.StartAt)) {
					ch.StartAt = a.At
				}
				if a.At.After(ch.EndAt) {
					ch.EndAt = a.At
				}
			}
		}
		ch.Seconds = math.Round(activeDur.Seconds()*1000) / 1000
		if hasPriced && !missingCost {
			rounded := math.Round(costSum*1e6) / 1e6
			ch.CostUSD = &rounded
		}
		seenFocus := map[string]bool{}
		for _, fe := range focusEvents {
			if fe.Action >= startAct && fe.Action <= endAct && !seenFocus[fe.Focus] {
				seenFocus[fe.Focus] = true
				ch.Focus = append(ch.Focus, fe.Focus)
			}
		}
		return ch
	}

	if len(allSteps) > 0 {
		chapters := make([]Chapter, 0, len(allSteps))
		for i, st := range allSteps {
			chapters = append(chapters, buildChapter(i, "step", st.title, st.status, st.startAction, st.endAction))
		}
		return chapters, focusEvents
	}

	// Sessions with update_focus but no update_steps checklist get lightweight focus chapters.
	if len(focusEvents) > 0 && len(s.Actions) > 0 {
		chapters := make([]Chapter, 0, len(focusEvents))
		for i, fe := range focusEvents {
			endAct := len(s.Actions) - 1
			status := "done"
			if i+1 < len(focusEvents) {
				endAct = max(fe.Action, focusEvents[i+1].Action-1)
			} else if last := s.Actions[len(s.Actions)-1]; len(last.ToolCalls) > 0 && !s.LastAt.IsZero() {
				// Still running tool calls at the tail of the transcript.
				status = "in_progress"
			}
			chapters = append(chapters, buildChapter(i, "focus", fe.Focus, status, fe.Action, endAct))
		}
		return chapters, focusEvents
	}

	return []Chapter{}, focusEvents
}
