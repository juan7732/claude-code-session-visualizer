package transcript

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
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
	add := func(sess *Session, r *Record, b Block, turn int, where, agent, toolID string, promptOrd int) {
		if b.Type != "image" || b.Source == nil {
			return
		}
		size := b.Source.Size
		mt := b.Source.MediaType
		needPayload := len(refs) == want
		if b.Source.Data != "" {
			size = len(b.Source.Data) * 3 / 4
			if needPayload {
				data = b.Source.Data
			}
		} else {
			extSize, extMedia, extB64 := resolveExternalImage(s, sess, b.Source, where, agent, toolID, promptOrd, needPayload)
			if extSize > 0 {
				size = extSize
			}
			if extMedia != "" {
				mt = extMedia
			}
			if needPayload && extB64 != "" {
				data = extB64
			}
		}
		refs = append(refs, ImageRef{Index: len(refs), Turn: turn, At: r.Timestamp, Where: where, Agent: agent, ToolID: toolID, MediaType: mt, Size: size})
	}
	// walk adds the images of one transcript. turnOf says which turn a record
	// belongs to, given the turn of the record before it.
	walk := func(sess *Session, agent string, turnOf func(r *Record, turn int) int, turn int) {
		promptOrd := 0
		for _, r := range sess.Records {
			if (r.Type != "user" && r.Type != AGTypeUserInput && r.Type != AGTypeGeneric) || r.Message == nil {
				continue
			}
			turn = turnOf(r, turn)
			for _, b := range r.Message.Content {
				if b.Type == "image" {
					add(sess, r, b, turn, "prompt", agent, "", promptOrd)
					promptOrd++
				}
				if b.Type == "tool_result" {
					for _, inner := range b.Content {
						add(sess, r, inner, turn, "tool_result", agent, b.ToolUseID, -1)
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

const maxResolvedImageBytes = 32 << 20

// ArchiveMediaKey builds the deterministic companion filename stem used to
// preserve external tool-read images in `<companion>/media/` (#22).
func ArchiveMediaKey(agent, toolID string) string {
	raw := toolID
	if agent != "" {
		raw = agent + "--" + toolID
	}
	var sb strings.Builder
	for i := 0; i < len(raw); i++ {
		ch := raw[i]
		if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '-' || ch == '_' {
			sb.WriteByte(ch)
		} else {
			sb.WriteByte('_')
		}
	}
	return sb.String()
}

// ToolImagePath extracts the image file path read by a `read_file` or `view_file`
// tool call (or `Read`), returning "" if the path does not have a standard image extension.
func ToolImagePath(c *ToolCall) string {
	if c == nil {
		return ""
	}
	switch c.Name {
	case "read_file", "view_file", "Read":
	default:
		return ""
	}
	var in toolInput
	if json.Unmarshal(c.Input, &in) != nil {
		return ""
	}
	p := cleanImageCandidatePath(in.targetPath())
	if !hasImageExt(p) {
		return ""
	}
	return p
}

func cleanImageCandidatePath(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if strings.HasPrefix(raw, "file://") {
		if u, err := url.Parse(raw); err == nil && u.Path != "" {
			raw = u.Path
		} else {
			raw = strings.TrimPrefix(raw, "file://")
		}
	}
	return filepath.Clean(raw)
}

func hasImageExt(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".png", ".jpg", ".jpeg", ".webp", ".gif":
		return true
	}
	return false
}

func mediaTypeForExt(path, fallback string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".webp":
		return "image/webp"
	case ".gif":
		return "image/gif"
	}
	return fallback
}

// resolveExternalImage resolves Antigravity image blocks whose inline base64
// payload was stripped from `transcript_full.jsonl` (#22):
//  1. Archived companion `<dir>/<rootID>/media/<key>.*` or `user_uploaded/*`
//  2. Live `<brain>/<id>/.user_uploaded/*` for prompt images
//  3. Paired `read_file` / `view_file` path on disk (regular image file <= 32 MB)
func resolveExternalImage(root, sess *Session, src *ImageSource, where, agent, toolID string, promptOrd int, loadBytes bool) (size int, mediaType, b64 string) {
	if src == nil || sess == nil {
		return 0, "", ""
	}

	tryFile := func(p string) (int, string, string, bool) {
		if p == "" || !filepath.IsAbs(p) || !hasImageExt(p) {
			return 0, "", "", false
		}
		st, err := os.Lstat(p)
		if err != nil || !st.Mode().IsRegular() || st.Size() <= 0 || st.Size() > maxResolvedImageBytes {
			return 0, "", "", false
		}
		mt := mediaTypeForExt(p, src.MediaType)
		if !loadBytes {
			return int(st.Size()), mt, "", true
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return 0, "", "", false
		}
		return len(b), mt, base64.StdEncoding.EncodeToString(b), true
	}

	var companionDir string
	if root != nil && root.Path != "" && strings.HasSuffix(root.Path, ".zst") && root.ID != "" {
		companionDir = filepath.Join(filepath.Dir(root.Path), root.ID)
	}
	brainDirOf := func(s *Session) string {
		if s == nil || s.Path == "" || strings.HasSuffix(s.Path, ".zst") {
			return ""
		}
		logsDir := filepath.Dir(s.Path)
		sysDir := filepath.Dir(logsDir)
		if filepath.Base(logsDir) == "logs" && filepath.Base(sysDir) == ".system_generated" {
			return filepath.Dir(sysDir)
		}
		return ""
	}

	if where == "tool_result" && toolID != "" {
		if companionDir != "" {
			stem := ArchiveMediaKey(agent, toolID)
			for _, ext := range []string{".png", ".jpg", ".jpeg", ".webp", ".gif"} {
				if sz, mt, enc, ok := tryFile(filepath.Join(companionDir, "media", stem+ext)); ok {
					return sz, mt, enc
				}
			}
		}
		var matchedCall *ToolCall
		for _, c := range sess.ToolCalls {
			if c.ID == toolID {
				matchedCall = c
				break
			}
		}
		if p := ToolImagePath(matchedCall); p != "" {
			if companionDir != "" {
				if sz, mt, enc, ok := tryFile(filepath.Join(companionDir, "artifacts", filepath.Base(p))); ok {
					return sz, mt, enc
				}
			}
			if sz, mt, enc, ok := tryFile(p); ok {
				return sz, mt, enc
			}
		}
	}

	if where == "prompt" {
		if hint := cleanImageCandidatePath(src.PathHint); hint != "" {
			if filepath.IsAbs(hint) {
				if sz, mt, enc, ok := tryFile(hint); ok {
					return sz, mt, enc
				}
			}
			base := filepath.Base(hint)
			if companionDir != "" {
				if sz, mt, enc, ok := tryFile(filepath.Join(companionDir, "user_uploaded", base)); ok {
					return sz, mt, enc
				}
			}
			if bd := brainDirOf(sess); bd != "" {
				if sz, mt, enc, ok := tryFile(filepath.Join(bd, ".user_uploaded", base)); ok {
					return sz, mt, enc
				}
			}
		}
		var uploadDirs []string
		if companionDir != "" {
			uploadDirs = append(uploadDirs, filepath.Join(companionDir, "user_uploaded"))
		}
		if bd := brainDirOf(sess); bd != "" {
			uploadDirs = append(uploadDirs, filepath.Join(bd, ".user_uploaded"))
		}
		for _, dir := range uploadDirs {
			entries, err := os.ReadDir(dir)
			if err != nil {
				continue
			}
			var files []string
			for _, e := range entries {
				if !e.IsDir() && !strings.HasPrefix(e.Name(), ".") && hasImageExt(e.Name()) {
					files = append(files, filepath.Join(dir, e.Name()))
				}
			}
			sort.Strings(files)
			if promptOrd >= 0 && promptOrd < len(files) {
				if sz, mt, enc, ok := tryFile(files[promptOrd]); ok {
					return sz, mt, enc
				}
			}
		}
	}
	return 0, "", ""
}
