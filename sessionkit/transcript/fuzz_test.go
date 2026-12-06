package transcript

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// FuzzParse feeds the parser, and everything built on a parsed session, lines
// it has never seen. The format is undocumented and changes with each Claude
// Code release (docs/record-anatomy.md), so the one promise is that no line
// makes skit fall over.
//
//	go test -run '^$' -fuzz FuzzParse -fuzztime 1m ./sessionkit/transcript/
func FuzzParse(f *testing.F) {
	for _, name := range []string{
		filepath.Join("synthetic-basics", "aaaaaaaa-0000-0000-0000-000000000001.jsonl"),
		filepath.Join("prose-search", "bbbbbbbb-0000-0000-0000-000000000002.jsonl"),
	} {
		if b, err := os.ReadFile(filepath.Join("..", "..", "internal", "testdata", "sessions", name)); err == nil {
			f.Add(b)
		}
	}
	// A request whose tail names a blob that is not there, by a hash shorter than a hash.
	f.Add([]byte(`{"type":"api-request","id":"q1","shapeHash":"s","tail":["ab","é"]}
{"type":"user","uuid":"u1","turnOrigin":"human","message":{"role":"user","content":"go"}}
{"type":"assistant","uuid":"a1","parentUuid":"u1","requestId":"r1","requestRef":"q1","message":{"role":"assistant","content":[{"type":"tool_use","id":"t","name":"Bash","input":{"command":"git commit -m x"}}]}}
{"type":"user","uuid":"r1","parentUuid":"a1","toolUseResult":{"persistedOutputPath":"/dev/zero"},"message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t","content":[{"type":"image","source":"x"},7,null]}]}}
{"type":"system","subtype":"compact_boundary","uuid":"c1","compactMetadata":{"trigger":1}}
`))
	f.Fuzz(func(t *testing.T, data []byte) {
		s, err := Parse(bytes.NewReader(data))
		if s == nil {
			if err == nil {
				t.Fatal("no session and no error")
			}
			return
		}
		for i := range s.Actions {
			_, _ = s.ContextOf(i, true)
		}
		for i := range s.Compactions {
			_, _ = s.CompactionOf(i, true)
		}
		_ = s.Relations()
		_ = PrimitivesOf(s)
		_ = s.DisplayTitle()
		_ = s.Attachments()
		for i := range s.Images() {
			_, _, _ = s.ImageData(i)
		}
		for _, c := range s.ToolCalls {
			_, _ = s.SpilledPath(c)
			_ = ToolSummary(c.Name, c.Input)
		}
		if _, err := json.Marshal(s); err != nil {
			t.Fatalf("a parsed session must encode: %v", err)
		}
	})
}

// FuzzParseAntigravity feeds the Antigravity step parser, chapter/swarm/file
// extractors, and JSON encoder arbitrary step JSONL streams.
//
//	go test -run '^$' -fuzz FuzzParseAntigravity -fuzztime 1m ./sessionkit/transcript/
func FuzzParseAntigravity(f *testing.F) {
	f.Add([]byte(`{"step_index":1,"type":"USER_INPUT","created_at":"2026-11-10T11:50:00Z","content":"<ADDITIONAL_METADATA>\nOS: mac\n</ADDITIONAL_METADATA>\n<USER_REQUEST>\nVerify parser.\n</USER_REQUEST>","media":[{"mime_type":"image/png","path":"/tmp/x.png"}]}
{"step_index":2,"type":"PLANNER_RESPONSE","created_at":"2026-11-10T11:50:02Z","model":"gemini-4-carbon-medium","thinking":"Checking.","content":"Running.","tool_calls":[{"name":"update_steps","args":{"steps":[{"title":"Step A","status":"in_progress"}]}},{"name":"update_focus","args":{"focus":"Fuzzing"}},{"name":"write_file","args":{"Path":"/brain/abc/plan.md","Content":"# Plan\n"}}],"input_tokens":500,"cache_read_tokens":2000,"output_tokens":90,"stop_reason":"STOP_REASON_TOOL_CALLS"}
{"step_index":3,"type":"GENERIC","created_at":"2026-11-10T11:50:03Z","content":"Created At: 2026-11-10T11:50:02Z\nCompleted At: 2026-11-10T11:50:03Z\nThe tool's output was truncated. file:///brain/abc/.system_generated/steps/3/output.txt"}
{"step_index":4,"type":"CHECKPOINT","created_at":"2026-11-10T11:51:00Z","model":"gemini-4-carbon-medium","content":"## Summary\nDone.","input_tokens":400,"cache_read_tokens":1000,"output_tokens":50}
{"step_index":5,"type":"SYSTEM_MESSAGE","created_at":"2026-11-10T11:52:00Z","content":"@worker-1 finished Screenshot: /tmp/shot.png"}
`))
	f.Fuzz(func(t *testing.T, data []byte) {
		s, err := ParseAntigravity(bytes.NewReader(data))
		if s == nil {
			if err == nil {
				t.Fatal("no session and no error")
			}
			return
		}
		for i := range s.Actions {
			_, _ = s.ContextOf(i, true)
		}
		for i := range s.Compactions {
			_, _ = s.CompactionOf(i, true)
		}
		rel := s.Relations()
		_ = PrimitivesOf(s)
		_ = s.DisplayTitle()
		_ = s.Attachments()
		for i := range s.Images() {
			_, _, _ = s.ImageData(i)
		}
		for _, c := range s.ToolCalls {
			_, _ = s.SpilledPath(c)
			_ = ToolSummary(c.Name, c.Input)
		}
		for _, fTouch := range rel.Files {
			_ = BuildSessionFile(s, fTouch, fTouch.Path, fTouch.Path, nil, nil, nil)
		}
		if _, err := json.Marshal(s); err != nil {
			t.Fatalf("a parsed Antigravity session must encode: %v", err)
		}
	})
}
