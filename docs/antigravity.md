# Antigravity sessions and Gemini transcripts

Observed on Antigravity 2.0 (`hub-2.38.0`, macOS) across three local conversations (1,151 steps;
`gemini-4-carbon-medium` and `gemini-4-neon-high`) and checked against Antigravity's built-in `conversations` and
`agy-customizations` documentation.

## Where data lives on disk

```text
~/.gemini/
  config/
    config.json                                  plugins, sidecars, userSettings
    mcp_config.json                              global MCP server definitions
    plugins/<name>/                              installed plugins (plugin.json, skills, MCP)
    projects/<project-uuid>.json                 project registry: id, name, projectResources.resources[].folderUri
  antigravity/                                   or $ANTIGRAVITY_APP_DATA_DIR
    conversation_summaries.db                    SQLite index of all conversations + FTS5 + live run status
    conversations/<conv-uuid>.db (+ -wal/-shm)   internal trajectory/step store (protobuf blobs; not needed by skit)
    annotations/<conv-uuid>.pbtxt                title and last_user_view_time (text protobuf)
    daemon/hub_<port>.json                       live language-server discovery: pid, httpPort, httpsPort, lsVersion, csrfToken
    presence/<conv-uuid>.lock                    lock file per conversation
    brain/<conv-uuid>/                           plain-text artifacts and logs per conversation:
      *.md, *.png, scratch/, .user_uploaded/     user-facing artifacts and scratchpad files
      .system_generated/
        logs/transcript_full.jsonl               complete, untruncated step log (one JSON object per step)
        logs/transcript.jsonl                    compact step log (marks truncated_fields)
        logs/chunks/                             ~100 KB rotating chunk files for both logs
        steps/<step_index>/output.txt            spilled large tool outputs
        tasks/task-<step_index>.log              background command logs
~/.gemini/antigravity-cli/
  settings.json                                  Antigravity CLI (agy) settings
```

**Implication for `skit`:** the engine never needs to decode the protobuf blobs in `conversations/<conv-uuid>.db` or
contact the running daemon to read history. `brain/<conv-uuid>/.system_generated/logs/transcript_full.jsonl` holds the
complete step-by-step transcript in plain JSONL, while `conversation_summaries.db` (opened read-only / `?immutable=1`),
`annotations/<conv-uuid>.pbtxt`, and `config/projects/<project-uuid>.json` supply workspace URIs, project names,
parent-child subagent links, titles, and run status.

## Projects and workspaces

Unlike Claude Code's lossy path slug (`-Users-me-ws-tools`), Antigravity stores exact `file://` URIs in two places:

1. `conversation_summaries.workspace_uris` — JSON array of `file://` URIs (e.g. `["file:///Users/me/ws/tools"]`).
2. `~/.gemini/config/projects/<project-uuid>.json` — maps `project_id` to a human `name` and
   `projectResources.resources[].folderUri`.

When both Claude Code and Antigravity run in the same workspace root (for example an `ergo` workspace), resolving
`file://` URIs to clean paths lets both harnesses group under the same project.

## Retention

Antigravity does not sweep conversations after 30 days by default; hiding a conversation sets
`annotations.archived = true` via `UpdateConversation`, whereas `DeleteConversation` permanently deletes the
conversation and its `brain/<conv-uuid>/` directory. Archiving `transcript_full.jsonl` into `~/.sessionkit/archive/`
protects against permanent UI deletion and puts both harnesses behind one search index.

## Record anatomy (`transcript_full.jsonl`)

Unlike Claude Code's `parentUuid` record tree and per-block `requestId` splitting, `transcript_full.jsonl` is a
sequential step log keyed by `step_index` (`0, 1, 2, …`). Across 1,151 observed steps, five `type` values appear:

| `type`             | `source`        | count | keys and meaning                                                                                                                                      |
| ------------------ | --------------- | ----- | ----------------------------------------------------------------------------------------------------------------------------------------------------- |
| `USER_INPUT`       | `USER_EXPLICIT` | 51    | `step_index`, `status`, `created_at`, `content`, optional `media`. Opens a human turn.                                                                |
| `PLANNER_RESPONSE` | `MODEL`         | 337   | `step_index`, `status`, `created_at`, `model`, `input_tokens`, `cache_read_tokens`, `output_tokens`, `thinking`, `content`, `tool_calls[]`.           |
| `GENERIC`          | `MODEL`         | 742   | `step_index`, `status`, `created_at`, `content`, optional `error`, optional `media`. Tool results in order of the preceding `PLANNER_RESPONSE` calls. |
| `SYSTEM_MESSAGE`   | `SYSTEM`        | 18    | `step_index`, `status`, `created_at`, `content`. Async background-task completions, subagent replies, `BROWSER_HOST_FACTS`.                           |
| `CHECKPOINT`       | `SYSTEM`        | 3     | `step_index`, `status`, `created_at`, `content`, `input_tokens`, `cache_read_tokens`, `output_tokens`. Context compaction summary and its own usage.  |

### Mapping onto `Session`, `Turn`, `Action`, and `ToolCall`

- **Human prompts (`USER_INPUT`):** `content` wraps the human's text in `<USER_REQUEST>…</USER_REQUEST>`, alongside
  harness-injected blocks (`<ADDITIONAL_METADATA>`, `<USER_SETTINGS_CHANGE>`). Splitting `<USER_REQUEST>` into
  `Prompt.Text` and the remaining tags into `Prompt.Context` matches Claude Code's `<ide_opened_file>` /
  `<system-reminder>` split.
- **Actions (`PLANNER_RESPONSE`):** One `PLANNER_RESPONSE` is already one complete API request (`Action`): `thinking`,
  visible `content`, `tool_calls[]` (`{name, args}`), `model`, and token usage live on the same record, so usage is
  never triplicated across blocks.
- **Tool calls and timings (`GENERIC`):** Each `GENERIC` step's `content` begins with RFC 3339 `Created At:` and
  `Completed At:` lines, giving exact per-tool start and end timestamps even when several tools ran in parallel. Large
  outputs spill to `.system_generated/steps/<step_index>/output.txt`; background commands write
  `.system_generated/tasks/task-<step_index>.log` and notify via `SYSTEM_MESSAGE`.
- **Compactions (`CHECKPOINT`):** Observed compactions triggered at 511k–576k context tokens and reduced the next
  action's context to 22k–25k tokens, writing a 25–33 KB summary in `content`. Unlike Claude Code, `CHECKPOINT` records
  the `input_tokens`, `cache_read_tokens`, and `output_tokens` spent generating the summary itself.

## Usage, cost, and Gemini's implicit prompt cache

Every `PLANNER_RESPONSE` (and `CHECKPOINT`) carries `input_tokens`, `cache_read_tokens`, and `output_tokens`:

- **Context size at an action:** `input_tokens + cache_read_tokens` (matches `Usage.ContextTokens()` with
  `cache_creation_input_tokens = 0`).
- **Implicit cache behaviour:** Gemini uses server-side implicit caching rather than explicit `ephemeral_5m` /
  `ephemeral_1h` cache writes. Across observed idle gaps, 99.9%+ cache hits persisted across 16–38 minute pauses and
  expired (`cache_read_tokens = 0`) across ≥57 minute pauses, though occasional misses also occurred across 3–8 minute
  gaps without a model switch. Conversely, a miss carries no cache-creation write surcharge. On `Now`, Gemini's cache
  should therefore be shown as an implicit ~1h indicator rather than a guaranteed countdown.
- **Cost:** Antigravity writes no `cost-state` USD record. Reporting API-equivalent value across Gemini
  (`gemini-4-carbon-*`, `gemini-4-neon-*`, `gemini-*`) and Claude requires the local pricing table (ADR 0003, issue #1).
- **Mid-session model switches:** Conversations can switch models between turns (recorded in `<USER_SETTINGS_CHANGE>`
  and on `PLANNER_RESPONSE.model`). Switching models resets `cache_read_tokens` to `0` on the first request to the new
  model.

## Subagents, swarms, battles, and artifacts

- **Subagents and swarms:** Child agents (`invoke_subagent` for `self`, `research`, `browser`, `image-generator`, or
  custom types, and `/swarm` workers) run as separate conversations under `brain/<child-uuid>/`, linked in
  `conversation_summaries` via `parent_conversation_id`, `nesting_depth`, and `conversation_parents`, and referenced in
  the parent transcript as `conversation://<uuid>`.
- **Battles:** `conversation_summaries` carries `battle_id` and `winning_conversation_id` for side-by-side model
  evaluations.
- **Step checklists and focus:** Agents call `update_steps` (`pending`, `in_progress`, `done`) and `update_focus`,
  providing explicit chapter titles and live status text without heuristics.
- **Artifacts:** Files created directly under `brain/<conv-uuid>/` (outside `.system_generated/`, `scratch/`, and
  `.user_uploaded/`) are structured deliverables (reports, plans, diagrams, generated images) that have no Claude Code
  counterpart.

## Live state and `ConversationService`

While Antigravity runs, `~/.gemini/antigravity/daemon/hub_<port>.json` records its `pid` and localhost `httpPort` (plus
`csrfToken`, mode `0600`), and `conversation_summaries.db` flips `status` between `CASCADE_RUN_STATUS_RUNNING` and
`CASCADE_RUN_STATUS_IDLE` (`not_fully_idle = 1 | 0`). The daemon's `product.v1.ConversationService` exposes five Connect
HTTP+JSON methods (`CreateConversation`, `ListConversations`, `GetConversation`, `UpdateConversation`,
`DeleteConversation`); it does not expose an external RPC to append a prompt into an already-open conversation.

## Customizations (primitives)

| Primitive       | Antigravity location                                                             | Notes                                                                       |
| --------------- | -------------------------------------------------------------------------------- | --------------------------------------------------------------------------- |
| **Rules**       | `GEMINI.md`, `AGENTS.md`, `.agents/rules/*.md`                                   | Loaded hierarchically from CWD to repo root; deduplicated by resolved path. |
| **Skills**      | `.agents/skills/*/SKILL.md`, `~/.gemini/config/skills/`, built-in mounted skills | Progressive disclosure: description in prompt, body loaded via `read_file`. |
| **Plugins**     | `.agents/plugins/*/plugin.json`, `~/.gemini/config/plugins/*/`                   | Bundles skills, rules, hooks, sidecars, and MCP servers.                    |
| **Hooks**       | `hooks.json`                                                                     | Lifecycle commands.                                                         |
| **MCP servers** | `mcp_config.json`                                                                | Also supports interactive UI panels via MCP Apps (`mcp-app-development`).   |
