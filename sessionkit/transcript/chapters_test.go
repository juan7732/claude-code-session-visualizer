package transcript

import (
	"strings"
	"testing"
)

func TestDeriveChaptersFromUpdateStepsAndFocus(t *testing.T) {
	jsonl := strings.Join([]string{
		`{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","created_at":"2026-12-05T10:00:00Z","content":"<USER_REQUEST>Build feature X and test it</USER_REQUEST>"}`,
		`{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","created_at":"2026-12-05T10:00:05Z","model":"gemini-4-carbon-medium","input_tokens":1000,"cache_read_tokens":500,"output_tokens":200,"tool_calls":[{"id":"c1","name":"update_steps","args":{"steps":[{"title":"Investigate codebase","status":"in_progress"},{"title":"Implement feature","status":"pending"},{"title":"Verify tests","status":"pending"}]}},{"id":"c2","name":"update_focus","args":{"focus":"Reading core packages"}}]}`,
		`{"step_index":2,"source":"MODEL","type":"GENERIC","created_at":"2026-12-05T10:00:06Z","content":"Created At: 2026-12-05T10:00:05Z\nCompleted At: 2026-12-05T10:00:06Z\nOK"}`,
		`{"step_index":3,"source":"MODEL","type":"GENERIC","created_at":"2026-12-05T10:00:06Z","content":"Created At: 2026-12-05T10:00:05Z\nCompleted At: 2026-12-05T10:00:06Z\nOK"}`,
		`{"step_index":4,"source":"MODEL","type":"PLANNER_RESPONSE","created_at":"2026-12-05T10:00:15Z","model":"gemini-4-carbon-medium","input_tokens":1200,"cache_read_tokens":800,"output_tokens":300,"tool_calls":[{"id":"c3","name":"read_file","args":{"Path":"/repo/main.go"}}]}`,
		`{"step_index":5,"source":"MODEL","type":"GENERIC","created_at":"2026-12-05T10:00:16Z","content":"Created At: 2026-12-05T10:00:15Z\nCompleted At: 2026-12-05T10:00:16Z\npackage main"}`,
		`{"step_index":6,"source":"MODEL","type":"PLANNER_RESPONSE","created_at":"2026-12-05T10:00:25Z","model":"gemini-4-carbon-medium","input_tokens":1500,"cache_read_tokens":1000,"output_tokens":500,"tool_calls":[{"id":"c4","name":"update_steps","args":{"steps":[{"title":"Investigate codebase","status":"done"},{"title":"Implement feature","status":"in_progress"},{"title":"Verify tests","status":"pending"}]}},{"id":"c5","name":"update_focus","args":{"focus":"Editing main.go"}},{"id":"c6","name":"edit_file","args":{"Path":"/repo/main.go","Target":"a","Replacement":"b"}}]}`,
		`{"step_index":7,"source":"MODEL","type":"GENERIC","created_at":"2026-12-05T10:00:26Z","content":"Created At: 2026-12-05T10:00:25Z\nCompleted At: 2026-12-05T10:00:26Z\nOK"}`,
		`{"step_index":8,"source":"MODEL","type":"GENERIC","created_at":"2026-12-05T10:00:26Z","content":"Created At: 2026-12-05T10:00:25Z\nCompleted At: 2026-12-05T10:00:26Z\nOK"}`,
		`{"step_index":9,"source":"MODEL","type":"GENERIC","created_at":"2026-12-05T10:00:27Z","content":"Created At: 2026-12-05T10:00:25Z\nCompleted At: 2026-12-05T10:00:27Z\nedited"}`,
	}, "\n")

	s, err := ParseAntigravity(strings.NewReader(jsonl))
	if err != nil {
		t.Fatal(err)
	}
	rel := s.Relations()
	if len(rel.Chapters) != 3 {
		t.Fatalf("len(Chapters) = %d, want 3: %+v", len(rel.Chapters), rel.Chapters)
	}
	c0, c1, c2 := rel.Chapters[0], rel.Chapters[1], rel.Chapters[2]
	if c0.Title != "Investigate codebase" || c0.Status != "done" || c0.StartAction != 0 || c0.EndAction != 1 || c0.Actions != 2 || c0.OutputTokens != 500 {
		t.Fatalf("chapter 0 = %+v", c0)
	}
	if len(c0.Focus) != 1 || c0.Focus[0] != "Reading core packages" || c0.CostUSD == nil || *c0.CostUSD <= 0 {
		t.Fatalf("chapter 0 focus/cost = %+v", c0)
	}
	if c1.Title != "Implement feature" || c1.Status != "in_progress" || c1.StartAction != 2 || c1.EndAction != 2 || c1.OutputTokens != 500 {
		t.Fatalf("chapter 1 = %+v", c1)
	}
	if len(c1.Focus) != 1 || c1.Focus[0] != "Editing main.go" {
		t.Fatalf("chapter 1 focus = %+v", c1.Focus)
	}
	if c2.Title != "Verify tests" || c2.Status != "pending" || c2.StartAction != -1 || c2.EndAction != -1 || c2.Actions != 0 {
		t.Fatalf("chapter 2 (pending) = %+v", c2)
	}
	if len(rel.Focus) != 2 {
		t.Fatalf("len(Focus) = %d, want 2", len(rel.Focus))
	}
}

func TestDeriveChaptersFromFocusOnly(t *testing.T) {
	jsonl := strings.Join([]string{
		`{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","created_at":"2026-12-05T10:00:00Z","content":"<USER_REQUEST>Quick lookup</USER_REQUEST>"}`,
		`{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","created_at":"2026-12-05T10:00:04Z","model":"gemini-4-neon-high","input_tokens":500,"output_tokens":100,"tool_calls":[{"id":"c1","name":"update_focus","args":{"focus":"Inspecting router"}}]}`,
		`{"step_index":2,"source":"MODEL","type":"GENERIC","created_at":"2026-12-05T10:00:05Z","content":"Created At: 2026-12-05T10:00:04Z\nCompleted At: 2026-12-05T10:00:05Z\nOK"}`,
		`{"step_index":3,"source":"MODEL","type":"PLANNER_RESPONSE","created_at":"2026-12-05T10:00:10Z","model":"gemini-4-neon-high","input_tokens":600,"output_tokens":150,"content":"All clear."}`,
	}, "\n")

	s, err := ParseAntigravity(strings.NewReader(jsonl))
	if err != nil {
		t.Fatal(err)
	}
	rel := s.Relations()
	if len(rel.Chapters) != 1 || rel.Chapters[0].Kind != "focus" || rel.Chapters[0].Title != "Inspecting router" || rel.Chapters[0].Status != "done" || rel.Chapters[0].Actions != 2 {
		t.Fatalf("focus-only chapters = %+v", rel.Chapters)
	}
}
