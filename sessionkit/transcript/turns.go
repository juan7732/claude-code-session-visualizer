package transcript

import (
	"strings"
	"time"
)

// InferredTurnGap is the idle stretch after which a promptless (resumed) turn
// opens a new inferred turn even when the preceding action stopped on tool_use
// rather than end_turn (#6). A single generation or tool call without an
// explicit prompt record does not stay silent for 10+ minutes unless the human
// stepped away and resumed later.
const InferredTurnGap = 10 * time.Minute

// startsTurn says whether a user record opens a new turn, and with which
// origin: a human prompt, or a system-originated message (task notification,
// hook output) that made the agent act again. Tool results, injected meta and
// compaction summaries continue the current turn.
func startsTurn(r *Record) (origin string, ok bool) {
	if r.Type != "user" || r.IsMeta || r.IsCompactSummary || r.Message == nil {
		return "", false
	}
	for _, b := range r.Message.Content {
		if b.Type == "tool_result" {
			return "", false
		}
	}
	origin = r.TurnStarter()
	return origin, origin != ""
}

// groupTurns assembles Session.Turns from the records in file order.
//
// When assistant actions appear before any user prompt record (a resumed
// session whose earlier prompts live in the parent session's file), groupTurns
// infers missing turn boundaries from:
//  1. Missing parent UUIDs: two actions whose ancestor chains in s.byUUID
//     terminate at different absent parent UUIDs (each omitted human prompt).
//  2. Explicit turn endings: a non-synthetic action that finished with
//     stop_reason == "end_turn" (or spoke with zero tool calls).
//  3. Multi-minute/multi-day idle gaps (> InferredTurnGap) after the previous
//     action and its tool calls completed (#6).
func (s *Session) groupTurns(actionsByReq map[string]*Action) {
	promptByUUID := map[string]*Prompt{}
	for _, p := range s.Prompts {
		promptByUUID[p.UUID] = p
	}
	var cur *Turn
	var curMissingRoot string
	open := func(origin string, p *Prompt, at time.Time, inferred bool) {
		cur = &Turn{Index: len(s.Turns), Origin: origin, Prompt: p, StartAt: at, EndAt: at, Inferred: inferred}
		s.Turns = append(s.Turns, cur)
		if origin == "human" {
			s.Totals.Turns++
		} else {
			s.Totals.SystemTurns++
			if inferred {
				s.Totals.InferredTurns++
			}
		}
	}
	seen := map[*Action]bool{}
	for _, r := range s.Records {
		switch r.Type {
		case "user":
			if origin, ok := startsTurn(r); ok {
				open(origin, promptByUUID[r.UUID], r.Timestamp, false)
				curMissingRoot = ""
			}
		case "assistant":
			key := r.RequestID
			if key == "" {
				key = "uuid:" + r.UUID
			}
			a := actionsByReq[key]
			if a == nil || seen[a] {
				continue
			}
			seen[a] = true
			aRoot := s.missingAncestorUUID(firstActionRecord(a))
			if cur == nil {
				open("system", nil, a.At, true)
				curMissingRoot = aRoot
			} else if cur.Inferred && len(cur.Actions) > 0 && shouldSplitInferredTurn(cur, curMissingRoot, a, aRoot) {
				open("system", nil, a.At, true)
				curMissingRoot = aRoot
			} else if cur.Inferred && curMissingRoot == "" && aRoot != "" {
				curMissingRoot = aRoot
			}
			a.Turn = cur.Index
			cur.Actions = append(cur.Actions, a)
			cur.Usage.Add(a.Usage)
			cur.ToolCalls += len(a.ToolCalls)
			for _, c := range a.ToolCalls {
				c.Turn, c.Action = cur.Index, a.Index
			}
			if a.At.After(cur.EndAt) {
				cur.EndAt = a.At
			}
			for _, c := range a.ToolCalls {
				if c.Paired && c.EndedAt.After(cur.EndAt) {
					cur.EndAt = c.EndedAt
				}
			}
		case "system":
			if cur == nil {
				continue
			}
			switch r.Subtype {
			case "api_error":
				cur.APIErrors++
			case "compact_boundary":
				for _, c := range s.Compactions {
					if c.Boundary == r {
						cur.Compactions = append(cur.Compactions, c)
					}
				}
			}
		}
	}
	for _, t := range s.Turns {
		switch {
		case t.Prompt != nil:
			t.Rewound = t.Prompt.Rewound
		case len(t.Actions) > 0:
			t.Rewound = true
			for _, a := range t.Actions {
				t.Rewound = t.Rewound && a.Rewound
			}
		}
		if t.Rewound {
			s.Totals.RewoundTurns++
		}
	}
	// Tool results can land after the action that asked for them; extend turn ends.
	for _, c := range s.ToolCalls {
		if c.Paired && c.Turn < len(s.Turns) && c.EndedAt.After(s.Turns[c.Turn].EndAt) {
			s.Turns[c.Turn].EndAt = c.EndedAt
		}
	}
}

func firstActionRecord(a *Action) *Record {
	if a == nil || len(a.Records) == 0 {
		return nil
	}
	return a.Records[0]
}

// missingAncestorUUID walks ParentUUID / LogicalParentUUID links in s.byUUID
// from r upwards. If the chain references a non-empty parent UUID that is NOT
// present in s.byUUID (such as an omitted human prompt from before --resume),
// it returns that missing UUID; otherwise "".
func (s *Session) missingAncestorUUID(r *Record) string {
	cur := r
	limit := len(s.Records) + 1
	for step := 0; cur != nil && step < limit; step++ {
		next := cur.ParentUUID
		if next == "" {
			next = cur.LogicalParentUUID
		}
		if next == "" {
			return ""
		}
		parent := s.byUUID[next]
		if parent == nil {
			return next
		}
		cur = parent
	}
	return ""
}

func shouldSplitInferredTurn(cur *Turn, curMissingRoot string, next *Action, nextMissingRoot string) bool {
	if next.Synthetic {
		return false
	}
	// Find the last non-synthetic action in cur, if any.
	var prev *Action
	for i := len(cur.Actions) - 1; i >= 0; i-- {
		if !cur.Actions[i].Synthetic {
			prev = cur.Actions[i]
			break
		}
	}
	if prev == nil {
		return false
	}
	if nextMissingRoot != "" && curMissingRoot != "" && nextMissingRoot != curMissingRoot {
		return true
	}
	if prev.StopReason == "end_turn" || (len(prev.ToolCalls) == 0 && strings.TrimSpace(prev.Text()) != "") {
		return true
	}
	if !cur.EndAt.IsZero() && !next.At.IsZero() && next.At.Sub(cur.EndAt) > InferredTurnGap {
		return true
	}
	return false
}
