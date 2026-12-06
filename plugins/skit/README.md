# SessionKit Plugin for Antigravity (`skit`)

Packages `skit mcp` and the interactive SessionKit MCP App (`ui://skit/app.html`) as a single installable Antigravity
plugin with:

- **Side-pane (`aux_pane`) & full-page (`global`) entrypoints** for browsing Claude Code and Antigravity sessions, live
  `Now` state, `Hybrid` / `Meaning` / `Keyword` search, `Chapters`, `Artifacts`, and `Stats` without leaving
  Antigravity.
- **Agent MCP tools** (`open_skit`, `search_sessions`, `session_summary`, `list_artifacts`) backed by `~/.sessionkit`.
- **`skit` skill** (`skills/skit/SKILL.md`) guiding agents on multi-harness session search and inspection.

## Install Locally in Antigravity

Link or copy this directory into `~/.gemini/config/plugins/skit`:

```sh
ln -s "$(pwd)/plugins/skit" ~/.gemini/config/plugins/skit
```

Then enable **SessionKit** in Antigravity's Plugins Manager.

## Live UI Development

Set `SKIT_MCP_APP_HTML` in `mcp_config.json`'s `env` block to point at `sessionkit/mcp/app.html` so reopening the
SessionKit side pane reloads HTML/CSS/JS edits immediately without rebuilding `skit`.
