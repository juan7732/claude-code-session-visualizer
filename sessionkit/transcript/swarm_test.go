package transcript

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestDeriveSwarmFromPlanPostsMentionsAndScreenshots(t *testing.T) {
	planRaw, err := json.Marshal(map[string]any{
		"goal": map[string]any{
			"title": "Implement Slices A, B, and C",
			"line":  "Build Antigravity ingestion, CLI, and Swift client parity",
		},
		"tasks": map[string]string{
			"slice-a":  "Build antigravity parser and catalog integration",
			"slice-b":  "Add archive, CLI, and HTTP harness filters",
			"verifier": "Verify client-contract and screenshot UI",
		},
		"threads": []map[string]any{
			{
				"id":    "engine",
				"title": "Go Engine & Archive",
				"goal":  "Parse and index Antigravity sessions",
				"tasks": []string{"slice-a", "slice-b"},
			},
			{
				"id":    "ui",
				"title": "macOS Client Verification",
				"goal":  "Verify all views and capture screenshots",
				"tasks": []string{"verifier"},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	parentJSONL := strings.Join([]string{
		`{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","created_at":"2026-12-05T18:00:00Z","content":"<USER_REQUEST>/swarm Implement the three slices</USER_REQUEST>"}`,
		`{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","created_at":"2026-12-05T18:00:05Z","model":"gemini-4-carbon-medium","tool_calls":[{"id":"tc_title","name":"swarm","args":{"action":"title","title":"Antigravity Parity Swarm"}},{"id":"tc_add_a","name":"swarm","args":{"action":"add","name":"slice-a","model":"carbon","workspace":"share","brief":"Own Slice A parser."}},{"id":"tc_add_b","name":"swarm","args":{"action":"add","name":"slice-b","model":"neon","workspace":"share","brief":"Own Slice B archive."}}]}`,
		`{"step_index":2,"source":"MODEL","type":"GENERIC","created_at":"2026-12-05T18:00:06Z","content":"OK"}`,
		`{"step_index":3,"source":"MODEL","type":"GENERIC","created_at":"2026-12-05T18:00:06Z","content":"OK"}`,
		`{"step_index":4,"source":"MODEL","type":"GENERIC","created_at":"2026-12-05T18:00:06Z","content":"OK"}`,
		`{"step_index":5,"source":"MODEL","type":"PLANNER_RESPONSE","created_at":"2026-12-05T18:03:00Z","model":"gemini-4-carbon-medium","tool_calls":[{"id":"tc_add_v","name":"swarm","args":{"action":"add","name":"verifier","model":"neon","workspace":"inherit","brief":"Verify everything."}}]}`,
		`{"step_index":6,"source":"MODEL","type":"GENERIC","created_at":"2026-12-05T18:03:01Z","content":"OK"}`,
		`{"step_index":7,"source":"MODEL","type":"PLANNER_RESPONSE","created_at":"2026-12-05T18:06:00Z","model":"gemini-4-carbon-medium","tool_calls":[{"id":"tc_post_all","name":"post_message","args":{"text":"@all Wrap up tests and report status."}}]}`,
		`{"step_index":8,"source":"MODEL","type":"GENERIC","created_at":"2026-12-05T18:06:01Z","content":"OK"}`,
		`{"step_index":9,"source":"MODEL","type":"PLANNER_RESPONSE","created_at":"2026-12-05T18:09:00Z","model":"gemini-4-carbon-medium","tool_calls":[{"id":"tc_kill_a","name":"swarm","args":{"action":"kill","name":"slice-a"}}]}`,
		`{"step_index":10,"source":"MODEL","type":"GENERIC","created_at":"2026-12-05T18:09:01Z","content":"OK"}`,
	}, "\n")

	s, err := ParseAntigravity(strings.NewReader(parentJSONL))
	if err != nil {
		t.Fatal(err)
	}
	s.SwarmPlanRaw = planRaw

	parseWorker := func(jsonl string) *Session {
		ws, werr := ParseAntigravity(strings.NewReader(jsonl))
		if werr != nil {
			t.Fatal(werr)
		}
		return ws
	}

	s.AttachSubagent(&Subagent{
		AgentID:   "sub-a",
		ToolUseID: "tc_add_a",
		Meta:      &SubagentMeta{AgentType: "slice-a", Description: "Own Slice A parser."},
		Session: parseWorker(strings.Join([]string{
			`{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","created_at":"2026-12-05T18:00:15Z","content":"<USER_REQUEST>@slice-a Own Slice A parser.</USER_REQUEST>"}`,
			`{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","created_at":"2026-12-05T18:02:00Z","model":"gemini-4-carbon-medium","tool_calls":[{"id":"sub_a_post","name":"post_message","args":{"text":"@slice-b Slice A types landed; ready for archive wiring! @coordinator FYI."}}]}`,
			`{"step_index":2,"source":"MODEL","type":"GENERIC","created_at":"2026-12-05T18:02:01Z","content":"OK"}`,
		}, "\n")),
	})
	s.AttachSubagent(&Subagent{
		AgentID:   "sub-b",
		ToolUseID: "tc_add_b",
		Meta:      &SubagentMeta{AgentType: "slice-b", Description: "Own Slice B archive."},
		Session: parseWorker(strings.Join([]string{
			`{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","created_at":"2026-12-05T18:00:20Z","content":"<USER_REQUEST>@slice-b Own Slice B archive.</USER_REQUEST>"}`,
			`{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","created_at":"2026-12-05T18:05:00Z","model":"gemini-4-neon-high","tool_calls":[{"id":"sub_b_post","name":"post_message","args":{"text":"@verifier Archive routes ready for UI check."}}]}`,
			`{"step_index":2,"source":"MODEL","type":"GENERIC","created_at":"2026-12-05T18:05:01Z","content":"OK"}`,
		}, "\n")),
	})
	s.AttachSubagent(&Subagent{
		AgentID:   "sub-v",
		ToolUseID: "tc_add_v",
		Meta:      &SubagentMeta{AgentType: "verifier", Description: "Verify everything."},
		Session: parseWorker(strings.Join([]string{
			`{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","created_at":"2026-12-05T18:03:10Z","content":"<USER_REQUEST>@verifier Verify everything.</USER_REQUEST>"}`,
			`{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","created_at":"2026-12-05T18:08:00Z","model":"gemini-4-neon-high","tool_calls":[{"id":"sub_v_post","name":"post_message","args":{"text":"@coordinator All checks green.\nScreenshot: /tmp/sessions-home.png | Sessions list with Antigravity badge"}}]}`,
			`{"step_index":2,"source":"MODEL","type":"GENERIC","created_at":"2026-12-05T18:08:01Z","content":"OK"}`,
		}, "\n")),
	})

	rel := s.Relations()
	if rel.Swarm == nil {
		t.Fatal("expected Relations.Swarm to be populated")
	}
	sw := rel.Swarm
	if sw.Title != "Antigravity Parity Swarm" {
		t.Fatalf("title = %q, want Antigravity Parity Swarm", sw.Title)
	}
	if sw.Goal == nil || sw.Goal.Title != "Implement Slices A, B, and C" {
		t.Fatalf("goal = %+v", sw.Goal)
	}
	if len(sw.Threads) != 2 {
		t.Fatalf("threads = %d, want 2", len(sw.Threads))
	}
	if len(sw.Members) != 3 {
		t.Fatalf("members = %d, want 3", len(sw.Members))
	}
	if sw.Members[0].Name != "slice-a" || sw.Members[0].AgentID != "sub-a" || !sw.Members[0].Killed {
		t.Fatalf("member[0] = %+v", sw.Members[0])
	}
	if sw.Members[0].Task != "Build antigravity parser and catalog integration" {
		t.Fatalf("member[0].Task = %q", sw.Members[0].Task)
	}
	if sw.Members[1].Name != "slice-b" || sw.Members[1].AgentID != "sub-b" || sw.Members[1].Posts != 1 {
		t.Fatalf("member[1] = %+v", sw.Members[1])
	}

	var foundPeer, foundBroadcast bool
	for _, e := range sw.Edges {
		if e.From == "slice-a" && e.FromAgentID == "sub-a" && e.To == "slice-b" && e.ToAgentID == "sub-b" {
			foundPeer = true
		}
		if e.From == "coordinator" && e.FromAction == 2 && e.To == "verifier" && e.ToAgentID == "sub-v" {
			foundBroadcast = true
		}
	}
	if !foundPeer {
		t.Fatalf("missing peer edge slice-a -> slice-b in %+v", sw.Edges)
	}
	if !foundBroadcast {
		t.Fatalf("missing @all broadcast edge coordinator -> verifier in %+v", sw.Edges)
	}

	if len(sw.Screenshots) != 1 {
		t.Fatalf("screenshots = %+v, want 1", sw.Screenshots)
	}
	if sw.Screenshots[0].Path != "/tmp/sessions-home.png" || sw.Screenshots[0].Caption != "Sessions list with Antigravity badge" || sw.Screenshots[0].From != "verifier" {
		t.Fatalf("screenshot[0] = %+v", sw.Screenshots[0])
	}
}

func TestDeriveSwarmNilForNonSwarmSession(t *testing.T) {
	s, err := ParseAntigravity(strings.NewReader(`{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","created_at":"2026-12-05T10:00:00Z","content":"<USER_REQUEST>Hello</USER_REQUEST>"}`))
	if err != nil {
		t.Fatal(err)
	}
	rel := s.Relations()
	if rel.Swarm != nil {
		t.Fatalf("expected nil Swarm on plain session, got %+v", rel.Swarm)
	}
}
