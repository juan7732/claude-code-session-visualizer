package transcript

import "time"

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
func (s *Session) groupTurns(actionsByReq map[string]*Action) {
	promptByUUID := map[string]*Prompt{}
	for _, p := range s.Prompts {
		promptByUUID[p.UUID] = p
	}
	var cur *Turn
	open := func(origin string, p *Prompt, at time.Time) {
		cur = &Turn{Index: len(s.Turns), Origin: origin, Prompt: p, StartAt: at, EndAt: at}
		s.Turns = append(s.Turns, cur)
		if origin == "human" {
			s.Totals.Turns++
		} else {
			s.Totals.SystemTurns++
		}
	}
	seen := map[*Action]bool{}
	for _, r := range s.Records {
		switch r.Type {
		case "user":
			if origin, ok := startsTurn(r); ok {
				open(origin, promptByUUID[r.UUID], r.Timestamp)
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
			if cur == nil {
				open("system", nil, a.At) // actions before any prompt (a resumed session's first records)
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
