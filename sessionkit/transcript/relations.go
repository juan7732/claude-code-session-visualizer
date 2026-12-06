package transcript

import (
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Relations are the links between a session's parts that the uuid tree does not
// state: how long each action really took, which tool calls ran in the
// background and where their output was read, where a subagent handed back,
// which calls were retries, which files and outside services the work touched,
// and the errors that happened along the way. Every face (CLI, API, client)
// reads them from here so they agree.
//
// DECISION: relations are derived on read, not stored. They are cheap to
// compute from a parsed session and the heuristics will keep improving; an
// index column would freeze them.
type Relations struct {
	Spans     []ActionSpan  `json:"spans"`
	Tasks     []Task        `json:"tasks"`
	Handbacks []Handback    `json:"handbacks"`
	Retries   []Retry       `json:"retries"`
	Files     []FileTouched `json:"files"`
	Outside   []Outside     `json:"outside"`
	Commits   []Commit      `json:"commits"`
	Events    []Event       `json:"events"`
}

// ActionSpan is the wall time of one action, in three stretches. The model
// worked from Start (the turn's start, or the end of the action before) until
// GenEnd: waiting for the response, thinking and writing. Its tools ran from
// GenEnd until ToolsEnd. The next action of the turn started at End; when the
// action Said something, the stretch from ToolsEnd to End is the agent waiting
// to be brought back, by a subagent's hand-back or a notification.
//
// DECISION: the time before At belongs to the model. A transcript stamps a
// block when it is complete, so an action whose first block is a long Write
// has almost all of its generation before At (measured 2026-11-10: 394 s
// before an action of 47k output tokens, on a session with no subagent and no
// background task). Reading the gap after ToolsEnd as "waiting" was wrong.
type ActionSpan struct {
	Action   int       `json:"action"`
	Turn     int       `json:"turn"`
	Start    time.Time `json:"start"`
	At       time.Time `json:"at"`
	GenEnd   time.Time `json:"gen_end"`
	ToolsEnd time.Time `json:"tools_end"`
	End      time.Time `json:"end"`
	// Said is true when the action ended the model's side with text for the human.
	Said bool `json:"said,omitempty"`
}

// CallRef points at a tool call.
type CallRef struct {
	ToolID string    `json:"tool_id"`
	Action int       `json:"action"`
	Turn   int       `json:"turn"`
	At     time.Time `json:"at"`
}

// Task is a command the agent started in the background: where it was
// launched, every later call that read its output, and the call that stopped it.
type Task struct {
	ID      string    `json:"id"`
	Label   string    `json:"label,omitempty"`
	Launch  CallRef   `json:"launch"`
	Pickups []CallRef `json:"pickups"`
	Stop    *CallRef  `json:"stop,omitempty"`
	// Output is what the agent saw when it last read the task's output.
	Output string `json:"output,omitempty"`
}

// Handback says which action of the parent first ran after a subagent finished:
// the action its result shaped. Action is -1 when the turn ended first.
type Handback struct {
	AgentID string    `json:"agent_id"`
	Spawn   CallRef   `json:"spawn"`
	EndedAt time.Time `json:"ended_at"`
	Action  int       `json:"action"`
	Message string    `json:"message,omitempty"` // the subagent's hand-back message, when it sent one
}

// Retry pairs a failed tool call with the next call of the same tool in its turn.
type Retry struct {
	Failed CallRef `json:"failed"`
	Retry  CallRef `json:"retry"`
}

// FileTouch is one tool call that read or wrote a file.
type FileTouch struct {
	CallRef
	Mode string `json:"mode"` // "read" or "write"
	Tool string `json:"tool"`
}

// FileTouched is a file with every touch, in order. Path is the path as the
// session wrote it. Places is where that may be on disk, the likeliest first
// (see resolvePath): what each touch's command and working directory say, most
// agreed first, then the path under each directory the session worked in. A
// transcript cannot say which one is right; whoever can look at the disk
// (the archive, when it indexes a session) takes the first that is there.
type FileTouched struct {
	Path    string      `json:"path"`
	Places  []string    `json:"-"`
	Writes  int         `json:"writes"`
	Turns   int         `json:"turns"`
	Touches []FileTouch `json:"touches"`
}

// Outside is a service beyond the machine: a web host, the web search, a skill
// or an MCP connector.
type Outside struct {
	Kind  string    `json:"kind"` // "web", "search", "skill", "connector"
	Name  string    `json:"name"`
	Calls []CallRef `json:"calls"`
}

// Commit is a git commit the session made: a `git commit` in a Bash call that
// did not fail. Subject is the message's first line; SHA is the new commit's
// id when the output named it. Call is the Bash call that ran it.
type Commit struct {
	SHA     string  `json:"sha,omitempty"` // abbreviated, as git printed it
	Branch  string  `json:"branch,omitempty"`
	Subject string  `json:"subject"`
	Call    CallRef `json:"call"`
}

// Event is something that happened to the session rather than in it: an API
// error Claude Code retried, or a message it wrote itself.
type Event struct {
	Kind    string    `json:"kind"` // "api_error", "synthetic_api_error", "synthetic"
	At      time.Time `json:"at"`
	Turn    int       `json:"turn"`
	Action  *int      `json:"action,omitempty"`
	Message string    `json:"message,omitempty"`
}

var (
	backgroundID  = regexp.MustCompile(`(?i)(?:running in background with ID:\s*([A-Za-z0-9_-]+)|background task (?:ID:?\s*)?([A-Za-z0-9_-]+)|\.system_generated/tasks/(task-[A-Za-z0-9_-]+)\.log)`)
	agSkillFileRe = regexp.MustCompile(`(?:^|/)skills/([^/]+)/SKILL\.md$`)
	// DECISION: paths in shell commands are found by extension, not by parsing
	// the shell. It misses extensionless files and can match a URL path; both
	// are acceptable for "which files did this session work on".
	pathInCommand     = regexp.MustCompile(`(?:~/|\.{0,2}/)?(?:[\w.@-]+/)+[\w.@-]+\.(?:md|py|go|js|mjs|css|html|json|jsonl|toml|swift|sh|txt|yaml|yml|png|sql|ts|tsx|rs|c|h|plist|mod|sum|cfg)\b`)
	noisePath         = regexp.MustCompile(`/tmp/|/\.claude/|node_modules|/scratchpad/|/\.system_generated/|/brain/[^/]+/(?:scratch|\.user_uploaded)/`)
	brainArtifactPath = regexp.MustCompile(`/brain/[^/]+/[^/.][^/]*$`)
	// DECISION: a commit is a `git commit` at a command position in a Bash
	// call that succeeded. Agents commit quietly (`git commit -qm … && git log
	// --oneline | head -1`), so git's own "[main 2b4b1ec] Subject" line is
	// often not there to read; when it is, it wins. Like the paths above this
	// reads the shell without parsing it: a script written through a heredoc
	// that itself runs `git commit` at the start of a line would count.
	commitCommand = regexp.MustCompile(`(?m)(?:^|&&|\|\||;|\()\s*git(?:\s+-[cC]\s+\S+)*\s+commit\b`)
	commitMessage = regexp.MustCompile(`\s-[a-zA-Z]*m\s*(?:"((?:[^"\\]|\\.)*)|'([^']*))`)
	commitLine    = regexp.MustCompile(`(?m)^\[(.+?)(?: \(root-commit\))? ([0-9a-f]{7,40})\] (.*)$`)
	logLine       = regexp.MustCompile(`(?m)^([0-9a-f]{7,40}) (.+)$`)
)

type toolInput struct {
	Command           string `json:"command"`
	CommandLine       string `json:"CommandLine"`
	Description       string `json:"description"`
	ToolSummary       string `json:"toolSummary"`
	RunInBackground   bool   `json:"run_in_background"`
	IsDaemon          bool   `json:"IsDaemon"`
	WaitMsBeforeAsync int    `json:"WaitMsBeforeAsync"`
	FilePath          string `json:"file_path"`
	NotebookPath      string `json:"notebook_path"`
	Path              string `json:"path"`
	CapPath           string `json:"Path"`
	TargetFile        string `json:"TargetFile"`
	DirectoryPath     string `json:"DirectoryPath"`
	SearchPath        string `json:"SearchPath"`
	URL               string `json:"url"`
	CapURL            string `json:"Url"`
	Query             string `json:"query"`
	CapQuery          string `json:"Query"`
	Domain            string `json:"domain"`
	Skill             string `json:"skill"`
	TaskID            string `json:"task_id"`
	CapTaskID         string `json:"TaskId"`
	Action            string `json:"action"`
	CapAction         string `json:"Action"`
	TypeName          string `json:"TypeName"`
	Role              string `json:"Role"`
	Message           string `json:"message"`
	Text              string `json:"text"`
}

func (in toolInput) cmd() string {
	return firstNonEmpty(in.Command, in.CommandLine)
}

func (in toolInput) desc() string {
	return firstNonEmpty(in.Description, in.ToolSummary, in.Role)
}

func (in toolInput) targetPath() string {
	return firstNonEmpty(in.FilePath, in.NotebookPath, in.Path, in.CapPath, in.TargetFile, in.DirectoryPath, in.SearchPath)
}

func (in toolInput) taskID() string {
	return firstNonEmpty(in.TaskID, in.CapTaskID)
}

func (in toolInput) taskAction() string {
	return strings.ToLower(firstNonEmpty(in.Action, in.CapAction))
}

func (in toolInput) urlStr() string {
	return firstNonEmpty(in.URL, in.CapURL)
}

func (c *ToolCall) ref() CallRef {
	return CallRef{ToolID: c.ID, Action: c.Action, Turn: c.Turn, At: c.At}
}

func firstLine(s string, max int) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if len(s) > max {
		s = clip(s, max-1) + "…"
	}
	return s
}

// Relations derives the session's relations. Subagents must be loaded (Load or
// the archive) for hand-backs to appear.
func (s *Session) Relations() *Relations {
	rel := &Relations{Spans: []ActionSpan{}, Tasks: []Task{}, Handbacks: []Handback{}, Retries: []Retry{}, Files: []FileTouched{}, Outside: []Outside{}, Commits: []Commit{}, Events: []Event{}}

	// spans
	for _, t := range s.Turns {
		start := t.StartAt
		for i, a := range t.Actions {
			if start.IsZero() || start.After(a.At) {
				start = a.At
			}
			sp := ActionSpan{Action: a.Index, Turn: t.Index, Start: start, At: a.At, GenEnd: a.At, ToolsEnd: a.At, End: t.EndAt,
				Said: a.StopReason == "end_turn" && a.Text() != ""}
			if i+1 < len(t.Actions) {
				sp.End = t.Actions[i+1].At
			}
			if sp.End.Before(sp.At) {
				sp.End = sp.At
			}
			switch {
			case len(a.ToolCalls) > 0:
				sp.GenEnd = a.ToolCalls[0].At
				for _, c := range a.ToolCalls {
					if c.At.Before(sp.GenEnd) {
						sp.GenEnd = c.At
					}
					if c.EndedAt.After(sp.ToolsEnd) {
						sp.ToolsEnd = c.EndedAt
					}
				}
				if sp.GenEnd.Before(sp.At) {
					sp.GenEnd = sp.At
				}
				if sp.ToolsEnd.Before(sp.GenEnd) {
					sp.ToolsEnd = sp.GenEnd
				}
			case sp.Said:
				// It finished writing at At; what follows is waiting.
			default:
				sp.GenEnd, sp.ToolsEnd = sp.End, sp.End
			}
			rel.Spans = append(rel.Spans, sp)
			// After its tools the model works on the next action; after it spoke, the turn waits.
			start = sp.ToolsEnd
			if sp.Said {
				start = sp.End
			}
		}
	}

	inputs := make([]toolInput, len(s.ToolCalls))
	for i, c := range s.ToolCalls {
		_ = json.Unmarshal(c.Input, &inputs[i]) // unknown shapes leave the zero value
	}

	// background tasks: launch, then every later call that names the task
	taskAt := map[string]int{}
	for i, c := range s.ToolCalls {
		res := c.ResultText()
		m := backgroundID.FindStringSubmatch(res)
		bgID := ""
		if m != nil {
			bgID = firstNonEmpty(m[1], m[2], m[3])
		}
		isAGBg := c.Name == "run_command" && (inputs[i].IsDaemon || bgID != "")
		if bgID == "" && !inputs[i].RunInBackground && !isAGBg {
			continue
		}
		id := fmt.Sprintf("task-%d", c.Action)
		if bgID != "" {
			id = bgID
		}
		label := inputs[i].desc()
		if label == "" {
			label = firstLine(inputs[i].cmd(), 60)
		}
		taskAt[id] = len(rel.Tasks)
		rel.Tasks = append(rel.Tasks, Task{ID: id, Label: label, Launch: c.ref(), Pickups: []CallRef{}})
	}
	for i, c := range s.ToolCalls {
		raw := string(c.Input)
		tid := inputs[i].taskID()
		tact := inputs[i].taskAction()
		for id, ti := range taskAt {
			t := &rel.Tasks[ti]
			if c.ID == t.Launch.ToolID || c.At.Before(t.Launch.At) {
				continue
			}
			switch {
			case (c.Name == "TaskStop" && tid == id) || (c.Name == "manage_task" && tact == "kill" && tid == id):
				r := c.ref()
				t.Stop = &r
			case (c.Name == "TaskOutput" && tid == id) ||
				(c.Name == "manage_task" && (tact == "status" || tact == "send_input") && tid == id) ||
				strings.Contains(raw, "/"+id+".") || strings.Contains(raw, id+".output") || strings.Contains(raw, "/"+id+".log"):
				t.Pickups = append(t.Pickups, c.ref())
				t.Output = c.ResultText()
			}
		}
	}

	// hand-backs
	for _, sa := range s.Subagents {
		var spawn *ToolCall
		for _, c := range s.ToolCalls {
			if c.Subagent == sa {
				spawn = c
				break
			}
		}
		if spawn == nil || sa.Session == nil {
			continue
		}
		hb := Handback{AgentID: sa.AgentID, Spawn: spawn.ref(), EndedAt: sa.Session.LastAt, Action: -1}
		if spawn.Turn < len(s.Turns) {
			for _, a := range s.Turns[spawn.Turn].Actions {
				if a.Index > spawn.Action && !a.At.Before(hb.EndedAt) {
					hb.Action = a.Index
					break
				}
			}
		}
		for _, c := range sa.Session.ToolCalls {
			if c.Name == "SubagentHandback" || c.Name == "send_message" || c.Name == "post_message" {
				var in toolInput
				if json.Unmarshal(c.Input, &in) == nil {
					if msg := firstNonEmpty(in.Message, in.Text); msg != "" {
						hb.Message = msg
					}
				}
			}
		}
		rel.Handbacks = append(rel.Handbacks, hb)
	}

	// retries
	for i, c := range s.ToolCalls {
		if !c.IsError {
			continue
		}
		for _, d := range s.ToolCalls[i+1:] {
			if d.Turn != c.Turn {
				break
			}
			if d.Name == c.Name && d.Action > c.Action { // the same action's parallel calls are siblings, not retries
				rel.Retries = append(rel.Retries, Retry{Failed: c.ref(), Retry: d.ref()})
				break
			}
		}
	}

	// files and outside services
	files := map[string]*FileTouched{}
	turnsOf := map[string]map[int]bool{}
	touch := func(c *ToolCall, path, mode string) {
		path = strings.TrimPrefix(path, "./")
		if path == "" || (noisePath.MatchString(path) && !brainArtifactPath.MatchString(path)) {
			return
		}
		f := files[path]
		if f == nil {
			f = &FileTouched{Path: path}
			files[path] = f
			turnsOf[path] = map[int]bool{}
		}
		for _, t := range f.Touches {
			if t.ToolID == c.ID {
				return
			}
		}
		f.Touches = append(f.Touches, FileTouch{CallRef: c.ref(), Mode: mode, Tool: c.Name})
		turnsOf[path][c.Turn] = true
		if mode == "write" {
			f.Writes++
		}
	}
	outside := map[string]*Outside{}
	reach := func(kind, name string, c *ToolCall) {
		k := kind + "\x00" + name
		o := outside[k]
		if o == nil {
			o = &Outside{Kind: kind, Name: name}
			outside[k] = o
		}
		o.Calls = append(o.Calls, c.ref())
	}
	for i, c := range s.ToolCalls {
		in := inputs[i]
		cmd := in.cmd()
		switch {
		case c.Name == "Read" || c.Name == "Glob" || c.Name == "Grep" || c.Name == "LS" ||
			c.Name == "read_file" || c.Name == "view_file" || c.Name == "list_dir" || c.Name == "grep_search" || c.Name == "find_by_name":
			p := in.targetPath()
			touch(c, p, "read")
			if (c.Name == "read_file" || c.Name == "Read") && p != "" {
				if m := agSkillFileRe.FindStringSubmatch(p); m != nil {
					reach("skill", m[1], c)
				}
			}
		case c.Name == "Write" || c.Name == "Edit" || c.Name == "MultiEdit" || c.Name == "NotebookEdit" ||
			c.Name == "write_file" || c.Name == "edit_file" || c.Name == "replace_file_content" || c.Name == "multi_replace_file_content":
			touch(c, in.targetPath(), "write")
		case (c.Name == "Bash" || c.Name == "run_command") && cmd != "":
			seen := map[string]bool{}
			for _, p := range pathInCommand.FindAllString(cmd, -1) {
				if seen[p] {
					continue
				}
				seen[p] = true
				mode := "read"
				if writesTo(cmd, p) {
					mode = "write"
				}
				touch(c, p, mode)
			}
			if !c.IsError && c.Paired {
				rel.Commits = append(rel.Commits, commitsIn(cmd, c.ResultText(), c.ref())...)
			}
		case (c.Name == "WebFetch" || c.Name == "read_url_content") && in.urlStr() != "":
			uStr := in.urlStr()
			host := uStr
			if u, err := url.Parse(uStr); err == nil && u.Host != "" {
				host = u.Host
			}
			reach("web", host, c)
		case c.Name == "WebSearch" || c.Name == "search_web":
			name := "web search"
			if in.Domain != "" {
				name = in.Domain
			}
			reach("search", name, c)
		case c.Name == "Skill" && in.Skill != "":
			reach("skill", in.Skill, c)
		case strings.HasPrefix(c.Name, "mcp__"):
			parts := strings.SplitN(c.Name, "__", 3)
			if len(parts) >= 2 {
				reach("connector", parts[1], c)
			}
		case strings.HasPrefix(c.Name, "mcp_"):
			parts := strings.SplitN(c.Name, "_", 3)
			if len(parts) >= 3 && parts[1] != "" {
				reach("connector", parts[1], c)
			}
		}
	}
	callAt := map[string]int{}
	for i, c := range s.ToolCalls {
		callAt[c.ID] = i
	}
	for p, f := range files {
		f.Turns = len(turnsOf[p])
		// Where the file may be: each touch says where its command was working,
		// and they do not always agree (a recorded directory can lag a `cd` in
		// the call before, and a path can be named from anywhere).
		votes := map[string]int{}
		var order []string
		for k := len(f.Touches) - 1; k >= 0; k-- {
			at := f.Touches[k]
			i, ok := callAt[at.ToolID]
			if !ok {
				continue
			}
			cwd := s.Cwd
			if at.Action >= 0 && at.Action < len(s.Actions) && s.Actions[at.Action].Cwd != "" {
				cwd = s.Actions[at.Action].Cwd
			}
			if where := resolvePath(p, cwd, inputs[i].cmd()); where != "" {
				if votes[where] == 0 {
					order = append(order, where)
				}
				votes[where]++
			}
		}
		sort.SliceStable(order, func(i, j int) bool { return votes[order[i]] > votes[order[j]] })
		for _, cwd := range s.Cwds {
			if where := resolvePath(p, cwd, ""); where != "" && votes[where] == 0 {
				votes[where] = 1
				order = append(order, where)
			}
		}
		f.Places = order
		rel.Files = append(rel.Files, *f)
	}
	sort.Slice(rel.Files, func(i, j int) bool {
		a, b := rel.Files[i], rel.Files[j]
		if a.Writes != b.Writes {
			return a.Writes > b.Writes
		}
		if len(a.Touches) != len(b.Touches) {
			return len(a.Touches) > len(b.Touches)
		}
		return a.Path < b.Path
	})
	for _, o := range outside {
		rel.Outside = append(rel.Outside, *o)
	}
	sort.Slice(rel.Outside, func(i, j int) bool {
		if rel.Outside[i].Kind != rel.Outside[j].Kind {
			return rel.Outside[i].Kind < rel.Outside[j].Kind
		}
		return rel.Outside[i].Name < rel.Outside[j].Name
	})

	// events
	turnAt := func(at time.Time) int {
		n := 0
		for _, t := range s.Turns {
			if !t.StartAt.After(at) {
				n = t.Index
			}
		}
		return n
	}
	for _, r := range s.Records {
		if r.Type == "system" && r.Subtype == "api_error" {
			rel.Events = append(rel.Events, Event{Kind: "api_error", At: r.Timestamp, Turn: turnAt(r.Timestamp), Message: errorText(r.Error)})
		}
	}
	for _, a := range s.Actions {
		if !a.Synthetic {
			continue
		}
		kind := "synthetic"
		if a.SyntheticKind == "api_error" {
			kind = "synthetic_api_error"
		}
		idx := a.Index
		rel.Events = append(rel.Events, Event{Kind: kind, At: a.At, Turn: a.Turn, Action: &idx, Message: firstLine(a.Text(), 200)})
	}
	sort.SliceStable(rel.Events, func(i, j int) bool { return rel.Events[i].At.Before(rel.Events[j].At) })
	return rel
}

// commitsIn finds the commits a successful shell command made: one per `git
// commit` it ran, with the subject from the message and the id from the output.
func commitsIn(cmd, output string, call CallRef) []Commit {
	runs := commitCommand.FindAllStringIndex(cmd, -1)
	if len(runs) == 0 || strings.Contains(output, "nothing to commit") || strings.Contains(output, "no changes added to commit") {
		return nil
	}
	printed := commitLine.FindAllStringSubmatch(output, -1)
	logged := logLine.FindAllStringSubmatch(output, -1)
	var out []Commit
	for i, run := range runs {
		// Its arguments: up to the next `git commit`, or the end. A message
		// may run over several lines (a multi-line -m, a heredoc).
		args := cmd[run[1]:]
		if i+1 < len(runs) {
			args = cmd[run[1]:runs[i+1][0]]
		}
		if strings.Contains(args, "--dry-run") {
			continue
		}
		co := Commit{Call: call, Subject: commitSubject(args)}
		if i < len(printed) {
			// git's own line: authoritative for all three.
			co.Branch, co.SHA, co.Subject = printed[i][1], printed[i][2], strings.TrimSpace(printed[i][3])
		} else if co.Subject != "" {
			for _, l := range logged {
				if strings.HasPrefix(co.Subject, strings.TrimSuffix(l[2], "…")) || strings.HasPrefix(l[2], co.Subject) {
					co.SHA = l[1]
					break
				}
			}
		}
		out = append(out, co)
	}
	return out
}

// commitSubject reads the first line of the commit message from a `git
// commit`'s arguments: a quoted string after -m, or a heredoc inside
// "$(cat <<'EOF' …)".
func commitSubject(from string) string {
	m := commitMessage.FindStringSubmatch(from)
	if m == nil {
		return ""
	}
	msg := m[1] + m[2]
	if strings.HasPrefix(msg, "$(cat <<") {
		// The message is the heredoc's body: skip the line that opens it.
		if nl := strings.IndexByte(msg, '\n'); nl >= 0 {
			msg = msg[nl+1:]
		} else {
			return ""
		}
	}
	msg = strings.NewReplacer(`\"`, `"`, "\\`", "`", `\$`, `$`).Replace(msg)
	return firstLine(msg, 200)
}

func firstNonEmpty(a ...string) string {
	for _, s := range a {
		if s != "" {
			return s
		}
	}
	return ""
}

var cdInCommand = regexp.MustCompile(`(?m)(?:^|&&|;|\()\s*cd\s+("[^"]+"|'[^']+'|[^\s;&|)]+)`)

// resolvePath says where a path a session wrote is on disk. An absolute path
// is itself; "~/x" is under the home the working directory sits in; a relative
// one is under the working directory of its action, or under the directory the
// command changed to before naming it (`cd agent && cat > sessions/x.md`).
// Empty when there is nothing to resolve against.
//
// DECISION: like the paths themselves this reads the shell without parsing it.
// A `cd` inside a subshell or a loop is followed as if it were not.
func resolvePath(raw, cwd, command string) string {
	home := ""
	if parts := strings.Split(cwd, "/"); len(parts) >= 3 && parts[0] == "" && (parts[1] == "Users" || parts[1] == "home") {
		home = "/" + parts[1] + "/" + parts[2]
	}
	expand := func(p string) string {
		if p == "~" || strings.HasPrefix(p, "~/") {
			if home == "" {
				return ""
			}
			return home + strings.TrimPrefix(p, "~")
		}
		return p
	}
	raw = expand(raw)
	if raw == "" {
		return ""
	}
	if strings.HasPrefix(raw, "/") {
		return pathClean(raw)
	}
	base := cwd
	if command != "" {
		upTo := len(command)
		if i := strings.Index(command, raw); i >= 0 {
			upTo = i
		}
		for _, m := range cdInCommand.FindAllStringSubmatch(command[:upTo], -1) {
			dir := expand(strings.Trim(m[1], `"'`))
			switch {
			case dir == "" || strings.ContainsAny(dir, "$`"):
				// A variable or a substitution: where it leads is not in the text.
			case strings.HasPrefix(dir, "/"):
				base = dir
			case base != "":
				base = base + "/" + dir
			}
		}
	}
	if base == "" {
		return ""
	}
	return pathClean(base + "/" + raw)
}

// pathClean is filepath.Clean for the slash-separated paths of a transcript.
func pathClean(p string) string {
	var out []string
	for _, part := range strings.Split(p, "/") {
		switch part {
		case "", ".":
		case "..":
			if len(out) > 0 {
				out = out[:len(out)-1]
			}
		default:
			out = append(out, part)
		}
	}
	return "/" + strings.Join(out, "/")
}

// writesTo says whether a shell command writes the path: a redirect, tee, an
// in-place edit, or the destination of cp, mv or touch.
func writesTo(cmd, path string) bool {
	// Find the path as plain text, then look at what stands just before it.
	// Running one pattern per path over the whole command (commands can be
	// whole files in a heredoc) was most of the relations pass.
	for from := 0; ; {
		i := strings.Index(cmd[from:], path)
		if i < 0 {
			return false
		}
		i += from
		if writeBefore.MatchString(cmd[max(0, i-writeLookback):i]) {
			return true
		}
		from = i + 1
	}
}

// writeBefore matches what precedes a path that is being written: a redirect,
// tee, an in-place sed, or the source argument of cp or mv, or touch.
var writeBefore = regexp.MustCompile(`(?:>{1,2}\s*|tee\s+(?:-a\s+)?|sed\s+-i[^|;&\n]*\s|cp\s+\S+\s+|mv\s+\S+\s+|touch\s+)$`)

// writeLookback is how far before a path writeBefore looks: room for a long
// sed expression or a long source path.
const writeLookback = 512

// errorText renders a record's error field: a string, or an object's message.
func errorText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return firstLine(s, 200)
	}
	var o struct {
		Message string `json:"message"`
		Error   struct {
			Message string `json:"message"`
			Type    string `json:"type"`
		} `json:"error"`
		Status int `json:"status"`
	}
	if json.Unmarshal(raw, &o) == nil {
		msg := firstNonEmpty(o.Message, o.Error.Message, o.Error.Type)
		if o.Status != 0 {
			msg = strings.TrimSpace(fmt.Sprintf("%d %s", o.Status, msg))
		}
		return firstLine(msg, 200)
	}
	return ""
}

// ImageRef describes one image in the session without its bytes.
type ImageRef struct {
	Index int       `json:"index"`
	Turn  int       `json:"turn"`
	At    time.Time `json:"at"`
	Where string    `json:"where"` // "prompt" or "tool_result"
	// Agent is the id of the subagent whose transcript holds the image, ""
	// for the session's own. Turn is then the turn that started the subagent.
	Agent     string `json:"agent,omitempty"`
	ToolID    string `json:"tool_id,omitempty"`
	MediaType string `json:"media_type"`
	Size      int    `json:"size"` // decoded bytes
}

// Images lists every inline image, without payloads: the session's own in
// file order, then each subagent's.
func (s *Session) Images() []ImageRef {
	refs, _ := s.images(-1)
	return refs
}

// ImageData returns image n's media type and base64 payload.
func (s *Session) ImageData(n int) (mediaType, b64 string, err error) {
	refs, data := s.images(n)
	if n < 0 || n >= len(refs) {
		return "", "", fmt.Errorf("image %d out of range (session has %d images)", n, len(refs))
	}
	if data == "" {
		return "", "", fmt.Errorf("image %d has no payload in this transcript", n)
	}
	return refs[n].MediaType, data, nil
}

// images lists what Images lists and returns the payload of image want.
//
// DECISION: the subagents' images are listed with the session's. The count
// beside them (stats.Summary.Images) has always added the subagents', so a
// session whose subagent read two pictures said "Images 2" over an empty list
// (seen 2026-11-11). They are the session's work and worth seeing; one level
// of subagents, as the count goes.
func (s *Session) images(want int) ([]ImageRef, string) {
	refs := []ImageRef{}
	data := ""
	add := func(r *Record, b Block, turn int, where, agent, toolID string) {
		if b.Type != "image" || b.Source == nil {
			return
		}
		size := b.Source.Size
		if b.Source.Data != "" {
			size = len(b.Source.Data) * 3 / 4
		}
		if len(refs) == want {
			data = b.Source.Data
		}
		refs = append(refs, ImageRef{Index: len(refs), Turn: turn, At: r.Timestamp, Where: where, Agent: agent, ToolID: toolID, MediaType: b.Source.MediaType, Size: size})
	}
	// walk adds the images of one transcript. turnOf says which turn a record
	// belongs to, given the turn of the record before it.
	walk := func(sess *Session, agent string, turnOf func(r *Record, turn int) int, turn int) {
		for _, r := range sess.Records {
			if (r.Type != "user" && r.Type != AGTypeUserInput && r.Type != AGTypeGeneric) || r.Message == nil {
				continue
			}
			turn = turnOf(r, turn)
			for _, b := range r.Message.Content {
				add(r, b, turn, "prompt", agent, "")
				if b.Type == "tool_result" {
					for _, inner := range b.Content {
						add(r, inner, turn, "tool_result", agent, b.ToolUseID)
					}
				}
			}
		}
	}
	promptTurn := map[string]int{}
	for _, t := range s.Turns {
		if t.Prompt != nil {
			promptTurn[t.Prompt.UUID] = t.Index
		}
	}
	walk(s, "", func(r *Record, turn int) int {
		if t, ok := promptTurn[r.UUID]; ok {
			return t
		}
		return turn
	}, 0)
	// A subagent's images sit in the turn whose tool call started it.
	started := map[string]int{}
	for _, c := range s.ToolCalls {
		if c.Subagent != nil {
			started[c.Subagent.AgentID] = c.Turn
		}
	}
	for _, sa := range s.Subagents {
		if sa.Session == nil {
			continue
		}
		walk(sa.Session, sa.AgentID, func(_ *Record, turn int) int { return turn }, started[sa.AgentID])
	}
	return refs, data
}
