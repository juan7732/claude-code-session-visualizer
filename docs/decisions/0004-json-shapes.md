# 0004 · JSON shapes are additive until 1.0

Date: 2026-11-08. Status: accepted.

**Context.** `--json` output is the agent contract. `skit serve` will version its routes under `/v0/`. The CLI needs a
policy too, without ceremony this early.

**Decision.** Before 1.0, JSON shapes only gain fields; nothing is renamed or removed. Every JSON document carries no
version field of its own; the binary version from `skit describe` identifies the shape. At 1.0 the shapes are frozen as
`v1`, `serve` moves to `/v1/`, and breaking changes bump both together.

**Consequences.** Agents can rely on fields once they appear. Removing or renaming a field before 1.0 requires a
documented exception.

**Exception (2026-12-05, issue #12).** Before freezing `/v1/`, five structs that leaked raw Claude Code `camelCase`
field names into `--json` and `/v0/` (`catalog.LiveSession`, `transcript.SubagentMeta`, `transcript.CompactMetadata`,
`transcript.CostState` / `ModelUsage`, and `transcript.PRLink`) were normalised to `snake_case` (`session_id`,
`waiting_for`, `started_at`, `updated_at`, `status_updated_at`, `agent_type`, `tool_use_id`, `spawn_depth`,
`pre_tokens`, `post_tokens`, `cumulative_dropped_tokens`, `preserved_segment`, `preserved_messages`, `total_cost_usd`,
`model_usage`, `total_duration`, `total_api_duration`, `total_api_duration_without_retries`, `total_tool_duration`,
`total_lines_added`, `total_lines_removed`, `has_unknown_model_cost`, `pr_number`, `pr_url`, `pr_repository`). Decoders
continue to read Claude Code's `camelCase` on disk; the Swift client and recorded `/v0/` contract fixtures were updated
in the same change.
