package antigravity

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

func createSummariesDB(t *testing.T, dbPath string, walMode bool) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if walMode {
		if _, err := db.Exec(`PRAGMA journal_mode=WAL`); err != nil {
			db.Close()
			t.Fatal(err)
		}
	}
	_, err = db.Exec(`
		CREATE TABLE conversation_summaries (
			conversation_id TEXT PRIMARY KEY,
			title TEXT,
			workspace_uris TEXT,
			status TEXT,
			not_fully_idle INTEGER,
			project_id TEXT,
			agent_name TEXT,
			parent_conversation_id TEXT,
			nesting_depth INTEGER,
			battle_id TEXT,
			winning_conversation_id TEXT
		);
		INSERT INTO conversation_summaries VALUES (
			'eeeeeeee-0000-0000-0000-000000000005',
			'Auto Summary Title',
			'["file:///Users/me/ws/tools"]',
			'CASCADE_RUN_STATUS_RUNNING',
			1,
			'proj-uuid-1',
			'',
			'',
			0,
			'battle-9',
			'eeeeeeee-0000-0000-0000-000000000005'
		);
		INSERT INTO conversation_summaries VALUES (
			'ffffffff-0000-0000-0000-000000000006',
			'Explore Subagent',
			'[]',
			'CASCADE_RUN_STATUS_IDLE',
			0,
			'proj-uuid-1',
			'research',
			'eeeeeeee-0000-0000-0000-000000000005',
			1,
			'',
			''
		);
	`)
	if err != nil {
		db.Close()
		t.Fatal(err)
	}
	if walMode {
		_, _ = db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	// Remove any leftover -wal/-shm before locking down the directory so we prove
	// ReadSummaries never creates sidecar files on either 0555 or 0755 directories.
	_ = os.Remove(dbPath + "-wal")
	_ = os.Remove(dbPath + "-shm")
}

func snapshotEntries(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

func TestReadSummariesReadOnlyZeroSidecarsIn0555And0755Dirs(t *testing.T) {
	for _, tc := range []struct {
		name string
		wal  bool
		mode os.FileMode
	}{
		{"journal-0555", false, 0o555},
		{"wal-0555", true, 0o555},
		{"wal-0755-no-shm", true, 0o755},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "rodir")
			dbPath := filepath.Join(dir, "conversation_summaries.db")
			createSummariesDB(t, dbPath, tc.wal)
			if err := os.Chmod(dbPath, 0o444); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(dir, tc.mode); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				_ = os.Chmod(dir, 0o755)
				_ = os.Chmod(dbPath, 0o644)
			})

			before := snapshotEntries(t, dir)
			got, err := ReadSummaries(dbPath)
			if err != nil {
				t.Fatalf("ReadSummaries(%s): %v", tc.name, err)
			}
			after := snapshotEntries(t, dir)
			if strings.Join(before, ",") != strings.Join(after, ",") {
				t.Fatalf("directory entries changed: before=%v after=%v", before, after)
			}

			parent, ok := got["eeeeeeee-0000-0000-0000-000000000005"]
			if !ok {
				t.Fatalf("missing parent row in %+v", got)
			}
			if parent.Title != "Auto Summary Title" || !parent.Running() || !parent.NotFullyIdle ||
				parent.ProjectID != "proj-uuid-1" || parent.BattleID != "battle-9" ||
				len(parent.Workspaces) != 1 || parent.Workspaces[0] != "/Users/me/ws/tools" {
				t.Fatalf("unexpected parent metadata: %+v", parent)
			}
			child := got["ffffffff-0000-0000-0000-000000000006"]
			if child.ParentConversationID != "eeeeeeee-0000-0000-0000-000000000005" || child.AgentName != "research" || child.NestingDepth != 1 {
				t.Fatalf("unexpected child metadata: %+v", child)
			}
		})
	}
}

func TestInspectDirsUnifiesWorkspaceAnnotationsSubagentsAndHidesCSRF(t *testing.T) {
	root := t.TempDir()
	appDir := filepath.Join(root, ".gemini", "antigravity")
	cfgDir := filepath.Join(root, ".gemini", "config")

	createSummariesDB(t, filepath.Join(appDir, "conversation_summaries.db"), true)

	// Project registry in config/projects/<uuid>.json
	if err := os.MkdirAll(filepath.Join(cfgDir, "projects"), 0o755); err != nil {
		t.Fatal(err)
	}
	projJSON := `{"id":"proj-uuid-1","name":"Tools Umbrella","projectResources":{"resources":[{"folderUri":"file:///Users/me/ws/tools"}]}}`
	if err := os.WriteFile(filepath.Join(cfgDir, "projects", "proj-uuid-1.json"), []byte(projJSON), 0o644); err != nil {
		t.Fatal(err)
	}

	// User-renamed title in annotations/<uuid>.pbtxt wins over DB summary.
	if err := os.MkdirAll(filepath.Join(appDir, "annotations"), 0o755); err != nil {
		t.Fatal(err)
	}
	pbtxt := "title: \"User Custom Title \\\"v2\\\"\"\nlast_user_view_time {\n  seconds: 1796500000\n}\n"
	if err := os.WriteFile(filepath.Join(appDir, "annotations", "eeeeeeee-0000-0000-0000-000000000005.pbtxt"), []byte(pbtxt), 0o644); err != nil {
		t.Fatal(err)
	}

	// Live daemon hub_<port>.json with sensitive csrfToken that must never leak.
	if err := os.MkdirAll(filepath.Join(appDir, "daemon"), 0o755); err != nil {
		t.Fatal(err)
	}
	hubJSON := `{"pid":` + jsonInt(os.Getpid()) + `,"httpPort":55123,"httpsPort":55124,"lsVersion":"hub-2.38.0","csrfToken":"super-secret-csrf-token-never-expose"}`
	if err := os.WriteFile(filepath.Join(appDir, "daemon", "hub_55123.json"), []byte(hubJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	// Parent uses transcript_full.jsonl; child falls back to transcript.jsonl.
	parentLogs := filepath.Join(appDir, "brain", "eeeeeeee-0000-0000-0000-000000000005", ".system_generated", "logs")
	childLogs := filepath.Join(appDir, "brain", "ffffffff-0000-0000-0000-000000000006", ".system_generated", "logs")
	for _, d := range []string{parentLogs, childLogs} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(parentLogs, "transcript_full.jsonl"), []byte(`{"step_index":0,"type":"USER_INPUT","created_at":"2026-12-05T10:00:00Z","content":"<USER_REQUEST>hi</USER_REQUEST>"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(childLogs, "transcript.jsonl"), []byte(`{"step_index":0,"type":"USER_INPUT","created_at":"2026-12-05T10:00:02Z","content":"<USER_REQUEST>sub</USER_REQUEST>"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	rep, err := InspectDirs(appDir, cfgDir)
	if err != nil {
		t.Fatal(err)
	}
	if !rep.Exists || !rep.HasLiveDaemon() || rep.LiveLSVersion() != "hub-2.38.0" {
		t.Fatalf("unexpected daemon state: %+v", rep)
	}
	encoded, err := json.Marshal(rep)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "super-secret-csrf-token") || strings.Contains(string(encoded), "csrfToken") || strings.Contains(string(encoded), "csrf_token") {
		t.Fatalf("csrfToken leaked in serialized report: %s", string(encoded))
	}

	if len(rep.Conversations) != 1 {
		t.Fatalf("expected 1 top-level conversation (child attached), got %d", len(rep.Conversations))
	}
	conv := rep.Conversations[0]
	if conv.Meta.EffectiveTitle() != `User Custom Title "v2"` {
		t.Fatalf("EffectiveTitle = %q", conv.Meta.EffectiveTitle())
	}
	if conv.Cwd != "/Users/me/ws/tools" || conv.Slug != "-Users-me-ws-tools" {
		t.Fatalf("workspace unification failed: cwd=%q slug=%q", conv.Cwd, conv.Slug)
	}
	if len(conv.Children) != 1 || conv.Children[0].ID != "ffffffff-0000-0000-0000-000000000006" {
		t.Fatalf("expected 1 attached child conversation, got %+v", conv.Children)
	}
}

func jsonInt(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}
