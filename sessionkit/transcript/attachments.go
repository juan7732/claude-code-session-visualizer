package transcript

import (
	"fmt"
	"strings"
	"time"
)

const maxAttachmentTextBytes = 64 << 10

// AttachmentEntry is one `attachment` record from a session transcript,
// positioned at the turn and following action it fed.
type AttachmentEntry struct {
	Index     int       `json:"index"`
	Turn      int       `json:"turn"`
	Action    int       `json:"action"` // next action after this attachment, or -1
	At        time.Time `json:"at"`
	Kind      string    `json:"kind"`
	Role      string    `json:"role,omitempty"`
	Filename  string    `json:"filename,omitempty"`
	Chars     int       `json:"chars"`
	Text      string    `json:"text"`
	Truncated bool      `json:"truncated,omitempty"`
}

// Attachments returns every `attachment` record in the main session in file
// order, with its rendered text or a summary of its structured payload.
func (s *Session) Attachments() []AttachmentEntry {
	out := []AttachmentEntry{}
	if s == nil {
		return out
	}

	// Map each action's opening record pointer to its action index so we can
	// walk forward in O(records + actions).
	actionFirstLine := make([]int, len(s.Actions))
	for i, a := range s.Actions {
		if len(a.Records) > 0 {
			actionFirstLine[i] = a.Records[0].Line
		} else {
			actionFirstLine[i] = -1
		}
	}

	turnFor := func(at time.Time, nextAction int) int {
		if nextAction >= 0 && nextAction < len(s.Actions) {
			return s.Actions[nextAction].Turn
		}
		if len(s.Turns) == 0 {
			return -1
		}
		if !at.IsZero() {
			turn := 0
			for _, t := range s.Turns {
				if !t.StartAt.IsZero() && !t.StartAt.After(at) {
					turn = t.Index
				}
			}
			return turn
		}
		return s.Turns[len(s.Turns)-1].Index
	}

	nextActCursor := 0
	for _, r := range s.Records {
		if r.Type != "attachment" || r.Attachment == nil {
			continue
		}
		for nextActCursor < len(s.Actions) && (actionFirstLine[nextActCursor] < 0 || actionFirstLine[nextActCursor] < r.Line) {
			nextActCursor++
		}
		nextAct := -1
		if nextActCursor < len(s.Actions) {
			nextAct = s.Actions[nextActCursor].Index
		}

		var env struct {
			Attachment struct {
				Type       string   `json:"type"`
				Filename   string   `json:"filename"`
				Path       string   `json:"path"`
				Names      []string `json:"names"`
				AddedTypes []string `json:"addedTypes"`
				AddedNames []string `json:"addedNames"`
				HookName   string   `json:"hookName"`
				HookEvent  string   `json:"hookEvent"`
				Content    []string `json:"content"`
				Files      []struct {
					Path string `json:"path"`
					Type string `json:"type"`
				} `json:"files"`
			} `json:"attachment"`
			Rendered []struct {
				Content string `json:"content"`
			} `json:"rendered"`
		}
		_ = r.Decode(&env)

		var sb strings.Builder
		for _, part := range env.Rendered {
			sb.WriteString(part.Content)
		}
		txt := strings.TrimSpace(sb.String())
		if txt == "" {
			txt = summarizeStructuredAttachment(
				env.Attachment.Type,
				env.Attachment.Names,
				env.Attachment.AddedTypes,
				env.Attachment.AddedNames,
				env.Attachment.HookName,
				env.Attachment.HookEvent,
				env.Attachment.Content,
				env.Attachment.Files,
			)
		}

		filename := firstNonEmpty(env.Attachment.Filename, env.Attachment.Path)
		if filename == "" && len(env.Attachment.Files) == 1 {
			filename = env.Attachment.Files[0].Path
		}

		at := r.Timestamp
		turn := turnFor(at, nextAct)
		if at.IsZero() {
			if nextAct >= 0 && nextAct < len(s.Actions) {
				at = s.Actions[nextAct].At
			} else if turn >= 0 && turn < len(s.Turns) {
				at = s.Turns[turn].StartAt
			} else {
				at = s.FirstAt
			}
		}

		chars := len(txt)
		truncated := false
		if len(txt) > maxAttachmentTextBytes {
			txt = clip(txt, maxAttachmentTextBytes)
			truncated = true
		}

		kind := r.Attachment.Type
		if kind == "" {
			kind = "attachment"
		}
		out = append(out, AttachmentEntry{
			Index:     len(out),
			Turn:      turn,
			Action:    nextAct,
			At:        at,
			Kind:      kind,
			Role:      r.RenderedRole,
			Filename:  filename,
			Chars:     chars,
			Text:      txt,
			Truncated: truncated,
		})
	}
	return out
}

func summarizeStructuredAttachment(
	kind string,
	names, addedTypes, addedNames []string,
	hookName, hookEvent string,
	content []string,
	files []struct {
		Path string `json:"path"`
		Type string `json:"type"`
	},
) string {
	switch {
	case len(names) > 0:
		return fmt.Sprintf("%d listed: %s", len(names), strings.Join(names, ", "))
	case len(addedTypes) > 0:
		return fmt.Sprintf("Added agent types: %s", strings.Join(addedTypes, ", "))
	case len(addedNames) > 0:
		return fmt.Sprintf("Deferred tools: %s", strings.Join(addedNames, ", "))
	case len(files) > 0:
		parts := make([]string, 0, len(files))
		for _, f := range files {
			if f.Type != "" {
				parts = append(parts, fmt.Sprintf("%s (%s)", f.Path, f.Type))
			} else {
				parts = append(parts, f.Path)
			}
		}
		return "Files:\n" + strings.Join(parts, "\n")
	case hookName != "" || hookEvent != "":
		label := firstNonEmpty(hookName, hookEvent)
		if len(content) > 0 {
			return label + ": " + strings.Join(content, "\n")
		}
		return label
	case len(content) > 0:
		return strings.Join(content, "\n")
	default:
		return strings.ReplaceAll(kind, "_", " ")
	}
}
