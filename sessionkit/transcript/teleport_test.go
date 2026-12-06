package transcript

import (
	"strings"
	"testing"
)

func TestTeleportedCoalescesByMessageIDAndInfersOrigin(t *testing.T) {
	jsonl := strings.Join([]string{
		`{"type":"teleported-from","version":"1.0","timestamp":"2026-09-01T10:00:00Z"}`,
		`{"type":"user","uuid":"u1","sessionId":"11111111-1111-1111-1111-111111111111","cwd":"/Users/juanv/ergo-workspaces/tools","timestamp":"2026-09-01T10:00:01Z","turnOrigin":{"kind":"human"},"message":{"role":"user","content":[{"type":"text","text":"Check the parce repo"}]}}`,
		`{"type":"assistant","uuid":"a1","parentUuid":"u1","requestId":"req_block_1","cwd":"/Users/juanv/ergo-workspaces/tools","timestamp":"2026-09-01T10:00:03Z","message":{"id":"msg_01AAA","model":"claude-sonnet-4-6","usage":{"input_tokens":100,"output_tokens":50,"cache_read_input_tokens":1000},"content":[{"type":"thinking","thinking":"Let me inspect parce."}]}}`,
		`{"type":"assistant","uuid":"a2","parentUuid":"a1","requestId":"req_block_2","cwd":"/Users/juanv/ergo-workspaces/tools","timestamp":"2026-09-01T10:00:04Z","message":{"id":"msg_01AAA","model":"claude-sonnet-4-6","usage":{"input_tokens":100,"output_tokens":50,"cache_read_input_tokens":1000},"content":[{"type":"text","text":"Reading the file now."}]}}`,
		`{"type":"assistant","uuid":"a3","parentUuid":"a2","requestId":"req_block_3","cwd":"/Users/juanv/ergo-workspaces/tools","timestamp":"2026-09-01T10:00:05Z","message":{"id":"msg_01AAA","model":"claude-sonnet-4-6","stop_reason":"tool_use","usage":{"input_tokens":100,"output_tokens":50,"cache_read_input_tokens":1000},"content":[{"type":"tool_use","id":"toolu_1","name":"Read","input":{"file_path":"/Users/jrv/ergo-workspaces/parce-exploration/README.md"}}]}}`,
		`{"type":"user","uuid":"u2","parentUuid":"a3","timestamp":"2026-09-01T10:00:06Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"Parce README"}]}}`,
		`{"type":"assistant","uuid":"a4","parentUuid":"u2","requestId":"req_block_4","cwd":"/Users/juanv/ergo-workspaces/tools","timestamp":"2026-09-01T10:00:08Z","message":{"id":"msg_01BBB","model":"claude-sonnet-4-6","stop_reason":"end_turn","usage":{"input_tokens":120,"output_tokens":30,"cache_read_input_tokens":1100},"content":[{"type":"text","text":"All set in /Users/jrv/ergo-workspaces/parce-exploration/src/main.py."}]}}`,
	}, "\n") + "\n"

	s, err := Parse(strings.NewReader(jsonl))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if !s.Recovered {
		t.Fatal("expected s.Recovered = true for teleported-from session")
	}
	// Three blocks sharing msg_01AAA must coalesce into 1 action, plus msg_01BBB = 2 actions total (not 4).
	if len(s.Actions) != 2 || s.Totals.Requests != 2 {
		t.Fatalf("got %d actions (Totals.Requests=%d), want 2", len(s.Actions), s.Totals.Requests)
	}
	if s.Totals.Usage.OutputTokens != 80 {
		t.Fatalf("OutputTokens = %d, want 80 (50 + 30 counted once per message.id)", s.Totals.Usage.OutputTokens)
	}
	if s.InferredCwd != "/Users/jrv/ergo-workspaces/parce-exploration" || s.Cwd != "/Users/jrv/ergo-workspaces/parce-exploration" {
		t.Fatalf("Cwd = %q (InferredCwd = %q), want /Users/jrv/ergo-workspaces/parce-exploration", s.Cwd, s.InferredCwd)
	}
	if s.TeleportedIntoCwd != "/Users/juanv/ergo-workspaces/tools" {
		t.Fatalf("TeleportedIntoCwd = %q, want /Users/juanv/ergo-workspaces/tools", s.TeleportedIntoCwd)
	}
	if s.OriginHost != "air" {
		t.Fatalf("OriginHost = %q, want air (from /Users/jrv)", s.OriginHost)
	}
	if got := ProjectSlugForCwd(s.InferredCwd); got != "-Users-jrv-ergo-workspaces-parce-exploration" {
		t.Fatalf("ProjectSlugForCwd = %q", got)
	}
}
