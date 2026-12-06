package catalog

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/juan7732/claude-code-session-visualizer/sessionkit/antigravity"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/transcript"
)

func (r *Report) mergeAntigravity(appDir, cfgDir string) error {
	ag, err := antigravity.InspectDirs(appDir, cfgDir)
	if err != nil {
		return err
	}
	r.Antigravity = ag
	r.AntigravityDir = ag.AppDataDir
	r.GeminiConfigDir = ag.ConfigDir
	r.AntigravityExists = ag.Exists
	r.AntigravityDaemons = ag.Daemons
	r.Warnings = append(r.Warnings, ag.Warnings...)
	if !ag.Exists {
		return nil
	}

	projIdx := map[string]int{}
	for i, p := range r.Projects {
		projIdx[p.Slug] = i
	}
	lsVer := ag.LiveLSVersion()

	for _, cf := range ag.Conversations {
		sf := sessionFileFromAG(cf, lsVer)
		idx, ok := projIdx[cf.Slug]
		if !ok {
			dir := cf.Cwd
			if dir == "" {
				dir = filepath.Join(ag.AppDataDir, "brain")
			}
			idx = len(r.Projects)
			projIdx[cf.Slug] = idx
			r.Projects = append(r.Projects, Project{Slug: cf.Slug, Dir: dir})
		}
		r.Projects[idx].Sessions = append(r.Projects[idx].Sessions, sf)
		r.AntigravitySessions++
		r.Totals.Sessions++
		r.Totals.Subagents += sf.Subagents
		r.Totals.Bytes += sf.Bytes + sf.SubagentBytes
	}

	for i := range r.Projects {
		p := &r.Projects[i]
		sort.Slice(p.Sessions, func(a, b int) bool {
			return p.Sessions[a].ModTime.After(p.Sessions[b].ModTime)
		})
	}
	sort.Slice(r.Projects, func(i, j int) bool {
		return r.Projects[i].Slug < r.Projects[j].Slug
	})
	return nil
}

func sessionFileFromAG(cf antigravity.ConversationFile, lsVer string) SessionFile {
	sf := SessionFile{
		ID:                    cf.ID,
		Harness:               transcript.HarnessAntigravity,
		Path:                  cf.Path,
		Kind:                  "main",
		Bytes:                 cf.Bytes,
		ModTime:               cf.ModTime,
		Subagents:             len(cf.Children),
		SubagentBytes:         cf.SubagentBytes(),
		Title:                 cf.Meta.EffectiveTitle(),
		Cwd:                   cf.Cwd,
		Cwds:                  cf.Cwds,
		Version:               lsVer,
		Status:                cf.Meta.Status,
		NotFullyIdle:          cf.Meta.NotFullyIdle,
		ProjectID:             cf.Meta.ProjectID,
		BattleID:              cf.Meta.BattleID,
		WinningConversationID: cf.Meta.WinningConversationID,
		BrainDir:              cf.BrainDir,
	}
	if cf.Project != nil {
		sf.ProjectName = cf.Project.Name
	}

	h := sha256.New()
	fmt.Fprintf(h, "title=%s\ncwd=%s\ncwds=%s\nproj=%s:%s\nbattle=%s:%s\n",
		sf.Title, sf.Cwd, strings.Join(sf.Cwds, ","), sf.ProjectID, sf.ProjectName, sf.BattleID, sf.WinningConversationID)
	if cf.BrainDir != "" {
		if entries, err := os.ReadDir(cf.BrainDir); err == nil {
			for _, e := range entries {
				if e.IsDir() || strings.HasPrefix(e.Name(), ".") {
					continue
				}
				if info, ierr := e.Info(); ierr == nil && info.Mode().IsRegular() {
					fmt.Fprintf(h, "art=%s:%d:%d\n", e.Name(), info.Size(), info.ModTime().UnixNano())
				}
			}
		}
		if info, serr := os.Stat(filepath.Join(cf.BrainDir, ".system_generated", "swarm", "plan.json")); serr == nil {
			fmt.Fprintf(h, "swarm=%d:%d\n", info.Size(), info.ModTime().UnixNano())
		}
	}
	for _, ch := range cf.Children {
		sub := SubagentFile{
			ID:           ch.ID,
			Path:         ch.Path,
			Title:        ch.Meta.EffectiveTitle(),
			AgentName:    ch.Meta.AgentName,
			Status:       ch.Meta.Status,
			NestingDepth: ch.Meta.NestingDepth,
			Bytes:        ch.Bytes,
			ModTime:      ch.ModTime,
		}
		sf.SubagentFiles = append(sf.SubagentFiles, sub)
		fmt.Fprintf(h, "sub=%s:%d:%d:%s:%s\n", sub.ID, sub.Bytes, sub.ModTime.UnixNano(), sub.Title, sub.AgentName)
	}
	sf.MetaHash = hex.EncodeToString(h.Sum(nil))[:16]
	return sf
}

// LoadSession parses a located session on disk and enriches it with any
// out-of-band metadata and child subagent transcripts discovered by catalog.
func LoadSession(l Located) (*transcript.Session, error) {
	s, err := transcript.Load(l.File.Path)
	if err != nil {
		return nil, err
	}
	if l.File.ID != "" {
		s.SetCanonicalID(l.File.ID)
	}
	if l.File.Harness != "" {
		s.Harness = l.File.Harness
	}
	if s.Harness != transcript.HarnessAntigravity {
		return s, nil
	}
	ApplyAntigravityMetadata(s, l.File)
	return s, nil
}

// ApplyAntigravityMetadata enriches an Antigravity session with title,
// workspace paths, daemon version, and attached child subagents.
func ApplyAntigravityMetadata(s *transcript.Session, f SessionFile) {
	if f.Title != "" {
		s.Title = f.Title
	}
	if f.BattleID != "" {
		s.BattleID = f.BattleID
	}
	if f.WinningConversationID != "" {
		s.WinningConversationID = f.WinningConversationID
	}
	if f.BrainDir != "" {
		s.BrainDir = f.BrainDir
		if b, err := os.ReadFile(filepath.Join(f.BrainDir, ".system_generated", "swarm", "plan.json")); err == nil && json.Valid(b) {
			s.SwarmPlanRaw = b
		}
	}
	if len(f.Cwds) > 0 {
		seen := map[string]bool{}
		var cwds []string
		for _, c := range f.Cwds {
			if c != "" && !seen[c] {
				seen[c] = true
				cwds = append(cwds, c)
			}
		}
		for _, c := range s.Cwds {
			if c != "" && !seen[c] {
				seen[c] = true
				cwds = append(cwds, c)
			}
		}
		s.Cwds = cwds
		if len(cwds) > 0 {
			s.Cwd = cwds[0]
		}
	} else if f.Cwd != "" && s.Cwd == "" {
		s.Cwd = f.Cwd
		s.Cwds = []string{f.Cwd}
	}
	if f.Version != "" {
		has := false
		for _, v := range s.Versions {
			if v == f.Version {
				has = true
				break
			}
		}
		if !has {
			s.Versions = append(s.Versions, f.Version)
			sort.Strings(s.Versions)
		}
	}

	usedCalls := map[string]bool{}
	for _, sub := range f.SubagentFiles {
		child, err := transcript.Load(sub.Path)
		if err != nil {
			continue
		}
		child.ID = sub.ID
		child.Harness = transcript.HarnessAntigravity
		if sub.Title != "" {
			child.Title = sub.Title
		}
		if len(s.Cwds) > 0 && len(child.Cwds) == 0 {
			child.Cwd = s.Cwd
			child.Cwds = append([]string(nil), s.Cwds...)
		}

		toolUseID, matchedCall := matchSubagentToolCall(s, sub, usedCalls)
		if toolUseID != "" {
			usedCalls[toolUseID] = true
		}

		agentType := sub.AgentName
		desc := sub.Title
		if matchedCall != nil {
			tName, role := parseInvokeSubagentInput(matchedCall.Input)
			if matchedCall.Name == "swarm" {
				var sw struct {
					Name  string `json:"name"`
					Brief string `json:"brief"`
				}
				if json.Unmarshal(matchedCall.Input, &sw) == nil {
					if tName == "" {
						tName = sw.Name
					}
					if role == "" {
						role = sw.Brief
					}
				}
			}
			if agentType == "" && tName != "" {
				agentType = tName
			}
			if desc == "" && role != "" {
				desc = role
			}
		}
		if agentType == "" {
			agentType = "subagent"
		}
		if desc == "" {
			desc = child.DisplayTitle()
		}
		depth := sub.NestingDepth
		if depth <= 0 {
			depth = 1
		}
		model := ""
		for _, a := range child.Actions {
			if a.Model != "" {
				model = a.Model
				break
			}
		}
		meta := &transcript.SubagentMeta{
			AgentType:   agentType,
			Description: desc,
			ToolUseID:   toolUseID,
			SpawnDepth:  depth,
			Model:       model,
			Finished:    sub.Status != antigravity.StatusRunning,
		}
		s.AttachSubagent(&transcript.Subagent{
			AgentID:   sub.ID,
			Path:      sub.Path,
			ToolUseID: toolUseID,
			Meta:      meta,
			Session:   child,
		})
	}
}

func matchSubagentToolCall(parent *transcript.Session, sub SubagentFile, used map[string]bool) (string, *transcript.ToolCall) {
	// 1. Exact ID match in tool result or input (e.g. conversation://<child-uuid>).
	for _, tc := range parent.ToolCalls {
		if used[tc.ID] {
			continue
		}
		if strings.Contains(strings.ToLower(tc.ResultText()), sub.ID) ||
			strings.Contains(strings.ToLower(string(tc.Input)), sub.ID) {
			return tc.ID, tc
		}
	}
	// 2. Match invoke_subagent by TypeName == AgentName, or swarm(action:"add") by worker name.
	if sub.AgentName != "" {
		for _, tc := range parent.ToolCalls {
			switch tc.Name {
			case "invoke_subagent":
				if used[tc.ID] {
					continue
				}
				tName, _ := parseInvokeSubagentInput(tc.Input)
				if strings.EqualFold(tName, sub.AgentName) {
					return tc.ID, tc
				}
			case "swarm":
				var sw struct {
					Action string   `json:"action"`
					Name   string   `json:"name"`
					Tasks  []string `json:"tasks"`
					N      int      `json:"n"`
				}
				if json.Unmarshal(tc.Input, &sw) == nil && strings.EqualFold(sw.Action, "add") && sw.Name != "" {
					sharded := len(sw.Tasks) > 1 || sw.N > 1
					if used[tc.ID] && !sharded {
						continue
					}
					if strings.EqualFold(sw.Name, sub.AgentName) || strings.HasPrefix(strings.ToLower(sub.AgentName), strings.ToLower(sw.Name)+"-") {
						return tc.ID, tc
					}
				}
			}
		}
	}
	// 3. Fallback to first unused invoke_subagent or swarm(action:"add") call.
	for _, tc := range parent.ToolCalls {
		if used[tc.ID] {
			continue
		}
		if tc.Name == "invoke_subagent" {
			return tc.ID, tc
		}
		if tc.Name == "swarm" {
			var sw struct {
				Action string `json:"action"`
			}
			if json.Unmarshal(tc.Input, &sw) == nil && strings.EqualFold(sw.Action, "add") {
				return tc.ID, tc
			}
		}
	}
	return "", nil
}

func parseInvokeSubagentInput(raw json.RawMessage) (typeName, role string) {
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return "", ""
	}
	pick := func(keys ...string) string {
		for _, k := range keys {
			if s, ok := m[k].(string); ok && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
		return ""
	}
	return pick("TypeName", "type_name", "name", "subagent_type"),
		pick("Role", "role", "Description", "description", "Task", "task")
}
