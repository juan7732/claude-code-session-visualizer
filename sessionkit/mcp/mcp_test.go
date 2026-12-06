package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/juan7732/claude-code-session-visualizer/sessionkit/archive"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/catalog"
)

func TestMCPProtocolResourcesAndTools(t *testing.T) {
	root := t.TempDir()
	claudeDir := filepath.Join(root, ".claude")
	projDir := filepath.Join(claudeDir, "projects", "-Users-me-work")
	if err := os.MkdirAll(projDir, 0o755); err != nil {
		t.Fatal(err)
	}
	sessID := "11111111-2222-3333-4444-555555555555"
	jsonl := `{"type":"user","uuid":"u1","sessionId":"` + sessID + `","cwd":"/Users/me/work","turnOrigin":"human","timestamp":"2026-11-10T10:00:00Z","message":{"role":"user","content":"Verify MCP app integration."}}` + "\n" +
		`{"type":"assistant","uuid":"a1","parentUuid":"u1","requestId":"r1","timestamp":"2026-11-10T10:00:02Z","message":{"model":"claude-fable-5-1","stop_reason":"end_turn","content":[{"type":"text","text":"MCP app verified with aux_pane and global entrypoints."}],"usage":{"input_tokens":20,"output_tokens":12}}}` + "\n"
	if err := os.WriteFile(filepath.Join(projDir, sessID+".jsonl"), []byte(jsonl), 0o644); err != nil {
		t.Fatal(err)
	}

	a, err := archive.OpenAt(filepath.Join(root, ".sessionkit"))
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()

	rep, err := catalog.InspectDir(claudeDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range rep.Sessions() {
		if _, err := a.Ingest(l, archive.Options{}); err != nil {
			t.Fatal(err)
		}
	}

	srv := &Server{
		Version: "0.5.0-test",
		Archive: a,
		Inspect: func() (*catalog.Report, error) {
			return catalog.InspectDir(claudeDir)
		},
	}

	requests := []string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized","params":{}}`,
		`{"jsonrpc":"2.0","id":2,"method":"resources/list","params":{}}`,
		`{"jsonrpc":"2.0","id":3,"method":"resources/read","params":{"uri":"ui://skit/app.html"}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/list","params":{}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"open_skit","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"search_sessions","arguments":{"query":"entrypoints"}}}`,
		`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"session_summary","arguments":{}}}`,
	}

	var out bytes.Buffer
	if err := srv.Serve(context.Background(), strings.NewReader(strings.Join(requests, "\n")+"\n"), &out); err != nil {
		t.Fatalf("Serve: %v", err)
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 7 { // notification produces no response
		t.Fatalf("expected 7 JSON-RPC responses, got %d:\n%s", len(lines), out.String())
	}

	// Verify resources/read returns SEP-1865 MIME and self-contained HTML with ui/initialize handshake.
	var resRead struct {
		Result struct {
			Contents []struct {
				URI      string `json:"uri"`
				MimeType string `json:"mimeType"`
				Text     string `json:"text"`
			} `json:"contents"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[2]), &resRead); err != nil {
		t.Fatal(err)
	}
	if len(resRead.Result.Contents) != 1 || resRead.Result.Contents[0].MimeType != AppResourceMIME {
		t.Fatalf("unexpected resource contents: %+v", resRead.Result.Contents)
	}
	if !strings.Contains(resRead.Result.Contents[0].Text, "ui/initialize") ||
		!strings.Contains(resRead.Result.Contents[0].Text, "ui/notifications/initialized") {
		t.Fatal("MCP app HTML missing SEP-1865 initialization handshake")
	}

	// Verify open_skit carries both aux_pane and global Antigravity entrypoints.
	if !strings.Contains(lines[3], `"aux_pane"`) || !strings.Contains(lines[3], `"global"`) || !strings.Contains(lines[3], `"visibility":["app"]`) {
		t.Fatalf("tools/list missing entrypoints or app-only visibility:\n%s", lines[3])
	}

	// Verify open_skit works with empty `{}` arguments (required for entrypoint launch).
	if !strings.Contains(lines[4], `"SessionKit ready: 1 sessions indexed."`) {
		t.Fatalf("unexpected open_skit result:\n%s", lines[4])
	}

	// Verify search_sessions finds the indexed reply.
	if !strings.Contains(lines[5], "Found 1 hit(s)") {
		t.Fatalf("unexpected search_sessions result:\n%s", lines[5])
	}
}
