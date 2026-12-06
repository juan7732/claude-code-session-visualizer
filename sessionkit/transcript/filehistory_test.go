package transcript

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuildSessionFileFromFileHistoryAndEdits(t *testing.T) {
	backupDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(backupDir, "ab12cd34@v1"), []byte("package demo\n\nfunc Greet() string {\n\treturn \"hello\"\n}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	raw := strings.Join([]string{
		`{"type":"file-history-snapshot","messageId":"u1","snapshot":{"messageId":"u1","trackedFileBackups":{"/work/greet.go":{"backupFileName":"ab12cd34@v1","version":1}}}}`,
		`{"type":"user","uuid":"u1","sessionId":"s-fh","cwd":"/work","turnOrigin":"human","timestamp":"2026-12-01T10:00:00Z","message":{"role":"user","content":"Update Greet and add Farewell"}}`,
		`{"type":"attachment","uuid":"at1","parentUuid":"u1","timestamp":"2026-12-01T10:00:00.1Z","attachment":{"type":"environment"},"rendered":[{"content":"<system-reminder>darwin</system-reminder>"}],"renderedRole":"system"}`,
		`{"type":"assistant","uuid":"a1","parentUuid":"at1","requestId":"r1","timestamp":"2026-12-01T10:00:01Z","message":{"model":"claude-fable-5-1","stop_reason":"tool_use","content":[{"type":"tool_use","id":"t1","name":"Edit","input":{"file_path":"/work/greet.go","old_string":"return \"hello\"","new_string":"return \"hi\""}}],"usage":{"input_tokens":10,"output_tokens":10}}}`,
		`{"type":"user","uuid":"tr1","parentUuid":"a1","timestamp":"2026-12-01T10:00:02Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":"Updated /work/greet.go"}]}}`,
		`{"type":"assistant","uuid":"a2","parentUuid":"tr1","requestId":"r2","timestamp":"2026-12-01T10:00:03Z","message":{"model":"claude-fable-5-1","stop_reason":"end_turn","content":[{"type":"text","text":"Done turn 0."}],"usage":{"input_tokens":12,"output_tokens":6}}}`,
		`{"type":"user","uuid":"u2","parentUuid":"a2","sessionId":"s-fh","cwd":"/work","turnOrigin":"human","timestamp":"2026-12-01T10:01:00Z","message":{"role":"user","content":"Add Farewell function"}}`,
		`{"type":"attachment","uuid":"at2","parentUuid":"u2","timestamp":"2026-12-01T10:01:00.1Z","attachment":{"type":"skill_listing","names":["deploy","review"]}}`,
		`{"type":"assistant","uuid":"a3","parentUuid":"at2","requestId":"r3","timestamp":"2026-12-01T10:01:02Z","message":{"model":"claude-fable-5-1","stop_reason":"tool_use","content":[{"type":"tool_use","id":"t2","name":"Edit","input":{"file_path":"/work/greet.go","old_string":"return \"hi\"\n}","new_string":"return \"hi\"\n}\n\nfunc Farewell() string {\n\treturn \"bye\"\n}"}}],"usage":{"input_tokens":14,"output_tokens":20}}}`,
		`{"type":"user","uuid":"tr2","parentUuid":"a3","timestamp":"2026-12-01T10:01:03Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t2","content":"Updated /work/greet.go"}]}}`,
		`{"type":"assistant","uuid":"a4","parentUuid":"tr2","requestId":"r4","timestamp":"2026-12-01T10:01:04Z","message":{"model":"claude-fable-5-1","stop_reason":"end_turn","content":[{"type":"text","text":"Done turn 1."}],"usage":{"input_tokens":16,"output_tokens":6}}}`,
	}, "\n") + "\n"

	s, err := Parse(strings.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	rel := s.Relations()
	if len(rel.Files) != 1 {
		t.Fatalf("files = %+v", rel.Files)
	}

	turn0 := 0
	sv := BuildSessionFile(s, rel.Files[0], "/work/greet.go", "/work/greet.go", &turn0, []string{backupDir}, nil)
	if len(sv.Snapshots) != 2 {
		t.Fatalf("snapshots = %+v, want 2", sv.Snapshots)
	}
	if sv.AtTurn == nil || sv.AtTurn.Turn != 0 || !strings.Contains(sv.AtTurn.Text, `return "hi"`) || strings.Contains(sv.AtTurn.Text, "Farewell") {
		t.Fatalf("at turn 0 = %+v", sv.AtTurn)
	}
	if !strings.Contains(sv.Snapshots[1].Text, "func Farewell()") {
		t.Fatalf("turn 1 snapshot missing Farewell: %q", sv.Snapshots[1].Text)
	}
	if len(sv.Touches) != 2 || sv.Touches[0].LinesAdded != 1 || sv.Touches[0].LinesRemoved != 1 || !strings.Contains(sv.Touches[0].Diff, `-\treturn "hello"`) && !strings.Contains(sv.Touches[0].Diff, "-\treturn \"hello\"") {
		t.Fatalf("touch 0 diff = %+v\n%s", sv.Touches[0], sv.Touches[0].Diff)
	}
	if sv.Touches[1].LinesAdded != 4 || sv.Touches[1].LinesRemoved != 0 {
		t.Fatalf("touch 1 diff counts = +%d -%d\n%s", sv.Touches[1].LinesAdded, sv.Touches[1].LinesRemoved, sv.Touches[1].Diff)
	}

	atts := s.Attachments()
	if len(atts) != 2 || atts[0].Kind != "environment" || atts[0].Turn != 0 || atts[0].Action != 0 {
		t.Fatalf("attachments[0] = %+v", atts)
	}
	if atts[1].Kind != "skill_listing" || atts[1].Turn != 1 || !strings.Contains(atts[1].Text, "deploy, review") {
		t.Fatalf("attachments[1] = %+v", atts[1])
	}
}

func TestAntigravityWriteEditAndInlineScriptWrites(t *testing.T) {
	agRaw := strings.Join([]string{
		`{"step_index":1,"type":"USER_INPUT","created_at":"2026-12-02T10:00:00Z","content":"<USER_REQUEST>\nCreate config.yaml and patch it, plus generate out.py.\n</USER_REQUEST>"}`,
		`{"step_index":2,"type":"PLANNER_RESPONSE","created_at":"2026-12-02T10:00:02Z","model":"gemini-4-carbon-medium","content":"Creating files.","tool_calls":[{"name":"write_file","args":{"Path":"/work/config.yaml","Content":"port: 8080\nmode: dev\n"}},{"name":"run_command","args":{"CommandLine":"python3 -c \"from pathlib import Path; Path('/work/out.py').write_text('x = 1\\n')\""}}],"input_tokens":100,"output_tokens":40,"stop_reason":"STOP_REASON_TOOL_CALLS"}`,
		`{"step_index":3,"type":"GENERIC","created_at":"2026-12-02T10:00:03Z","content":"Created At: 2026-12-02T10:00:02Z\nCompleted At: 2026-12-02T10:00:03Z\nCreated file."}`,
		`{"step_index":4,"type":"GENERIC","created_at":"2026-12-02T10:00:04Z","content":"Created At: 2026-12-02T10:00:02Z\nCompleted At: 2026-12-02T10:00:04Z\nCommand exited with code 0."}`,
		`{"step_index":5,"type":"PLANNER_RESPONSE","created_at":"2026-12-02T10:00:06Z","model":"gemini-4-carbon-medium","content":"Updating config.","tool_calls":[{"name":"edit_file","args":{"Path":"/work/config.yaml","Target":"mode: dev","Replacement":"mode: prod\ntls: true"}}],"input_tokens":120,"output_tokens":30,"stop_reason":"STOP_REASON_TOOL_CALLS"}`,
		`{"step_index":6,"type":"GENERIC","created_at":"2026-12-02T10:00:07Z","content":"Created At: 2026-12-02T10:00:06Z\nCompleted At: 2026-12-02T10:00:07Z\nMade 1 replacement."}`,
	}, "\n") + "\n"

	s, err := ParseAntigravity(strings.NewReader(agRaw))
	if err != nil {
		t.Fatal(err)
	}
	rel := s.Relations()
	byPath := map[string]FileTouched{}
	for _, f := range rel.Files {
		byPath[f.Path] = f
	}
	outPy, ok := byPath["/work/out.py"]
	if !ok || outPy.Writes != 1 {
		t.Fatalf("inline python write_text should count as write: %+v", outPy)
	}
	cfg, ok := byPath["/work/config.yaml"]
	if !ok || cfg.Writes != 2 {
		t.Fatalf("config.yaml writes = %+v", cfg)
	}
	sv := BuildSessionFile(s, cfg, "/work/config.yaml", "/work/config.yaml", nil, nil, nil)
	if len(sv.Touches) != 2 || !strings.Contains(sv.Touches[0].Diff, "--- /dev/null") || sv.Touches[0].LinesAdded != 2 {
		t.Fatalf("initial write diff = %+v\n%s", sv.Touches[0], sv.Touches[0].Diff)
	}
	if sv.Touches[1].LinesAdded != 2 || sv.Touches[1].LinesRemoved != 1 || !strings.Contains(sv.Touches[1].Diff, "+tls: true") {
		t.Fatalf("second edit diff = %+v\n%s", sv.Touches[1], sv.Touches[1].Diff)
	}
	if len(sv.Snapshots) != 1 || sv.Snapshots[0].Text != "port: 8080\nmode: prod\ntls: true\n" {
		t.Fatalf("reconstructed snapshot = %+v", sv.Snapshots)
	}
}
