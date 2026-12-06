package transcript

import (
	"encoding/json"
	"sort"
	"strings"
)

// DisplayTitle is the generated title, else the first line of the first
// prompt, else the slug, else the id.
func (s *Session) DisplayTitle() string {
	if s.Title != "" {
		return s.Title
	}
	if len(s.Prompts) > 0 {
		if line := FirstLine(s.Prompts[0].Text); line != "" {
			return line
		}
	}
	if s.Slug != "" {
		return s.Slug
	}
	return s.ID
}

// SubagentSession is the transcript of the subagent with this agent id, nil
// when the session has none by that name or it was not loaded.
func (s *Session) SubagentSession(agentID string) *Session {
	for _, sa := range s.Subagents {
		if sa.AgentID == agentID {
			return sa.Session
		}
	}
	return nil
}

// FirstLine returns the first non-empty line of text, trimmed.
func FirstLine(text string) string {
	for _, line := range strings.Split(text, "\n") {
		if t := strings.TrimSpace(line); t != "" {
			return t
		}
	}
	return ""
}

// ToolSummary is a one-line description of a tool call from its input: what
// the model said the call was for when it said so, else the argument that
// names its target.
func ToolSummary(name string, input json.RawMessage) string {
	var m map[string]any
	if json.Unmarshal(input, &m) != nil {
		return ""
	}
	pick := func(keys ...string) string {
		for _, k := range keys {
			if v, ok := m[k].(string); ok && v != "" {
				return v
			}
		}
		return ""
	}
	switch name {
	case "Bash":
		if d := pick("description"); d != "" {
			return d
		}
		return pick("command")
	case "run_command":
		if d := pick("toolSummary"); d != "" {
			return d
		}
		return pick("CommandLine", "command")
	case "manage_task":
		act := pick("Action", "action")
		tid := pick("TaskId", "task_id")
		if act != "" && tid != "" {
			return act + " " + tid
		}
		return firstNonEmptySummary(act, tid)
	case "Read", "Edit", "Write", "NotebookEdit":
		return pick("file_path", "notebook_path")
	case "read_file", "edit_file", "write_file", "list_dir", "view_file", "replace_file_content", "multi_replace_file_content":
		return pick("Path", "path", "TargetFile", "DirectoryPath")
	case "Grep", "Glob":
		return pick("pattern")
	case "grep_search", "find_by_name":
		return pick("Query", "Pattern", "SearchPath", "SearchDirectory")
	case "Agent", "Task":
		return pick("description")
	case "invoke_subagent":
		return pick("Role", "Description", "Task", "TypeName")
	case "Skill":
		return pick("skill")
	case "WebFetch", "WebSearch", "search_web", "read_url_content":
		return pick("url", "Url", "query", "Query", "domain")
	case "update_focus":
		return pick("focus")
	case "update_steps":
		if steps, ok := m["steps"].([]any); ok {
			for _, raw := range steps {
				if sm, ok := raw.(map[string]any); ok && sm["status"] == "in_progress" {
					if title, ok := sm["title"].(string); ok && title != "" {
						return title
					}
				}
			}
		}
	}
	// The longest string field; of two as long, the one whose key sorts first.
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	best := ""
	for _, k := range keys {
		if s, ok := m[k].(string); ok && len(s) > len(best) {
			best = s
		}
	}
	return best
}

func firstNonEmptySummary(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
