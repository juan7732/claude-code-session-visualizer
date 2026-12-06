# Now: what the sessions at work are doing

M20. `skit now` and the Now page list every session that did something in the last hour and say, for each, what it is
doing at this moment and how long its prompt cache will last.

```
skit now                     sessions at work in the last 60 minutes
skit now --minutes 240       a wider window
GET /v0/now?minutes=
```

This takes back a decision: live tailing was declined on 2026-11-09. It is done here without tailing: the engine is
asked every few seconds and reads only the end of the transcripts that changed.

## What was measured first (2026-11-11)

On this Mac, 17 transcripts, one of them a session running at the time:

- **Claude Code keeps a file per running process**, `~/.claude/sessions/<pid>.json`: the session id, the directory it
  started in, its own name for the session ("tools-77"), `entrypoint` ("claude-vscode", "cli"), `status` (`busy`,
  `idle`, `waiting`), `statusUpdatedAt`, and `waitingFor` when it waits (its binary writes "dialog open", "input
  needed", "sandbox request", "worker request", or what the open dialog names). It is not removed when a process dies
  badly, so a process is asked for by signal 0 before its file is believed.
- **What exactly it is doing is in the last records of its transcript**: a `tool_use` with no result yet is a tool
  running, and says which and since when; a last record that is the person's or a tool's means the model is being asked;
  an answer that stopped without asking for a tool ended the turn, and its text is what the agent last said.
  `last-prompt` and `ai-title` records are written every few records, so a turn of hundreds of actions does not hide the
  prompt that started it. On five transcripts all of this lay within the last 32 kB. The running session's transcript
  was 115 MB.
- **A waiting permission prompt is not in a transcript.** How a call was allowed is written on its result
  (`permissionDecision`: config, hook, user_temporary), after the fact. A prompt that is still open shows only as the
  process's `status: waiting`.
- **How long a cache lives is on every request.** A request's usage splits what it wrote to the cache into
  `ephemeral_5m_input_tokens` and `ephemeral_1h_input_tokens`. All 2,211 requests here wrote one-hour entries; 7 wrote
  nothing. A transcript that keeps copies of its requests (`api-request` records) also says when each was sent.
- **Subagents still running**: `subagents/agent-<id>.meta.json` gets `finished: true` when one is done.

## What a session is doing

`state` is one of:

| State        | Means                                                          | `since`                      |
| ------------ | -------------------------------------------------------------- | ---------------------------- |
| `model`      | the model is being asked or is answering                       | the last record handed to it |
| `tool`       | one or more tool calls are out (`tools`: name, summary, since) | the oldest call still out    |
| `blocked`    | Claude Code says it waits for the person inside a turn         | when the process said so     |
|              | (`waiting_for`, in its words)                                  |                              |
| `background` | the agent stopped, and subagents it started have not finished  | when it stopped              |
| `you`        | the turn is over (`said`: the first line of what it last said) | when it stopped              |
| `closed`     | no process has the session open; it can be resumed             | its last record              |

Two things the transcript does say about waiting, added after Juan's pass (2026-11-11), who never saw "needs you" on a
card while VS Code was asking him for a permission:

- A call that is itself a question to the person, `AskUserQuestion` or `ExitPlanMode`, makes the session `blocked` with
  `waiting_for` "an answer to its question" or "your word on its plan", whatever the process says.
- `maybe_waiting_for_permission`: the calls that are out only read or edit files, which answer within a moment, and have
  been out for ten seconds. The likeliest reason is a permission prompt. It is a guess and is worded as one ("Editing a
  file, or waiting for your permission"); the state stays `tool`. Nothing of the kind can be said of a shell command,
  which may take as long as it likes.

`last_tool` is the call whose result came back last, with when it ended and whether it failed: what the model is looking
at while the state is `model`.

The process is believed for whether work is going on, the transcript for what the work is. They are written by different
parts of Claude Code, and after a turn was interrupted they disagree for good: the transcript ends on a call that will
never come back, and the process is idle. That reads as `you`, since the moment the process went idle. Busy with a
transcript whose last turn ended is `model`: the next turn has begun and is not written yet.

Each session also carries its `title`, `last_prompt`, the process's `name`, `entrypoint` and `pid`, `cwd` (where it
started) and `work_dir` (where its last record was written from), `model`, `last_at` and the transcript's size.

A session is in the window by when its transcript was last written, which costs a `stat` and no read. Processes that run
and were quiet for longer are counted in `running_outside_window`. A process whose session has no transcript yet (just
opened, nothing asked) is listed from its file alone.

## The prompt cache

`cache` is read off the last request of the main conversation:

- how much of its input was read from the cache, written to it, and neither; `hit_ratio`; and `context_tokens`, which is
  what the next prompt pays for in full once the cache is gone;
- `ttl_seconds`: the lifetime of the last write the tail shows, 300 or 3600 (where a request wrote both kinds, 300: the
  conversation is what the short one holds), 0 when no request in the tail wrote anything;
- `last_request_at`: when the last request was sent, or, in a transcript that keeps no copies of its requests, when it
  was answered;
- `expires_at` = `last_request_at` + `ttl_seconds`, and `seconds_left` at the moment asked.

So expiry is told from the last request alone, which was the plan's question. It rests on one thing a transcript cannot
show: that reading an entry refreshes it. That is how the cache is documented to behave, and it is why every request of
a busy session pushes the end back. A subagent's requests keep their own cache warm, not the session's.

## What it costs to keep current

Each answer lists `~/.claude/projects` (a `stat` per transcript), reads the few process files, and reads the **tail** of
each transcript in the window that changed since the last answer: the last megabyte, four times more (up to 16 MB) only
when that megabyte holds no request, as when one line is a 3 MB image. `skit serve` keeps what it read by size and time,
so an unchanged transcript is not read again. On this Mac `skit now` answers in about 20 ms with a 115 MB transcript
running.

The app asks every 3 seconds while the Now page shows and every 10 seconds otherwise (for the count on the rail, the
reminders, and the mark on Refresh). The clocks on the cards count by themselves between two answers.

## The page

A card reads at two distances. Its left edge says whose move it is and holds still: indigo while the session is at work,
amber when the move is the person's, red when it is blocked inside a turn, grey when closed. The line at the top says
what kind of work, with an icon and a hue of its own that change with it: thinking, running a command, reading or
searching files, editing a file, on the web or a connector, a subagent. Amber and red are never used for a kind of work.
While the model thinks, the card keeps the call it has just had back ("after Bash …").

A card per session: a colour and a line for the state with a running clock, the title, what is running or what was last
said, what was last asked, and the cache as a bar that empties ("Warm for 58m · 100% from cache · 620k context"), green
until the reminder time, amber inside it, grey with "the next prompt pays for 513k" once expired. Running sessions come
first, in the order their processes started, so cards do not trade places as sessions take turns writing; closed ones
follow, the latest first. The window is an hour, four hours or a day.

**Reminders.** On by default (Settings › General › Now: "Remind me before a warm prompt cache expires"). Every session
in the window with a live warm cache is armed automatically for one notification when its cache has five minutes left
(2, 5, 10 or 15: Settings › General › Now), and moves that notification each time the engine reports a later end. A
card's bell mutes or unmutes that session when default reminders are on, and opts in per card when default reminders are
off. Notification permission is requested on launch once onboarding has been seen (and when enabling reminders in
Settings or on a card). Notifications are delivered as `.timeSensitive`, and when a warm cache enters its lead window
the app also bounces its Dock icon and plays the alert sound so Focus or ad-hoc signing cannot silence it. System
notifications need the installed app; run from the build directory, the Dock bounce and sound still alert while the app
is open.

**Menu bar timer.** Enabled by default (Settings › General › Now: "Show active sessions and cache timer in the menu
bar", and hidden during snapshots and exercises). The menu bar item shows a compact live countdown of the
soonest-expiring warm prompt cache (for example `4m` or `48m`), or the active session count when no warm cache is
ticking. Clicking it opens a window popover listing active sessions and closed sessions whose cache is still warm, with
each session's title and project, live state badge, remaining cache bar and countdown, bell toggle, `Keep Warm…`,
`Open in VS Code` / `Show Terminal`, and a button to bring the main `SessionVisualizer` window forward on `Now`.

**Keep Warm.** Clicking `Keep Warm…` on a card or in the menu bar popover opens an inline composer pre-filled with
`"I need a little bit more time to review this"`. The text is editable and is never sent automatically; it acts only
when the person clicks the confirmation button:

- When the session is `closed` and the `claude` CLI is available (`~/.local/bin/claude`, `/opt/homebrew/bin/claude`,
  `/usr/local/bin/claude`, or `PATH`), `Send via Claude CLI` runs `claude --resume <id> -p <message>` in the session's
  `cwd` and refreshes `Now` when it finishes.
- When a live editor or terminal already holds the session open (where external `--resume` cannot append in place) or
  `claude` is not installed, `Copy & Open in <Host>` (or `Copy Message` when there is no host) copies the edited message
  to the clipboard and brings the host window forward via `HostOpener` so the person can paste and press Return.

**Refresh (⌘R)**, by the back and forward arrows, on every page: the sessions, and whatever the page in front shows,
read again. The app reads a session once when it is opened; the button carries a dot when the session in front has moved
on since (the engine's `last_at` is later than the document's).

## Back to the editor (M21)

A running session carries `host`: where its process lives, so a card can take the person back to it.

```json
"host": { "kind": "editor", "app": "Visual Studio Code", "app_path": "/Applications/Visual Studio Code.app",
          "open": "/Users/me/ws/tools.code-workspace", "folders": ["/Users/me/ws/tools", "…"], "sure": true }
```

**Which window**, as measured with two VS Code windows on two workspaces (2026-11-11):

- Each window's Claude Code extension listens on a port and writes `~/.claude/ide/<port>.lock` with that window's
  workspace folders and the editor's name. (The file also holds a token, which is never read out.)
- A session of the extension is a child process of that window's extension host, and the extension host is the process
  that listens on that port. So: the session's parent, the ports it listens on, the lock with one of them. That is
  exact, and it does not look at folders: two windows can have the same folder open.
- `claude` run in the editor's own terminal is told the port in `CLAUDE_CODE_SSE_PORT`; its parents are a terminal host
  all windows share. A port no lock has is a leftover and is ignored.
- Only when neither says: the window that has the session's folder open (the deepest folder wins), and `sure` is false.

**What brings it forward.** An editor asked to open a workspace it already has open raises that window instead of making
another: checked, both ways, with the two windows. For a window on one folder that folder is opened. For a window on
several, the workspace file is needed (opening one of its folders would make a new window on that folder alone): the
editor's own record of its open windows (`~/Library/Application Support/Code/User/globalStorage/storage.json`) is
searched for the workspace that lists exactly the lock's folders, then the folders' own directories for a
`.code-workspace` file that does. When none is found `open` is empty and only the application can be brought forward.

**A terminal.** A session whose nearest ancestor inside an application bundle is not an editor has `kind: "terminal"`
and that application. The application can be brought forward; which of its windows or tabs runs the session cannot be
told from outside. A process with no such ancestor (under a multiplexer, started by a daemon) has no host, unless an
editor window has its folder open.

The engine asks `ps` (parent and executable, environment) and `lsof` (listening ports): once per session process, kept
for half a minute. Both ship with macOS; skit is built without cgo, so the system calls behind them are out of reach.
Without `lsof` the answer falls back to the folder and says so.

In the app: "Open in VS Code" (or "Show Terminal") on each card of a running session, in the card's menu, in an open
session's More menu, in Session › Open in VS Code (⌥⌘E) and in the palette. The app opens `open` with `app_path`; the
engine launches nothing. A card's "Details" is what "Open" was: the session in this app.

## Limits

- Only Visual Studio Code was there to measure. Cursor, Windsurf, VSCodium and VS Code Insiders are VS Code's kin and
  are handled the same way from their own folder of state; none was tried.
- A terminal's own window or tab is not raised, only its application.

- **A permission prompt in VS Code is not seen as such.** Claude Code does not mark the process as waiting while the
  editor's own dialog is open (Juan's pass, 2026-11-11). For a file tool the engine guesses after ten seconds
  (`maybe_waiting_for_permission`); a shell command that waits to be allowed reads as a command that is running. In a
  terminal the dialog is Claude Code's own, and the process says it waits.
- Background shell commands are not counted: a session that stopped with one still running reads as `you`.
- A subagent that wrote nothing for half an hour is not counted as running: one that was interrupted never gets its
  `finished`.
- An open session's page does not follow by itself. Refresh reads it again; whether it should follow a running session,
  and how (a 100 MB session is not free to read every few seconds), is open.
- A notification is scheduled by the app: quit the app and the last one scheduled stands, even if the session went on
  working and its cache now ends later.
