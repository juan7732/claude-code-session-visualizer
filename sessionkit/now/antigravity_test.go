package now

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"github.com/juan7732/claude-code-session-visualizer/sessionkit/catalog"
)

func TestNowIncludesAntigravityFocusImplicitCacheAndHost(t *testing.T) {
	root := t.TempDir()
	claudeDir := filepath.Join(root, ".claude")
	agDir := filepath.Join(root, ".gemini", "antigravity")
	cfgDir := filepath.Join(root, ".gemini", "config")
	fakeApp := filepath.Join(root, "Antigravity.app")
	if err := os.MkdirAll(fakeApp, 0o755); err != nil {
		t.Fatal(err)
	}

	convID := "eeeeeeee-0000-0000-0000-000000000005"
	logsDir := filepath.Join(agDir, "brain", convID, ".system_generated", "logs")
	daemonDir := filepath.Join(agDir, "daemon")
	for _, d := range []string{claudeDir, logsDir, daemonDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	db, err := sql.Open("sqlite", filepath.Join(agDir, "conversation_summaries.db"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`
		CREATE TABLE conversation_summaries (
			conversation_id TEXT PRIMARY KEY,
			title TEXT,
			workspace_uris TEXT,
			status TEXT,
			not_fully_idle INTEGER
		);
		INSERT INTO conversation_summaries VALUES (?, 'Live Antigravity Refactor', '["file:///Users/me/ws/tools"]', 'CASCADE_RUN_STATUS_RUNNING', 1);
	`, convID)
	db.Close()
	if err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(daemonDir, "hub_55123.json"), []byte(`{"pid":9999,"httpPort":55123,"lsVersion":"hub-2.38.0"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	t0 := time.Date(2026, 12, 5, 18, 0, 0, 0, time.UTC)
	lines := strings.Join([]string{
		`{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","status":"DONE","created_at":"2026-12-05T17:48:00Z","content":"<USER_REQUEST>Wire implicit cache indicator</USER_REQUEST>"}`,
		`{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","created_at":"2026-12-05T17:48:05Z","model":"gemini-4-carbon-medium","input_tokens":5000,"cache_read_tokens":45000,"output_tokens":200,"content":"","tool_calls":[{"name":"update_focus","args":{"focus":"Wiring Now implicit cache indicator"}},{"name":"run_command","args":{"CommandLine":"go test ./...","toolSummary":"Run unit tests"}}]}`,
		`{"step_index":2,"source":"MODEL","type":"GENERIC","status":"DONE","created_at":"2026-12-05T17:48:06Z","content":"Created At: 2026-12-05T17:48:05Z\nCompleted At: 2026-12-05T17:48:06Z\nOK"}`,
	}, "\n") + "\n"
	logPath := filepath.Join(logsDir, "transcript_full.jsonl")
	if err := os.WriteFile(logPath, []byte(lines), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(logPath, t0.Add(-11*time.Minute), t0.Add(-11*time.Minute))

	rep, err := catalog.InspectAll(claudeDir, agDir, cfgDir)
	if err != nil {
		t.Fatal(err)
	}

	rd := &Reader{Alive: func(pid int) bool { return pid == 9999 }}
	out, err := rd.Read(rep, Options{Now: t0, Window: time.Hour, AntigravityAppPath: fakeApp})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Sessions) != 1 {
		t.Fatalf("Sessions = %+v", out.Sessions)
	}
	s := out.Sessions[0]
	if s.Harness != "antigravity" || !s.Running || s.State != StateTool {
		t.Fatalf("unexpected state: %+v", s)
	}
	if s.Focus != "Wiring Now implicit cache indicator" {
		t.Fatalf("Focus = %q", s.Focus)
	}
	if len(s.Tools) != 1 || s.Tools[0].Name != "run_command" || s.Tools[0].Summary != "Run unit tests" {
		t.Fatalf("Tools = %+v", s.Tools)
	}
	if s.Cache == nil || !s.Cache.Implicit || s.Cache.TTLSeconds != 3600 || s.Cache.ContextTokens != 50_000 {
		t.Fatalf("Cache = %+v", s.Cache)
	}
	if s.Host == nil || s.Host.App != "Antigravity" || s.Host.AppPath != fakeApp || s.Host.Open != "/Users/me/ws/tools" {
		t.Fatalf("Host = %+v", s.Host)
	}

	// Harness filter excludes Antigravity when asking for claude.
	claudeOnly, err := rd.Read(rep, Options{Now: t0, Window: time.Hour, Harness: "claude"})
	if err != nil || len(claudeOnly.Sessions) != 0 {
		t.Fatalf("claudeOnly = %+v, err=%v", claudeOnly, err)
	}
}
