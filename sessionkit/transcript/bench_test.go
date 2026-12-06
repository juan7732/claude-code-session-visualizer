package transcript

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

func makeSyntheticClaudeJSONL(turns int) []byte {
	var b bytes.Buffer
	prev := ""
	for t := 0; t < turns; t++ {
		uID := fmt.Sprintf("u_%d", t)
		parentJSON := "null"
		if prev != "" {
			parentJSON = fmt.Sprintf("%q", prev)
		}
		fmt.Fprintf(&b, `{"type":"user","uuid":%q,"parentUuid":%s,"sessionId":"aaaaaaaa-0000-0000-0000-000000000099","cwd":"/Users/me/work","turnOrigin":"human","timestamp":"2026-11-10T10:%02d:00Z","message":{"role":"user","content":"Inspect module %d and update tests."}}`+"\n",
			uID, parentJSON, t%60, t)

		a1 := fmt.Sprintf("a_%d_1", t)
		r1 := fmt.Sprintf("r_%d_1", t)
		tool1 := fmt.Sprintf("toolu_%d_1", t)
		fmt.Fprintf(&b, `{"type":"assistant","uuid":%q,"parentUuid":%q,"requestId":"req_%d_1","timestamp":"2026-11-10T10:%02d:01Z","message":{"model":"claude-fable-5-1","content":[{"type":"thinking","thinking":"Checking files for module %d."},{"type":"tool_use","id":%q,"name":"Read","input":{"file_path":"/Users/me/work/pkg/mod_%d.go"}}],"usage":{"input_tokens":800,"output_tokens":90,"cache_read_input_tokens":12000}}}`+"\n",
			a1, uID, t, t%60, t, tool1, t)
		bigRead := strings.Repeat("package pkg\nfunc Helper() int { return 42 }\n", 80)
		fmt.Fprintf(&b, `{"type":"user","uuid":%q,"parentUuid":%q,"timestamp":"2026-11-10T10:%02d:02Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":%q,"content":%q}]}}`+"\n",
			r1, a1, t%60, tool1, bigRead)

		a2 := fmt.Sprintf("a_%d_2", t)
		r2 := fmt.Sprintf("r_%d_2", t)
		tool2 := fmt.Sprintf("toolu_%d_2", t)
		fmt.Fprintf(&b, `{"type":"assistant","uuid":%q,"parentUuid":%q,"requestId":"req_%d_2","timestamp":"2026-11-10T10:%02d:03Z","message":{"model":"claude-fable-5-1","content":[{"type":"tool_use","id":%q,"name":"Bash","input":{"command":"go test ./pkg/...","description":"Run package tests"}}],"usage":{"input_tokens":900,"output_tokens":60,"cache_read_input_tokens":13000}}}`+"\n",
			a2, r1, t, t%60, tool2)
		fmt.Fprintf(&b, `{"type":"user","uuid":%q,"parentUuid":%q,"timestamp":"2026-11-10T10:%02d:04Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":%q,"content":"ok  \texample.com/pkg\t0.142s"}]}}`+"\n",
			r2, a2, t%60, tool2)

		a3 := fmt.Sprintf("a_%d_3", t)
		fmt.Fprintf(&b, `{"type":"assistant","uuid":%q,"parentUuid":%q,"requestId":"req_%d_3","timestamp":"2026-11-10T10:%02d:05Z","message":{"model":"claude-fable-5-1","stop_reason":"end_turn","content":[{"type":"text","text":"Module %d verified."}],"usage":{"input_tokens":950,"output_tokens":40,"cache_read_input_tokens":13500}}}`+"\n",
			a3, r2, t, t%60, t)
		prev = a3
	}
	return b.Bytes()
}

func makeSyntheticAntigravityJSONL(turns int) []byte {
	var b bytes.Buffer
	step := 1
	bigRead := strings.Repeat("1: package pkg\n2: func Helper() int { return 42 }\n", 80)
	for t := 0; t < turns; t++ {
		fmt.Fprintf(&b, `{"step_index":%d,"type":"USER_INPUT","created_at":"2026-11-10T11:%02d:00Z","content":"<ADDITIONAL_METADATA>\nOS: mac\n</ADDITIONAL_METADATA>\n<USER_REQUEST>\nVerify step %d and update files.\n</USER_REQUEST>"}`+"\n",
			step, t%60, t)
		step++
		fmt.Fprintf(&b, `{"step_index":%d,"type":"PLANNER_RESPONSE","created_at":"2026-11-10T11:%02d:01Z","model":"gemini-4-carbon-medium","thinking":"Inspecting module %d.","content":"Reading file.","tool_calls":[{"name":"read_file","args":{"Path":"/Users/me/work/pkg/mod_%d.go"}},{"name":"run_command","args":{"CommandLine":"go test ./pkg/...","WaitMsBeforeAsync":5000}}],"input_tokens":1500,"cache_read_tokens":18000,"output_tokens":140,"stop_reason":"STOP_REASON_TOOL_CALLS"}`+"\n",
			step, t%60, t, t)
		step++
		fmt.Fprintf(&b, `{"step_index":%d,"type":"GENERIC","created_at":"2026-11-10T11:%02d:02Z","content":%q}`+"\n",
			step, t%60, "Created At: 2026-11-10T11:00:01Z\nCompleted At: 2026-11-10T11:00:02Z\n"+bigRead)
		step++
		fmt.Fprintf(&b, `{"step_index":%d,"type":"GENERIC","created_at":"2026-11-10T11:%02d:03Z","content":"Created At: 2026-11-10T11:00:01Z\nCompleted At: 2026-11-10T11:00:03Z\nok  \texample.com/pkg\t0.112s"}`+"\n",
			step, t%60)
		step++
		fmt.Fprintf(&b, `{"step_index":%d,"type":"PLANNER_RESPONSE","created_at":"2026-11-10T11:%02d:04Z","model":"gemini-4-carbon-medium","content":"Verified step %d.","input_tokens":1600,"cache_read_tokens":18500,"output_tokens":50,"stop_reason":"STOP_REASON_STOP_PATTERN"}`+"\n",
			step, t%60, t)
		step++
	}
	return b.Bytes()
}

func BenchmarkParseClaude(b *testing.B) {
	data := makeSyntheticClaudeJSONL(200)
	b.SetBytes(int64(len(data)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := Parse(bytes.NewReader(data)); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkParseAntigravity(b *testing.B) {
	data := makeSyntheticAntigravityJSONL(200)
	b.SetBytes(int64(len(data)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := ParseAntigravity(bytes.NewReader(data)); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkRelations(b *testing.B) {
	data := makeSyntheticClaudeJSONL(200)
	sess, err := Parse(bytes.NewReader(data))
	if err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = sess.Relations()
	}
}
