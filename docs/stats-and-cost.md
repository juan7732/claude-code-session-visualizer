# Stats and cost

## Per request: `assistant.message.usage`

`input_tokens`, `output_tokens`, `cache_creation_input_tokens`, `cache_read_input_tokens`,
`cache_creation{ephemeral_5m_input_tokens, ephemeral_1h_input_tokens}`, `output_tokens_details{thinking_tokens}`,
`server_tool_use{web_search_requests, web_fetch_requests}`, `service_tier`, `speed`, `inference_geo`, `iterations[]`.
Same object repeated on every split record of the request: **sum once per `requestId`** (one action). Turn usage is the
sum of its actions.

Largest session, summed once per request: input 5.8k, output 327k, cache creation 1.38M, cache read 44.7M tokens over
224 requests. Cache reads dominate by two orders of magnitude; any cost view must show them separately.

## Context window fill, for free

`input_tokens + cache_creation_input_tokens + cache_read_input_tokens` of a request ≈ the context size at that moment.
Plot it per request and you get the context-window curve, with compaction as the vertical drop
(`compactMetadata.preTokens → postTokens`, served as `pre_tokens → post_tokens`, confirms it). This is probably the
single most useful chart for a session.

## Claude Code's own totals: `cost-state`

`totalCostUSD`,
`modelUsage{model → inputTokens, outputTokens, thinkingTokens, cacheReadInputTokens, cacheCreationInputTokens, webSearchRequests, costUSD}`,
`totalDuration`, `totalAPIDuration`, `totalAPIDurationWithoutRetries`, `totalToolDuration`, `totalLinesAdded`,
`totalLinesRemoved`, `hasUnknownModelCost`. Written periodically (1 to 5 records per session seen); last one wins,
decoded from Claude Code's `camelCase` and served in `snake_case` (`total_cost_usd`, `model_usage`, `total_duration`,
`total_api_duration`, `total_api_duration_without_retries`, `total_tool_duration`, `total_lines_added`,
`total_lines_removed`, `has_unknown_model_cost`). Observed: $46.06 for the 18 MB session.

Keep it alongside `claude_code_cost_usd` as Claude Code's own figure, and compute skit's own `cost_usd` and
`cache_saved_usd` from usage × `~/.sessionkit/pricing.json` so sessions without a `cost-state` record (crashes,
subagents, Antigravity conversations) still get an exact API-equivalent figure. Show both when they disagree by at least
`$0.01`. For subscription users the dollar figure is an API-equivalent, not a bill; label it that way.

## Subagents

A subagent transcript has no `cost-state`; its `usage` is summed from its own assistant records once per request.
**Subagent usage and cost roll into the parent session's totals** (decided 2026-11-08): they are work done for that
session. The breakdown by agent stays available for the subagent lane.

## Rewound work

A `/rewind` leaves the abandoned prompts and replies in the transcript. skit flags them (`rewound` on a prompt, an
action and a turn) and reports `rewound_turns`, `rewound_actions` and `rewound_usage`. Every other count and the token
totals include them: the work was done and paid for. Detection is structural (a branch point's child the main chain did
not take, `record-anatomy.md`) and has only been checked on synthetic transcripts so far.

## Pricing (`~/.sessionkit/pricing.json`)

Implemented in `sessionkit/pricing` (issue #1, `decisions/0003-pricing-table.md`):

- On first archive/index open, skit writes a starter `~/.sessionkit/pricing.json` (mode `0600`) if the file does not
  already exist, and never overwrites user edits. Zero network access.
- Rules map an exact model ID or a `prefix*` pattern (longest prefix wins) to per-million-token USD rates
  (`input_per_million`, `output_per_million`, `cache_write_5m_per_million`, `cache_write_1h_per_million`,
  `cache_read_per_million`) covering Claude (`claude-fable-*`, `claude-opus-4*`, `claude-sonnet-4*`,
  `claude-haiku-4-5*`, `claude-haiku-5*`) and Gemini (`gemini-4-carbon-*`, `gemini-4-neon-*`, `gemini-2.5-pro*`,
  `gemini-2.5-flash*`).
- `<synthetic>` messages cost `$0`. Any real model not matched by the table leaves `cost_usd` and `cache_saved_usd`
  `nil` (unknown) and records the model in `unknown_cost_models` (Tenet 4: never estimate). Rewound branch tokens and
  subagent requests were spent and are included in session totals.
- `cache_saved_usd` reports what reading `cache_read_input_tokens` at the full `input_per_million` rate would have cost,
  minus the discounted cache-read cost and any explicit 5m/1h cache-write surcharge.

## Other sources

- `~/.claude.json → projects[<cwd>]`: `lastSessionId`, `lastCost`, `lastModelUsage`, `lastTotal*Tokens`, `lastDuration`,
  `lastAPIDuration`, `lastToolDuration`, `lastLinesAdded/Removed`. Last session per project only.
- `~/.claude/stats-cache.json`: `dailyActivity[{date, messageCount, sessionCount, toolCallCount}]`,
  `dailyModelTokens[{date, tokensByModel}]`. Powers `/usage`. Was last computed 2026-09-09 here, so it lags.
- `~/.claude/history.jsonl`: one line per prompt typed, with `project` and `sessionId`. Cheap prompt index across
  everything, including sessions whose transcripts are gone.

## Per-session metadata worth extracting at index time

title (last `ai-title`), slug, cwd and project slug, git branch(es), Claude Code version(s), entrypoint, first/last
timestamp, wall duration, prompts (human turns), requests, assistant text blocks, tool calls by name, tool errors
(`toolUseResult` failures, `permissionDecision` denials), models used, tokens by category, thinking tokens, compactions
(count, dropped tokens), api_error count, files touched (`file-history-*`), PR links, images attached, cost (Claude
Code's and ours), permission mode(s), skills invoked (`attributionSkill`).
