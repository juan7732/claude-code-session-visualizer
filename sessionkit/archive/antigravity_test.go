package archive

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "modernc.org/sqlite"

	"github.com/juan7732/claude-code-session-visualizer/sessionkit/catalog"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/search"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/transcript"
)

func seedAntigravityWorkspace(t *testing.T, root string) (claudeDir, agDir, cfgDir, parentID, childID string) {
	t.Helper()
	claudeDir = filepath.Join(root, ".claude")
	agDir = filepath.Join(root, ".gemini", "antigravity")
	cfgDir = filepath.Join(root, ".gemini", "config")
	parentID = "eeeeeeee-0000-0000-0000-000000000005"
	childID = "ffffffff-0000-0000-0000-000000000006"

	// Seed Claude session in /Users/me/ws/tools (-Users-me-ws-tools)
	cProj := filepath.Join(claudeDir, "projects", "-Users-me-ws-tools")
	if err := os.MkdirAll(cProj, 0o755); err != nil {
		t.Fatal(err)
	}
	claudeLines := strings.Join([]string{
		`{"type":"user","uuid":"u1","sessionId":"11111111-0000-0000-0000-000000000001","cwd":"/Users/me/ws/tools","turnOrigin":"human","timestamp":"2026-12-05T10:00:00Z","message":{"role":"user","content":"Fix claude widget"}}`,
		`{"type":"assistant","uuid":"a1","parentUuid":"u1","requestId":"r1","timestamp":"2026-12-05T10:00:02Z","message":{"model":"claude-sonnet-4-5","stop_reason":"end_turn","content":[{"type":"text","text":"Fixed claude widget."}],"usage":{"input_tokens":100,"output_tokens":40}}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(cProj, "11111111-0000-0000-0000-000000000001.jsonl"), []byte(claudeLines), 0o644); err != nil {
		t.Fatal(err)
	}

	// Seed Antigravity DB + project + parent + child + spilled step
	if err := os.MkdirAll(agDir, 0o755); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(agDir, "conversation_summaries.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`
		CREATE TABLE conversation_summaries (
			conversation_id TEXT PRIMARY KEY,
			title TEXT,
			workspace_uris TEXT,
			status TEXT,
			not_fully_idle INTEGER,
			project_id TEXT,
			agent_name TEXT,
			parent_conversation_id TEXT,
			nesting_depth INTEGER
		)`); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO conversation_summaries VALUES (?, 'Unified Antigravity Session', '["file:///Users/me/ws/tools"]', 'CASCADE_RUN_STATUS_IDLE', 0, 'p1', '', '', 0)`, parentID); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO conversation_summaries VALUES (?, 'Child Explorer', '[]', 'CASCADE_RUN_STATUS_IDLE', 0, 'p1', 'research', ?, 1)`, childID, parentID); err != nil {
		db.Close()
		t.Fatal(err)
	}
	db.Close()

	parentSys := filepath.Join(agDir, "brain", parentID, ".system_generated")
	childSys := filepath.Join(agDir, "brain", childID, ".system_generated")
	for _, d := range []string{
		filepath.Join(parentSys, "logs"),
		filepath.Join(parentSys, "steps", "2"),
		filepath.Join(parentSys, "tasks"),
		filepath.Join(childSys, "logs"),
	} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	spilled := filepath.Join(parentSys, "steps", "2", "output.txt")
	if err := os.WriteFile(spilled, []byte("LARGE ANTIGRAVITY STEP OUTPUT\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(parentSys, "tasks", "task-2.log"), []byte("daemon log line\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	parentTranscript := strings.Join([]string{
		`{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","status":"DONE","created_at":"2026-12-05T11:00:00Z","content":"<USER_REQUEST>Build quantum hyperdrive</USER_REQUEST>"}`,
		`{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","created_at":"2026-12-05T11:00:02Z","model":"gemini-4-carbon-medium","input_tokens":1000,"cache_read_tokens":4000,"output_tokens":120,"content":"Delegating to subagent.","tool_calls":[{"name":"invoke_subagent","args":{"TypeName":"research","Role":"Inspect hyperdrive"}}]}`,
		`{"step_index":2,"source":"MODEL","type":"GENERIC","status":"DONE","created_at":"2026-12-05T11:00:10Z","content":"Created At: 2026-12-05T11:00:02Z\nCompleted At: 2026-12-05T11:00:10Z\nSubagent conversation://` + childID + ` completed. Full output in file://` + filepath.ToSlash(spilled) + `."}`,
		`{"step_index":3,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","created_at":"2026-12-05T11:00:12Z","model":"gemini-4-carbon-medium","input_tokens":1200,"cache_read_tokens":4500,"output_tokens":80,"content":"Quantum hyperdrive ready.","tool_calls":[]}`,
	}, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(parentSys, "logs", "transcript_full.jsonl"), []byte(parentTranscript), 0o644); err != nil {
		t.Fatal(err)
	}

	childTranscript := strings.Join([]string{
		`{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","status":"DONE","created_at":"2026-12-05T11:00:03Z","content":"<USER_REQUEST>Inspect hyperdrive</USER_REQUEST>"}`,
		`{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","created_at":"2026-12-05T11:00:08Z","model":"gemini-4-neon-high","input_tokens":500,"cache_read_tokens":0,"output_tokens":60,"content":"Subagent nebula telemetry verified.","tool_calls":[]}`,
	}, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(childSys, "logs", "transcript_full.jsonl"), []byte(childTranscript), 0o644); err != nil {
		t.Fatal(err)
	}
	return claudeDir, agDir, cfgDir, parentID, childID
}

func TestAntigravityArchiveIngestReloadSearchAndADR0008Safety(t *testing.T) {
	root := t.TempDir()
	claudeDir, agDir, cfgDir, parentID, _ := seedAntigravityWorkspace(t, root)

	rep, err := catalog.InspectAll(claudeDir, agDir, cfgDir)
	if err != nil {
		t.Fatal(err)
	}
	// Both Claude and Antigravity sessions in /Users/me/ws/tools unify into 1 project!
	if len(rep.Projects) != 1 || rep.Projects[0].Slug != "-Users-me-ws-tools" || len(rep.Projects[0].Sessions) != 2 {
		t.Fatalf("workspace unification failed: %+v", rep.Projects)
	}

	a, err := OpenAt(filepath.Join(root, ".sessionkit"))
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()

	for _, l := range rep.Sessions() {
		res, err := a.Ingest(l, Options{})
		if err != nil {
			t.Fatalf("Ingest(%s): %v", l.File.ID, err)
		}
		if l.File.Harness == transcript.HarnessAntigravity {
			wantSuffix := filepath.ToSlash(filepath.Join("archive", "antigravity", "-Users-me-ws-tools", parentID+".jsonl.zst"))
			if !strings.HasSuffix(filepath.ToSlash(res.Path), wantSuffix) {
				t.Fatalf("archive path = %s, want suffix %s", res.Path, wantSuffix)
			}
		}
	}

	checks, err := a.Verify(nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(checks) != 2 {
		t.Fatalf("Verify count = %d", len(checks))
	}
	for _, ch := range checks {
		if ch.Status != "ok" {
			t.Fatalf("Verify failed: %+v", ch)
		}
		if ch.ID == parentID && ch.Subagents != 1 {
			t.Fatalf("expected 1 verified subagent on Antigravity copy, got %+v", ch)
		}
	}

	// Harness filtering in ListWithHarness & FTS5 search (including subagent text!).
	agRows, err := a.ListWithHarness(rep, "", "antigravity", true, 0, nil)
	if err != nil || len(agRows) != 1 || agRows[0].ID != parentID || agRows[0].Requests != 3 {
		t.Fatalf("agRows = %+v, err=%v", agRows, err)
	}
	clRows, err := a.ListWithHarness(rep, "", "claude", true, 0, nil)
	if err != nil || len(clRows) != 1 || clRows[0].Harness != "claude" {
		t.Fatalf("clRows = %+v, err=%v", clRows, err)
	}

	hits, err := search.Run(a.Store, "nebula telemetry", search.Options{Harness: "antigravity"})
	if err != nil || len(hits) != 1 || hits[0].Session != parentID || hits[0].Harness != "antigravity" {
		t.Fatalf("search subagent hit = %+v, err=%v", hits, err)
	}
	noHits, err := search.Run(a.Store, "nebula telemetry", search.Options{Harness: "claude"})
	if err != nil || len(noHits) != 0 {
		t.Fatalf("expected 0 hits under harness=claude, got %+v (err=%v)", noHits, err)
	}

	// ADR 0008 safety: shrinking transcript_full.jsonl keeps earlier copy as .prev-<time>.
	agLoc, err := rep.Find(parentID)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(agLoc.File.Path, []byte(`{"step_index":0,"type":"USER_INPUT","created_at":"2026-12-05T11:00:00Z","content":"<USER_REQUEST>short</USER_REQUEST>"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rep2, _ := catalog.InspectAll(claudeDir, agDir, cfgDir)
	agLoc2, _ := rep2.Find(parentID)
	res2, err := a.Ingest(agLoc2, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(res2.Kept) == 0 {
		t.Fatalf("ADR 0008: expected .prev- copy to be kept when source shrank: %+v", res2)
	}

	// Delete source brain/ directory completely -> archive.Load & Resolve still reconstruct session, title, cwd, subagent, and spilled step output!
	if err := os.RemoveAll(filepath.Join(agDir, "brain")); err != nil {
		t.Fatal(err)
	}
	repGone, _ := catalog.InspectAll(claudeDir, agDir, cfgDir)
	resolved, err := a.Resolve(repGone, parentID)
	if err != nil {
		t.Fatal(err)
	}
	if !resolved.ArchivedOnly || resolved.Session.Harness != "antigravity" || resolved.Session.Title != "Unified Antigravity Session" ||
		resolved.Session.Cwd != "/Users/me/ws/tools" || len(resolved.Session.Subagents) != 1 {
		t.Fatalf("reloaded archived Antigravity session = %+v", resolved.Session)
	}
}

func TestAntigravityExternalImageResolutionAndArchiveMirroring(t *testing.T) {
	tmp := t.TempDir()
	claudeDir := filepath.Join(tmp, "claude")
	agDir := filepath.Join(tmp, "antigravity")
	cfgDir := filepath.Join(tmp, "gemini-config")
	skitHome := filepath.Join(tmp, "skit")
	shotDir := filepath.Join(tmp, "shots")
	os.MkdirAll(claudeDir, 0o755)
	os.MkdirAll(shotDir, 0o755)

	id := "12121212-3434-5656-7878-909090909090"
	brainDir := filepath.Join(agDir, "brain", id)
	logsDir := filepath.Join(brainDir, ".system_generated", "logs")
	upDir := filepath.Join(brainDir, ".user_uploaded")
	os.MkdirAll(logsDir, 0o755)
	os.MkdirAll(upDir, 0o755)

	pngBytes := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 1, 2, 3, 4}
	jpgBytes := []byte{0xff, 0xd8, 0xff, 0xe0, 5, 6, 7, 8, 9}
	upFile := filepath.Join(upDir, "paste-1.png")
	shotFile := filepath.Join(shotDir, "verify.jpg")
	os.WriteFile(upFile, pngBytes, 0o600)
	os.WriteFile(shotFile, jpgBytes, 0o600)

	lines := `{"step_index":1,"type":"USER_INPUT","created_at":"2026-12-06T01:00:00Z","content":"<USER_REQUEST>\nCheck uploaded image and screenshot.\n</USER_REQUEST>","media":[{"mime_type":"image/png"}]}` + "\n" +
		`{"step_index":2,"type":"PLANNER_RESPONSE","created_at":"2026-12-06T01:00:02Z","model":"gemini-4-carbon-medium","content":"Reading screenshot.","tool_calls":[{"name":"read_file","args":{"Path":"` + shotFile + `"}}],"input_tokens":100,"output_tokens":20,"stop_reason":"STOP_REASON_TOOL_CALLS"}` + "\n" +
		`{"step_index":3,"type":"GENERIC","created_at":"2026-12-06T01:00:03Z","content":"Created At: 2026-12-06T01:00:02Z\nCompleted At: 2026-12-06T01:00:03Z\nRead image.","media":[{"mime_type":"image/jpeg"}]}` + "\n"
	os.WriteFile(filepath.Join(logsDir, "transcript_full.jsonl"), []byte(lines), 0o600)

	rep, err := catalog.InspectAll(claudeDir, agDir, cfgDir)
	if err != nil {
		t.Fatal(err)
	}
	loc, err := rep.Find(id)
	if err != nil {
		t.Fatal(err)
	}

	// Live resolution before archiving: sizes and payloads come from .user_uploaded and read_file path.
	liveSess, err := catalog.LoadSession(loc)
	if err != nil {
		t.Fatal(err)
	}
	imgs := liveSess.Images()
	if len(imgs) != 2 || imgs[0].Size != len(pngBytes) || imgs[1].Size != len(jpgBytes) {
		t.Fatalf("live Images() = %+v, want sizes %d and %d", imgs, len(pngBytes), len(jpgBytes))
	}
	if mt, b64, err := liveSess.ImageData(1); err != nil || mt != "image/jpeg" || b64 == "" {
		t.Fatalf("live ImageData(1) = %q len=%d err=%v", mt, len(b64), err)
	}

	// Archive, then delete BOTH the brain directory AND the external screenshot dir!
	a, err := OpenAt(skitHome)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if _, err := a.Ingest(loc, Options{}); err != nil {
		t.Fatal(err)
	}
	os.RemoveAll(agDir)
	os.RemoveAll(shotDir)

	arcSess, _, err := a.Load(id)
	if err != nil {
		t.Fatal(err)
	}
	arcImgs := arcSess.Images()
	if len(arcImgs) != 2 || arcImgs[0].Size != len(pngBytes) || arcImgs[1].Size != len(jpgBytes) {
		t.Fatalf("archived Images() after source deletion = %+v", arcImgs)
	}
	if _, b64, err := arcSess.ImageData(0); err != nil || b64 == "" {
		t.Fatalf("archived ImageData(0) err=%v", err)
	}
	if _, b64, err := arcSess.ImageData(1); err != nil || b64 == "" {
		t.Fatalf("archived ImageData(1) err=%v", err)
	}
}
