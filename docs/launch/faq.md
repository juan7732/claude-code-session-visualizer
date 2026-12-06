# Questions and answers

Answers that are true of the code today.

**How do I install it?** `brew install --cask juan7732/tap/sessionvisualizer`, or the zip from the repository's
releases. The app is signed with a Developer ID and notarised by Apple, so it opens by double click. The README has both
ways and how to remove it.

**Does it send my sessions anywhere?** Not unless you point it at a self-hosted [`skitd`](../skitd.md) vault of your own
(`skit sync setup` or **Settings › Sync**). There is no hosted service, no account, no telemetry and no update check. By
default the engine listens on a Unix socket in `~/.sessionkit`, not on a network port. The only other network request is
the one-time download of the embedding model for search by meaning (about 310 MB from Hugging Face, checksum verified)
when you run `skit embed`.

**Does it change Claude Code, Antigravity, or my sessions?** No. It reads `~/.claude` and `~/.gemini` strictly read-only
and never writes there. Its own files live in `~/.sessionkit`.

**What does it install?** One login item, `dev.sessionkit.skit`, which runs `skit serve`: it archives each session as it
is written and answers the app. The first run explains this and installs nothing until you press the button.
`skit service uninstall` removes it; deleting `~/.sessionkit` removes the archive. If you ask for `skit` in your
terminal, it also makes one link in a folder of yours, and nothing else.

**Why does it need a background program at all?** Because Claude Code deletes transcripts on its own schedule. Something
has to copy a session before that happens, whether or not the app is open.

**How much disk does the archive take?** Transcripts compress well: the archive is a zstd copy of each one plus a SQLite
index. `skit doctor` says how large Claude Code's own folder is and how large the index is. `docs/archive-sizing.md` has
measured numbers.

**Is the cost it shows accurate?** It computes API-equivalent USD from the exact input, output, cache-creation and
cache-read token counts recorded on each request using a local, editable rate table (`~/.sessionkit/pricing.json`,
covering Claude and Gemini models), and also keeps any cost figure Claude Code itself recorded alongside it. On a flat
subscription it tells you what those requests would have cost at API rates and how much the prompt cache saved.

**Does it work on Intel Macs, Windows or Linux?** The app is for Apple silicon Macs on macOS 14 or later. The engine is
Go and its tests run on Linux, but only Apple silicon is supported, and there is no app elsewhere.

**Does it work with Google Antigravity, Cursor, Windsurf or the terminal?** It natively supports both **Claude Code**
(VS Code extension, Cursor/Windsurf relatives, desktop app, or terminal) and **Google Antigravity** (`~/.gemini`,
including step transcripts, checkpoints, subagents, swarms, Battle Mode pairs, and deliverables).

**Will a Claude Code update break it?** It can. The transcript format is not documented and changes. The parser keeps
every line it does not understand and counts it rather than failing, and the app says when an engine and an app do not
match. A fix follows the release.

**Can it tell when a session is waiting for my permission?** In a terminal, yes. In an editor Claude Code records
nothing while its permission dialog is open. A question the agent asks you is shown as "needs you"; a file edit that has
been out for ten seconds is shown as "or waiting for your permission", which is a guess and worded as one; a shell
command that waits to be allowed looks like a command that is running.

**What is the prompt cache countdown?** Each request to the model can read earlier context from a cache at a fraction of
the price. Entries live for five minutes or an hour after they were last used. The card counts down from the session's
last request; after that, the next prompt pays for the whole context again. The reminder is a notification five minutes
before.

**Is it affiliated with Anthropic or Google?** No.

**What is `skit`?** The engine as a command line tool: `skit list`, `skit show`, `skit search`, `skit now`,
`skit primitives` and more, each with `--json`. `skit describe` prints every command and flag for an agent to read. The
app carries one inside it; SessionVisualizer › Install Command Line Tool… links it into your terminal.

**Licence?** MIT.
