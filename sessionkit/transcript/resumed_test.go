package transcript_test

import (
	"strings"
	"testing"

	"github.com/juan7732/claude-code-session-visualizer/sessionkit/stats"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/transcript"
)

func TestResumedSessionInfersMissingTurnsFixesIdleTimeAndExtractsLineage(t *testing.T) {
	// Simulates a 5-day resumed session:
	// - Day 1 (Nov 1 10:00): copied from parent-001, 2 actions ending in tool_use (interrupted), prompt u0 missing.
	// - Day 3 (Nov 3 14:00): 52 hours later, prompt u_day3 missing, 1 action ending in end_turn.
	// - Day 5 (Nov 5 09:00): 43 hours later, prompt u_day5 missing, 1 action ending in end_turn.
	// - Day 5 (Nov 5 10:00): 1 hour later, explicit human prompt u_live in child-002.
	jsonl := strings.Join([]string{
		`{"type":"assistant","uuid":"a1","parentUuid":"u0_missing","requestId":"r1","sessionId":"parent-001","timestamp":"2026-11-01T10:00:02Z","message":{"model":"claude-fable-5-1","role":"assistant","stop_reason":"tool_use","content":[{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"ls"}}],"usage":{"input_tokens":100,"output_tokens":20}}}`,
		`{"type":"user","uuid":"tr1","parentUuid":"a1","sessionId":"parent-001","timestamp":"2026-11-01T10:00:04Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":"ok"}]}}`,
		`{"type":"assistant","uuid":"a2","parentUuid":"tr1","requestId":"r2","sessionId":"parent-001","timestamp":"2026-11-01T10:00:07Z","message":{"model":"claude-fable-5-1","role":"assistant","stop_reason":"tool_use","content":[{"type":"tool_use","id":"t2","name":"Bash","input":{"command":"pwd"}}],"usage":{"input_tokens":120,"output_tokens":15}}}`,
		`{"type":"user","uuid":"tr2","parentUuid":"a2","sessionId":"parent-001","timestamp":"2026-11-01T10:00:08Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t2","content":"/work"}]}}`,
		// 52 hours later, after a tool result (previously lumped into Turn 0 and counted as 52h of model time!):
		`{"type":"assistant","uuid":"a3","parentUuid":"u_day3_missing","requestId":"r3","sessionId":"parent-001","timestamp":"2026-11-03T14:00:05Z","message":{"model":"claude-fable-5-1","role":"assistant","stop_reason":"end_turn","content":[{"type":"text","text":"Day 3 answer."}],"usage":{"input_tokens":150,"output_tokens":30}}}`,
		// 43 hours later, another pre-resume turn:
		`{"type":"assistant","uuid":"a4","parentUuid":"u_day5_missing","requestId":"r4","sessionId":"parent-001","timestamp":"2026-11-05T09:00:03Z","message":{"model":"claude-fable-5-1","role":"assistant","stop_reason":"end_turn","content":[{"type":"text","text":"Day 5 morning answer."}],"usage":{"input_tokens":180,"output_tokens":25}}}`,
		// First explicit prompt in child-002:
		`{"type":"user","uuid":"u_live","parentUuid":"a4","turnOrigin":"human","sessionId":"child-002","timestamp":"2026-11-05T10:00:00Z","message":{"role":"user","content":"Now continue from here."}}`,
		`{"type":"assistant","uuid":"a5","parentUuid":"u_live","requestId":"r5","sessionId":"child-002","timestamp":"2026-11-05T10:00:04Z","message":{"model":"claude-fable-5-1","role":"assistant","stop_reason":"end_turn","content":[{"type":"text","text":"All done."}],"usage":{"input_tokens":200,"output_tokens":40}}}`,
	}, "\n")

	s, err := transcript.Parse(strings.NewReader(jsonl))
	if err != nil {
		t.Fatal(err)
	}
	if s.ID != "child-002" || s.ParentSessionID != "parent-001" {
		t.Fatalf("ID=%q ParentSessionID=%q, want child-002 / parent-001", s.ID, s.ParentSessionID)
	}
	if len(s.Turns) != 4 || s.Totals.InferredTurns != 3 || s.Totals.Turns != 1 {
		t.Fatalf("Turns=%d (inferred=%d, human=%d), want 4 (3 inferred, 1 human)", len(s.Turns), s.Totals.InferredTurns, s.Totals.Turns)
	}
	for i := 0; i < 3; i++ {
		if !s.Turns[i].Inferred {
			t.Fatalf("turn %d should be marked Inferred", i)
		}
	}
	if s.Turns[3].Inferred || s.Turns[3].Origin != "human" {
		t.Fatalf("turn 3 = %+v, want non-inferred human turn", s.Turns[3])
	}

	rel := s.Relations()
	tm := stats.TimeOf(s, rel, 10)
	// Active time across all 4 turns is ~10 seconds (6s + 0s + 0s + 4s), NOT 4 days!
	if tm.InTurns.Seconds > 30 {
		t.Fatalf("InTurns.Seconds = %.1f, expected < 30s (multi-day idle gaps must not inflate model time)", tm.InTurns.Seconds)
	}
	if tm.ForBackground != 0 {
		t.Fatalf("ForBackground = %.1f, want 0 (waits before inferred resumed turns belong to waiting_for_you)", tm.ForBackground)
	}
	if tm.ForYou < 90*3600 {
		t.Fatalf("ForYou = %.1f, expected > 90h of human idle time", tm.ForYou)
	}
}
