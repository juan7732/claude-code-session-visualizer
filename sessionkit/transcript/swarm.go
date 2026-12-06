package transcript

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Swarm describes an Antigravity `/swarm` session: roster members, coordinator
// `plan.json` goal and outcome threads, peer-to-peer message-board posts with
// `@mentions`, and `Screenshot:` timeline markers (issue #20).
type Swarm struct {
	Title       string            `json:"title,omitempty"`
	Goal        *SwarmGoal        `json:"goal,omitempty"`
	Threads     []SwarmThread     `json:"threads,omitempty"`
	Members     []SwarmMember     `json:"members"`
	Posts       []SwarmPost       `json:"posts"`
	Edges       []SwarmEdge       `json:"edges,omitempty"`
	Screenshots []SwarmScreenshot `json:"screenshots,omitempty"`
}

// SwarmGoal is the top-level goal in `.system_generated/swarm/plan.json`.
type SwarmGoal struct {
	Title string `json:"title"`
	Line  string `json:"line,omitempty"`
}

// SwarmThread is one outcome group in `.system_generated/swarm/plan.json`.
type SwarmThread struct {
	ID    string   `json:"id"`
	Title string   `json:"title"`
	Goal  string   `json:"goal,omitempty"`
	Tasks []string `json:"tasks"`
}

// SwarmMember is one worker spawned via `swarm(action:"add")`.
type SwarmMember struct {
	Name      string  `json:"name"`
	AgentID   string  `json:"agent_id,omitempty"` // attached Subagent.AgentID when known
	Model     string  `json:"model,omitempty"`
	Workspace string  `json:"workspace,omitempty"`
	Task      string  `json:"task,omitempty"`
	Brief     string  `json:"brief,omitempty"`
	Spawn     CallRef `json:"spawn"`
	Killed    bool    `json:"killed,omitempty"`
	Posts     int     `json:"posts"`
}

// SwarmPost is one message posted to the shared swarm board (`post_message` or initial `add` brief).
type SwarmPost struct {
	Seq      int       `json:"seq"`
	From     string    `json:"from"`               // "coordinator" or worker roster name
	AgentID  string    `json:"agent_id,omitempty"` // empty for coordinator
	Action   int       `json:"action"`
	Turn     int       `json:"turn"`
	At       time.Time `json:"at"`
	Mentions []string  `json:"mentions,omitempty"` // mentioned roster names (or "all", "coordinator")
	Text     string    `json:"text"`
}

// SwarmEdge is a directed peer-board mention from one swarm participant to another.
type SwarmEdge struct {
	Seq         int       `json:"seq"`
	From        string    `json:"from"`
	FromAgentID string    `json:"from_agent_id,omitempty"`
	FromAction  int       `json:"from_action"`
	To          string    `json:"to"`
	ToAgentID   string    `json:"to_agent_id,omitempty"`
	At          time.Time `json:"at"`
	Summary     string    `json:"summary,omitempty"`
}

// SwarmScreenshot is a `Screenshot: <absolute path> | <caption>` marker posted by a worker.
type SwarmScreenshot struct {
	From    string    `json:"from"`
	AgentID string    `json:"agent_id,omitempty"`
	Action  int       `json:"action"`
	At      time.Time `json:"at"`
	Path    string    `json:"path"`
	Caption string    `json:"caption,omitempty"`
}

var (
	swarmMentionRe    = regexp.MustCompile(`(?:^|[\s(])@([a-z0-9][a-z0-9_-]{0,23})\b`)
	swarmScreenshotRe = regexp.MustCompile(`(?m)^\s*Screenshot:\s*([^|\n]+?)(?:\s*\|\s*(.+))?\s*$`)
)

type swarmPlanDoc struct {
	Goal    *SwarmGoal        `json:"goal"`
	Tasks   map[string]string `json:"tasks"`
	Threads []SwarmThread     `json:"threads"`
}

func extractSwarmPlan(s *Session) *swarmPlanDoc {
	raw := s.SwarmPlanRaw
	for _, c := range s.ToolCalls {
		if c.IsError || c.Name != "write_file" {
			continue
		}
		var in struct {
			Path    string `json:"Path"`
			Content string `json:"Content"`
		}
		if json.Unmarshal(c.Input, &in) == nil && strings.HasSuffix(filepath.ToSlash(in.Path), "/.system_generated/swarm/plan.json") && in.Content != "" {
			raw = []byte(in.Content)
		}
	}
	if len(raw) == 0 {
		return nil
	}
	var doc swarmPlanDoc
	if json.Unmarshal(raw, &doc) != nil {
		return nil
	}
	return &doc
}

func parseMentions(text string) []string {
	matches := swarmMentionRe.FindAllStringSubmatch(strings.ToLower(text), -1)
	if len(matches) == 0 {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, m := range matches {
		name := m[1]
		if !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	return out
}

func parseScreenshots(text, from, agentID string, action int, at time.Time) []SwarmScreenshot {
	matches := swarmScreenshotRe.FindAllStringSubmatch(text, -1)
	if len(matches) == 0 {
		return nil
	}
	var out []SwarmScreenshot
	for _, m := range matches {
		p := strings.TrimSpace(m[1])
		if p == "" {
			continue
		}
		capTxt := ""
		if len(m) > 2 {
			capTxt = strings.TrimSpace(m[2])
		}
		out = append(out, SwarmScreenshot{
			From:    from,
			AgentID: agentID,
			Action:  action,
			At:      at,
			Path:    p,
			Caption: capTxt,
		})
	}
	return out
}

func deriveSwarm(s *Session) *Swarm {
	plan := extractSwarmPlan(s)
	hasSwarmActivity := plan != nil

	var title string
	var members []SwarmMember
	memberIdx := map[string]int{}

	type rawPost struct {
		from    string
		agentID string
		action  int
		turn    int
		at      time.Time
		text    string
	}
	var rawPosts []rawPost

	// Map attached subagents by toolUseID and by AgentType / Description so
	// swarm workers connect to their Subagent.AgentID.
	subByTool := map[string]*Subagent{}
	subByName := map[string]*Subagent{}
	for _, sa := range s.Subagents {
		if sa.ToolUseID != "" {
			subByTool[sa.ToolUseID] = sa
		}
		if sa.Meta != nil {
			if sa.Meta.AgentType != "" {
				subByName[strings.ToLower(sa.Meta.AgentType)] = sa
			}
			if sa.Meta.Description != "" {
				subByName[strings.ToLower(sa.Meta.Description)] = sa
			}
		}
	}

	addMember := func(name, model, workspace, brief string, tc *ToolCall, sharded bool) {
		key := strings.ToLower(strings.TrimSpace(name))
		if key == "" {
			return
		}
		agentID := ""
		if sa := subByName[key]; sa != nil {
			agentID = sa.AgentID
		} else if !sharded {
			if sa := subByTool[tc.ID]; sa != nil {
				agentID = sa.AgentID
			}
		}
		task := ""
		if plan != nil && plan.Tasks != nil {
			task = plan.Tasks[name]
			if task == "" {
				task = plan.Tasks[key]
			}
		}
		if idx, exists := memberIdx[key]; exists {
			if model != "" {
				members[idx].Model = model
			}
			if agentID != "" && members[idx].AgentID == "" {
				members[idx].AgentID = agentID
			}
			return
		}
		memberIdx[key] = len(members)
		members = append(members, SwarmMember{
			Name:      key,
			AgentID:   agentID,
			Model:     model,
			Workspace: workspace,
			Task:      task,
			Brief:     firstLine(brief, 200),
			Spawn:     tc.ref(),
		})
	}

	for _, tc := range s.ToolCalls {
		if tc.IsError {
			continue
		}
		switch tc.Name {
		case "swarm":
			hasSwarmActivity = true
			var in struct {
				Action    string   `json:"action"`
				Name      string   `json:"name"`
				Model     string   `json:"model"`
				Workspace string   `json:"workspace"`
				Brief     string   `json:"brief"`
				Title     string   `json:"title"`
				Tasks     []string `json:"tasks"`
				N         int      `json:"n"`
			}
			if json.Unmarshal(tc.Input, &in) != nil {
				continue
			}
			switch strings.ToLower(in.Action) {
			case "title":
				if strings.TrimSpace(in.Title) != "" {
					title = strings.TrimSpace(in.Title)
				}
			case "add":
				switch {
				case len(in.Tasks) > 0:
					sharded := len(in.Tasks) > 1
					for k, sliceTask := range in.Tasks {
						workerName := fmt.Sprintf("%s-%d", in.Name, k+1)
						combined := strings.TrimSpace(in.Brief + " " + sliceTask)
						addMember(workerName, in.Model, in.Workspace, combined, tc, sharded)
						rawPosts = append(rawPosts, rawPost{
							from: "coordinator", action: tc.Action, turn: tc.Turn, at: tc.At,
							text: "@" + strings.ToLower(workerName) + " " + combined,
						})
					}
				case in.N > 1:
					for k := 1; k <= in.N; k++ {
						workerName := fmt.Sprintf("%s-%d", in.Name, k)
						addMember(workerName, in.Model, in.Workspace, in.Brief, tc, true)
						rawPosts = append(rawPosts, rawPost{
							from: "coordinator", action: tc.Action, turn: tc.Turn, at: tc.At,
							text: "@" + strings.ToLower(workerName) + " " + in.Brief,
						})
					}
				default:
					addMember(in.Name, in.Model, in.Workspace, in.Brief, tc, false)
					if strings.TrimSpace(in.Brief) != "" && in.Name != "" {
						rawPosts = append(rawPosts, rawPost{
							from: "coordinator", action: tc.Action, turn: tc.Turn, at: tc.At,
							text: "@" + strings.ToLower(in.Name) + " " + in.Brief,
						})
					}
				}
			case "model":
				if idx, ok := memberIdx[strings.ToLower(in.Name)]; ok && in.Model != "" {
					members[idx].Model = in.Model
				}
			case "kill":
				if idx, ok := memberIdx[strings.ToLower(in.Name)]; ok {
					members[idx].Killed = true
				}
			}
		case "post_message":
			hasSwarmActivity = true
			var in struct {
				Text string `json:"text"`
			}
			if json.Unmarshal(tc.Input, &in) == nil && strings.TrimSpace(in.Text) != "" {
				rawPosts = append(rawPosts, rawPost{
					from: "coordinator", action: tc.Action, turn: tc.Turn, at: tc.At, text: strings.TrimSpace(in.Text),
				})
			}
		case "read_board", "swarm_wait":
			hasSwarmActivity = true
		}
	}

	// Scan attached worker subagents for their own `post_message` calls (peer-to-peer mentions + Screenshot: lines).
	nameByAgentID := map[string]string{}
	for _, m := range members {
		if m.AgentID != "" {
			nameByAgentID[m.AgentID] = m.Name
		}
	}
	for _, sa := range s.Subagents {
		if sa.Session == nil {
			continue
		}
		workerName := nameByAgentID[sa.AgentID]
		if workerName == "" && sa.Meta != nil && sa.Meta.AgentType != "" && sa.Meta.AgentType != "subagent" {
			workerName = strings.ToLower(sa.Meta.AgentType)
		}
		if workerName == "" {
			workerName = sa.AgentID
		}
		for _, tc := range sa.Session.ToolCalls {
			if tc.IsError || tc.Name != "post_message" {
				continue
			}
			hasSwarmActivity = true
			var in struct {
				Text string `json:"text"`
			}
			if json.Unmarshal(tc.Input, &in) == nil && strings.TrimSpace(in.Text) != "" {
				rawPosts = append(rawPosts, rawPost{
					from: workerName, agentID: sa.AgentID, action: tc.Action, turn: tc.Turn, at: tc.At, text: strings.TrimSpace(in.Text),
				})
			}
		}
	}

	if !hasSwarmActivity {
		return nil
	}

	// Ensure any worker named in plan.json tasks appears in Members even if spawned earlier.
	if plan != nil {
		names := make([]string, 0, len(plan.Tasks))
		for k := range plan.Tasks {
			names = append(names, k)
		}
		sort.Strings(names)
		for _, name := range names {
			key := strings.ToLower(name)
			if idx, ok := memberIdx[key]; ok {
				if members[idx].Task == "" {
					members[idx].Task = plan.Tasks[name]
				}
				continue
			}
			agentID := ""
			if sa := subByName[key]; sa != nil {
				agentID = sa.AgentID
			}
			memberIdx[key] = len(members)
			members = append(members, SwarmMember{Name: key, AgentID: agentID, Task: plan.Tasks[name]})
		}
	}

	sort.SliceStable(rawPosts, func(i, j int) bool { return rawPosts[i].at.Before(rawPosts[j].at) })

	posts := make([]SwarmPost, 0, len(rawPosts))
	var edges []SwarmEdge
	var screenshots []SwarmScreenshot
	postCounts := map[string]int{}

	agentIDOf := func(rosterName string) string {
		if idx, ok := memberIdx[rosterName]; ok {
			return members[idx].AgentID
		}
		if sa := subByName[rosterName]; sa != nil {
			return sa.AgentID
		}
		return ""
	}

	for i, rp := range rawPosts {
		seq := i + 1
		mentions := parseMentions(rp.text)
		postCounts[rp.from]++
		screenshots = append(screenshots, parseScreenshots(rp.text, rp.from, rp.agentID, rp.action, rp.at)...)
		posts = append(posts, SwarmPost{
			Seq:      seq,
			From:     rp.from,
			AgentID:  rp.agentID,
			Action:   rp.action,
			Turn:     rp.turn,
			At:       rp.at,
			Mentions: mentions,
			Text:     firstLine(rp.text, 220),
		})

		targets := mentions
		for _, target := range targets {
			if target == rp.from {
				continue
			}
			if target == "all" {
				for _, m := range members {
					if m.Name != rp.from {
						edges = append(edges, SwarmEdge{
							Seq: seq, From: rp.from, FromAgentID: rp.agentID, FromAction: rp.action,
							To: m.Name, ToAgentID: m.AgentID, At: rp.at, Summary: firstLine(rp.text, 120),
						})
					}
				}
				continue
			}
			_, knownMember := memberIdx[target]
			if knownMember || target == "coordinator" {
				edges = append(edges, SwarmEdge{
					Seq: seq, From: rp.from, FromAgentID: rp.agentID, FromAction: rp.action,
					To: target, ToAgentID: agentIDOf(target), At: rp.at, Summary: firstLine(rp.text, 120),
				})
			}
		}
	}

	for i := range members {
		members[i].Posts = postCounts[members[i].Name]
	}
	if title == "" && plan != nil && plan.Goal != nil {
		title = plan.Goal.Title
	}
	if members == nil {
		members = []SwarmMember{}
	}
	out := &Swarm{
		Title:       title,
		Members:     members,
		Posts:       posts,
		Edges:       edges,
		Screenshots: screenshots,
	}
	if plan != nil {
		out.Goal = plan.Goal
		out.Threads = plan.Threads
	}
	return out
}
