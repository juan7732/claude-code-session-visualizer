import Foundation

/// How Claude Code is set up on this Mac: `GET /v0/claude` (`skit claude`).
/// Read-only and whitelisted: the engine never copies the account, tokens or
/// ids; `identity` says only whether each is set.
public struct ClaudeSnapshot: Codable, Sendable, Equatable {
    public var claudeDir: String
    @EmptyWhenNull public var layers: [Layer]
    @EmptyWhenNull public var effective: [Setting]
    @EmptyWhenNull public var experiments: [Experiment]
    @EmptyWhenNull public var flags: [Flag]
    public var flagsCachedAt: Date?
    @EmptyWhenNull public var projects: [Project]
    @EmptyWhenNull public var connectors: [String]
    @EmptyWhenNull public var memory: [File]
    @EmptyWhenNull public var skills: [Skill]
    public var state: [String: JSONValue]?
    public var identity: [String: String]?

    enum CodingKeys: String, CodingKey {
        case layers, effective, experiments, flags, projects, connectors, memory, skills, state, identity
        case claudeDir = "claude_dir"
        case flagsCachedAt = "flags_cached_at"
    }

    /// One settings file, lowest precedence first in the list.
    public struct Layer: Codable, Sendable, Equatable {
        public var name: String
        public var path: String
        public var exists: Bool
        public var modified: Date?
        public var settings: [String: JSONValue]?
    }

    /// A setting as it is in effect: the layer that wins, and the ones it overrides.
    public struct Setting: Codable, Sendable, Equatable {
        public var key: String
        public var value: JSONValue
        public var from: String
        @EmptyWhenNull public var also: [String]
    }

    /// An experiment this install is assigned to. Variation 0 is the control group.
    public struct Experiment: Codable, Sendable, Equatable {
        public var flag: String
        public var experimentId: String
        public var variationId: Int
        public var value: JSONValue

        enum CodingKeys: String, CodingKey {
            case flag, value
            case experimentId = "experiment_id"
            case variationId = "variation_id"
        }
    }

    public struct Flag: Codable, Sendable, Equatable {
        public var key: String
        public var value: JSONValue
        public var inExperiment: Bool?

        enum CodingKeys: String, CodingKey {
            case key, value
            case inExperiment = "in_experiment"
        }
    }

    public struct Project: Codable, Sendable, Equatable {
        public var path: String
        public var allowedTools: Int
        @EmptyWhenNull public var mcpServers: [String]
        public var trusted: Bool

        enum CodingKeys: String, CodingKey {
            case path, trusted
            case allowedTools = "allowed_tools"
            case mcpServers = "mcp_servers"
        }
    }

    /// A memory file, listed and never read out. `kind` is "instructions" (a CLAUDE.md a person
    /// wrote) or "memory" (a note Claude Code keeps for itself); `project` is the directory or the slug it is for.
    public struct File: Codable, Sendable, Equatable {
        public var path: String
        public var bytes: Int
        public var lines: Int
        public var modified: Date
        public var kind: String?
        public var project: String?
    }

    public struct Skill: Codable, Sendable, Equatable {
        public var name: String
        public var path: String?
        public var uses: Int?
        public var onDisk: Bool

        enum CodingKeys: String, CodingKey {
            case name, path, uses
            case onDisk = "on_disk"
        }
    }
}

/// How Antigravity is configured on this Mac: `GET /v0/antigravity` (`skit antigravity`).
public struct AntigravitySnapshot: Codable, Sendable, Equatable {
    public var appDataDir: String
    public var configDir: String
    public var exists: Bool
    public var conversations: Int
    @EmptyWhenNull public var daemons: [Daemon]
    public var settingsPath: String?
    public var settings: [String: JSONValue]?
    @EmptyWhenNull public var mcpServers: [MCPServer]
    @EmptyWhenNull public var plugins: [Plugin]
    @EmptyWhenNull public var projects: [Project]
    @EmptyWhenNull public var instructions: [InstructionFile]
    @EmptyWhenNull public var skills: [Skill]

    enum CodingKeys: String, CodingKey {
        case exists, conversations, daemons, settings, plugins, projects, instructions, skills
        case appDataDir = "app_data_dir"
        case configDir = "config_dir"
        case settingsPath = "settings_path"
        case mcpServers = "mcp_servers"
    }

    public struct Daemon: Codable, Sendable, Equatable, Identifiable {
        public var pid: Int
        public var httpPort: Int?
        public var httpsPort: Int?
        public var lsVersion: String?
        public var alive: Bool

        public var id: Int { pid }

        enum CodingKeys: String, CodingKey {
            case pid, alive
            case httpPort = "http_port"
            case httpsPort = "https_port"
            case lsVersion = "ls_version"
        }
    }

    public struct MCPServer: Codable, Sendable, Equatable, Identifiable {
        public var name: String
        public var scope: String
        public var transport: String
        public var program: String?
        public var url: String?
        public var disabled: Bool?

        public var id: String { scope + ":" + name }
    }

    public struct Plugin: Codable, Sendable, Equatable, Identifiable {
        public var dir: String
        public var name: String
        public var displayName: String?
        public var description: String?
        public var version: String?
        public var disabled: Bool?
        @EmptyWhenNull public var skills: [String]
        @EmptyWhenNull public var agents: [String]
        @EmptyWhenNull public var mcpServers: [String]
        public var hasRules: Bool?
        public var hasHooks: Bool?

        public var id: String { dir }

        enum CodingKeys: String, CodingKey {
            case dir, name, description, version, disabled, skills, agents
            case displayName = "display_name"
            case mcpServers = "mcp_servers"
            case hasRules = "has_rules"
            case hasHooks = "has_hooks"
        }
    }

    public struct Project: Codable, Sendable, Equatable, Identifiable {
        public var id: String
        public var name: String?
        @EmptyWhenNull public var folders: [String]
    }

    public struct InstructionFile: Codable, Sendable, Equatable, Identifiable {
        public var path: String
        public var kind: String
        public var project: String?
        public var bytes: Int
        public var lines: Int
        public var modified: Date

        public var id: String { path }
    }

    public struct Skill: Codable, Sendable, Equatable, Identifiable {
        public var name: String
        public var scope: String
        public var path: String
        public var onDisk: Bool

        public var id: String { scope + ":" + path }

        enum CodingKeys: String, CodingKey {
            case name, scope, path
            case onDisk = "on_disk"
        }
    }
}
