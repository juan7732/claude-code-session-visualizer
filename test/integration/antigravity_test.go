//go:build integration

package integration

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"github.com/juan7732/claude-code-session-visualizer/test/integration/harness"
)

func TestAntigravity_EndToEnd(t *testing.T) {
	t.Parallel()
	h := harness.New(t)

	// 1. Seed a Claude session in /Users/me/ws/tools (-Users-me-ws-tools)
	claudeID := "11111111-2222-3333-4444-555555555555"
	h.SeedSession("-Users-me-ws-tools", claudeID,
		`{"type":"user","uuid":"u1","sessionId":"`+claudeID+`","cwd":"/Users/me/ws/tools","turnOrigin":"human","timestamp":"2026-12-05T10:00:00Z","message":{"role":"user","content":"Check Claude pipeline"}}`,
		`{"type":"assistant","uuid":"a1","parentUuid":"u1","requestId":"r1","timestamp":"2026-12-05T10:00:02Z","message":{"model":"claude-sonnet-4-5","stop_reason":"end_turn","content":[{"type":"text","text":"Claude pipeline checked."}],"usage":{"input_tokens":200,"output_tokens":50}}}`,
	)

	// 2. Seed an Antigravity parent + child session in the SAME workspace (/Users/me/ws/tools)
	agDir := filepath.Join(h.Home, ".gemini", "antigravity")
	cfgDir := filepath.Join(h.Home, ".gemini", "config")
	wsDir := filepath.Join(h.Home, "ws", "tools")
	agID := "eeeeeeee-0000-0000-0000-000000000005"
	childID := "ffffffff-0000-0000-0000-000000000006"

	for _, d := range []string{
		filepath.Join(cfgDir, "projects"),
		filepath.Join(cfgDir, "plugins", "demo-plugin"),
		filepath.Join(agDir, "annotations"),
		filepath.Join(agDir, "daemon"),
		filepath.Join(agDir, "brain", agID, ".system_generated", "logs"),
		filepath.Join(agDir, "brain", agID, ".system_generated", "steps", "3"),
		filepath.Join(agDir, "brain", childID, ".system_generated", "logs"),
		filepath.Join(wsDir, ".agents", "skills", "orbit"),
	} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	// Project config + customizations
	_ = os.WriteFile(filepath.Join(cfgDir, "projects", "p-tools.json"), []byte(`{"id":"p-tools","name":"Tools","projectResources":{"resources":[{"folderUri":"file:///Users/me/ws/tools"}]}}`), 0o644)
	_ = os.WriteFile(filepath.Join(cfgDir, "plugins", "demo-plugin", "plugin.json"), []byte(`{"name":"demo-plugin","version":"0.1.0","description":"Demo Antigravity plugin"}`), 0o644)
	_ = os.WriteFile(filepath.Join(cfgDir, "mcp_config.json"), []byte(`{"mcpServers":{"orbit_mcp":{"command":"/usr/bin/true","args":["--secret","hidden"]}}}`), 0o644)
	_ = os.WriteFile(filepath.Join(wsDir, "GEMINI.md"), []byte("# Gemini\n"), 0o644)
	_ = os.WriteFile(filepath.Join(wsDir, ".agents", "skills", "orbit", "SKILL.md"), []byte("---\nname: orbit\ndescription: Orbit skill\n---\nBody.\n"), 0o644)

	// Summaries DB
	dbPath := filepath.Join(agDir, "conversation_summaries.db")
	db, err := sql.Open("sqlite", dbPath)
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
			nesting_depth INTEGER,
			battle_id TEXT,
			winning_conversation_id TEXT
		)`); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO conversation_summaries VALUES (?, 'Auto Summary', '["file:///Users/me/ws/tools"]', 'CASCADE_RUN_STATUS_RUNNING', 1, 'p-tools', '', '', 0, '', '')`, agID); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO conversation_summaries VALUES (?, 'Research Worker', '[]', 'CASCADE_RUN_STATUS_IDLE', 0, 'p-tools', 'research', ?, 1, '', '')`, childID, agID); err != nil {
		db.Close()
		t.Fatal(err)
	}
	db.Close()

	// User annotation title overrides auto summary
	_ = os.WriteFile(filepath.Join(agDir, "annotations", agID+".pbtxt"), []byte("title: \"Unified Antigravity Engine\"\n"), 0o644)
	// Daemon hub file with current test process PID (alive!) and a csrfToken that must never appear in output
	_ = os.WriteFile(filepath.Join(agDir, "daemon", "hub_55100.json"), []byte(fmt.Sprintf(`{"pid":%d,"httpPort":55100,"lsVersion":"hub-2.38.0","csrfToken":"never-expose-csrf-999"}`, os.Getpid())), 0o600)

	spilledPath := filepath.Join(agDir, "brain", agID, ".system_generated", "steps", "3", "output.txt")
	_ = os.WriteFile(spilledPath, []byte("SPILLED INTEGRATION PAYLOAD\n"), 0o644)

	nowStr := time.Now().UTC().Add(-2 * time.Minute).Format(time.RFC3339)
	parentLines := []string{
		`{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","status":"DONE","created_at":"` + nowStr + `","content":"<ADDITIONAL_METADATA>meta</ADDITIONAL_METADATA>\n<USER_REQUEST>Build orbit adapter</USER_REQUEST>"}`,
		`{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","created_at":"` + nowStr + `","model":"gemini-4-carbon-medium","input_tokens":10000,"cache_read_tokens":40000,"output_tokens":300,"thinking":"Checking skill.","content":"Working on orbit adapter.","tool_calls":[{"name":"update_focus","args":{"focus":"Building orbit adapter"}},{"name":"read_file","args":{"Path":"` + filepath.ToSlash(filepath.Join(wsDir, ".agents", "skills", "orbit", "SKILL.md")) + `"}},{"name":"invoke_subagent","args":{"TypeName":"research","Role":"Audit schema"}}]}`,
		`{"step_index":2,"source":"MODEL","type":"GENERIC","status":"DONE","created_at":"` + nowStr + `","content":"Created At: ` + nowStr + `\nCompleted At: ` + nowStr + `\nOK"}`,
		`{"step_index":3,"source":"MODEL","type":"GENERIC","status":"DONE","created_at":"` + nowStr + `","content":"Created At: ` + nowStr + `\nCompleted At: ` + nowStr + `\nThe tool's output was truncated due to being too long. You can find the full output in a file at file://` + filepath.ToSlash(spilledPath) + `."}`,
		`{"step_index":4,"source":"MODEL","type":"GENERIC","status":"DONE","created_at":"` + nowStr + `","content":"Created At: ` + nowStr + `\nCompleted At: ` + nowStr + `\nDone conversation://` + childID + `"}`,
		`{"step_index":5,"source":"SYSTEM","type":"CHECKPOINT","status":"DONE","created_at":"` + nowStr + `","content":"1. Summary:\nCompacted orbit context.","input_tokens":2000,"cache_read_tokens":48000,"output_tokens":800}`,
		`{"step_index":6,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","created_at":"` + nowStr + `","model":"gemini-4-carbon-medium","input_tokens":3000,"cache_read_tokens":12000,"output_tokens":150,"content":"","tool_calls":[{"name":"run_command","args":{"CommandLine":"go test ./...","toolSummary":"Run suite"}}]}`,
	}
	parentLog := filepath.Join(agDir, "brain", agID, ".system_generated", "logs", "transcript_full.jsonl")
	if err := os.WriteFile(parentLog, []byte(strings.Join(parentLines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	childLines := []string{
		`{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","status":"DONE","created_at":"` + nowStr + `","content":"<USER_REQUEST>Audit schema</USER_REQUEST>"}`,
		`{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","created_at":"` + nowStr + `","model":"gemini-4-neon-high","input_tokens":1000,"cache_read_tokens":0,"output_tokens":90,"content":"Unique starlight schema verified.","tool_calls":[]}`,
	}
	if err := os.WriteFile(filepath.Join(agDir, "brain", childID, ".system_generated", "logs", "transcript_full.jsonl"), []byte(strings.Join(childLines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 3. Verify `skit doctor --json` sees both harnesses under ONE unified project and never leaks csrfToken
	docRes := h.Run("doctor", "--json")
	docRes.AssertOK(t)
	if strings.Contains(docRes.Stdout, "never-expose-csrf-999") {
		t.Fatalf("csrfToken leaked in doctor output:\n%s", docRes.Stdout)
	}
	var doc struct {
		AntigravityDir      string `json:"antigravity_dir"`
		AntigravitySessions int    `json:"antigravity_sessions_on_disk"`
		Projects            []struct {
			Slug     string `json:"slug"`
			Sessions []any  `json:"sessions"`
		} `json:"projects"`
	}
	if err := json.Unmarshal([]byte(docRes.Stdout), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.AntigravityDir == "" || doc.AntigravitySessions != 1 || len(doc.Projects) != 1 || doc.Projects[0].Slug != "-Users-me-ws-tools" || len(doc.Projects[0].Sessions) != 2 {
		t.Fatalf("unexpected doctor report: %+v", doc)
	}

	// 4. Verify `skit list --harness` filtering
	listAG := h.Run("list", "--harness", "antigravity", "--json")
	listAG.AssertOK(t)
	var agRows []struct {
		ID      string   `json:"id"`
		Harness string   `json:"harness"`
		Title   string   `json:"title"`
		Project string   `json:"project"`
		CostUSD *float64 `json:"cost_usd"`
	}
	if err := json.Unmarshal([]byte(listAG.Stdout), &agRows); err != nil {
		t.Fatal(err)
	}
	if len(agRows) != 1 || agRows[0].ID != agID || agRows[0].Harness != "antigravity" ||
		agRows[0].Title != "Unified Antigravity Engine" || agRows[0].Project != "-Users-me-ws-tools" ||
		agRows[0].CostUSD == nil || *agRows[0].CostUSD <= 0 {
		t.Fatalf("unexpected list --harness antigravity: %+v", agRows)
	}

	// 5. Verify `skit now --harness antigravity --json` surfaces focus & implicit cache
	nowRes := h.Run("now", "--harness", "antigravity", "--json")
	nowRes.AssertOK(t)
	var nowDoc struct {
		Sessions []struct {
			ID      string `json:"id"`
			Harness string `json:"harness"`
			State   string `json:"state"`
			Focus   string `json:"focus"`
			Cache   struct {
				Implicit   bool `json:"implicit"`
				TTLSeconds int  `json:"ttl_seconds"`
			} `json:"cache"`
		} `json:"sessions"`
	}
	if err := json.Unmarshal([]byte(nowRes.Stdout), &nowDoc); err != nil {
		t.Fatal(err)
	}
	if len(nowDoc.Sessions) != 1 || nowDoc.Sessions[0].Harness != "antigravity" ||
		nowDoc.Sessions[0].State != "tool" || nowDoc.Sessions[0].Focus != "Building orbit adapter" ||
		!nowDoc.Sessions[0].Cache.Implicit || nowDoc.Sessions[0].Cache.TTLSeconds != 3600 {
		t.Fatalf("unexpected now report: %+v", nowDoc)
	}

	// 6. Archive, search across harnesses, and test serve + watcher!
	h.Run("archive", "--json").AssertOK(t)
	h.Run("archive", "--verify", "--json").AssertOK(t)

	searchAG := h.Run("search", "starlight", "--harness", "antigravity", "--json")
	searchAG.AssertOK(t)
	if !strings.Contains(searchAG.Stdout, agID) {
		t.Fatalf("expected Antigravity child subagent hit in search:\n%s", searchAG.Stdout)
	}
	searchCL := h.Run("search", "starlight", "--harness", "claude", "--json")
	searchCL.AssertOK(t)
	if strings.Contains(searchCL.Stdout, agID) {
		t.Fatalf("Antigravity hit leaked into --harness claude:\n%s", searchCL.Stdout)
	}

	// Test `skit serve` HTTP routes (/v0/status, /v0/sessions?harness=, /v0/overview?harness=, /v0/now?harness=, /v0/primitives)
	sockDir, err := os.MkdirTemp("/tmp", "sk-ag-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
	sock := filepath.Join(sockDir, "s.sock")
	srv := h.Start("serve", "--socket", sock, "--settle", "150ms", "--quiet")
	defer srv.Stop()
	if !h.WaitForFile(sock, 5*time.Second) {
		t.Fatalf("socket never appeared:\n%s", srv.Output())
	}

	hc := unixClient(sock)
	getText := func(route string) string {
		t.Helper()
		resp, err := hc.Get("http://skit" + route)
		if err != nil {
			t.Fatalf("GET %s: %v\n%s", route, err, srv.Output())
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != 200 {
			t.Fatalf("GET %s: status %d\n%s", route, resp.StatusCode, string(b))
		}
		return string(b)
	}

	stJSON := getText("/v0/status")
	if !strings.Contains(stJSON, `"antigravity_sessions_on_disk": 1`) && !strings.Contains(stJSON, `"antigravity_sessions_on_disk":1`) {
		t.Fatalf("status missing antigravity_sessions_on_disk:\n%s", stJSON)
	}
	ovJSON := getText("/v0/overview?harness=antigravity")
	if !strings.Contains(ovJSON, `"sessions": 1`) && !strings.Contains(ovJSON, `"sessions":1`) {
		t.Fatalf("overview?harness=antigravity unexpected:\n%s", ovJSON)
	}
	primsJSON := getText("/v0/primitives?root=" + url.QueryEscape(wsDir))
	if !strings.Contains(primsJSON, "demo-plugin") || !strings.Contains(primsJSON, "orbit_mcp") || strings.Contains(primsJSON, "hidden") {
		t.Fatalf("primitives unexpected:\n%s", primsJSON)
	}

	// Append a new step to transcript_full.jsonl while `skit serve` is watching brain/ -> verify watcher ingests it!
	appended := `{"step_index":7,"source":"MODEL","type":"GENERIC","status":"DONE","created_at":"` + nowStr + `","content":"Created At: ` + nowStr + `\nCompleted At: ` + nowStr + `\nLiveWatchedMarkerToken987"}` + "\n"
	f, err := os.OpenFile(parentLog, os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString(appended)
	_ = f.Close()

	deadline := time.Now().Add(5 * time.Second)
	foundWatched := false
	for time.Now().Before(deadline) {
		sr := getText("/v0/search?q=LiveWatchedMarkerToken987&harness=antigravity")
		if strings.Contains(sr, agID) {
			foundWatched = true
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !foundWatched {
		t.Fatalf("WatchAntigravity did not ingest appended step within 5s; serve log:\n%s", srv.Output())
	}
}
