---
name: skit
description:
  Browse, search (by keyword, meaning, or hybrid), and inspect archived and live Claude Code and Antigravity sessions,
  chapters, touched files, and deliverable artifacts via SessionKit.
---

# SessionKit (`skit`)

Use SessionKit whenever the user asks about past or live coding sessions across **Claude Code** or **Antigravity**,
wants to find where a decision, bug, error, or file change happened, or wants to open the interactive SessionKit
explorer in Antigravity.

## MCP Tools (Interactive UI + Structured Data)

- `open_skit`: Opens the interactive SessionKit MCP App (`ui://skit/app.html`, available inline, in the Antigravity side
  pane, and from the global sidebar). Accepts optional `tab` (`sessions`, `now`, `search`, `artifacts`, `stats`),
  `session`, or `query`.
- `search_sessions`: Searches archived prompts, replies, thinking, file touches, and prose tool outputs (`mode`:
  `hybrid`, `meaning`, or `keyword`; optional `harness`: `claude` or `antigravity`, `project`, `kind`).
- `session_summary`: Returns a session's summary, chapters, turns, touched files, and artifacts (defaults to the most
  recent session when `id` is omitted).
- `list_artifacts`: Lists deliverables (plans, walkthroughs, Mermaid diagrams, HTML previews, images) across sessions.

## Privacy & Safety Rules

- SessionKit is strictly local-first (`~/.sessionkit`).
- Never modify `~/.claude` or `~/.gemini` directly; use `skit` read commands (`--json`) or the MCP tools above.
