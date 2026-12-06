# 0003 · Pricing is a user-configured table

Date: 2026-11-08. Status: accepted (implemented 2026-12-05, issue #1).

**Context.** Cost needs prices per model and token category. Claude Code writes its own `cost-state` for most sessions,
but not for all (crashes, subagents, older versions), Antigravity writes none, and prices change. For flat-rate
subscription users, computed dollar figures measure API-equivalent leverage and prompt-cache savings rather than a bill.

**Decision.** skit ships a starter pricing table (`sessionkit/pricing`, written to `~/.sessionkit/pricing.json` with
mode `0600` when missing and never overwritten) that the user can edit or replace (`models`: exact model ID or longest
`prefix*` → USD per million tokens for `input_per_million`, `output_per_million`, `cache_write_5m_per_million`,
`cache_write_1h_per_million`, `cache_read_per_million`). API-equivalent value (`cost_usd`) and net prompt-cache savings
(`cache_saved_usd`) are computed per action, turn, session, and `overview`, and shown alongside Claude Code's own
`claude_code_cost_usd` when both exist. No network lookup in the engine. A pulled price source may arrive with the sync
service.

**Consequences.** `<synthetic>` actions cost `$0`; any real model not matched by the table leaves `cost_usd` unknown
(`nil`, listed in `unknown_cost_models`), never estimated. Editing `~/.sessionkit/pricing.json` automatically refreshes
cached session summaries on the next `list`, `overview`, or `archive` run.
