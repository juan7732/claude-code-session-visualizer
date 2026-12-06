package transcript

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/juan7732/claude-code-session-visualizer/sessionkit/pricing"
)

// Antigravity transcript step types (docs/antigravity.md).
const (
	AGTypeUserInput       = "USER_INPUT"
	AGTypePlannerResponse = "PLANNER_RESPONSE"
	AGTypeGeneric         = "GENERIC"
	AGTypeSystemMessage   = "SYSTEM_MESSAGE"
	AGTypeCheckpoint      = "CHECKPOINT"
)

type agStep struct {
	StepIndex       int             `json:"step_index"`
	Source          string          `json:"source"`
	Type            string          `json:"type"`
	Status          string          `json:"status"`
	CreatedAt       string          `json:"created_at"`
	Model           string          `json:"model"`
	InputTokens     int             `json:"input_tokens"`
	CacheReadTokens int             `json:"cache_read_tokens"`
	OutputTokens    int             `json:"output_tokens"`
	Thinking        string          `json:"thinking"`
	Content         string          `json:"content"`
	Error           json.RawMessage `json:"error"`
	ToolCalls       []agToolCall    `json:"tool_calls"`
	Media           []agMedia       `json:"media"`
}

type agToolCall struct {
	ID   string          `json:"id"`
	Name string          `json:"name"`
	Args json.RawMessage `json:"args"`
}

type agMedia struct {
	MimeType   string `json:"mime_type"`
	MimeType2  string `json:"mimeType"`
	MediaType  string `json:"media_type"`
	Data       string `json:"data"`
	Size       int    `json:"size"`
	URI        string `json:"uri"`
	Path       string `json:"path"`
	FilePath   string `json:"file_path"`
	Filename   string `json:"filename"`
	InlineData *struct {
		MimeType  string `json:"mime_type"`
		MimeType2 string `json:"mimeType"`
		Data      string `json:"data"`
	} `json:"inline_data"`
}

func (m agMedia) toImageSource() *ImageSource {
	mt := m.MimeType
	if mt == "" {
		mt = m.MimeType2
	}
	if mt == "" {
		mt = m.MediaType
	}
	data := m.Data
	if m.InlineData != nil {
		if mt == "" {
			mt = m.InlineData.MimeType
		}
		if mt == "" {
			mt = m.InlineData.MimeType2
		}
		if data == "" {
			data = m.InlineData.Data
		}
	}
	if mt == "" {
		mt = "image/png"
	}
	hint := firstNonEmpty(m.Path, m.FilePath, m.URI, m.Filename)
	return &ImageSource{
		Type:      "base64",
		MediaType: mt,
		Data:      data,
		Size:      m.Size,
		PathHint:  hint,
	}
}

var (
	userRequestRe = regexp.MustCompile(`(?s)<USER_REQUEST>\s*(.*?)\s*</USER_REQUEST>`)
	injectedTagRe = regexp.MustCompile(`(?s)<(ADDITIONAL_METADATA|USER_SETTINGS_CHANGE|CONTEXT_SUMMARY|EPHEMERAL_MESSAGE|BROWSER_HOST_FACTS|ide_opened_file|ide_selection|system-reminder|ide_diagnostics)\b[^>]*>.*?</(?:ADDITIONAL_METADATA|USER_SETTINGS_CHANGE|CONTEXT_SUMMARY|EPHEMERAL_MESSAGE|BROWSER_HOST_FACTS|ide_opened_file|ide_selection|system-reminder|ide_diagnostics)>`)
	agSpilledRe   = regexp.MustCompile(`(?:file://)?(/[^\s"'<>]*?/\.system_generated/steps/\d+/output\.txt)`)
)

// ParseAntigravity reads an Antigravity transcript stream (transcript_full.jsonl
// or transcript.jsonl) and builds a Session with Harness == HarnessAntigravity.
// Raw lines are read once and decoded into agStep in parallel across GOMAXPROCS
// workers, avoiding a wasted first decode into Claude's Record envelope.
func ParseAntigravity(r io.Reader) (*Session, error) {
	recs, err := readRawAll(r)
	partial := errors.Is(err, ErrPartialLine)
	if err != nil && !partial {
		return nil, err
	}
	steps := decodeAGStepsParallel(recs)
	s := buildAntigravitySteps(recs, steps)
	s.Partial = partial
	return s, nil
}

type decodedAGStep struct {
	step agStep
	err  error
}

func decodeAGStepsParallel(recs []*Record) []decodedAGStep {
	steps := make([]decodedAGStep, len(recs))
	parallelFor(len(recs), func(i int) {
		r := recs[i]
		if r.Type == MalformedType {
			steps[i].err = r.Malformed
			return
		}
		steps[i].err = lenient(json.Unmarshal(r.Raw, &steps[i].step))
	})
	return steps
}

func isAntigravityRecords(recs []*Record) bool {
	for _, r := range recs {
		if r.Type == MalformedType || len(r.Raw) == 0 {
			continue
		}
		switch r.Type {
		case AGTypeUserInput, AGTypePlannerResponse, AGTypeGeneric, AGTypeSystemMessage, AGTypeCheckpoint:
			return true
		}
		if bytes.Contains(r.Raw, []byte(`"step_index"`)) {
			var probe map[string]json.RawMessage
			if json.Unmarshal(r.Raw, &probe) == nil {
				if _, ok := probe["step_index"]; ok {
					return true
				}
			}
		}
		return false
	}
	return false
}

func isAntigravityPath(path string) bool {
	clean := filepath.ToSlash(filepath.Clean(path))
	if strings.HasSuffix(clean, "/.system_generated/logs/transcript_full.jsonl") ||
		strings.HasSuffix(clean, "/.system_generated/logs/transcript.jsonl") {
		return true
	}
	if strings.Contains(clean, "/archive/antigravity/") {
		return true
	}
	return false
}

// BuildAntigravity assembles a Session from Antigravity step records.
func BuildAntigravity(recs []*Record) *Session {
	return buildAntigravitySteps(recs, decodeAGStepsParallel(recs))
}

func buildAntigravitySteps(recs []*Record, steps []decodedAGStep) *Session {
	s := &Session{
		Harness:      HarnessAntigravity,
		Records:      recs,
		byUUID:       make(map[string]*Record, len(recs)),
		UnknownTypes: map[string]int{},
	}
	s.Totals.Models = map[string]int{}
	s.Totals.Tools = map[string]int{}
	s.Totals.Types = map[string]int{}

	var curTurn *Turn
	var pendingSystemTurn bool
	var pendingSystemAt time.Time
	var currentBatch []*ToolCall

	openTurn := func(origin string, p *Prompt, at time.Time) *Turn {
		t := &Turn{
			Index:   len(s.Turns),
			Origin:  origin,
			Prompt:  p,
			StartAt: at,
			EndAt:   at,
		}
		s.Turns = append(s.Turns, t)
		if origin == "human" {
			s.Totals.Turns++
		} else {
			s.Totals.SystemTurns++
		}
		return t
	}

	updateBounds := func(at time.Time) {
		if at.IsZero() {
			return
		}
		if s.FirstAt.IsZero() || at.Before(s.FirstAt) {
			s.FirstAt = at
		}
		if at.After(s.LastAt) {
			s.LastAt = at
		}
	}

	for i, r := range recs {
		s.Totals.Records++
		if r.Type == MalformedType {
			s.Totals.Malformed++
			s.Totals.Types[MalformedType]++
			continue
		}

		if err := steps[i].err; err != nil {
			r.Type = MalformedType
			r.Malformed = err
			s.Totals.Malformed++
			s.Totals.Types[MalformedType]++
			continue
		}
		step := steps[i].step
		if step.Type != "" {
			r.Type = step.Type
		}
		s.Totals.Types[r.Type]++

		if step.CreatedAt != "" {
			if at, err := time.Parse(time.RFC3339Nano, step.CreatedAt); err == nil {
				r.Timestamp = at
				updateBounds(at)
			}
		}

		uuid := fmt.Sprintf("step-%d", step.StepIndex)
		if _, exists := s.byUUID[uuid]; exists {
			uuid = fmt.Sprintf("step-%d-line-%d", step.StepIndex, r.Line)
		}
		r.UUID = uuid
		s.byUUID[uuid] = r
		s.Chain = append(s.Chain, uuid)

		switch step.Type {
		case AGTypeUserInput:
			s.Totals.UserRecords++
			text, injected := splitAntigravityUserInput(step.Content)
			images := len(step.Media)
			s.Totals.Images += images

			var msgBlocks Blocks
			if text != "" {
				msgBlocks = append(msgBlocks, Block{Type: "text", Text: text})
			}
			msgBlocks = append(msgBlocks, injected...)
			for _, m := range step.Media {
				msgBlocks = append(msgBlocks, Block{Type: "image", Source: m.toImageSource()})
			}
			r.TurnOrigin = "human"
			r.Message = &Message{Role: "user", Content: msgBlocks}

			p := &Prompt{
				Index:   len(s.Prompts),
				UUID:    r.UUID,
				At:      r.Timestamp,
				Text:    text,
				Images:  images,
				Context: injected,
				Record:  r,
			}
			s.Prompts = append(s.Prompts, p)
			s.Totals.Prompts++
			s.Totals.InjectedBlocks += len(injected)

			pendingSystemTurn = false
			pendingSystemAt = time.Time{}
			currentBatch = nil
			curTurn = openTurn("human", p, r.Timestamp)

		case AGTypeSystemMessage:
			r.Subtype = "system_message"
			r.Message = &Message{
				Role:    "user",
				Content: Blocks{{Type: "text", Text: step.Content}},
			}
			// Outside an open human turn (before any prompt, or after the model had
			// already stopped with no tool calls), a SYSTEM_MESSAGE followed by a
			// PLANNER_RESPONSE opens a "system" turn.
			if curTurn == nil || (len(curTurn.Actions) > 0 && len(curTurn.Actions[len(curTurn.Actions)-1].ToolCalls) == 0) {
				pendingSystemTurn = true
				if pendingSystemAt.IsZero() {
					pendingSystemAt = r.Timestamp
				}
			} else if !r.Timestamp.IsZero() && r.Timestamp.After(curTurn.EndAt) {
				curTurn.EndAt = r.Timestamp
			}

		case AGTypePlannerResponse:
			s.Totals.AssistantRecords++
			if pendingSystemTurn || curTurn == nil {
				startAt := r.Timestamp
				if !pendingSystemAt.IsZero() && (startAt.IsZero() || pendingSystemAt.Before(startAt)) {
					startAt = pendingSystemAt
				}
				curTurn = openTurn("system", nil, startAt)
				pendingSystemTurn = false
				pendingSystemAt = time.Time{}
			}

			stopReason := "end_turn"
			if len(step.ToolCalls) > 0 {
				stopReason = "tool_use"
			}
			u := Usage{
				InputTokens:          step.InputTokens,
				CacheReadInputTokens: step.CacheReadTokens,
				OutputTokens:         step.OutputTokens,
			}
			reqID := fmt.Sprintf("step_%d", step.StepIndex)
			a := &Action{
				Index:      len(s.Actions),
				Turn:       curTurn.Index,
				RequestID:  reqID,
				Model:      step.Model,
				At:         r.Timestamp,
				StopReason: stopReason,
				Usage:      u,
				Records:    []*Record{r},
			}

			currentBatch = nil
			if step.Thinking != "" {
				a.Blocks = append(a.Blocks, Block{Type: "thinking", Thinking: step.Thinking})
			}
			if step.Content != "" {
				a.Blocks = append(a.Blocks, Block{Type: "text", Text: step.Content})
			}
			for i, tc := range step.ToolCalls {
				callID := tc.ID
				if callID == "" {
					callID = fmt.Sprintf("step_%d_call_%d", step.StepIndex, i)
				}
				args := tc.Args
				if len(bytes.TrimSpace(args)) == 0 {
					args = json.RawMessage("{}")
				}
				a.Blocks = append(a.Blocks, Block{
					Type:  "tool_use",
					ID:    callID,
					Name:  tc.Name,
					Input: args,
				})
				call := &ToolCall{
					ID:     callID,
					Name:   tc.Name,
					Input:  args,
					At:     r.Timestamp,
					Turn:   curTurn.Index,
					Action: a.Index,
					Use:    r,
				}
				s.ToolCalls = append(s.ToolCalls, call)
				a.ToolCalls = append(a.ToolCalls, call)
				currentBatch = append(currentBatch, call)
				s.Totals.ToolCalls++
				if tc.Name != "" {
					s.Totals.Tools[tc.Name]++
				}
			}

			r.RequestID = reqID
			r.Message = &Message{
				Role:       "assistant",
				Model:      step.Model,
				StopReason: stopReason,
				Content:    a.Blocks,
				Usage:      &u,
			}

			s.Actions = append(s.Actions, a)
			s.Totals.Requests++
			if step.Model != "" {
				s.Totals.Models[step.Model]++
			}
			s.Totals.Usage.Add(u)

			curTurn.Actions = append(curTurn.Actions, a)
			curTurn.Usage.Add(u)
			curTurn.ToolCalls += len(a.ToolCalls)
			if a.At.After(curTurn.EndAt) {
				curTurn.EndAt = a.At
			}

		case AGTypeGeneric:
			s.Totals.ToolResults++
			images := len(step.Media)
			s.Totals.Images += images

			callStart, callEnd, body := splitGenericTimings(step.Content)
			updateBounds(callStart)
			updateBounds(callEnd)
			errText, isErr := parseAGError(step.Error)

			resultText := body
			if isErr && errText != "" {
				if strings.TrimSpace(resultText) == "" {
					resultText = errText
				} else if !strings.Contains(resultText, errText) {
					resultText = errText + "\n" + resultText
				}
			}

			var resBlocks Blocks
			if resultText != "" {
				resBlocks = append(resBlocks, Block{Type: "text", Text: resultText})
			}
			for _, m := range step.Media {
				resBlocks = append(resBlocks, Block{Type: "image", Source: m.toImageSource()})
			}

			var paired *ToolCall
			if len(currentBatch) > 0 {
				paired = currentBatch[0]
				currentBatch = currentBatch[1:]
			} else {
				for _, tc := range s.ToolCalls {
					if !tc.Paired {
						paired = tc
						break
					}
				}
			}

			toolUseID := ""
			if paired != nil {
				toolUseID = paired.ID
			}
			r.Message = &Message{
				Role: "user",
				Content: Blocks{{
					Type:      "tool_result",
					ToolUseID: toolUseID,
					IsError:   isErr,
					Content:   resBlocks,
				}},
			}

			if paired != nil {
				paired.Paired = true
				paired.Result = r
				paired.ResultIdx = 0
				paired.IsError = isErr
				if !callStart.IsZero() {
					paired.At = callStart
				}
				switch {
				case !callEnd.IsZero():
					paired.EndedAt = callEnd
				case !r.Timestamp.IsZero():
					paired.EndedAt = r.Timestamp
				default:
					paired.EndedAt = paired.At
				}
				paired.Spilled = antigravitySpilledPath(step.Content)
				paired.ResultHead = headLine(resultText, maxResultHead)
				paired.ResultBytes = len(resultText)
				if isErr {
					s.Totals.ToolErrors++
				}
				if paired.Turn >= 0 && paired.Turn < len(s.Turns) && paired.EndedAt.After(s.Turns[paired.Turn].EndAt) {
					s.Turns[paired.Turn].EndAt = paired.EndedAt
				}
			} else if isErr {
				s.Totals.ToolErrors++
			}

		case AGTypeCheckpoint:
			u := Usage{
				InputTokens:          step.InputTokens,
				CacheReadInputTokens: step.CacheReadTokens,
				OutputTokens:         step.OutputTokens,
			}
			var uPtr *Usage
			if u.InputTokens > 0 || u.CacheReadInputTokens > 0 || u.OutputTokens > 0 {
				uCopy := u
				uPtr = &uCopy
				s.Totals.Usage.Add(u)
				if curTurn != nil {
					curTurn.Usage.Add(u)
				}
			}
			r.Subtype = "compact_boundary"
			r.Message = &Message{
				Role:    "user",
				Content: Blocks{{Type: "text", Text: step.Content}},
			}
			c := &Compaction{
				At:         r.Timestamp,
				Metadata:   &CompactMetadata{Trigger: "checkpoint"},
				Boundary:   r,
				Summary:    r,
				SummaryTxt: step.Content,
				Usage:      uPtr,
				Model:      step.Model,
			}
			s.Compactions = append(s.Compactions, c)
			s.Totals.Compactions++
			if curTurn != nil {
				curTurn.Compactions = append(curTurn.Compactions, c)
				if !r.Timestamp.IsZero() && r.Timestamp.After(curTurn.EndAt) {
					curTurn.EndAt = r.Timestamp
				}
			}

		default:
			key := step.Type
			if key == "" {
				key = "<empty>"
			}
			s.UnknownTypes[key]++
		}
	}

	for _, c := range s.ToolCalls {
		if !c.Paired {
			s.Totals.UnpairedToolUses++
		}
	}

	// Fill PreTokens, PostTokens, CumulativeDroppedTokens, and active model on
	// every CHECKPOINT compaction now that surrounding actions are assembled.
	cumDropped := 0
	for _, c := range s.Compactions {
		bIdx := recordIndex(s, c.Boundary)
		var prevAct, nextAct *Action
		for _, a := range s.Actions {
			if len(a.Records) == 0 {
				continue
			}
			ri := recordIndex(s, a.Records[0])
			if ri < bIdx {
				prevAct = a
			} else if nextAct == nil {
				nextAct = a
			}
		}
		if c.Metadata == nil {
			c.Metadata = &CompactMetadata{Trigger: "checkpoint"}
		}
		if prevAct != nil {
			c.Metadata.PreTokens = prevAct.Usage.ContextTokens()
		}
		if nextAct != nil {
			c.Metadata.PostTokens = nextAct.Usage.ContextTokens()
		}
		if c.Metadata.PreTokens > c.Metadata.PostTokens && c.Metadata.PostTokens > 0 {
			cumDropped += c.Metadata.PreTokens - c.Metadata.PostTokens
		}
		c.Metadata.CumulativeDroppedTokens = cumDropped
		if c.Usage != nil && c.Model == "" {
			if prevAct != nil && prevAct.Model != "" {
				c.Model = prevAct.Model
			} else if nextAct != nil && nextAct.Model != "" {
				c.Model = nextAct.Model
			}
		}
	}

	s.ApplyPricing(pricing.Starter())
	s.noNullLists()
	return s
}

func splitAntigravityUserInput(raw string) (text string, injected []Block) {
	if raw == "" {
		return "", nil
	}
	for _, m := range injectedTagRe.FindAllString(raw, -1) {
		injected = append(injected, Block{Type: "text", Text: strings.TrimSpace(m)})
	}
	matches := userRequestRe.FindAllStringSubmatch(raw, -1)
	if len(matches) > 0 {
		var parts []string
		for _, m := range matches {
			if t := strings.TrimSpace(m[1]); t != "" {
				parts = append(parts, t)
			}
		}
		return strings.Join(parts, "\n\n"), injected
	}
	stripped := injectedTagRe.ReplaceAllString(raw, "")
	return strings.TrimSpace(stripped), injected
}

func splitGenericTimings(content string) (createdAt, completedAt time.Time, body string) {
	rest := content
	for {
		nl := strings.IndexByte(rest, '\n')
		var line, after string
		if nl >= 0 {
			line = strings.TrimRight(rest[:nl], "\r")
			after = rest[nl+1:]
		} else {
			line = strings.TrimRight(rest, "\r")
			after = ""
		}
		switch {
		case strings.HasPrefix(line, "Created At:"):
			ts := strings.TrimSpace(strings.TrimPrefix(line, "Created At:"))
			if t, err := time.Parse(time.RFC3339Nano, ts); err == nil && createdAt.IsZero() {
				createdAt = t
			}
			rest = after
			if nl < 0 {
				return createdAt, completedAt, ""
			}
		case strings.HasPrefix(line, "Completed At:"):
			ts := strings.TrimSpace(strings.TrimPrefix(line, "Completed At:"))
			if t, err := time.Parse(time.RFC3339Nano, ts); err == nil && completedAt.IsZero() {
				completedAt = t
			}
			rest = after
			if nl < 0 {
				return createdAt, completedAt, ""
			}
		default:
			return createdAt, completedAt, rest
		}
	}
}

func parseAGError(raw json.RawMessage) (string, bool) {
	raw = trimSpace(raw)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return "", false
	}
	if raw[0] == '"' {
		var s string
		if json.Unmarshal(raw, &s) == nil {
			s = strings.TrimSpace(s)
			return s, s != ""
		}
	}
	var obj struct {
		Message string `json:"message"`
		Error   string `json:"error"`
	}
	if json.Unmarshal(raw, &obj) == nil {
		if obj.Message != "" {
			return obj.Message, true
		}
		if obj.Error != "" {
			return obj.Error, true
		}
	}
	s := strings.TrimSpace(string(raw))
	if s == "{}" || s == "[]" || s == "false" {
		return "", false
	}
	return s, true
}

func antigravitySpilledPath(content string) string {
	if !strings.Contains(content, "/.system_generated/steps/") {
		return ""
	}
	m := agSpilledRe.FindStringSubmatch(content)
	if m == nil {
		return ""
	}
	raw := m[1]
	if u, err := url.Parse("file://" + raw); err == nil && u.Path != "" {
		return filepath.Clean(u.Path)
	}
	return filepath.Clean(raw)
}
