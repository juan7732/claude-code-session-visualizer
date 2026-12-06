import Foundation

/// The sessions at work and what each is doing at this moment: `GET /v0/now` (`skit now`).
/// The engine reads Claude Code's files about its running processes and the last records of
/// each transcript; the app asks every few seconds while it shows them.
public struct NowReport: Codable, Sendable, Equatable {
    /// The moment the engine looked.
    public var at: Date
    public var windowMinutes: Int
    /// Name of the machine answering (`mbp-1`, `air`, `jojo-3`).
    public var device: String?
    /// Personal Macs reporting live Now state (#25).
    @EmptyWhenNull public var devices: [DeviceStatus]
    /// Sessions that did something in the window, the latest first.
    @EmptyWhenNull public var sessions: [Session]
    /// Sessions whose process runs and that did nothing in the window.
    public var runningOutsideWindow: Int

    enum CodingKeys: String, CodingKey {
        case at, device, devices, sessions
        case windowMinutes = "window_minutes"
        case runningOutsideWindow = "running_outside_window"
    }

    /// One machine reporting live Now state (#25).
    public struct DeviceStatus: Codable, Sendable, Equatable, Identifiable {
        public var id: String { device }
        public var device: String
        public var updatedAt: Date
        public var stale: Bool?
        public var active: Int
        public var inWindow: Int

        enum CodingKeys: String, CodingKey {
            case device, stale, active
            case updatedAt = "updated_at"
            case inWindow = "in_window"
        }
    }

    /// What a session is doing.
    public enum State: String, Codable, Sendable, Equatable {
        /// The model is being asked or is answering.
        case model
        /// One or more tool calls are running (a subagent is a tool call).
        case tool
        /// Claude Code says it waits for the person inside a turn: a permission, a question.
        case blocked
        /// The agent stopped, and subagents it started still run.
        case background
        /// The turn is over; it waits for the next prompt.
        case you
        /// No process runs it.
        case closed
        /// A state this app does not know yet.
        case unknown

        public init(from decoder: Decoder) throws {
            self = State(rawValue: try decoder.singleValueContainer().decode(String.self)) ?? .unknown
        }
    }

    public struct Session: Codable, Sendable, Equatable, Identifiable {
        public var id: String
        /// "claude" or "antigravity".
        public var harness: String?
        /// The slug Claude Code files the session under; empty for a process with no transcript yet.
        public var project: String?
        /// Machine where this session runs (`mbp-1`, `air`, etc.; #25).
        public var originHost: String?
        /// True when reported by another personal Mac via `skitd` (#25).
        public var remote: Bool?
        /// True when `skitd` already holds an archived copy of this session (#25).
        public var vaulted: Bool?
        /// Where the session started; `workDir` is where its last record was written from.
        public var cwd: String?
        public var workDir: String?
        public var title: String?
        /// A Claude Code process has the session open. `name`, `entrypoint`, `pid` and
        /// `processStatus` are that process's own.
        public var running: Bool
        public var name: String?
        public var entrypoint: String?
        public var pid: Int?
        public var processStatus: String?
        public var state: State
        /// When it began doing what `state` says.
        public var since: Date
        /// Claude Code's word for what a blocked session waits for.
        public var waitingFor: String?
        /// Latest `update_focus` phrase reported by an active Antigravity turn.
        public var focus: String?
        /// The calls running now, oldest first.
        @EmptyWhenNull public var tools: [Tool]
        /// The call that came back last: what the model is looking at while it works.
        public var lastTool: Tool?
        /// The calls that are out answer at once as a rule and have been out for a while: the engine
        /// suspects a permission prompt nobody answered. A guess, to be worded as one.
        public var maybeWaitingForPermission: Bool?
        public var subagentsRunning: Int?
        /// The first line of what the agent last said when it stopped.
        public var said: String?
        public var lastPrompt: String?
        public var lastAt: Date
        public var model: String?
        public var cache: Cache?
        /// The editor window or the terminal a running session is in, when the engine found it.
        public var host: Host?
        public var bytes: Int?

        enum CodingKeys: String, CodingKey {
            case id, harness, project, remote, vaulted, cwd, title, running, name, entrypoint, pid, state, since, focus, tools, said, model, cache, host, bytes
            case originHost = "origin_host"
            case workDir = "work_dir"
            case lastTool = "last_tool"
            case maybeWaitingForPermission = "maybe_waiting_for_permission"
            case processStatus = "process_status"
            case waitingFor = "waiting_for"
            case subagentsRunning = "subagents_running"
            case lastPrompt = "last_prompt"
            case lastAt = "last_at"
        }
    }

    /// Where a running session's process lives.
    public struct Host: Codable, Sendable, Equatable {
        /// "editor" (the extension, or `claude` in the editor's own terminal) or "terminal".
        public var kind: String
        /// The application's name, and its bundle when the process tree showed one.
        public var app: String
        public var appPath: String?
        /// What to open with the application to bring that window forward: a workspace file or a
        /// folder. Nil when the window cannot be named; opening the application is then all there is.
        public var open: String?
        @EmptyWhenNull public var folders: [String]
        /// False when the window was chosen because it has the session's folder open, not found from its process.
        public var sure: Bool

        enum CodingKeys: String, CodingKey {
            case kind, app, open, folders, sure
            case appPath = "app_path"
        }
    }

    /// A tool call: one that has not come back, or the last one that did (`endedAt`, `failed`).
    public struct Tool: Codable, Sendable, Equatable, Identifiable {
        public var id: String
        public var name: String
        public var summary: String?
        public var since: Date
        public var endedAt: Date?
        public var failed: Bool?

        enum CodingKeys: String, CodingKey {
            case id, name, summary, since, failed
            case endedAt = "ended_at"
        }
    }

    /// The prompt cache as the session's last request left it.
    public struct Cache: Codable, Sendable, Equatable {
        /// True for Gemini's server-side implicit cache (no write surcharge, soft ~1h window).
        public var implicit: Bool?
        public var readTokens: Int
        public var writtenTokens: Int
        public var uncachedTokens: Int
        /// The part of the last request's input that was read from the cache.
        public var hitRatio: Double
        /// What the next prompt pays for in full once the cache is gone.
        public var contextTokens: Int
        /// The lifetime of the last write: 300 or 3600 seconds, 0 when not known.
        public var ttlSeconds: Int
        public var lastRequestAt: Date
        /// The last request's time plus the lifetime; nil when the lifetime is not known.
        public var expiresAt: Date?
        public var secondsLeft: Int

        enum CodingKeys: String, CodingKey {
            case implicit
            case readTokens = "read_tokens"
            case writtenTokens = "written_tokens"
            case uncachedTokens = "uncached_tokens"
            case hitRatio = "hit_ratio"
            case contextTokens = "context_tokens"
            case ttlSeconds = "ttl_seconds"
            case lastRequestAt = "last_request_at"
            case expiresAt = "expires_at"
            case secondsLeft = "seconds_left"
        }
    }
}
