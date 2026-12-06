import Foundation

// The session document: `GET /v0/sessions/{id}`, what `skit show --json` prints.
// Everything a view of one session reads comes from here, from /relations, and
// (for the full text of one result) from /actions/{n}.

public struct SessionDocument: Codable, Sendable, Equatable, Identifiable {
    public var id: String
    public var harness: String?
    public var title: String?
    public var cwd: String?
    public var gitBranch: String?
    /// How the session was started ("cli", "claude-vscode").
    @EmptyWhenNull public var entrypoints: [String]
    /// The Claude Code versions that wrote the transcript, in order.
    @EmptyWhenNull public var versions: [String]
    /// Every directory the session worked in; the first is where it started.
    @EmptyWhenNull public var cwds: [String]
    public var firstAt: Date
    public var lastAt: Date
    public var project: String?
    public var archivedOnly: Bool?
    public var partial: Bool?
    public var branches: Int?
    public var parentSessionId: String?
    @EmptyWhenNull public var childSessionIds: [String]

    @EmptyWhenNull public var prompts: [Prompt]
    @EmptyWhenNull public var turns: [Turn]
    @EmptyWhenNull public var actions: [Action]
    @EmptyWhenNull public var toolCalls: [ToolCall]
    @EmptyWhenNull public var compactions: [Compaction]
    @EmptyWhenNull public var subagents: [Subagent]
    @EmptyWhenNull public var prLinks: [PRLink]
    public var cost: CostState?
    public var summary: SessionSummary

    enum CodingKeys: String, CodingKey {
        case id, harness, title, cwd, cwds, entrypoints, versions, project, partial, branches, cost
        case gitBranch = "git_branch"
        case firstAt = "first_at"
        case lastAt = "last_at"
        case archivedOnly = "archived_only"
        case parentSessionId = "parent_session_id"
        case childSessionIds = "child_session_ids"
        case prompts, turns, actions, compactions, subagents, summary
        case toolCalls = "tool_calls"
        case prLinks = "pr_links"
    }
}

/// Claude Code's own running `cost-state` record in snake_case.
public struct CostState: Codable, Sendable, Equatable {
    public var totalCostUsd: Double
    public var totalDuration: Int64
    public var totalApiDuration: Int64
    public var totalApiDurationWithoutRetries: Int64
    public var totalToolDuration: Int64
    public var totalLinesAdded: Int
    public var totalLinesRemoved: Int
    public var hasUnknownModelCost: Bool
    public var modelUsage: [String: ModelUsage]?

    public struct ModelUsage: Codable, Sendable, Equatable {
        public var inputTokens: Int
        public var outputTokens: Int
        public var thinkingTokens: Int
        public var cacheReadInputTokens: Int
        public var cacheCreationInputTokens: Int
        public var webSearchRequests: Int
        public var costUsd: Double

        enum CodingKeys: String, CodingKey {
            case inputTokens = "input_tokens"
            case outputTokens = "output_tokens"
            case thinkingTokens = "thinking_tokens"
            case cacheReadInputTokens = "cache_read_input_tokens"
            case cacheCreationInputTokens = "cache_creation_input_tokens"
            case webSearchRequests = "web_search_requests"
            case costUsd = "cost_usd"
        }
    }

    enum CodingKeys: String, CodingKey {
        case totalCostUsd = "total_cost_usd"
        case totalDuration = "total_duration"
        case totalApiDuration = "total_api_duration"
        case totalApiDurationWithoutRetries = "total_api_duration_without_retries"
        case totalToolDuration = "total_tool_duration"
        case totalLinesAdded = "total_lines_added"
        case totalLinesRemoved = "total_lines_removed"
        case hasUnknownModelCost = "has_unknown_model_cost"
        case modelUsage = "model_usage"
    }
}

/// One human message.
public struct Prompt: Codable, Sendable, Equatable {
    public var index: Int
    public var at: Date
    public var text: String
    public var images: Int
    /// Blocks the IDE or Claude Code injected around the prompt.
    @EmptyWhenNull public var context: [Block]
    public var rewound: Bool?
}

/// One turn of the conversation: a prompt (or a system message) and every
/// action the agent took until it stopped. The document repeats the prompt and
/// the actions inside each turn; here a turn refers to them by index.
public struct Turn: Codable, Sendable, Equatable {
    public var index: Int
    /// "human", or what else started the turn ("task_notification", "hook", "system").
    public var origin: String
    public var promptIndex: Int?
    public var startAt: Date
    public var endAt: Date
    public var actionIndexes: [Int]
    public var toolCalls: Int
    public var usage: Usage
    public var costUsd: Double?
    public var cacheSavedUsd: Double?
    public var apiErrors: Int
    public var rewound: Bool
    public var inferred: Bool

    public var isHuman: Bool { origin == "human" }
    public var duration: TimeInterval { max(0, endAt.timeIntervalSince(startAt)) }

    public init(index: Int, origin: String, promptIndex: Int?, startAt: Date, endAt: Date, actionIndexes: [Int], toolCalls: Int, usage: Usage, costUsd: Double? = nil, cacheSavedUsd: Double? = nil, apiErrors: Int = 0, rewound: Bool = false, inferred: Bool = false) {
        self.index = index
        self.origin = origin
        self.promptIndex = promptIndex
        self.startAt = startAt
        self.endAt = endAt
        self.actionIndexes = actionIndexes
        self.toolCalls = toolCalls
        self.usage = usage
        self.costUsd = costUsd
        self.cacheSavedUsd = cacheSavedUsd
        self.apiErrors = apiErrors
        self.rewound = rewound
        self.inferred = inferred
    }

    enum CodingKeys: String, CodingKey {
        case index, origin, prompt, actions, usage, rewound, inferred
        case startAt = "start_at"
        case endAt = "end_at"
        case toolCalls = "tool_calls"
        case costUsd = "cost_usd"
        case cacheSavedUsd = "cache_saved_usd"
        case apiErrors = "api_errors"
    }

    private struct Ref: Decodable {
        var index: Int
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        index = try c.decode(Int.self, forKey: .index)
        origin = try c.decode(String.self, forKey: .origin)
        promptIndex = try c.decodeIfPresent(Ref.self, forKey: .prompt)?.index
        startAt = try c.decode(Date.self, forKey: .startAt)
        endAt = try c.decode(Date.self, forKey: .endAt)
        actionIndexes = (try c.decodeIfPresent([Ref].self, forKey: .actions) ?? []).map(\.index)
        toolCalls = try c.decodeIfPresent(Int.self, forKey: .toolCalls) ?? 0
        usage = try c.decode(Usage.self, forKey: .usage)
        costUsd = try c.decodeIfPresent(Double.self, forKey: .costUsd)
        cacheSavedUsd = try c.decodeIfPresent(Double.self, forKey: .cacheSavedUsd)
        apiErrors = try c.decodeIfPresent(Int.self, forKey: .apiErrors) ?? 0
        rewound = try c.decodeIfPresent(Bool.self, forKey: .rewound) ?? false
        inferred = try c.decodeIfPresent(Bool.self, forKey: .inferred) ?? false
    }

    public func encode(to encoder: Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        try c.encode(index, forKey: .index)
        try c.encode(origin, forKey: .origin)
        try c.encode(startAt, forKey: .startAt)
        try c.encode(endAt, forKey: .endAt)
        try c.encode(toolCalls, forKey: .toolCalls)
        try c.encode(usage, forKey: .usage)
        try c.encodeIfPresent(costUsd, forKey: .costUsd)
        try c.encodeIfPresent(cacheSavedUsd, forKey: .cacheSavedUsd)
    }
}

/// One step of an agent turn: one API request, its blocks in order.
public struct Action: Codable, Sendable, Equatable {
    public var index: Int
    public var turn: Int
    public var model: String
    public var at: Date
    public var stopReason: String?
    /// Written by Claude Code itself, not by the model ("api_error", "no_response", "other").
    public var synthetic: Bool?
    public var syntheticKind: String?
    public var rewound: Bool?
    public var cwd: String?
    public var usage: Usage
    public var costUsd: Double?
    public var cacheSavedUsd: Double?
    @EmptyWhenNull public var blocks: [Block]

    enum CodingKeys: String, CodingKey {
        case index, turn, model, at, synthetic, rewound, cwd, usage, blocks
        case stopReason = "stop_reason"
        case syntheticKind = "synthetic_kind"
        case costUsd = "cost_usd"
        case cacheSavedUsd = "cache_saved_usd"
    }

    /// What the model wrote for the human to read.
    public var text: String {
        blocks.filter { $0.type == "text" }.compactMap(\.text).joined(separator: "\n")
    }

    public var thinking: String {
        blocks.filter { $0.type == "thinking" }.compactMap(\.thinking).filter { !$0.isEmpty }.joined(separator: "\n\n")
    }

    /// The ids of the tool calls this action made, in order.
    public var toolUseIDs: [String] {
        blocks.filter { $0.type == "tool_use" }.compactMap(\.id)
    }

    /// Everything the model read for this request, cached or not.
    public var contextTokens: Int {
        usage.inputTokens + usage.cacheCreationInputTokens + usage.cacheReadInputTokens
    }
}

/// A content block: text, thinking, tool_use, tool_result, image, or a newer kind kept by its type.
public struct Block: Codable, Sendable, Equatable {
    public var type: String
    public var text: String?
    public var thinking: String?
    public var id: String?
    public var name: String?
    public var input: JSONValue?
}

/// A tool call with the fact of its answer. The full result is on `/actions/{n}`.
public struct ToolCall: Codable, Sendable, Equatable, Identifiable {
    public var id: String
    public var name: String
    public var input: JSONValue?
    public var at: Date
    /// When the result arrived; nil while unanswered.
    public var endedAt: Date?
    public var isError: Bool
    public var paired: Bool
    public var turn: Int
    public var action: Int
    /// The output was too large for the transcript and went to a file.
    public var spilled: String?
    /// The first line of what came back.
    public var resultHead: String?
    public var resultBytes: Int?

    enum CodingKeys: String, CodingKey {
        case id, name, input, at, paired, turn, action, spilled
        case endedAt = "ended_at"
        case isError = "is_error"
        case resultHead = "result_head"
        case resultBytes = "result_bytes"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        name = try c.decode(String.self, forKey: .name)
        input = try c.decodeIfPresent(JSONValue.self, forKey: .input)
        at = try c.decode(Date.self, forKey: .at)
        // Go writes its zero time for "no result yet".
        let ended = try c.decodeIfPresent(Date.self, forKey: .endedAt)
        endedAt = ended.flatMap { $0.timeIntervalSince1970 > 0 ? $0 : nil }
        isError = try c.decodeIfPresent(Bool.self, forKey: .isError) ?? false
        paired = try c.decodeIfPresent(Bool.self, forKey: .paired) ?? false
        turn = try c.decodeIfPresent(Int.self, forKey: .turn) ?? 0
        action = try c.decodeIfPresent(Int.self, forKey: .action) ?? 0
        spilled = try c.decodeIfPresent(String.self, forKey: .spilled)
        resultHead = try c.decodeIfPresent(String.self, forKey: .resultHead)
        resultBytes = try c.decodeIfPresent(Int.self, forKey: .resultBytes)
    }

    /// Seconds from the call to its result.
    public var duration: TimeInterval? {
        endedAt.map { max(0, $0.timeIntervalSince(at)) }
    }
}

/// A compaction: where the context was cut and the summary the model continued from.
public struct Compaction: Codable, Sendable, Equatable {
    public var at: Date
    public var metadata: Metadata?
    public var summary: String?
    public var usage: Usage?
    public var model: String?
    public var costUsd: Double?
    public var cacheSavedUsd: Double?

    enum CodingKeys: String, CodingKey {
        case at, metadata, summary, usage, model
        case costUsd = "cost_usd"
        case cacheSavedUsd = "cache_saved_usd"
    }

    public struct Metadata: Codable, Sendable, Equatable {
        public var trigger: String?
        public var preTokens: Int?
        public var postTokens: Int?
        public var cumulativeDroppedTokens: Int?
        public var durationMs: Int?
        public var preservedSegment: PreservedSegment?
        public var preservedMessages: PreservedMessages?

        public struct PreservedSegment: Codable, Sendable, Equatable {
            public var headUuid: String?
            public var anchorUuid: String?
            public var tailUuid: String?

            enum CodingKeys: String, CodingKey {
                case headUuid = "head_uuid"
                case anchorUuid = "anchor_uuid"
                case tailUuid = "tail_uuid"
            }
        }

        public struct PreservedMessages: Codable, Sendable, Equatable {
            public var anchorUuid: String?
            public var uuids: [String]?
            public var allUuids: [String]?

            enum CodingKeys: String, CodingKey {
                case uuids
                case anchorUuid = "anchor_uuid"
                case allUuids = "all_uuids"
            }
        }

        enum CodingKeys: String, CodingKey {
            case trigger
            case preTokens = "pre_tokens"
            case postTokens = "post_tokens"
            case cumulativeDroppedTokens = "cumulative_dropped_tokens"
            case durationMs = "duration_ms"
            case preservedSegment = "preserved_segment"
            case preservedMessages = "preserved_messages"
        }
    }
}

/// A subagent's own transcript, nested under the Agent call that spawned it.
public struct Subagent: Codable, Sendable, Equatable, Identifiable {
    public var agentId: String
    public var toolUseId: String?
    public var meta: Meta?
    public var session: Run?

    public var id: String { agentId }

    public struct Meta: Codable, Sendable, Equatable {
        public var agentType: String?
        public var description: String?
        public var toolUseId: String?
        public var spawnDepth: Int?
        public var model: String?
        public var finished: Bool?

        enum CodingKeys: String, CodingKey {
            case description, model, finished
            case agentType = "agent_type"
            case toolUseId = "tool_use_id"
            case spawnDepth = "spawn_depth"
        }
    }

    /// The subagent's steps: the same shapes as the parent's, one level down.
    public struct Run: Codable, Sendable, Equatable {
        public var firstAt: Date
        public var lastAt: Date
        @EmptyWhenNull public var actions: [Action]
        @EmptyWhenNull public var toolCalls: [ToolCall]

        enum CodingKeys: String, CodingKey {
            case actions
            case firstAt = "first_at"
            case lastAt = "last_at"
            case toolCalls = "tool_calls"
        }
    }

    enum CodingKeys: String, CodingKey {
        case meta, session
        case agentId = "agent_id"
        case toolUseId = "tool_use_id"
    }
}

/// `GET /v0/sessions/{id}/actions/{n}`: one action with the full text of its results.
public struct ActionDetail: Codable, Sendable, Equatable {
    public var index: Int
    public var turn: Int
    public var thinking: String?
    @EmptyWhenNull public var toolCalls: [Result]

    public struct Result: Codable, Sendable, Equatable, Identifiable {
        public var id: String
        public var name: String
        public var result: String?
        /// "transcript", or the path of the file a large output was spilled to.
        public var resultSource: String?

        enum CodingKeys: String, CodingKey {
            case id, name, result
            case resultSource = "result_source"
        }
    }

    enum CodingKeys: String, CodingKey {
        case index, turn, thinking
        case toolCalls = "tool_calls"
    }
}

/// `GET /v0/sessions/{id}/relations`: what is connected to what, derived by the engine.
public struct Relations: Codable, Sendable, Equatable {
    @EmptyWhenNull public var spans: [Span]
    @EmptyWhenNull public var tasks: [BackgroundTask]
    @EmptyWhenNull public var handbacks: [Handback]
    @EmptyWhenNull public var retries: [Retry]
    @EmptyWhenNull public var files: [FileTouched]
    @EmptyWhenNull public var outside: [Outside]
    @EmptyWhenNull public var commits: [Commit]
    @EmptyWhenNull public var events: [Event]
    @EmptyWhenNull public var chapters: [Chapter]
    @EmptyWhenNull public var focus: [FocusEvent]
    public var swarm: Swarm?

    public init(spans: [Span] = [], tasks: [BackgroundTask] = [], handbacks: [Handback] = [], retries: [Retry] = [],
                files: [FileTouched] = [], outside: [Outside] = [], commits: [Commit] = [], events: [Event] = [],
                chapters: [Chapter] = [], focus: [FocusEvent] = [], swarm: Swarm? = nil) {
        self.spans = spans
        self.tasks = tasks
        self.handbacks = handbacks
        self.retries = retries
        self.files = files
        self.outside = outside
        self.commits = commits
        self.events = events
        self.chapters = chapters
        self.focus = focus
        self.swarm = swarm
    }

    /// A file the session read or wrote, with every call that touched it, in order.
    public struct FileTouched: Codable, Sendable, Equatable, Identifiable {
        public var path: String
        public var writes: Int
        /// In how many turns it was touched.
        public var turns: Int
        @EmptyWhenNull public var touches: [Touch]

        public var id: String { path }

        public struct Touch: Codable, Sendable, Equatable {
            public var toolId: String
            public var action: Int
            public var turn: Int
            public var at: Date
            /// "read" or "write"
            public var mode: String
            public var tool: String

            enum CodingKeys: String, CodingKey {
                case action, turn, at, mode, tool
                case toolId = "tool_id"
            }
        }
    }

    /// A service beyond the machine: a web host, the web search, a skill, a connector.
    public struct Outside: Codable, Sendable, Equatable, Identifiable {
        /// "web", "search", "skill", "connector"
        public var kind: String
        public var name: String
        @EmptyWhenNull public var calls: [CallRef]

        public var id: String { kind + ":" + name }
    }

    /// A git commit the session made: a `git commit` that did not fail. The id
    /// is there when the output named it (agents often commit quietly).
    public struct Commit: Codable, Sendable, Equatable {
        public var sha: String?
        public var branch: String?
        public var subject: String
        public var call: CallRef
    }

    /// The wall time of one action in three stretches: the model worked from
    /// `start` (waiting for the response, thinking, writing) until `genEnd`,
    /// its tools ran until `toolsEnd`, and the next action of the turn began at
    /// `end`. When the action `said` something, `toolsEnd` to `end` is the agent
    /// waiting to be brought back by a hand-back or a notification.
    public struct Span: Codable, Sendable, Equatable {
        public var action: Int
        public var turn: Int
        public var start: Date
        /// When the action's first block was complete.
        public var at: Date
        public var genEnd: Date
        public var toolsEnd: Date
        public var end: Date
        /// The action's text was said to the human (the turn stopped on it).
        public var said: Bool?

        enum CodingKeys: String, CodingKey {
            case action, turn, start, at, end, said
            case genEnd = "gen_end"
            case toolsEnd = "tools_end"
        }
    }

    public struct CallRef: Codable, Sendable, Equatable {
        public var toolId: String
        public var action: Int
        public var turn: Int
        public var at: Date

        enum CodingKeys: String, CodingKey {
            case action, turn, at
            case toolId = "tool_id"
        }
    }

    /// A command started in the background, and every later call that read it.
    public struct BackgroundTask: Codable, Sendable, Equatable, Identifiable {
        public var id: String
        public var label: String?
        public var launch: CallRef
        @EmptyWhenNull public var pickups: [CallRef]
        public var stop: CallRef?
        public var output: String?
    }

    /// A subagent finishing and the parent action that started after it.
    public struct Handback: Codable, Sendable, Equatable {
        public var agentId: String
        public var spawn: CallRef
        public var endedAt: Date
        public var action: Int
        public var message: String?

        enum CodingKeys: String, CodingKey {
            case spawn, action, message
            case agentId = "agent_id"
            case endedAt = "ended_at"
        }
    }

    /// A failed tool call and the next call of the same tool in the turn.
    public struct Retry: Codable, Sendable, Equatable {
        public var failed: CallRef
        public var retry: CallRef
    }

    /// An API error, or a message Claude Code wrote itself.
    public struct Event: Codable, Sendable, Equatable {
        public var kind: String
        public var at: Date
        public var turn: Int
        public var action: Int?
        public var message: String?
    }

    /// One explicit phase of work (`update_steps`, `update_focus`, or `TodoWrite`).
    public struct Chapter: Codable, Sendable, Equatable, Identifiable {
        public var index: Int
        public var kind: String
        public var title: String
        public var status: String
        public var startTurn: Int
        public var endTurn: Int
        public var startAction: Int
        public var endAction: Int
        public var startAt: Date?
        public var endAt: Date?
        public var seconds: Double
        public var actions: Int
        public var toolCalls: Int
        public var toolErrors: Int?
        public var inputTokens: Int
        public var outputTokens: Int
        public var cacheReadTokens: Int
        public var costUsd: Double?
        @EmptyWhenNull public var focus: [String]

        public var id: Int { index }

        public init(index: Int, kind: String, title: String, status: String, startTurn: Int, endTurn: Int,
                    startAction: Int, endAction: Int, startAt: Date? = nil, endAt: Date? = nil, seconds: Double,
                    actions: Int, toolCalls: Int, toolErrors: Int? = nil, inputTokens: Int, outputTokens: Int,
                    cacheReadTokens: Int, costUsd: Double? = nil, focus: [String] = []) {
            self.index = index
            self.kind = kind
            self.title = title
            self.status = status
            self.startTurn = startTurn
            self.endTurn = endTurn
            self.startAction = startAction
            self.endAction = endAction
            self.startAt = startAt
            self.endAt = endAt
            self.seconds = seconds
            self.actions = actions
            self.toolCalls = toolCalls
            self.toolErrors = toolErrors
            self.inputTokens = inputTokens
            self.outputTokens = outputTokens
            self.cacheReadTokens = cacheReadTokens
            self.costUsd = costUsd
            self.focus = focus
        }

        enum CodingKeys: String, CodingKey {
            case index, kind, title, status, seconds, actions, focus
            case startTurn = "start_turn"
            case endTurn = "end_turn"
            case startAction = "start_action"
            case endAction = "end_action"
            case startAt = "start_at"
            case endAt = "end_at"
            case toolCalls = "tool_calls"
            case toolErrors = "tool_errors"
            case inputTokens = "input_tokens"
            case outputTokens = "output_tokens"
            case cacheReadTokens = "cache_read_tokens"
            case costUsd = "cost_usd"
        }
    }

    /// One live status phrase set via `update_focus`.
    public struct FocusEvent: Codable, Sendable, Equatable {
        public var action: Int
        public var turn: Int
        public var at: Date
        public var focus: String
    }

    /// Antigravity `/swarm` session topology: goal, outcome threads, roster,
    /// message-board `@mentions`, and `Screenshot:` markers (#20).
    public struct Swarm: Codable, Sendable, Equatable {
        public var title: String?
        public var goal: Goal?
        @EmptyWhenNull public var threads: [Thread]
        @EmptyWhenNull public var members: [Member]
        @EmptyWhenNull public var posts: [Post]
        @EmptyWhenNull public var edges: [Edge]
        @EmptyWhenNull public var screenshots: [Screenshot]

        public init(title: String? = nil, goal: Goal? = nil, threads: [Thread] = [], members: [Member] = [],
                    posts: [Post] = [], edges: [Edge] = [], screenshots: [Screenshot] = []) {
            self.title = title
            self.goal = goal
            self.threads = threads
            self.members = members
            self.posts = posts
            self.edges = edges
            self.screenshots = screenshots
        }

        public struct Goal: Codable, Sendable, Equatable {
            public var title: String
            public var line: String?

            public init(title: String, line: String? = nil) {
                self.title = title
                self.line = line
            }
        }

        public struct Thread: Codable, Sendable, Equatable, Identifiable {
            public var id: String
            public var title: String
            public var goal: String?
            @EmptyWhenNull public var tasks: [String]

            public init(id: String, title: String, goal: String? = nil, tasks: [String] = []) {
                self.id = id
                self.title = title
                self.goal = goal
                self.tasks = tasks
            }
        }

        public struct Member: Codable, Sendable, Equatable, Identifiable {
            public var name: String
            public var agentId: String?
            public var model: String?
            public var workspace: String?
            public var task: String?
            public var brief: String?
            public var spawn: CallRef?
            public var killed: Bool?
            public var posts: Int

            public var id: String { name }

            public init(name: String, agentId: String? = nil, model: String? = nil, workspace: String? = nil,
                        task: String? = nil, brief: String? = nil, spawn: CallRef? = nil, killed: Bool? = nil, posts: Int = 0) {
                self.name = name
                self.agentId = agentId
                self.model = model
                self.workspace = workspace
                self.task = task
                self.brief = brief
                self.spawn = spawn
                self.killed = killed
                self.posts = posts
            }

            enum CodingKeys: String, CodingKey {
                case name, model, workspace, task, brief, spawn, killed, posts
                case agentId = "agent_id"
            }
        }

        public struct Post: Codable, Sendable, Equatable, Identifiable {
            public var seq: Int
            public var from: String
            public var agentId: String?
            public var action: Int
            public var turn: Int
            public var at: Date
            @EmptyWhenNull public var mentions: [String]
            public var text: String

            public var id: Int { seq }

            public init(seq: Int, from: String, agentId: String? = nil, action: Int, turn: Int, at: Date,
                        mentions: [String] = [], text: String) {
                self.seq = seq
                self.from = from
                self.agentId = agentId
                self.action = action
                self.turn = turn
                self.at = at
                self.mentions = mentions
                self.text = text
            }

            enum CodingKeys: String, CodingKey {
                case seq, from, action, turn, at, mentions, text
                case agentId = "agent_id"
            }
        }

        public struct Edge: Codable, Sendable, Equatable {
            public var seq: Int
            public var from: String
            public var fromAgentId: String?
            public var fromAction: Int
            public var to: String
            public var toAgentId: String?
            public var at: Date
            public var summary: String?

            public init(seq: Int, from: String, fromAgentId: String? = nil, fromAction: Int,
                        to: String, toAgentId: String? = nil, at: Date, summary: String? = nil) {
                self.seq = seq
                self.from = from
                self.fromAgentId = fromAgentId
                self.fromAction = fromAction
                self.to = to
                self.toAgentId = toAgentId
                self.at = at
                self.summary = summary
            }

            enum CodingKeys: String, CodingKey {
                case seq, from, to, at, summary
                case fromAgentId = "from_agent_id"
                case fromAction = "from_action"
                case toAgentId = "to_agent_id"
            }
        }

        public struct Screenshot: Codable, Sendable, Equatable {
            public var from: String
            public var agentId: String?
            public var action: Int
            public var at: Date
            public var path: String
            public var caption: String?

            public init(from: String, agentId: String? = nil, action: Int, at: Date, path: String, caption: String? = nil) {
                self.from = from
                self.agentId = agentId
                self.action = action
                self.at = at
                self.path = path
                self.caption = caption
            }

            enum CodingKeys: String, CodingKey {
                case from, action, at, path, caption
                case agentId = "agent_id"
            }
        }
    }
}

/// `GET /v0/sessions/{id}/compactions/{n}`: what a compaction did to the context.
public struct CompactionDetail: Codable, Sendable, Equatable {
    public var index: Int
    public var turn: Int
    public var at: Date
    public var trigger: String?
    public var durationMs: Int?
    public var preTokens: Int
    public var postTokens: Int
    public var cumulativeDropped: Int?
    /// The last action before the cut and the context it read; -1 when there was none.
    public var lastActionBefore: Int?
    public var contextBefore: Int?
    public var firstActionAfter: Int?
    public var contextAfter: Int?
    public var reinjectedChars: Int?
    public var summarisedPrompts: Int?
    public var summary: Summary?
    /// Messages kept word for word across the cut.
    @EmptyWhenNull public var preserved: [Piece]
    /// What Claude Code put back after the cut: instructions, files, reminders.
    @EmptyWhenNull public var reinjected: [Piece]
    /// Files the model was told to read again.
    @EmptyWhenNull public var fileRefs: [String]

    public struct Summary: Codable, Sendable, Equatable {
        public var chars: Int
        @EmptyWhenNull public var sections: [Section]

        public struct Section: Codable, Sendable, Equatable {
            public var title: String
            public var chars: Int
        }
    }

    public struct Piece: Codable, Sendable, Equatable {
        public var type: String
        public var role: String?
        public var kind: String?
        public var turn: Int?
        public var action: Int?
        public var chars: Int
        public var head: String?
    }

    enum CodingKeys: String, CodingKey {
        case index, turn, at, trigger, summary, preserved, reinjected
        case durationMs = "duration_ms"
        case preTokens = "pre_tokens"
        case postTokens = "post_tokens"
        case cumulativeDropped = "cumulative_dropped"
        case lastActionBefore = "last_action_before"
        case contextBefore = "context_before"
        case firstActionAfter = "first_action_after"
        case contextAfter = "context_after"
        case reinjectedChars = "reinjected_chars"
        case summarisedPrompts = "summarised_prompts"
        case fileRefs = "file_refs"
    }
}

/// One hit of `GET /v0/search`.
public struct SearchHit: Codable, Sendable, Equatable {
    public var session: String
    public var harness: String?
    public var project: String?
    public var title: String?
    public var agent: String?
    /// The agent turn; -1 for session-level pieces.
    public var turn: Int
    /// The action; -1 for prompts and summaries.
    public var action: Int
    /// prompt | assistant | thinking | tool_use | tool_result | context | summary
    public var kind: String
    public var tool: String?
    public var at: Date?
    /// The matching text with the words between « and ».
    public var snippet: String
    /// Why it is here: "keyword" (it has the words) or "meaning".
    public var match: String?
    /// On a meaning hit: how close its passage is to the query, 1 being the same.
    public var cosine: Double?

    public init(session: String, harness: String? = nil, project: String? = nil, title: String? = nil, agent: String? = nil, turn: Int, action: Int,
                kind: String, tool: String? = nil, at: Date? = nil, snippet: String, match: String? = nil, cosine: Double? = nil) {
        self.session = session
        self.harness = harness
        self.project = project
        self.title = title
        self.agent = agent
        self.turn = turn
        self.action = action
        self.kind = kind
        self.tool = tool
        self.at = at
        self.snippet = snippet
        self.match = match
        self.cosine = cosine
    }
}
