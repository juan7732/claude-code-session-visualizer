#!/bin/sh
# Records the /v0 responses the contract tests decode, from the engine in this
# checkout serving the synthetic-basics fixture in a throwaway home.
#
#   Scripts/record-fixtures.sh [output directory]
#
# Default output: Sources/SkitTestSupport/Fixtures. CI records into a temp directory
# and points the tests at it (SKIT_FIXTURES), so the tests always decode what
# the current engine really serves.
set -eu
here=$(cd "$(dirname "$0")/.." && pwd)
repo=$(cd "$here/../.." && pwd)
out=${1:-$here/Sources/SkitTestSupport/Fixtures}
# A throwaway directory. Its path appears in the responses and is rewritten to
# /fixture below, so a recording does not depend on where it was made.
work=$(mktemp -d)
id=aaaaaaaa-0000-0000-0000-000000000001

mkdir -p "$work/home/.claude/projects/-Users-me-work" "$out"
cp -R "$repo/internal/testdata/sessions/synthetic-basics/." "$work/home/.claude/projects/-Users-me-work/"
rm -f "$work/home/.claude/projects/-Users-me-work/expected.json"
# A session Claude Code opened and never used: no prompt, no request. Real homes have several.
printf '%s\n' '{"type":"queue-operation","operation":"enqueue","sessionId":"bbbbbbbb-0000-0000-0000-000000000002","timestamp":"2026-11-08T09:00:00.000Z"}' \
  > "$work/home/.claude/projects/-Users-me-work/bbbbbbbb-0000-0000-0000-000000000002.jsonl"
# A session that reached outside the machine and committed: what the first fixture never does.
out_id=cccccccc-0000-0000-0000-000000000003
cat > "$work/home/.claude/projects/-Users-me-work/$out_id.jsonl" <<'JSONL'
{"type":"user","uuid":"u1","sessionId":"cccccccc-0000-0000-0000-000000000003","cwd":"/Users/me/work","turnOrigin":"human","timestamp":"2026-11-08T11:00:00Z","message":{"role":"user","content":"Read the docs, then commit."}}
{"type":"assistant","uuid":"a1","parentUuid":"u1","requestId":"r1","timestamp":"2026-11-08T11:00:01Z","message":{"model":"claude-fable-5-1","content":[{"type":"tool_use","id":"toolu_w1","name":"WebFetch","input":{"url":"https://docs.example.com/guide","prompt":"what does it say"}},{"type":"tool_use","id":"toolu_w2","name":"mcp__notes__search","input":{"query":"guide"}}],"usage":{"input_tokens":10,"output_tokens":5}}}
{"type":"user","uuid":"r1a","parentUuid":"a1","timestamp":"2026-11-08T11:00:02Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_w1","content":"It says hello."}]}}
{"type":"user","uuid":"r1b","parentUuid":"a1","timestamp":"2026-11-08T11:00:03Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_w2","content":"one note"}]}}
{"type":"assistant","uuid":"a2","parentUuid":"r1b","requestId":"r2","timestamp":"2026-11-08T11:00:04Z","message":{"model":"claude-fable-5-1","content":[{"type":"tool_use","id":"toolu_c1","name":"Bash","input":{"command":"git commit -am 'Add the guide'","description":"Commit the guide"}}],"usage":{"input_tokens":12,"output_tokens":5}}}
{"type":"user","uuid":"r2a","parentUuid":"a2","timestamp":"2026-11-08T11:00:05Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_c1","content":"[main 2b4b1ec] Add the guide\n 1 file changed, 3 insertions(+)"}]}}
{"type":"assistant","uuid":"a3","parentUuid":"r2a","requestId":"r3","timestamp":"2026-11-08T11:00:06Z","message":{"model":"claude-fable-5-1","stop_reason":"end_turn","content":[{"type":"text","text":"Committed as 2b4b1ec."}],"usage":{"input_tokens":14,"output_tokens":6}}}
JSONL
# What Claude Code is extended with: a skill defined for the user and again in a
# project, one from the account, an agent, a hook, a connector, memory files; and
# a session that was offered them and used some, typed and by the model's choice.
home="$work/home"
proj="$home/proj"
prim_id=dddddddd-0000-0000-0000-000000000004
mkdir -p "$home/.claude/skills/deploy" "$home/.claude/skills/tidy" "$home/.claude/skills/synced/bucket/pdf" "$home/.claude/agents" \
  "$proj/.claude/skills/deploy" "$home/.claude/projects/-fixture-proj/memory"
printf -- '---\nname: deploy\ndescription: Ship it, for every project\n---\nSteps.\n' > "$home/.claude/skills/deploy/SKILL.md"
printf -- '---\nname: deploy\ndescription: Ship this project\n---\nSteps.\n' > "$proj/.claude/skills/deploy/SKILL.md"
printf -- '---\ndescription: Tidy up after a change\n---\n' > "$home/.claude/skills/tidy/SKILL.md"
printf -- '---\nname: pdf\ndescription: Read and make PDF files\n---\n' > "$home/.claude/skills/synced/bucket/pdf/SKILL.md"
printf -- '---\nname: reviewer\ndescription: Reviews a change before it is committed\n---\n' > "$home/.claude/agents/reviewer.md"
printf '# Mine\nBe brief.\n' > "$home/.claude/CLAUDE.md"
printf '# Project\nUse just.\n' > "$proj/CLAUDE.md"
printf -- '- [A note](a-note.md)\n' > "$home/.claude/projects/-fixture-proj/memory/MEMORY.md"
printf 'A note.\n' > "$home/.claude/projects/-fixture-proj/memory/a-note.md"
printf '%s\n' '{"hooks":{"PostToolUse":[{"matcher":"Edit|Write","hooks":[{"type":"command","command":"gofmt -l ."}]}]}}' > "$home/.claude/settings.json"
printf '%s\n' '{"mcpServers":{"notes":{"command":"/usr/local/bin/notes-mcp","args":["--token","never-recorded"]}},"claudeAiMcpEverConnected":["claude.ai Gmail"],"skillUsage":{"deploy":{"usageCount":5,"lastUsedAt":1794000000000},"old-skill":{"usageCount":2,"lastUsedAt":1780000000000}}}' > "$home/.claude.json"
cat > "$home/.claude/projects/-Users-me-work/$prim_id.jsonl" <<JSONL
{"type":"attachment","uuid":"at1","sessionId":"$prim_id","cwd":"$proj","timestamp":"2026-11-09T09:00:00Z","attachment":{"type":"skill_listing","names":["deploy","tidy","anthropic-skills:pdf","init"],"isInitial":true}}
{"type":"attachment","uuid":"at2","parentUuid":"at1","timestamp":"2026-11-09T09:00:00Z","attachment":{"type":"agent_listing_delta","addedTypes":["Explore","reviewer"],"builtInTypes":["Explore"],"isInitial":true}}
{"type":"attachment","uuid":"at3","parentUuid":"at2","timestamp":"2026-11-09T09:00:00Z","attachment":{"type":"deferred_tools_delta","addedNames":["mcp__notes__search","mcp__claude_ai_Gmail__send"],"surfacedNames":[]}}
{"type":"attachment","uuid":"at4","parentUuid":"at3","timestamp":"2026-11-09T09:00:00Z","attachment":{"type":"instructions","files":[{"path":"$home/.claude/CLAUDE.md","type":"User","content":"x"},{"path":"$proj/CLAUDE.md","type":"Project","content":"x"},{"path":"$home/.claude/projects/-fixture-proj/memory/MEMORY.md","type":"AutoMem","content":"x"}]}}
{"type":"user","uuid":"u1","parentUuid":"at4","sessionId":"$prim_id","cwd":"$proj","turnOrigin":"human","timestamp":"2026-11-09T09:00:01Z","message":{"role":"user","content":"<command-message>deploy</command-message>\n<command-name>/deploy</command-name>\n<command-args>staging</command-args>"}}
{"type":"user","uuid":"u1m","parentUuid":"u1","isMeta":true,"timestamp":"2026-11-09T09:00:01.1Z","message":{"role":"user","content":[{"type":"text","text":"Base directory for this skill: $home/.claude/skills/deploy\n\nSteps."}]}}
{"type":"assistant","uuid":"a1","parentUuid":"u1m","requestId":"r1","timestamp":"2026-11-09T09:00:03Z","message":{"model":"claude-fable-5-1","content":[{"type":"tool_use","id":"toolu_p1","name":"mcp__notes__search","input":{"query":"staging"}},{"type":"tool_use","id":"toolu_p2","name":"Agent","input":{"subagent_type":"Explore","description":"Find the deploy script","prompt":"Where is it?"}}],"usage":{"input_tokens":10,"output_tokens":5}}}
{"type":"user","uuid":"r1a","parentUuid":"a1","timestamp":"2026-11-09T09:00:05Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_p1","is_error":true,"content":"not connected"}]}}
{"type":"user","uuid":"r1b","parentUuid":"r1a","timestamp":"2026-11-09T09:00:33Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_p2","content":"scripts/deploy.sh"}]}}
{"type":"assistant","uuid":"a2","parentUuid":"r1b","requestId":"r2","timestamp":"2026-11-09T09:00:35Z","message":{"model":"claude-fable-5-1","content":[{"type":"tool_use","id":"toolu_p3","name":"Skill","input":{"skill":"deploy"}},{"type":"tool_use","id":"toolu_p4","name":"Read","input":{"file_path":"$home/.claude/projects/-fixture-proj/memory/a-note.md"}}],"usage":{"input_tokens":12,"output_tokens":5}}}
{"type":"user","uuid":"r2a","parentUuid":"a2","timestamp":"2026-11-09T09:00:36Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_p3","content":"Launching skill: deploy"}]}}
{"type":"user","uuid":"r2m","parentUuid":"r2a","isMeta":true,"sourceToolUseID":"toolu_p3","timestamp":"2026-11-09T09:00:36.1Z","message":{"role":"user","content":[{"type":"text","text":"Base directory for this skill: $home/.claude/skills/deploy\n\nSteps."}]}}
{"type":"user","uuid":"r2b","parentUuid":"r2m","timestamp":"2026-11-09T09:00:37Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_p4","content":"A note."}]}}
{"type":"attachment","uuid":"at5","parentUuid":"r2b","timestamp":"2026-11-09T09:00:37.5Z","attachment":{"type":"hook_additional_context","hookName":"PostToolUse:Edit","hookEvent":"PostToolUse","content":["ok"]}}
{"type":"assistant","uuid":"a3","parentUuid":"r2b","requestId":"r3","timestamp":"2026-11-09T09:00:40Z","message":{"model":"claude-fable-5-1","stop_reason":"end_turn","content":[{"type":"text","text":"Deployed to staging."}],"usage":{"input_tokens":14,"output_tokens":6,"cache_read_input_tokens":900,"cache_creation_input_tokens":86,"cache_creation":{"ephemeral_1h_input_tokens":86,"ephemeral_5m_input_tokens":0}}}}
{"type":"user","uuid":"u2","parentUuid":"a3","timestamp":"2026-11-10T08:00:00Z","message":{"role":"user","content":"<command-name>/compact</command-name>\n<command-message>compact</command-message>"}}
{"type":"ai-title","aiTitle":"Deploy to staging","sessionId":"$prim_id"}
JSONL

# A synthetic Antigravity conversation (all 5 record types, parallel tool calls, spilled step output,
# CHECKPOINT compaction with usage, update_focus, child subagent, annotations.pbtxt, and summaries DB)
# sharing the same /Users/me/work workspace as Claude Code.
ag_id=eeeeeeee-0000-0000-0000-000000000005
ag_sub_id=ffffffff-0000-0000-0000-000000000006
ag_proj_id=11111111-2222-3333-4444-555555555555
ag_dir="$home/.gemini/antigravity"
mkdir -p "$ag_dir/brain/$ag_id/.system_generated/logs" \
  "$ag_dir/brain/$ag_id/.system_generated/steps/4" \
  "$ag_dir/brain/$ag_sub_id/.system_generated/logs" \
  "$ag_dir/annotations" \
  "$home/.gemini/config/projects" \
  "$work/Antigravity.app"
printf '%s\n' '{"id":"11111111-2222-3333-4444-555555555555","name":"work","projectResources":{"resources":[{"folderUri":"file:///Users/me/work"}]}}' \
  > "$home/.gemini/config/projects/$ag_proj_id.json"
printf 'title: "Unified Antigravity fixture"\n' > "$ag_dir/annotations/$ag_id.pbtxt"
printf '# Unified Plan\n' > "$ag_dir/brain/$ag_id/plan.md"
printf 'spilled full output line 1\nspilled full output line 2\n' > "$ag_dir/brain/$ag_id/.system_generated/steps/4/output.txt"
cat > "$ag_dir/brain/$ag_id/.system_generated/logs/transcript_full.jsonl" <<JSONL
{"step_index":1,"type":"USER_INPUT","created_at":"2026-11-10T11:50:00Z","content":"<ADDITIONAL_METADATA>\nOS: mac\n</ADDITIONAL_METADATA>\n<USER_REQUEST>\nBuild unified archive support and verify tests.\n</USER_REQUEST>","media":[{"mime_type":"image/png"}]}
{"step_index":2,"type":"PLANNER_RESPONSE","created_at":"2026-11-10T11:50:02Z","model":"gemini-4-carbon-medium","thinking":"Let us run tests and spawn explorer.","content":"Starting unified verification.","tool_calls":[{"name":"run_command","args":{"CommandLine":"go test ./...","WaitMsBeforeAsync":5000}},{"name":"invoke_subagent","args":{"TypeName":"explorer","Role":"Inspect schema"}}],"input_tokens":2000,"cache_read_tokens":18000,"output_tokens":300,"thinking_tokens":80,"stop_reason":"STOP_REASON_TOOL_CALLS"}
{"step_index":3,"type":"GENERIC","created_at":"2026-11-10T11:50:05Z","content":"Created At: 2026-11-10T11:50:02Z\nCompleted At: 2026-11-10T11:50:05Z\nThe tool's output was truncated due to being too long. You can find the full output in a file at file://$ag_dir/brain/$ag_id/.system_generated/steps/4/output.txt."}
{"step_index":4,"type":"GENERIC","created_at":"2026-11-10T11:50:12Z","content":"Created At: 2026-11-10T11:50:02Z\nCompleted At: 2026-11-10T11:50:12Z\nSpawned subagent conversation://$ag_sub_id — schema verified."}
{"step_index":5,"type":"PLANNER_RESPONSE","created_at":"2026-11-10T11:50:15Z","model":"gemini-4-carbon-medium","content":"Initial verification complete.","input_tokens":500,"cache_read_tokens":19000,"output_tokens":80,"stop_reason":"STOP_REASON_STOP_PATTERN"}
{"step_index":6,"type":"CHECKPOINT","created_at":"2026-11-10T11:51:00Z","model":"gemini-4-carbon-medium","content":"## Summary\nVerified tests and subagent schema.","input_tokens":1200,"cache_read_tokens":8000,"output_tokens":250,"stop_reason":"STOP_REASON_STOP_PATTERN"}
{"step_index":7,"type":"SYSTEM_MESSAGE","created_at":"2026-11-10T11:52:00Z","content":"Background check finished."}
{"step_index":8,"type":"PLANNER_RESPONSE","created_at":"2026-11-10T11:52:04Z","model":"gemini-4-carbon-medium","thinking":"Write plan artifact.","content":"Writing plan artifact.","tool_calls":[{"name":"update_focus","args":{"focus":"Verifying unified session archive"}},{"name":"write_file","args":{"Path":"$ag_dir/brain/$ag_id/plan.md","Content":"# Unified Plan\n","ArtifactMetadata":{"Summary":"Unified verification plan","UserFacing":true,"RequestFeedback":false}}}],"input_tokens":1000,"cache_read_tokens":4000,"output_tokens":150,"stop_reason":"STOP_REASON_TOOL_CALLS"}
{"step_index":9,"type":"GENERIC","created_at":"2026-11-10T11:52:04.5Z","content":"Created At: 2026-11-10T11:52:04Z\nCompleted At: 2026-11-10T11:52:04.5Z\nOK"}
{"step_index":10,"type":"GENERIC","created_at":"2026-11-10T11:52:05Z","content":"Created At: 2026-11-10T11:52:04Z\nCompleted At: 2026-11-10T11:52:05Z\nWrote plan.md"}
JSONL
cat > "$ag_dir/brain/$ag_sub_id/.system_generated/logs/transcript_full.jsonl" <<'JSONL'
{"step_index":1,"type":"USER_INPUT","created_at":"2026-11-10T11:50:03Z","content":"<USER_REQUEST>\nInspect schema.\n</USER_REQUEST>"}
{"step_index":2,"type":"PLANNER_RESPONSE","created_at":"2026-11-10T11:50:06Z","model":"gemini-4-neon-high","content":"Reading schema file.","tool_calls":[{"name":"read_file","args":{"Path":"/Users/me/work/schema.sql"}}],"input_tokens":500,"cache_read_tokens":1500,"output_tokens":90,"stop_reason":"STOP_REASON_TOOL_CALLS"}
{"step_index":3,"type":"GENERIC","created_at":"2026-11-10T11:50:07Z","content":"Created At: 2026-11-10T11:50:06Z\nCompleted At: 2026-11-10T11:50:07Z\nCREATE TABLE items(id INT);"}
{"step_index":4,"type":"PLANNER_RESPONSE","created_at":"2026-11-10T11:50:11Z","model":"gemini-4-neon-high","content":"Schema verified.","input_tokens":600,"cache_read_tokens":1800,"output_tokens":60,"stop_reason":"STOP_REASON_STOP_PATTERN"}
JSONL
python3 - "$ag_dir/conversation_summaries.db" "$ag_id" "$ag_sub_id" "$ag_proj_id" <<'PY'
import sqlite3, sys
db, ag_id, sub_id, proj_id = sys.argv[1:5]
con = sqlite3.connect(db)
con.execute("""
CREATE TABLE conversation_summaries (
    conversation_id TEXT PRIMARY KEY,
    title TEXT,
    step_count INTEGER,
    created_at TEXT,
    updated_at TEXT,
    status TEXT,
    not_fully_idle INTEGER,
    workspace_uris TEXT,
    project_id TEXT,
    agent_name TEXT,
    parent_conversation_id TEXT,
    nesting_depth INTEGER,
    battle_id TEXT,
    winning_conversation_id TEXT
)
""")
con.execute("INSERT INTO conversation_summaries VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)",
    (ag_id, "Auto summary overridden by pbtxt", 9, "2026-11-10T11:50:00Z", "2026-11-10T11:52:05Z",
     "CASCADE_RUN_STATUS_RUNNING", 1, '["file:///Users/me/work"]', proj_id, "", "", 0, "", ""))
con.execute("INSERT INTO conversation_summaries VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)",
    (sub_id, "Explorer subagent", 4, "2026-11-10T11:50:03Z", "2026-11-10T11:50:11Z",
     "CASCADE_RUN_STATUS_IDLE", 0, '["file:///Users/me/work"]', proj_id, "explorer", ag_id, 1, "", ""))
con.commit()
con.close()
PY

(cd "$repo" && CGO_ENABLED=0 go build -ldflags "-X main.version=fixture" -o "$work/skit" ./cmd/skit)

export HOME="$work/home"
# Times in the Markdown export are local: record them the same everywhere.
export TZ=UTC
export SKIT_ORIGIN=fixture-mac
export ANTIGRAVITY_APP_PATH="$work/Antigravity.app"
unset SKIT_HOME CLAUDE_CONFIG_DIR ANTIGRAVITY_APP_DATA_DIR GEMINI_CONFIG_DIR
sock="$work/s.sock"
# The server asks ps and lsof where a running session's process lives. It finds stand-ins first,
# so a recording says the same wherever it is made (they are written further down).
mkdir -p "$work/bin"
PATH="$work/bin:$PATH" "$work/skit" serve --socket "$sock" --no-watch --quiet 2>"$work/serve.log" &
pid=$!
trap 'kill $pid 2>/dev/null; rm -rf "$work"' EXIT
for _ in 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 19 20; do [ -S "$sock" ] && break; sleep 0.1; done
[ -S "$sock" ] || { cat "$work/serve.log" >&2; exit 1; }

get() { curl -sS --fail-with-body --unix-socket "$sock" "http://skit$1" -o "$out/$2"; }
send() { curl -sS --fail-with-body --unix-socket "$sock" -X "$1" -d "$3" "http://skit$2" -o "$out/$4"; }

get /v0 routes.json
get /v0/status status.json
get /v0/sessions sessions.json
get /v0/overview overview.json
get /v0/claude claude.json
get "/v0/sessions/$id/stats" stats.json
get "/v0/sessions/$id" document.json
get "/v0/sessions/$id/actions/3" action.json
get "/v0/sessions/$id/actions/0?agent=a1b2c3d4e5f607182" subagent-action.json
get "/v0/sessions/$id/relations" relations.json
get "/v0/sessions/$out_id/relations" relations-outside.json
get "/v0/sessions/$id/time?top=3" time.json
get "/v0/sessions/$id/images" images.json
get "/v0/sessions/$id/attachments" attachments.json
get "/v0/sessions/$id/compactions/0" compaction.json
get "/v0/sessions/$id/export?turn=0" export-turn.md
get "/v0/sessions/$id/annotations" annotation-empty.json
send PATCH "/v0/sessions/$id/annotations" '{"pinned":true,"add_tags":["keep"],"notes":{"session":"a note","tool:toolu_01AbC":"on a tool call"}}' annotation.json
get /v0/annotations annotations.json
send POST /v0/archive "{\"ids\":[\"$id\"]}" archive.json
get "/v0/search?q=Bash&session=$id&limit=50" search.json
get "/v0/search?q=y.go&kind=file&session=$id&limit=50" search-files.json
get "/v0/file?path=/xxx/y.go&session=$id" file.json
get "/v0/sessions/$ag_id/file?path=$ag_dir/brain/$ag_id/plan.md" session-file.json
get "/v0/search?q=xxxx&kind=prompt&limit=50" search-prompts.json
curl -sS --fail-with-body --unix-socket "$sock" -X POST -d "{\"ids\":[\"$prim_id\"]}" "http://skit/v0/archive" -o /dev/null
get /v0/primitives primitives.json
# Two running processes, as Claude Code records them: this server stands in for one that waits
# for a permission, this script for one that is at work. The other sessions are closed.
mkdir -p "$home/.claude/sessions"
printf '{"pid":%s,"sessionId":"%s","cwd":"/Users/me/work","name":"work-1","status":"waiting","waitingFor":"approve Bash","entrypoint":"claude-vscode","kind":"interactive","startedAt":1794300000000,"updatedAt":1794300060000,"statusUpdatedAt":1794300060000}\n' "$pid" "$out_id" > "$home/.claude/sessions/$pid.json"
printf '{"pid":%s,"sessionId":"%s","cwd":"%s","name":"proj-2","status":"busy","entrypoint":"cli","kind":"interactive","startedAt":1794300000000,"updatedAt":1794300090000,"statusUpdatedAt":1794300090000}\n' "$$" "$prim_id" "$proj" > "$home/.claude/sessions/$$.json"
# Where they run: the first is the extension's, a child of the editor process that listens on the
# port of a window's lock file; the second descends from a terminal.
mkdir -p "$home/.claude/ide"
printf '{"pid":%s,"workspaceFolders":["%s"],"ideName":"Visual Studio Code","authToken":"never-recorded"}\n' "$pid" "$proj" > "$home/.claude/ide/4455.lock"
cat > "$work/bin/ps" <<SH
#!/bin/sh
case "\$*" in
  *"comm="*"-p $pid") echo "900 /Users/me/.vscode/extensions/anthropic.claude-code/resources/native-binary/claude" ;;
  *"comm="*"-p 900") echo "1 /Applications/Visual Studio Code.app/Contents/Frameworks/Code Helper (Plugin).app/Contents/MacOS/Code Helper (Plugin)" ;;
  *"comm="*"-p $$") echo "901 /usr/local/bin/claude" ;;
  *"comm="*"-p 901") echo "902 /bin/zsh" ;;
  *"comm="*"-p 902") echo "1 /System/Applications/Utilities/Terminal.app/Contents/MacOS/Terminal" ;;
  *"command="*) echo "claude" ;;
  *) exit 1 ;;
esac
SH
cat > "$work/bin/lsof" <<SH
#!/bin/sh
case "\$*" in *"-p 900"*) printf 'p900\\nn127.0.0.1:4455\\n' ;; *) exit 1 ;; esac
SH
chmod +x "$work/bin/ps" "$work/bin/lsof"
mkdir -p "$ag_dir/daemon"
printf '{"pid":%s,"httpPort":55123,"lsVersion":"1.22.4","csrfToken":"never-recorded"}\n' "$pid" > "$ag_dir/daemon/hub_55123.json"
get "/v0/now?minutes=600" now.json
get /v0/antigravity antigravity.json
rm -rf "$home/.claude/sessions" "$home/.claude/ide" "$ag_dir/daemon"
get "/v0/primitives?kind=skill&name=deploy" primitive.json
get "/v0/sessions/$ag_id" document-antigravity.json
get "/v0/sessions/$ag_id/actions/0" action-antigravity.json
get "/v0/sessions/$ag_id/relations" relations-antigravity.json
send POST /v0/archive "{\"ids\":[\"$ag_id\"]}" archive-antigravity.json
get /v0/artifacts artifacts.json
get /v0/sync sync.json
get "/v0/sessions/$ag_id/artifacts" session-artifacts.json
get "/v0/sessions/$ag_id/artifacts/plan.md" artifact-plan.json
get "/v0/search?q=unified&harness=antigravity&limit=50" search-antigravity.json
curl -sS --unix-socket "$sock" "http://skit/v0/sessions/nope/stats" -o "$out/error.json"
"$work/skit" service status --json > "$out/service-status.json"

# What changes from run to run: the throwaway directory, a timestamp, the uptime.
python3 - "$out" "$work" <<'PY'
import json, sys, pathlib
out = pathlib.Path(sys.argv[1])
for p in list(out.glob("*.json")) + list(out.glob("*.md")):
    txt = p.read_text()
    txt = txt.replace("/private" + sys.argv[2] + "/Antigravity.app", "/Applications/Antigravity.app")
    txt = txt.replace(sys.argv[2] + "/Antigravity.app", "/Applications/Antigravity.app")
    txt = txt.replace("/private" + sys.argv[2], "/fixture").replace(sys.argv[2], "/fixture")
    p.write_text(txt)
for name in ("annotation.json", "annotations.json"):
    p = out / name
    doc = json.loads(p.read_text())
    for a in ([doc] if "pinned" in doc else doc.values()):
        a["updated_at"] = "2026-11-10T12:00:00.123456789Z"
    p.write_text(json.dumps(doc, indent=2) + "\n")
# The files this script made a moment ago carry the moment in their "modified".
def pin(v):
    if isinstance(v, dict):
        return {k: ("2026-11-10T12:00:00Z" if k in ("modified", "updated_at") and isinstance(x, str) else pin(x)) for k, x in v.items()}
    return [pin(x) for x in v] if isinstance(v, list) else v
for name in ("claude.json", "antigravity.json", "primitives.json", "primitive.json", "artifacts.json", "session-artifacts.json", "artifact-plan.json"):
    p = out / name
    p.write_text(json.dumps(pin(json.loads(p.read_text())), indent=2) + "\n")
p = out / "antigravity.json"
doc = json.loads(p.read_text())
for i, d in enumerate(doc.get("daemons", [])):
    d["pid"] = 5200 + i
p.write_text(json.dumps(doc, indent=2) + "\n")
# "Now" is told from the clock, the files' times and two process ids: pin them.
p = out / "now.json"
doc = json.loads(p.read_text())
doc["at"] = "2026-11-10T12:00:00Z"
pids = {}
for s in doc["sessions"]:
    if "pid" in s: s["pid"] = pids.setdefault(s["pid"], 4242 + len(pids))
    if not s.get("cache") and not s.get("running"): s["last_at"] = s["since"] = "2026-11-10T11:59:00Z"  # a transcript with no record: the file's own time
doc["sessions"].sort(key=lambda s: (s["last_at"], s["id"]), reverse=True)
p.write_text(json.dumps(doc, indent=2) + "\n")
p = out / "status.json"
doc = json.loads(p.read_text()); doc["uptime"] = "0s"; doc["live"] = [{"pid": 4242, "session_id": "aaaaaaaa-0000-0000-0000-000000000001", "cwd": "/Users/me/work", "name": "work-1", "status": "busy", "version": "2.1.319"}]
p.write_text(json.dumps(doc, indent=2) + "\n")
PY
echo "recorded $(ls "$out" | wc -l | tr -d ' ') responses into $out"
