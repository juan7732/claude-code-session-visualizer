package transcript

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// persistedOutput is how Claude Code opens a tool result it wrote to a file
// because it was too large for the transcript.
const persistedOutput = "<persisted-output>"

var spilledMarker = regexp.MustCompile(`Full output saved to: (\S+)`)

// MaxSpilledBytes is how much of a spilled tool output is read back.
const MaxSpilledBytes = 8 << 20

// spilledPath finds the persisted-output path of a large tool result: the
// toolUseResult's persistedOutputPath, else the marker line in the text.
//
// DECISION: the marker counts only in a result that opens with
// <persisted-output>, as every real spill does (14 of 14 on 2026-11-11). The
// sentence alone is something a tool can print: six results in the same
// transcripts merely quoted it (a grep over this file, a page about it), and
// each of those became a path the engine would go and read.
func spilledPath(toolUseResult json.RawMessage, text string) string {
	if len(toolUseResult) > 0 {
		var t struct {
			Path string `json:"persistedOutputPath"`
		}
		if json.Unmarshal(toolUseResult, &t) == nil && t.Path != "" {
			return t.Path
		}
	}
	if !strings.HasPrefix(strings.TrimSpace(text), persistedOutput) {
		return ""
	}
	if m := spilledMarker.FindStringSubmatch(text); m != nil {
		return m[1]
	}
	return ""
}

// SpilledPath resolves a tool call's spilled output to a readable file: first
// under this session's own companion directory (so archives and fixtures
// work), then at the path Claude Code recorded. ok is false when neither exists.
//
// DECISION: the recorded path is taken only when it is a regular file in a
// directory named tool-results, which is where Claude Code puts them. What a
// transcript says is not trusted to name any file: a tool result, or a
// connector's structured answer, could otherwise point the engine at
// ~/.ssh/id_rsa and have it shown as the tool's output, or at /dev/zero.
func (s *Session) SpilledPath(c *ToolCall) (path string, ok bool) {
	if c == nil || c.Spilled == "" {
		return "", false
	}
	recorded := filepath.Clean(c.Spilled)
	// Antigravity spills large outputs to <brain>/<id>/.system_generated/steps/<idx>/output.txt
	// (mirrored in the archive under <archive>/antigravity/<project>/<id>/steps/<idx>/output.txt).
	if filepath.Base(recorded) == "output.txt" {
		stepIdx := filepath.Base(filepath.Dir(recorded))
		stepsDir := filepath.Dir(filepath.Dir(recorded))
		if isDigits(stepIdx) && filepath.Base(stepsDir) == "steps" {
			if s.Path != "" {
				// Archive companion directory: <dir>/<session-id>/steps/<idx>/output.txt
				if s.ID != "" {
					arch := filepath.Join(filepath.Dir(s.Path), s.ID, "steps", stepIdx, "output.txt")
					if isRegular(arch) {
						return arch, true
					}
				}
				// Live brain directory: <brain>/<id>/.system_generated/logs/transcript*.jsonl
				logsDir := filepath.Dir(s.Path)
				sysDir := filepath.Dir(logsDir)
				if filepath.Base(logsDir) == "logs" && filepath.Base(sysDir) == ".system_generated" {
					live := filepath.Join(sysDir, "steps", stepIdx, "output.txt")
					if isRegular(live) {
						return live, true
					}
				}
			}
			sysGenDir := filepath.Dir(stepsDir)
			convDir := filepath.Dir(sysGenDir)
			if filepath.IsAbs(recorded) && filepath.Base(sysGenDir) == ".system_generated" &&
				(s.ID == "" || strings.EqualFold(filepath.Base(convDir), s.ID)) && isRegular(recorded) {
				return recorded, true
			}
			return "", false
		}
	}
	if s.Path != "" {
		local := filepath.Join(filepath.Dir(s.Path), s.ID, "tool-results", filepath.Base(c.Spilled))
		if isRegular(local) {
			return local, true
		}
	}
	if filepath.IsAbs(recorded) && filepath.Base(filepath.Dir(recorded)) == "tool-results" && isRegular(recorded) {
		return recorded, true
	}
	return "", false
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// isRegular reports whether path is a regular file, not following a link.
func isRegular(path string) bool {
	st, err := os.Lstat(path)
	return err == nil && st.Mode().IsRegular()
}

// SpilledText reads a tool call's spilled output, at most MaxSpilledBytes of
// it. path is where it was read from; ok is false when there is none to read.
func (s *Session) SpilledText(c *ToolCall) (text, path string, truncated, ok bool) {
	path, ok = s.SpilledPath(c)
	if !ok {
		return "", "", false, false
	}
	f, err := os.Open(path)
	if err != nil {
		return "", path, false, false
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, MaxSpilledBytes+1))
	if err != nil {
		return "", path, false, false
	}
	if len(b) > MaxSpilledBytes {
		b, truncated = b[:MaxSpilledBytes], true
		// Do not end inside a character: back to the last one's first byte, and drop it when it is cut.
		i := len(b) - 1
		for i > 0 && i > len(b)-utf8.UTFMax && !utf8.RuneStart(b[i]) {
			i--
		}
		if !utf8.FullRune(b[i:]) {
			b = b[:i]
		}
	}
	return string(b), path, truncated, true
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
