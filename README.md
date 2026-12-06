# SessionVisualizer

A native Mac app that keeps every Claude Code and Antigravity session and shows what happened in it.

![One session's Summary: what it was about, where it ended, the files it wrote, a failed call, context and cost](docs/launch/screenshots/summary.png)

Claude Code and Google Antigravity write a transcript of every session — and Claude Code, by default, deletes
transcripts after 30 days. SessionVisualizer keeps a lossless copy on your Mac and turns each session from either
harness into something you can read: a summary, the transcript, a canvas of how the work branched (subagents, swarms and
Battle Mode pairs), a timeline of where the time went, deliverables (Markdown, Mermaid diagrams and sandboxed HTML), and
the files it touched. It merges sessions from the same workspace under one project, searches across all of them by words
or by meaning, and shows what every running session is doing right now.

It comes with `skit`, the same engine as a command line tool (plus an MCP server and Antigravity plugin), with `--json`
on every command and `--harness` / `--origin` filtering for scripts and agents.

Nothing leaves your machine unless you point it at a self-hosted [`skitd`](docs/skitd.md) vault of your own to sync
across your personal Macs or check live sessions from your phone. It is free and open source, and it is not made by or
affiliated with Anthropic or Google.

> **An early release.** Everything on this page works today, and the app is signed and notarised:
> [install it with Homebrew](#install). It is not 1.0 yet, so things will still change. Apple silicon Macs only, macOS
> 14 or later. It is shared as it comes, without warranty.

## What is in it

### What is running now

![Now: three cards, one running a command, one waiting for you with three minutes of cache left, one closed](docs/launch/screenshots/now.png)

A card for every Claude Code and Antigravity session at work — on this Mac, and across your other personal Macs when
synced with [`skitd`](docs/skitd.md): what it is doing at this moment, its live focus, whether it is waiting for you,
and a countdown to when its prompt cache expires (plus a macOS menu bar countdown and optional Keep Warm helper). One
click brings the editor window or terminal that runs a local session to the front.

### One session, five ways

The Summary is the picture at the top. The other four:

<table>
  <tr>
    <td width="50%" valign="top">
      <a href="docs/launch/screenshots/transcript.png"><img src="docs/launch/screenshots/transcript.png" alt="Transcript of a debugging session with two subagents"></a>
      <br><b>Transcript.</b> The conversation, with tool calls, subagents and thinking folded where you want them.
    </td>
    <td width="50%" valign="top">
      <a href="docs/launch/screenshots/canvas.png"><img src="docs/launch/screenshots/canvas.png" alt="Canvas: the session drawn as a braid of prompts, steps and subagents"></a>
      <br><b>Canvas.</b> The session as a braid of prompts, steps, parallel calls and subagents, or
      <a href="docs/launch/screenshots/canvas-score.png">laid out in time</a>.
    </td>
  </tr>
  <tr>
    <td width="50%" valign="top">
      <a href="docs/launch/screenshots/timeline.png"><img src="docs/launch/screenshots/timeline.png" alt="Timeline: a strip of the session, a ledger of its steps, and where the time went"></a>
      <br><b>Timeline.</b> Where the wall time went: the model, tools, subagents, waiting for you.
    </td>
    <td width="50%" valign="top">
      <a href="docs/launch/screenshots/files.png"><img src="docs/launch/screenshots/files.png" alt="Files: a Go file as it is now, with the six sessions that touched it"></a>
      <br><b>Files.</b> Every file the session touched, as it is now, with every other session that touched it.
    </td>
  </tr>
</table>

The Summary also draws the session as a map: each turn down a spine, tied to the files it touched and the services it
reached. Thick strands are writes, thin ones are reads.

![The Summary's map: five turns down a spine, with strands to the three files they read and wrote, a web search and GitHub](docs/launch/screenshots/summary-map.png)

### Every session together

<table>
  <tr>
    <td width="50%" valign="top">
      <a href="docs/launch/screenshots/sessions.png"><img src="docs/launch/screenshots/sessions.png" alt="Sessions: the list of every session kept, most recent first"></a>
      <br><b>Sessions.</b> Everything kept, including what Claude Code has since deleted. Pin, tag and note what matters.
    </td>
    <td width="50%" valign="top">
      <a href="docs/launch/screenshots/search.png"><img src="docs/launch/screenshots/search.png" alt="Search for 'race detector' across sessions, with the turn it found"></a>
      <br><b>Search.</b> Across every session. By words at once; by meaning with a model that runs on your Mac.
    </td>
  </tr>
  <tr>
    <td width="50%" valign="top">
      <a href="docs/launch/screenshots/stats.png"><img src="docs/launch/screenshots/stats.png" alt="Stats: totals, a year of days, tools and where the time went"></a>
      <br><b>Stats.</b> A year of days, tools and failures, models, the prompt cache, actions per prompt.
    </td>
    <td width="50%" valign="top">
      <a href="docs/launch/screenshots/primitives.png"><img src="docs/launch/screenshots/primitives.png" alt="Primitives: skills with where each is defined, its size and lines, and whether it was ever used"></a>
      <br><b>Primitives.</b> Skills, agents, connectors, hooks: where each is defined, how big it is, how much it is used,
      what never is.
    </td>
  </tr>
</table>

Every picture here is of made-up sessions. [`docs/launch/`](docs/launch/README.md) has all of them and the script that
takes them.

## What it touches

<img src="docs/launch/screenshots/onboarding-3.png" alt="The first run, step three: what the archiver is, what it installs and how to remove it" width="640">

The first run says all of this before the app does any of it.

- **It reads Claude Code's and Antigravity's files and never writes them.** Nothing under `~/.claude` or `~/.gemini` is
  changed. It does not start, resume or steer sessions (unless you explicitly confirm a local Keep Warm resume or run
  `skit recover`).
- **It keeps its own copy in `~/.sessionkit/`:** each transcript as plain JSONL under zstd (`zstd -dc <file>` gives it
  back without this tool), companion subagents and Antigravity deliverables, and a SQLite index. The archive never ends
  up holding less than it did, and `skit forget <id>` (or **Session › Forget from Archive…**) cleanly purges any single
  session you do not want kept.
- **It installs one background program,** a login item that runs `skit serve`. It watches both `~/.claude/projects` and
  `~/.gemini/antigravity/brain`, copying each session before either harness can delete it, whether or not the app is
  open, and it is what the app talks to. Nothing is installed until you press the button.
- **It does not use the network by default.** No account, no telemetry, no update check. The engine listens on a Unix
  socket, not a port. Two opt-in features use the network only when you ask: `skit embed` downloads its local embedding
  model once from Hugging Face (about 310 MB, checksum verified), and `skit sync` syncs with a self-hosted
  [`skitd`](docs/skitd.md) server of your own if you configure one.

Transcripts hold file contents, command output and, by accident, secrets. So does the archive; it is readable by your
user alone. [`PRIVACY.md`](PRIVACY.md) lists exactly what is read, what is stored and what is sent; the
[questions and answers](docs/launch/faq.md) cover the rest.

## Install

On an Apple silicon Mac with macOS 14 or later and [Homebrew](https://brew.sh):

```sh
brew install --cask juan7732/tap/sessionvisualizer
```

That puts SessionVisualizer in /Applications and `skit` in your terminal, and brings `llama.cpp` along for search by
meaning. Open the app: the first run walks through what it reads and keeps, then starts the archiver when you press the
button. The sessions Claude Code still has are archived soon after.

**Search by meaning** is optional: one run of `skit embed` downloads the model (about 310 MB) and gives what is archived
its vectors. After that the archiver keeps them current.

**Without Homebrew,** download the zip from the
[latest release](https://github.com/juan7732/claude-code-session-visualizer/releases/latest) and move the app to
Applications. For `skit` in your terminal choose SessionVisualizer › Install Command Line Tool… in the app: it links the
skit inside the app into a folder your shell searches (`~/.local/bin` unless a better one is there) and tells you if a
line is missing from your shell's profile. Search by meaning needs `llama-server` from somewhere
(`brew install llama.cpp`).

**To remove it:**

```sh
brew uninstall --cask sessionvisualizer   # the app, the archiver's login item, the terminal's skit
rm -rf ~/.sessionkit                      # the archive: every session it kept
```

Leave the last line out to keep the sessions; the archive is plain files and does not need the app to be read.
`brew uninstall --zap --cask sessionvisualizer` does both, and removes the app's settings too.

### From source

You need [Go](https://go.dev/dl/) 1.26 or later, Swift 6.2 or later (Xcode, or only the Command Line Tools:
`xcode-select --install`) and [just](https://github.com/casey/just) (`brew install just`).

```sh
git clone https://github.com/juan7732/claude-code-session-visualizer
cd claude-code-session-visualizer
just client-app-install   # builds the app, with skit inside, into /Applications
```

If Xcode is installed but is not the selected toolchain, point at it for that one command, with no `sudo` needed:
`DEVELOPER_DIR=/Applications/Xcode.app/Contents/Developer just client-app-install`. `skit` in your terminal comes from
the app's Install Command Line Tool…, or from `just install`, which builds one into `~/go/bin`.

To remove a copy that Homebrew did not install:

```sh
skit service uninstall    # stop the archiver and remove its login item
rm -f ~/.local/bin/skit   # the terminal's link, if you installed it
rm -rf /Applications/SessionVisualizer.app
rm -rf ~/.sessionkit      # the archive: every session it kept
```

Without `skit` in your terminal, the one inside the app does the same:
`/Applications/SessionVisualizer.app/Contents/Helpers/skit service uninstall`.

## The command line

Everything the app shows comes from `skit`, and everything `skit` prints is also JSON.

```sh
skit doctor                  # what it can see on this Mac; does the archiver run
skit list -n 10              # the ten most recent sessions
skit show 36086585           # one session as a timeline, by id or unique prefix
skit search retention sweep  # turns across every archived session
skit now                     # what running sessions are doing
skit export 36086585         # a session as Markdown
```

For an agent: every read command takes `--json`, errors are JSON on stderr when it is set, and `skit describe` prints a
manifest of every command and flag. The same operations are served over HTTP on a Unix socket:

```sh
curl --unix-socket ~/.sessionkit/skit.sock http://skit/v0/status
curl --unix-socket ~/.sessionkit/skit.sock 'http://skit/v0/search?q=retention+sweep'
```

<details>
<summary>Every command</summary>

```
skit doctor                    where Claude Code keeps sessions, retention setting, live sessions, disk use, index size,
                               whether the background agent runs and how many sessions still wait to be archived
skit projects                  projects (start directories) that have sessions
skit list [-p slug] [-n N]     sessions, most recent first, with prompts, requests, tool calls, tokens, cost, title
skit show <id> [--turn N]      one session as a timeline grouped by turn; --turn N prints an agent turn with all its
                               actions and tool results, --action N one action, --thinking adds thinking text;
                               --context adds injected prompt blocks and every attachment Claude Code added
skit export <id> [--turn N]    the session, or one turn, as Markdown: what was asked, what was said, one line per tool call
skit stats <id> [--context]    tokens once per request (subagents rolled in), models, tools, compactions, context curve
skit time <id> [--top N]       where the wall time went: waiting for you or for background work against in turns; in turns
                               the model, tools, subagents, waiting for a hand-back; slowest calls, longest waits
skit context <id> [--action N] what the model received for an action: system prompt, tool definitions, messages (CLAUDE.md
                               labelled), injected attachments, each with size, next to the reported token counts; --show prints one;
                               --compaction N explains a compaction: before, summary sections, preserved, re-injected, after
skit relations <id>            the links a transcript does not state: background commands and where their output was read,
                               subagent hand-backs, retried calls, files, web hosts, skills and connectors reached, API errors
skit images <id> [--extract N] the images pasted into prompts or returned by tools; --extract N writes one out
skit file <path> [--session id] a file some session touched: there or gone, and every session that read or wrote it;
                               --text prints it. Only files a session touched are ever read
skit annotate <id>             pin, tag or note a session (--pin, --tag, --note turn:3='…'); with no flags, show what is there
skit overview [-p text]        every session added up from the index: totals, by project, by day, tools, models, time
skit now [--minutes N]         sessions at work across Claude Code and Antigravity (and synced Macs): what each is doing
                               at this moment, its focus, and when its prompt cache expires; --origin <host>, --local
skit primitives [kind [name]]  skills, agents, commands, connectors, hooks, plugins, instructions, memory across Claude
                               Code and Antigravity: where each is defined, how much it is used; --days N, --unused
skit claude [--root dir]       how Claude Code is set up here, read-only: each settings layer and the value that wins,
                               experiments, feature flags, memory files, skills; keys and tokens are never printed
skit antigravity               how Google Antigravity is set up here, read-only: active daemons, installed plugins, MCP
                               servers (redacted), mapped workspaces and global instructions
skit artifacts [<id> [name]]   Antigravity deliverables (brain/<id>/* plans, reports, Mermaid diagrams, HTML, images)
                               across archived and live sessions
skit archive [id...]           copy sessions losslessly into ~/.sessionkit/archive (raw JSONL, zstd) and index them;
                               --from <path> [--origin <host>] imports from another Mac's backup; --verify checks copies
skit recover [--check] [id...] recover server-retained sessions via isolated `claude --teleport` runs without touching
                               credentials, coalescing teleported blocks and reconciling superseded partial pulls
skit forget <id> [--yes]       purge a session from archive, SQLite/FTS5 index, vectors and annotations, and record a
                               tombstone so background sweeps skip it (--undo to allow re-archiving)
skit sync <subcommand>         sync with a self-hosted skitd vault (`setup`, `status`, `run`, `pull`, `disable`)
skit mcp                       run the Model Context Protocol server over stdio (powers the Antigravity plugin & MCP App)
skit search <words> [--kind K] find turns across archived sessions; a query of ids or codes weighs exact words more;
                               --mode meaning ranks by what the text says, shared words or not (after `skit embed`), and
                               says so when nothing is close; --mode hybrid lists those first and the keyword hits after;
                               --session, --project, --kind, --no-tools narrow any mode
skit embed                     give archived prose vectors for meaning search, with EmbeddingGemma 2 in a local
                               llama-server; the first run downloads the model once (310 MB, checksum verified)
skit eval <queries.json>       measure search against queries whose answers are known: R@1, R@5, R@10, MRR per mode
skit serve [--socket P]        the same operations over HTTP on a Unix socket (/v0/…); watches ~/.claude and archives
skit service install           keep `skit serve` running from login on (a launchd agent), so sessions are archived
                               without being asked; `service status`, `service uninstall`
skit describe                  machine-readable manifest of every command and flag (for agents)
```

`<id>` is a session id, a unique prefix, or the path to a `.jsonl` transcript. `list`, `show` and `stats` keep working
from the archive after Claude Code has deleted the source. `list` reads indexed summaries from
`~/.sessionkit/skit.sqlite` when a transcript has not changed (`--no-cache` to bypass). If a transcript shrinks or is
replaced, the fuller copy stays beside the new one as `<copy>.prev-<time>`
([ADR 0008](docs/decisions/0008-the-archive-never-shrinks.md)). Search by meaning is described in
[`docs/meaning-search.md`](docs/meaning-search.md).

</details>

## Multi-Mac Sync, Remote Vault (`skitd`) & Agent Plugin

- **Self-hosted vault & mobile `Now` (`skitd`):** Run `skitd` in Docker on a Raspberry Pi, NAS, or home server to keep a
  backed-up vault across multiple Macs (pushing 100% of archives and `fp16[768]` vectors while pulling a rolling window
  such as the last 90 days) and check live `Now` cards or vaulted transcripts from your phone over LAN/VPN. Full setup
  guide: [`docs/skitd.md`](docs/skitd.md).
- **MCP server & Antigravity plugin:** `plugins/skit` packages `skit mcp` (stdio MCP server + interactive inline MCP App
  UI and `skit` skill) so agents inside Antigravity or any MCP host can search past sessions, inspect
  summaries/chapters, and open deliverables directly.

## How it is built

One engine, several faces. `sessionkit` is a Go engine that reads, archives, indexes, searches and syncs; `skit` is its
command line and MCP server; `skit serve` is the same operations over a Unix socket; `skitd` is the self-hosted remote
vault and web UI; SessionVisualizer is a SwiftUI app that talks only to `skit serve`'s socket and never parses a
transcript itself. The command line came first on purpose: whatever the app can show, an agent can ask for.

| Path                        | What                                                                           |
| --------------------------- | ------------------------------------------------------------------------------ |
| `cmd/skit`, `internal/cli`  | The command line and stdio MCP entrypoint.                                     |
| `cmd/skitd`                 | Self-hosted remote vault daemon, live `Now` hub, web UI, and Dockerfile.       |
| `sessionkit/`               | The engine: Claude & Antigravity transcripts, stats, archive, search, sync.    |
| `client/SessionVisualizer/` | The Mac app, a Swift package with no external dependencies (Mermaid/HTML/App). |
| `plugins/skit/`             | Antigravity plugin bundle (`skit mcp` + inline MCP App UI + skill).            |
| `test/integration/`         | The end-to-end suite: the real binary in a throwaway home.                     |
| `docs/`                     | The source of truth: tenets, principles, ADRs, `skitd` guide, format specs.    |

Where to read next:

- [`docs/tenets.md`](docs/tenets.md): the beliefs that settle trade-offs here, in priority order.
- [`docs/architecture.md`](docs/architecture.md) and [`docs/design-principles.md`](docs/design-principles.md): how it is
  put together and why.
- [`docs/plan-v0.md`](docs/plan-v0.md): what is done and what is next.
- [`docs/skitd.md`](docs/skitd.md): self-hosting `skitd` with Docker Compose and syncing across Macs and mobile.
- [`docs/antigravity.md`](docs/antigravity.md): how Antigravity transcripts, checkpoints, deliverables and swarms map
  into the engine.
- [`docs/`](docs/README.md): everything else, including what is known about Claude Code's and Antigravity's transcript
  formats.

## Contributing

Bug reports and fixes are welcome. [`CONTRIBUTING.md`](CONTRIBUTING.md) says how to build and test, what a change needs,
and what must never be committed (anyone's real sessions).

## License

[MIT](LICENSE). Claude and Claude Code are trademarks of Anthropic; Antigravity and Gemini are trademarks of Google;
this project is independent of both.
