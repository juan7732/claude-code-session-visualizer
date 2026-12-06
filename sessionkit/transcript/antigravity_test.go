package transcript

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAntigravityTranscriptParserRelationsPrimitivesAndSpills(t *testing.T) {
	root := t.TempDir()
	convID := "eeeeeeee-0000-0000-0000-000000000005"
	brainDir := filepath.Join(root, "brain", convID)
	logsDir := filepath.Join(brainDir, ".system_generated", "logs")
	stepsDir := filepath.Join(brainDir, ".system_generated", "steps", "4")
	tasksDir := filepath.Join(brainDir, ".system_generated", "tasks")
	for _, d := range []string{logsDir, stepsDir, tasksDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	spilledPath := filepath.Join(stepsDir, "output.txt")
	spilledContent := "FULL SPILLED STEP OUTPUT\nline 2\nline 3\n"
	if err := os.WriteFile(spilledPath, []byte(spilledContent), 0o644); err != nil {
		t.Fatal(err)
	}

	lines := []string{
		// Step 0: USER_INPUT with <USER_REQUEST>, injected metadata tags, and 1 media image.
		`{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","status":"DONE","created_at":"2026-12-05T12:00:00Z","content":"<ADDITIONAL_METADATA>\ncwd=/Users/me/ws/tools\n</ADDITIONAL_METADATA>\n<USER_SETTINGS_CHANGE>\nmodel=gemini-4-carbon-medium\n</USER_SETTINGS_CHANGE>\n<USER_REQUEST>\nImplement Antigravity adapter and commit it.\n</USER_REQUEST>","media":[{"mime_type":"image/png","data":"iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="}]}`,
		// Step 1: PLANNER_RESPONSE with parallel tool_calls (update_focus, read_file skill, write_file artifact, run_command commit, search_web, invoke_subagent).
		`{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","created_at":"2026-12-05T12:00:03Z","model":"gemini-4-carbon-medium","input_tokens":20000,"cache_read_tokens":180000,"output_tokens":500,"thinking":"Let us inspect the skill and write the plan.","content":"Starting work on the adapter.","tool_calls":[{"name":"update_focus","args":{"focus":"Inspecting deploy skill and writing plan"}},{"name":"read_file","args":{"Path":"/Users/me/ws/tools/.agents/skills/deploy-dir/SKILL.md"}},{"name":"write_file","args":{"Path":"/tmp/test-home/.gemini/antigravity/brain/` + convID + `/plan.md"}},{"name":"run_command","args":{"CommandLine":"git commit -m 'Add Antigravity parser'","WaitMsBeforeAsync":5000,"IsDaemon":true,"toolSummary":"Commit parser"}},{"name":"search_web","args":{"query":"sqlite immutable query_only","domain":"sqlite.org"}},{"name":"invoke_subagent","args":{"TypeName":"research","Role":"Check schema"}}]}`,
		// Step 2: GENERIC for update_focus
		`{"step_index":2,"source":"MODEL","type":"GENERIC","status":"DONE","created_at":"2026-12-05T12:00:04Z","content":"Created At: 2026-12-05T12:00:03Z\nCompleted At: 2026-12-05T12:00:04Z\nOK"}`,
		// Step 3: GENERIC for read_file (SKILL.md with frontmatter name)
		`{"step_index":3,"source":"MODEL","type":"GENERIC","status":"DONE","created_at":"2026-12-05T12:00:05Z","content":"Created At: 2026-12-05T12:00:03.2Z\nCompleted At: 2026-12-05T12:00:05Z\nShowing lines 1-5 of 5\n1: ---\n2: name: deploy-helper\n3: description: Deploys safely\n4: ---\n5: Steps"}`,
		// Step 4: GENERIC for write_file with spilled output
		`{"step_index":4,"source":"MODEL","type":"GENERIC","status":"DONE","created_at":"2026-12-05T12:00:06Z","content":"Created At: 2026-12-05T12:00:03.5Z\nCompleted At: 2026-12-05T12:00:06Z\nThe tool's output was truncated due to being too long. You can find the full output in a file at file://` + filepath.ToSlash(spilledPath) + `."}`,
		// Step 5: GENERIC for run_command (background daemon + git commit output)
		`{"step_index":5,"source":"MODEL","type":"GENERIC","status":"DONE","created_at":"2026-12-05T12:00:08Z","content":"Created At: 2026-12-05T12:00:04Z\nCompleted At: 2026-12-05T12:00:08Z\nTask logs are available at: file://` + filepath.ToSlash(filepath.Join(tasksDir, "task-5.log")) + `\n[main a1b2c3d] Add Antigravity parser\n 1 file changed"}`,
		// Step 6: GENERIC for search_web with error
		`{"step_index":6,"source":"MODEL","type":"GENERIC","status":"DONE","created_at":"2026-12-05T12:00:09Z","content":"Created At: 2026-12-05T12:00:04.5Z\nCompleted At: 2026-12-05T12:00:09Z\n","error":"rate limit exceeded"}`,
		// Step 7: GENERIC for invoke_subagent
		`{"step_index":7,"source":"MODEL","type":"GENERIC","status":"DONE","created_at":"2026-12-05T12:00:15Z","content":"Created At: 2026-12-05T12:00:05Z\nCompleted At: 2026-12-05T12:00:15Z\nSubagent conversation://ffffffff-0000-0000-0000-000000000006 finished."}`,
		// Step 8: CHECKPOINT compaction with its own token usage!
		`{"step_index":8,"source":"SYSTEM","type":"CHECKPOINT","status":"DONE","created_at":"2026-12-05T12:00:20Z","content":"1. Task Overview:\nSummarized context.\n2. Next Steps:\nFinish up.","input_tokens":5000,"cache_read_tokens":195000,"output_tokens":2000}`,
		// Step 9: PLANNER_RESPONSE after compaction checking background task and finishing human turn.
		`{"step_index":9,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","created_at":"2026-12-05T12:00:25Z","model":"gemini-4-carbon-medium","input_tokens":4000,"cache_read_tokens":20000,"output_tokens":200,"content":"","tool_calls":[{"name":"manage_task","args":{"Action":"kill","TaskId":"task-5"}}]}`,
		`{"step_index":10,"source":"MODEL","type":"GENERIC","status":"DONE","created_at":"2026-12-05T12:00:26Z","content":"Created At: 2026-12-05T12:00:25Z\nCompleted At: 2026-12-05T12:00:26Z\nKilled task-5"}`,
		`{"step_index":11,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","created_at":"2026-12-05T12:00:28Z","model":"gemini-4-carbon-medium","input_tokens":4500,"cache_read_tokens":20000,"output_tokens":150,"content":"All done with turn 1.","tool_calls":[]}`,
		// Step 12: SYSTEM_MESSAGE outside an open human turn -> followed by PLANNER_RESPONSE -> opens a "system" Turn!
		`{"step_index":12,"source":"SYSTEM","type":"SYSTEM_MESSAGE","status":"DONE","created_at":"2026-12-05T12:05:00Z","content":"Background task task-5 exited cleanly."}`,
		`{"step_index":13,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","created_at":"2026-12-05T12:05:03Z","model":"gemini-4-neon-high","input_tokens":1000,"cache_read_tokens":23000,"output_tokens":100,"content":"Noted background task completion.","tool_calls":[]}`,
		// Unknown step type + malformed line
		`{"step_index":14,"source":"SYSTEM","type":"FUTURE_EVENT","status":"DONE","created_at":"2026-12-05T12:05:04Z","content":"opaque"}`,
		`{not-valid-json`,
	}

	logFile := filepath.Join(logsDir, "transcript_full.jsonl")
	if err := os.WriteFile(logFile, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	s, err := Load(logFile)
	if err != nil {
		t.Fatal(err)
	}
	if s.Harness != HarnessAntigravity || s.ID != convID {
		t.Fatalf("Harness=%q ID=%q", s.Harness, s.ID)
	}
	if s.Totals.Prompts != 1 || s.Prompts[0].Text != "Implement Antigravity adapter and commit it." {
		t.Fatalf("Prompt = %+v", s.Prompts)
	}
	if len(s.Prompts[0].Context) != 2 || s.Totals.InjectedBlocks != 2 || s.Prompts[0].Images != 1 || s.Totals.Images != 1 {
		t.Fatalf("Prompt context/images = %+v totals=%+v", s.Prompts[0], s.Totals)
	}
	if len(s.Images()) != 1 {
		t.Fatalf("Session.Images() = %+v", s.Images())
	}
	if s.Totals.Turns != 1 || s.Totals.SystemTurns != 1 || len(s.Turns) != 2 || s.Turns[1].Origin != "system" {
		t.Fatalf("Turns = %d human, %d system", s.Totals.Turns, s.Totals.SystemTurns)
	}
	if s.Totals.Requests != 4 || len(s.Actions) != 4 {
		t.Fatalf("Requests=%d len(Actions)=%d", s.Totals.Requests, len(s.Actions))
	}
	if s.Totals.ToolCalls != 7 || s.Totals.ToolErrors != 1 || s.Totals.UnpairedToolUses != 0 {
		t.Fatalf("ToolCalls=%d Errors=%d Unpaired=%d", s.Totals.ToolCalls, s.Totals.ToolErrors, s.Totals.UnpairedToolUses)
	}
	if s.UnknownTypes["FUTURE_EVENT"] != 1 || s.Totals.Malformed != 1 {
		t.Fatalf("UnknownTypes=%v Malformed=%d", s.UnknownTypes, s.Totals.Malformed)
	}

	// CHECKPOINT compaction PreTokens (20k + 180k = 200k) -> PostTokens (4k + 20k = 24k)
	// AND its own usage (5k in, 195k cache_read, 2k out) counted in Totals.Usage and priced!
	if len(s.Compactions) != 1 {
		t.Fatalf("Compactions = %d", len(s.Compactions))
	}
	comp := s.Compactions[0]
	if comp.Metadata.PreTokens != 200_000 || comp.Metadata.PostTokens != 24_000 {
		t.Fatalf("Compaction tokens = %+v", comp.Metadata)
	}
	if comp.CostUSD == nil || *comp.CostUSD <= 0 {
		t.Fatalf("Compaction CostUSD not priced: %+v", comp)
	}
	// Total input tokens: 20000 + 5000 (checkpoint) + 4000 + 4500 + 1000 = 34500
	if s.Totals.Usage.InputTokens != 34_500 || s.Totals.Usage.OutputTokens != 2_950 {
		t.Fatalf("Totals.Usage = %+v", s.Totals.Usage)
	}
	cd, err := s.CompactionOf(0, true)
	if err != nil || len(cd.Summary.Sections) != 2 || !strings.Contains(cd.Summary.Text, "Summarized context.") {
		t.Fatalf("CompactionOf = %+v, err=%v", cd, err)
	}

	// Spilled output resolution & path-traversal rejection.
	var writeCall *ToolCall
	for _, tc := range s.ToolCalls {
		if tc.Name == "write_file" {
			writeCall = tc
			break
		}
	}
	if writeCall == nil {
		t.Fatal("missing write_file call")
	}
	txt, resolved, trunc, ok := s.SpilledText(writeCall)
	if !ok || trunc || txt != spilledContent || resolved != spilledPath {
		t.Fatalf("SpilledText = (%q, %q, %v, %v)", txt, resolved, trunc, ok)
	}
	// Pointing Spilled at /etc/hosts or a symlink must be rejected.
	evil := &ToolCall{Spilled: "/etc/hosts"}
	if _, ok := s.SpilledPath(evil); ok {
		t.Fatal("SpilledPath must reject arbitrary paths outside steps/<idx>/output.txt")
	}
	linkDir := filepath.Join(brainDir, ".system_generated", "steps", "99")
	_ = os.MkdirAll(linkDir, 0o755)
	_ = os.Symlink(spilledPath, filepath.Join(linkDir, "output.txt"))
	if _, ok := s.SpilledPath(&ToolCall{Spilled: filepath.Join(linkDir, "output.txt")}); ok {
		t.Fatal("SpilledPath must reject symlinks")
	}

	// Relations: commit, artifact write_file, background task + kill, web search, skill reach.
	rel := s.Relations()
	if len(rel.Commits) != 1 || rel.Commits[0].SHA != "a1b2c3d" {
		t.Fatalf("Commits = %+v", rel.Commits)
	}
	if len(rel.Tasks) != 1 || rel.Tasks[0].ID != "task-5" || rel.Tasks[0].Stop == nil {
		t.Fatalf("Tasks = %+v", rel.Tasks)
	}
	foundArtifact := false
	for _, f := range rel.Files {
		if strings.HasSuffix(f.Path, "/plan.md") && f.Writes == 1 {
			foundArtifact = true
		}
		if strings.Contains(f.Path, ".system_generated") {
			t.Fatalf(".system_generated leaked into Relations.Files: %+v", f)
		}
	}
	if !foundArtifact {
		t.Fatalf("brain/<id>/plan.md artifact missing from Relations.Files: %+v", rel.Files)
	}

	// Primitives: read_file of SKILL.md -> KindSkill "deploy-helper", invoke_subagent -> KindAgent "research".
	prims := PrimitivesOf(s)
	var sawSkill, sawAgent bool
	for _, u := range prims.Uses {
		if u.Kind == KindSkill && u.Name == "deploy-helper" && u.Path == "/Users/me/ws/tools/.agents/skills/deploy-dir" {
			sawSkill = true
		}
		if u.Kind == KindAgent && u.Name == "research" {
			sawAgent = true
		}
	}
	if !sawSkill || !sawAgent {
		t.Fatalf("PrimitivesOf = %+v", prims.Uses)
	}

	// Turn 0 cost includes Actions 0, 1, 2 AND Checkpoint 0.
	wantTurn0 := *s.Actions[0].CostUSD + *s.Actions[1].CostUSD + *s.Actions[2].CostUSD + *s.Compactions[0].CostUSD
	if s.Turns[0].CostUSD == nil || math.Abs(*s.Turns[0].CostUSD-wantTurn0) > 1e-9 {
		t.Fatalf("Turn[0].CostUSD = %v, want %v", s.Turns[0].CostUSD, wantTurn0)
	}
}
