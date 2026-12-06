import Foundation

// The shapes `skit serve` returns under /v0, as far as the client reads them.
// They are the CLI's `--json` shapes (ADR 0004): fields are only ever added, so
// anything newer than the first /v0 is optional here and an older engine still
// decodes.
//
// Keys are spelled out in CodingKeys instead of using the decoder's snake_case
// conversion: that conversion also rewrites dictionary keys, and note keys
// ("tool:toolu_01AbC") and session ids must arrive exactly as written.

/// A list that an older engine may send as `null` (Go's empty slice) or leave
/// out. Either way it is empty here, so a view never has to ask.
@propertyWrapper
public struct EmptyWhenNull<Element: Codable & Sendable & Equatable>: Codable, Sendable, Equatable {
    public var wrappedValue: [Element]

    public init(wrappedValue: [Element]) {
        self.wrappedValue = wrappedValue
    }

    public init(from decoder: Decoder) throws {
        let container = try decoder.singleValueContainer()
        wrappedValue = container.decodeNil() ? [] : try container.decode([Element].self)
    }

    public func encode(to encoder: Encoder) throws {
        var container = encoder.singleValueContainer()
        try container.encode(wrappedValue)
    }
}

extension KeyedDecodingContainer {
    /// A missing key is an empty list too.
    public func decode<Element>(_ type: EmptyWhenNull<Element>.Type, forKey key: Key) throws -> EmptyWhenNull<Element> {
        try decodeIfPresent(type, forKey: key) ?? EmptyWhenNull(wrappedValue: [])
    }
}

/// `GET /v0`: the routes this engine serves.
public struct RouteList: Codable, Sendable, Equatable {
    public var version: String
    public var routes: [String]
}

/// `GET /v0/status`.
public struct EngineStatus: Codable, Sendable, Equatable {
    public var version: String
    public var uptime: String
    public var claudeDir: String
    public var antigravityDir: String?
    public var skitHome: String
    public var index: IndexCounts
    @EmptyWhenNull public var live: [LiveSession]
    public var sessionsOnDisk: Int
    public var antigravitySessionsOnDisk: Int?
    public var cachedSessions: Int?

    enum CodingKeys: String, CodingKey {
        case version
        case uptime
        case claudeDir = "claude_dir"
        case antigravityDir = "antigravity_dir"
        case skitHome = "skit_home"
        case index
        case live
        case sessionsOnDisk = "sessions_on_disk"
        case antigravitySessionsOnDisk = "antigravity_sessions_on_disk"
        case cachedSessions = "cached_sessions"
    }
}

public struct IndexCounts: Codable, Sendable, Equatable {
    public var sessions: Int
    public var archived: Int
    public var segments: Int
    public var bytes: Int64
}

/// A running Claude Code process, from `~/.claude/sessions/<pid>.json`.
public struct LiveSession: Codable, Sendable, Equatable, Identifiable {
    public var pid: Int
    public var sessionId: String?
    public var cwd: String?
    public var name: String?
    public var status: String?
    public var version: String?
    public var waitingFor: String?
    public var kind: String?
    public var entrypoint: String?
    public var startedAt: Int64?
    public var updatedAt: Int64?
    public var statusUpdatedAt: Int64?
    public var id: Int { pid }

    enum CodingKeys: String, CodingKey {
        case pid, cwd, name, status, version, kind, entrypoint
        case sessionId = "session_id"
        case waitingFor = "waiting_for"
        case startedAt = "started_at"
        case updatedAt = "updated_at"
        case statusUpdatedAt = "status_updated_at"
    }
}

/// A pull request associated with a session.
public struct PRLink: Codable, Sendable, Equatable {
    public var prNumber: Int
    public var prUrl: String
    public var prRepository: String

    enum CodingKeys: String, CodingKey {
        case prNumber = "pr_number"
        case prUrl = "pr_url"
        case prRepository = "pr_repository"
    }
}

/// A session's numbers: one row of `GET /v0/sessions`, and with the context
/// curve, `GET /v0/sessions/{id}/stats`.
public struct SessionSummary: Codable, Sendable, Equatable, Identifiable {
    public var id: String
    public var harness: String?
    public var path: String?
    public var project: String?
    public var title: String
    public var slug: String?
    public var cwd: String?
    public var cwds: [String]?
    public var gitBranch: String?
    public var claudeCodeVersions: [String]?
    public var firstAt: Date
    public var lastAt: Date
    public var duration: String
    /// The part of `duration` spent inside turns; the rest waited for the human.
    public var inTurns: String?
    public var partial: Bool?
    public var battleId: String?
    public var winningConversationId: String?
    public var parentSessionId: String?
    public var childSessionIds: [String]?
    public var originHost: String?
    public var recovered: Bool?

    public var prompts: Int
    public var turns: Int
    public var systemTurns: Int
    public var inferredTurns: Int?
    public var rewoundTurns: Int?
    public var rewoundActions: Int?
    /// API requests: the session's actions, subagents included.
    public var requests: Int
    public var toolCalls: Int
    public var toolErrors: Int
    public var images: Int
    public var compactions: Int
    public var apiErrors: Int
    public var subagents: Int
    public var branches: Int
    /// Blocks the IDE or Claude Code injected into prompts; attachments it added.
    public var injectedBlocks: Int?
    public var attachments: Int?

    public var usage: Usage
    public var cacheHitRatio: Double
    @EmptyWhenNull public var models: [NameCount]
    @EmptyWhenNull public var tools: [ToolCount]
    public var compactionList: [CompactionInfo]?
    public var prLinks: [PRLink]?

    /// API-equivalent USD value computed from `~/.sessionkit/pricing.json`, when every model matched.
    public var costUsd: Double?
    /// Net USD saved by prompt caching (full input rate minus cache-read cost and write surcharge).
    public var cacheSavedUsd: Double?
    /// Real models in the session that had no rule in `pricing.json` (`costUsd` is then nil).
    public var unknownCostModels: [String]?
    /// Claude Code's own figure, when the transcript carries one.
    public var claudeCodeCostUsd: Double?
    public var linesAdded: Int?
    public var linesRemoved: Int?

    /// The context-window size at each action, in order (stats only).
    public var context: [ContextPoint]?
    /// The source transcript is gone; this row comes from the archive.
    public var archivedOnly: Bool?
    /// How many actions each prompt of the human's started, in order.
    public var shape: [Int]?
    /// Where the wall time went, in seconds (`skit time`, without its lists).
    public var time: TimeTotals?

    enum CodingKeys: String, CodingKey {
        case id
        case harness
        case path
        case project
        case title
        case slug
        case cwd
        case cwds
        case gitBranch = "git_branch"
        case claudeCodeVersions = "claude_code_versions"
        case firstAt = "first_at"
        case lastAt = "last_at"
        case duration
        case inTurns = "in_turns"
        case partial
        case battleId = "battle_id"
        case winningConversationId = "winning_conversation_id"
        case parentSessionId = "parent_session_id"
        case childSessionIds = "child_session_ids"
        case originHost = "origin_host"
        case recovered
        case prompts
        case turns
        case systemTurns = "system_turns"
        case inferredTurns = "inferred_turns"
        case rewoundTurns = "rewound_turns"
        case rewoundActions = "rewound_actions"
        case requests
        case toolCalls = "tool_calls"
        case toolErrors = "tool_errors"
        case images
        case compactions
        case apiErrors = "api_errors"
        case subagents
        case branches
        case injectedBlocks = "injected_blocks"
        case attachments
        case usage
        case cacheHitRatio = "cache_hit_ratio"
        case models
        case tools
        case compactionList = "compaction_list"
        case prLinks = "pr_links"
        case costUsd = "cost_usd"
        case cacheSavedUsd = "cache_saved_usd"
        case unknownCostModels = "unknown_cost_models"
        case claudeCodeCostUsd = "claude_code_cost_usd"
        case linesAdded = "lines_added"
        case linesRemoved = "lines_removed"
        case context
        case archivedOnly = "archived_only"
        case shape
        case time
    }
}

public struct Usage: Codable, Sendable, Equatable {
    public var inputTokens: Int
    public var outputTokens: Int
    public var cacheCreationInputTokens: Int
    public var cacheReadInputTokens: Int

    public init(inputTokens: Int = 0, outputTokens: Int = 0, cacheCreationInputTokens: Int = 0, cacheReadInputTokens: Int = 0) {
        self.inputTokens = inputTokens
        self.outputTokens = outputTokens
        self.cacheCreationInputTokens = cacheCreationInputTokens
        self.cacheReadInputTokens = cacheReadInputTokens
    }

    enum CodingKeys: String, CodingKey {
        case inputTokens = "input_tokens"
        case outputTokens = "output_tokens"
        case cacheCreationInputTokens = "cache_creation_input_tokens"
        case cacheReadInputTokens = "cache_read_input_tokens"
    }
}

public struct NameCount: Codable, Sendable, Equatable {
    public var name: String
    public var count: Int
}

public struct ToolCount: Codable, Sendable, Equatable {
    public var name: String
    public var calls: Int
    public var errors: Int
}

public struct CompactionInfo: Codable, Sendable, Equatable {
    public var at: Date
    public var trigger: String?
    public var preTokens: Int
    public var postTokens: Int

    enum CodingKeys: String, CodingKey {
        case at
        case trigger
        case preTokens = "pre_tokens"
        case postTokens = "post_tokens"
    }
}

public struct ContextPoint: Codable, Sendable, Equatable {
    public var index: Int
    public var turn: Int
    public var at: Date
    public var tokens: Int
    public var cacheRead: Int
    public var output: Int

    enum CodingKeys: String, CodingKey {
        case index
        case turn
        case at
        case tokens
        case cacheRead = "cache_read"
        case output
    }
}

/// What the human added to a session: `GET /v0/sessions/{id}/annotations`.
public struct Annotation: Codable, Sendable, Equatable {
    public var pinned: Bool
    @EmptyWhenNull public var tags: [String]
    /// Keyed by what the note is about: "session", "turn:3", "action:60", "tool:<id>".
    public var notes: [String: String]
    public var updatedAt: Date?

    public init(pinned: Bool = false, tags: [String] = [], notes: [String: String] = [:], updatedAt: Date? = nil) {
        self.pinned = pinned
        self.tags = tags
        self.notes = notes
        self.updatedAt = updatedAt
    }

    public init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        pinned = try container.decodeIfPresent(Bool.self, forKey: .pinned) ?? false
        _tags = try container.decode(EmptyWhenNull<String>.self, forKey: .tags)
        notes = try container.decodeIfPresent([String: String].self, forKey: .notes) ?? [:]
        updatedAt = try container.decodeIfPresent(Date.self, forKey: .updatedAt)
    }

    enum CodingKeys: String, CodingKey {
        case pinned
        case tags
        case notes
        case updatedAt = "updated_at"
    }
}

/// The body of `PATCH /v0/sessions/{id}/annotations`. Nil fields are left alone;
/// a note set to "" is removed.
public struct AnnotationPatch: Codable, Sendable, Equatable {
    public var pinned: Bool?
    public var addTags: [String]?
    public var removeTags: [String]?
    public var notes: [String: String]?

    public init(pinned: Bool? = nil, addTags: [String]? = nil, removeTags: [String]? = nil, notes: [String: String]? = nil) {
        self.pinned = pinned
        self.addTags = addTags
        self.removeTags = removeTags
        self.notes = notes
    }

    enum CodingKeys: String, CodingKey {
        case pinned
        case addTags = "add_tags"
        case removeTags = "remove_tags"
        case notes
    }
}

/// One result of `POST /v0/archive`.
public struct ArchiveResult: Codable, Sendable, Equatable {
    public var id: String
    public var project: String
    /// archived | updated | unchanged | failed
    public var action: String
    public var records: Int
    public var bytes: Int64
    public var path: String
    public var kept: [String]?
}

/// `skit service status --json`: the background agent that keeps `skit serve` running.
public struct ServiceStatus: Codable, Sendable, Equatable {
    public var supported: Bool
    public var installed: Bool
    public var running: Bool
    public var pid: Int?
    public var label: String
    public var plist: String?
    public var binary: String?
    public var binaryExists: Bool?
    public var log: String?
    public var detail: String?

    enum CodingKeys: String, CodingKey {
        case supported
        case installed
        case running
        case pid
        case label
        case plist
        case binary
        case binaryExists = "binary_exists"
        case log
        case detail
    }
}

/// Where a session's wall time went: `GET /v0/sessions/{id}/time` (`skit time`).
/// Seconds throughout, and the parts add up: the wall is waiting for you,
/// waiting for background work and the turns; the turns are the model, tools,
/// subagents and waiting for a hand-back.
public struct SessionTime: Codable, Sendable, Equatable {
    public var id: String
    public var firstAt: Date
    public var lastAt: Date
    public var wall: Double
    /// Outside turns, before a prompt of the human's.
    public var waitingForYou: Double
    /// Outside turns, before a turn a notification started.
    public var waitingForBackground: Double
    public var inTurns: Split
    @EmptyWhenNull public var turns: [TurnTime]
    @EmptyWhenNull public var chapters: [Relations.Chapter]
    @EmptyWhenNull public var slowestCalls: [SlowCall]
    @EmptyWhenNull public var longestWaits: [Wait]

    enum CodingKeys: String, CodingKey {
        case id, turns, chapters
        case firstAt = "first_at"
        case lastAt = "last_at"
        case wall = "wall_seconds"
        case waitingForYou = "waiting_for_you_seconds"
        case waitingForBackground = "waiting_for_background_seconds"
        case inTurns = "in_turns"
        case slowestCalls = "slowest_calls"
        case longestWaits = "longest_waits"
    }

    /// Time inside turns. The model: waiting for its response, thinking and
    /// writing. Tools: calls running, a wait for permission included. Waiting:
    /// after the agent spoke, until a hand-back or a notification.
    public struct Split: Codable, Sendable, Equatable {
        public var seconds: Double
        public var model: Double
        public var tools: Double
        public var subagents: Double
        public var waiting: Double

        enum CodingKeys: String, CodingKey {
            case seconds
            case model = "model_seconds"
            case tools = "tools_seconds"
            case subagents = "subagents_seconds"
            case waiting = "waiting_seconds"
        }
    }

    public struct TurnTime: Codable, Sendable, Equatable {
        public var turn: Int
        public var origin: String
        public var at: Date
        public var end: Date
        public var actions: Int
        public var seconds: Double
        public var model: Double
        public var tools: Double
        public var subagents: Double
        public var waiting: Double

        enum CodingKeys: String, CodingKey {
            case turn, origin, at, end, actions, seconds
            case model = "model_seconds"
            case tools = "tools_seconds"
            case subagents = "subagents_seconds"
            case waiting = "waiting_seconds"
        }
    }

    public struct SlowCall: Codable, Sendable, Equatable {
        public var toolId: String
        public var action: Int
        public var turn: Int
        public var at: Date
        public var name: String
        public var summary: String?
        public var seconds: Double
        public var subagent: Bool?
        public var isError: Bool?

        enum CodingKeys: String, CodingKey {
            case action, turn, at, name, summary, seconds, subagent
            case toolId = "tool_id"
            case isError = "is_error"
        }
    }

    /// A stretch between two turns; `whom` is "you" or "background".
    public struct Wait: Codable, Sendable, Equatable {
        public var afterTurn: Int
        public var beforeTurn: Int
        public var at: Date
        public var end: Date
        public var seconds: Double
        public var whom: String

        enum CodingKeys: String, CodingKey {
            case at, end, seconds
            case afterTurn = "after_turn"
            case beforeTurn = "before_turn"
            case whom = "for"
        }
    }
}

/// An image in a session, without its bytes: `GET /v0/sessions/{id}/images` (`skit images`).
/// The bytes are on `/images/{index}`.
public struct SessionImage: Codable, Sendable, Equatable, Identifiable {
    public var index: Int
    public var turn: Int
    public var at: Date
    /// "prompt" (pasted or dropped by the human) or "tool_result" (a tool returned it).
    public var place: String
    /// The id of the subagent whose transcript holds the image; nil for the session's own.
    public var agent: String?
    public var toolId: String?
    public var mediaType: String
    /// Decoded size in bytes.
    public var size: Int

    public var id: Int { index }

    enum CodingKeys: String, CodingKey {
        case index, turn, at, size, agent
        case place = "where"
        case toolId = "tool_id"
        case mediaType = "media_type"
    }
}

/// Every session added up: `GET /v0/overview` (`skit overview`). Made from the
/// summaries the index keeps; days are days in `timezone`, the engine's own.
public struct Overview: Codable, Sendable, Equatable {
    public var sessions: Int
    public var timezone: String
    public var totals: Totals
    @EmptyWhenNull public var projects: [Project]
    @EmptyWhenNull public var days: [Day]
    @EmptyWhenNull public var hours: [WeekdayHour]
    @EmptyWhenNull public var tools: [ToolCount]
    @EmptyWhenNull public var models: [NameCount]
    public var cacheHitRatio: Double
    public var cacheRead: Int
    public var time: TimeTotals
    /// Sessions summarised before the index kept activity and since gone from disk: in the totals, on no day.
    public var withoutActivity: Int

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        sessions = try c.decode(Int.self, forKey: .sessions)
        timezone = try c.decode(String.self, forKey: .timezone)
        totals = try c.decode(Totals.self, forKey: .totals)
        _projects = try c.decode(EmptyWhenNull<Project>.self, forKey: .projects)
        _days = try c.decode(EmptyWhenNull<Day>.self, forKey: .days)
        _hours = try c.decodeIfPresent(EmptyWhenNull<WeekdayHour>.self, forKey: .hours) ?? EmptyWhenNull(wrappedValue: [])
        _tools = try c.decode(EmptyWhenNull<ToolCount>.self, forKey: .tools)
        _models = try c.decode(EmptyWhenNull<NameCount>.self, forKey: .models)
        cacheHitRatio = try c.decode(Double.self, forKey: .cacheHitRatio)
        cacheRead = try c.decode(Int.self, forKey: .cacheRead)
        time = try c.decode(TimeTotals.self, forKey: .time)
        withoutActivity = try c.decodeIfPresent(Int.self, forKey: .withoutActivity) ?? 0
    }

    enum CodingKeys: String, CodingKey {
        case sessions, timezone, totals, projects, days, hours, tools, models, time
        case cacheHitRatio = "cache_hit_ratio"
        case cacheRead = "cache_read_tokens"
        case withoutActivity = "sessions_without_activity"
    }

    public struct Totals: Codable, Sendable, Equatable {
        public var turns: Int
        public var systemTurns: Int
        public var actions: Int
        public var toolCalls: Int
        public var toolErrors: Int
        public var outputTokens: Int
        public var subagents: Int
        public var compactions: Int
        public var images: Int
        public var apiErrors: Int
        /// API-equivalent USD value from `pricing.json`, summed over `pricedSessions`.
        public var costUsd: Double?
        public var cacheSavedUsd: Double?
        public var pricedSessions: Int?
        public var unknownCostSessions: Int?
        /// Claude Code's own figure, over the sessions that recorded one.
        public var cost: Double
        public var sessionsWithCost: Int

        enum CodingKeys: String, CodingKey {
            case turns, actions, subagents, compactions, images
            case systemTurns = "system_turns"
            case toolCalls = "tool_calls"
            case toolErrors = "tool_errors"
            case outputTokens = "output_tokens"
            case apiErrors = "api_errors"
            case costUsd = "cost_usd"
            case cacheSavedUsd = "cache_saved_usd"
            case pricedSessions = "priced_sessions"
            case unknownCostSessions = "unknown_cost_sessions"
            case cost = "claude_code_cost_usd"
            case sessionsWithCost = "sessions_with_cost"
        }
    }

    /// One project's sessions added up. `project` is the slug Claude Code files it under.
    public struct Project: Codable, Sendable, Equatable, Identifiable {
        public var project: String
        public var cwd: String?
        public var sessions: Int
        public var actions: Int
        public var toolCalls: Int
        public var toolErrors: Int
        public var outputTokens: Int
        public var costUsd: Double?
        public var cacheSavedUsd: Double?
        public var pricedSessions: Int?
        public var unknownCostSessions: Int?

        public var id: String { project }

        enum CodingKeys: String, CodingKey {
            case project, cwd, sessions, actions
            case toolCalls = "tool_calls"
            case toolErrors = "tool_errors"
            case outputTokens = "output_tokens"
            case costUsd = "cost_usd"
            case cacheSavedUsd = "cache_saved_usd"
            case pricedSessions = "priced_sessions"
            case unknownCostSessions = "unknown_cost_sessions"
        }
    }

    /// One day, as "2026-11-07", with the sessions that did something on it and active in-turn time.
    public struct Day: Codable, Sendable, Equatable, Identifiable {
        public var day: String
        public var actions: Int
        public var toolCalls: Int
        public var toolErrors: Int
        public var outputTokens: Int
        public var seconds: Double
        public var model: Double
        public var tools: Double
        public var subagents: Double
        public var waiting: Double
        @EmptyWhenNull public var sessions: [String]

        public var id: String { day }

        public init(
            day: String, actions: Int = 0, toolCalls: Int = 0, toolErrors: Int = 0, outputTokens: Int = 0,
            seconds: Double = 0, model: Double = 0, tools: Double = 0, subagents: Double = 0, waiting: Double = 0,
            sessions: [String] = []
        ) {
            self.day = day
            self.actions = actions
            self.toolCalls = toolCalls
            self.toolErrors = toolErrors
            self.outputTokens = outputTokens
            self.seconds = seconds
            self.model = model
            self.tools = tools
            self.subagents = subagents
            self.waiting = waiting
            self.sessions = sessions
        }

        public init(from decoder: Decoder) throws {
            let c = try decoder.container(keyedBy: CodingKeys.self)
            day = try c.decode(String.self, forKey: .day)
            actions = try c.decodeIfPresent(Int.self, forKey: .actions) ?? 0
            toolCalls = try c.decodeIfPresent(Int.self, forKey: .toolCalls) ?? 0
            toolErrors = try c.decodeIfPresent(Int.self, forKey: .toolErrors) ?? 0
            outputTokens = try c.decodeIfPresent(Int.self, forKey: .outputTokens) ?? 0
            seconds = try c.decodeIfPresent(Double.self, forKey: .seconds) ?? 0
            model = try c.decodeIfPresent(Double.self, forKey: .model) ?? 0
            tools = try c.decodeIfPresent(Double.self, forKey: .tools) ?? 0
            subagents = try c.decodeIfPresent(Double.self, forKey: .subagents) ?? 0
            waiting = try c.decodeIfPresent(Double.self, forKey: .waiting) ?? 0
            _sessions = try c.decodeIfPresent(EmptyWhenNull<String>.self, forKey: .sessions) ?? EmptyWhenNull(wrappedValue: [])
        }

        enum CodingKeys: String, CodingKey {
            case day, actions, sessions, seconds
            case toolCalls = "tool_calls"
            case toolErrors = "tool_errors"
            case outputTokens = "output_tokens"
            case model = "model_seconds"
            case tools = "tools_seconds"
            case subagents = "subagents_seconds"
            case waiting = "waiting_seconds"
        }
    }

    /// One active cell in the 7x24 weekday-by-hour rhythm grid (`0 = Sunday .. 6 = Saturday`, `0 .. 23`).
    public struct WeekdayHour: Codable, Sendable, Equatable, Identifiable {
        public var weekday: Int
        public var hour: Int
        public var actions: Int
        public var seconds: Double
        public var sessions: Int

        public var id: String { "\(weekday)-\(hour)" }

        public init(weekday: Int, hour: Int, actions: Int = 0, seconds: Double = 0, sessions: Int = 0) {
            self.weekday = weekday
            self.hour = hour
            self.actions = actions
            self.seconds = seconds
            self.sessions = sessions
        }
    }
}

/// The split of `skit time` in seconds, as a session's summary and the overview carry it.
public struct TimeTotals: Codable, Sendable, Equatable {
    public var wall: Double
    public var waitingForYou: Double
    public var waitingForBackground: Double
    public var seconds: Double
    public var model: Double
    public var tools: Double
    public var subagents: Double
    public var waiting: Double

    enum CodingKeys: String, CodingKey {
        case seconds
        case wall = "wall_seconds"
        case waitingForYou = "waiting_for_you_seconds"
        case waitingForBackground = "waiting_for_background_seconds"
        case model = "model_seconds"
        case tools = "tools_seconds"
        case subagents = "subagents_seconds"
        case waiting = "waiting_seconds"
    }
}

/// A file some session touched, as it is on disk now, and every archived session that
/// touched it: `GET /v0/file` (`skit file`). The engine reads no other files.
public struct FileView: Codable, Sendable, Equatable {
    /// Where the file is on disk.
    public var path: String
    public var exists: Bool
    /// Why there is no text: "deleted", "binary", "directory", "unreadable".
    public var reason: String?
    public var bytes: Int?
    public var modified: Date?
    /// The content, at most two megabytes of it (`truncated` says so).
    public var text: String?
    public var truncated: Bool?
    @EmptyWhenNull public var sessions: [History]

    /// One session's dealings with the file. `raw` is the path as that session wrote it.
    public struct History: Codable, Sendable, Equatable, Identifiable {
        public var session: String
        public var title: String
        public var project: String
        public var raw: String
        public var reads: Int
        public var writes: Int
        public var firstAt: Date
        public var lastAt: Date

        public var id: String { session }

        enum CodingKeys: String, CodingKey {
            case session, title, project, raw, reads, writes
            case firstAt = "first_at"
            case lastAt = "last_at"
        }
    }
}

/// One Antigravity deliverable under `brain/<id>/*`: `GET /v0/artifacts` and `GET /v0/sessions/{id}/artifacts`.
public struct ArtifactItem: Codable, Sendable, Equatable, Identifiable {
    public var session: String
    public var harness: String?
    public var project: String
    public var sessionTitle: String
    public var name: String
    public var kind: String
    public var mediaType: String?
    public var bytes: Int64
    public var summary: String?
    public var userFacing: Bool
    public var requestFeedback: Bool?
    public var hasMermaid: Bool?
    public var writes: Int
    public var firstTurn: Int
    public var lastTurn: Int
    public var lastAction: Int
    public var updatedAt: Date

    public var id: String { session + "/" + name }

    enum CodingKeys: String, CodingKey {
        case session, harness, project, name, kind, bytes, summary, writes
        case sessionTitle = "session_title"
        case mediaType = "media_type"
        case userFacing = "user_facing"
        case requestFeedback = "request_feedback"
        case hasMermaid = "has_mermaid"
        case firstTurn = "first_turn"
        case lastTurn = "last_turn"
        case lastAction = "last_action"
        case updatedAt = "updated_at"
    }
}

/// One deliverable's metadata and text: `GET /v0/sessions/{id}/artifacts/{name}`.
public struct ArtifactContent: Codable, Sendable, Equatable {
    public var session: String
    public var name: String
    public var kind: String
    public var mediaType: String
    public var bytes: Int64
    public var summary: String?
    public var userFacing: Bool
    public var requestFeedback: Bool?
    public var hasMermaid: Bool?
    public var writes: Int
    public var firstTurn: Int
    public var lastTurn: Int
    public var lastAction: Int
    public var updatedAt: Date
    public var exists: Bool
    public var reason: String?
    public var text: String?
    public var truncated: Bool?

    enum CodingKeys: String, CodingKey {
        case session, name, kind, bytes, summary, writes, exists, reason, text, truncated
        case mediaType = "media_type"
        case userFacing = "user_facing"
        case requestFeedback = "request_feedback"
        case hasMermaid = "has_mermaid"
        case firstTurn = "first_turn"
        case lastTurn = "last_turn"
        case lastAction = "last_action"
        case updatedAt = "updated_at"
    }
}

/// Answer of `DELETE /v0/sessions/{id}` (`skit forget`).
public struct ForgetResult: Codable, Sendable, Equatable {
    public var id: String
    public var harness: String?
    public var project: String?
    public var title: String?
    public var removedFiles: Int
    public var removedBytes: Int64
    public var removedIndex: Bool
    public var prunedVectors: Int
    public var removedAnnotation: Bool
    public var sourceExists: Bool
    public var forgotten: Bool

    enum CodingKeys: String, CodingKey {
        case id, harness, project, title, forgotten
        case removedFiles = "removed_files"
        case removedBytes = "removed_bytes"
        case removedIndex = "removed_index"
        case prunedVectors = "pruned_vectors"
        case removedAnnotation = "removed_annotation"
        case sourceExists = "source_exists"
    }
}

/// One `attachment` record injected between actions: `GET /v0/sessions/{id}/attachments`.
public struct SessionAttachment: Codable, Sendable, Equatable, Identifiable {
    public var index: Int
    public var turn: Int
    public var action: Int
    public var at: Date
    public var kind: String
    public var role: String?
    public var filename: String?
    public var chars: Int
    public var text: String
    public var truncated: Bool?

    public var id: Int { index }

    public init(index: Int, turn: Int, action: Int, at: Date, kind: String, role: String? = nil, filename: String? = nil, chars: Int, text: String, truncated: Bool? = nil) {
        self.index = index
        self.turn = turn
        self.action = action
        self.at = at
        self.kind = kind
        self.role = role
        self.filename = filename
        self.chars = chars
        self.text = text
        self.truncated = truncated
    }
}

/// Reconstructed per-turn snapshots and per-write unified diffs for one file in a session:
/// `GET /v0/sessions/{id}/file?path=&turn=` (`skit file --session <id> --turn N --diff`).
public struct SessionFileView: Codable, Sendable, Equatable {
    public var session: String
    public var path: String
    public var asked: String?
    public var raw: String
    public var turn: Int?
    @EmptyWhenNull public var snapshots: [Snapshot]
    @EmptyWhenNull public var touches: [TouchDiff]
    public var atTurn: Snapshot?

    enum CodingKeys: String, CodingKey {
        case session, path, asked, raw, turn, snapshots, touches
        case atTurn = "at_turn"
    }

    public struct Snapshot: Codable, Sendable, Equatable, Identifiable {
        public var turn: Int
        public var action: Int
        public var source: String
        public var exists: Bool
        public var bytes: Int
        public var text: String?
        public var truncated: Bool?

        public var id: Int { turn }
    }

    public struct TouchDiff: Codable, Sendable, Equatable, Identifiable {
        public var toolId: String
        public var action: Int
        public var turn: Int
        public var at: Date
        public var mode: String
        public var tool: String
        public var source: String?
        public var linesAdded: Int?
        public var linesRemoved: Int?
        public var diff: String?
        public var hasSnapshot: Bool?

        public var id: String { toolId }

        enum CodingKeys: String, CodingKey {
            case action, turn, at, mode, tool, source, diff
            case toolId = "tool_id"
            case linesAdded = "lines_added"
            case linesRemoved = "lines_removed"
            case hasSnapshot = "has_snapshot"
        }
    }
}
