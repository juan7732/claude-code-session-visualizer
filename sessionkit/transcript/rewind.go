package transcript

// buildChain walks from the tip to the root, following logicalParentUuid
// across compaction boundaries, and counts branch points.
func (s *Session) buildChain(leaf string) {
	children := map[string]int{}
	var latest *Record
	for _, r := range s.Records {
		if r.UUID == "" {
			continue
		}
		if r.ParentUUID != "" && s.isContinuation(r) {
			children[r.ParentUUID]++
		}
		if latest == nil || r.Timestamp.After(latest.Timestamp) {
			latest = r
		}
	}
	for _, n := range children {
		if n > 1 {
			s.Branches++
		}
	}
	tip := leaf
	if _, ok := s.byUUID[tip]; !ok && latest != nil {
		tip = latest.UUID
	}
	seen := map[string]bool{}
	var chain []string
	for id := tip; id != "" && !seen[id]; {
		seen[id] = true
		r, ok := s.byUUID[id]
		if !ok {
			break
		}
		chain = append(chain, id)
		next := r.ParentUUID
		if next == "" {
			next = r.LogicalParentUUID
		}
		id = next
	}
	for i, j := 0, len(chain)-1; i < j; i, j = i+1, j-1 {
		chain[i], chain[j] = chain[j], chain[i]
	}
	s.Chain = chain
}

// isContinuation reports whether r is a conversation step that could start a
// branch under its parent. Three kinds of sibling are not branches: attachments
// and system notes (they hang off the same parent as the next message), the
// next block of the same split request (same requestId as the parent), and a
// tool_result answering a tool_use held by the parent (parallel tool calls make
// several of these point at the same record).
func (s *Session) isContinuation(r *Record) bool {
	switch r.Type {
	case "assistant":
		if p := s.byUUID[r.ParentUUID]; p != nil && p.Type == "assistant" && p.RequestID != "" && p.RequestID == r.RequestID {
			return false
		}
		return true
	case "user":
		if r.Message != nil {
			for _, b := range r.Message.Content {
				if b.Type == "tool_result" {
					return false
				}
			}
		}
		return true
	}
	return false
}

// markRewound flags the prompts and actions on branches the conversation left.
//
// DECISION: "not on the main chain" is not the test. Plenty of records are off
// the chain without being rewound: the results of parallel tool calls, a final
// reply that is a sibling of the tip, everything written after a stale
// last-prompt. A record is rewound only when it sits under a branch point's
// child that the chain did not take, where a branch point is what Branches
// counts: one parent, several continuations. When none of a branch point's
// children is on the chain, the live line cannot be told apart and nothing
// under it is flagged: a missed rewind is better than history mislabelled.
//
// REVIEW: verified on synthetic transcripts only. No session on the machine
// this was written on contains a rewind (Branches is 0 for all of them).
func (s *Session) markRewound() {
	if s.Branches == 0 {
		return
	}
	on := make(map[string]bool, len(s.Chain))
	for _, id := range s.Chain {
		on[id] = true
	}
	kids := map[string][]*Record{}
	for _, r := range s.Records {
		if r.UUID != "" && r.ParentUUID != "" && s.isContinuation(r) {
			kids[r.ParentUUID] = append(kids[r.ParentUUID], r)
		}
	}
	left := map[string]bool{} // roots of the branches the chain did not take
	for _, list := range kids {
		taken := false
		for _, k := range list {
			taken = taken || on[k.UUID]
		}
		if len(list) < 2 || !taken {
			continue
		}
		for _, k := range list {
			if !on[k.UUID] {
				left[k.UUID] = true
			}
		}
	}
	if len(left) == 0 {
		return
	}
	rewound := func(r *Record) bool {
		seen := map[string]bool{}
		for id := r.UUID; id != "" && !seen[id]; {
			seen[id] = true
			if left[id] {
				return true
			}
			p := s.byUUID[id]
			if p == nil || on[id] {
				return false
			}
			if id = p.ParentUUID; id == "" {
				id = p.LogicalParentUUID
			}
		}
		return false
	}
	for _, p := range s.Prompts {
		p.Rewound = rewound(p.Record)
	}
	for _, a := range s.Actions {
		if len(a.Records) > 0 && rewound(a.Records[0]) {
			a.Rewound = true
			s.Totals.RewoundActions++
			s.Totals.RewoundUsage.Add(a.Usage)
		}
	}
}
