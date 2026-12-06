import Foundation

/// Status and remote vault manifest returned by `GET /v0/sync` and `POST /v0/sync` (ADR 0013).
public struct SyncStatusReport: Codable, Sendable, Equatable {
    public var configured: Bool
    public var enabled: Bool
    public var url: String?
    public var device: String
    public var pullDays: Int
    public var hasToken: Bool
    public var lastSyncAt: Date?
    public var lastResult: SyncRunResult?
    public var remoteItems: [SyncManifestEntry]

    enum CodingKeys: String, CodingKey {
        case configured, enabled, url, device
        case pullDays = "pull_days"
        case hasToken = "has_token"
        case lastSyncAt = "last_sync_at"
        case lastResult = "last_result"
        case remoteItems = "remote_items"
    }
}

public struct SyncRunResult: Codable, Sendable, Equatable {
    public var url: String
    public var device: String
    public var reachable: Bool
    public var pushed: Int
    public var pulled: Int
    public var unchanged: Int
    public var remoteVaulted: Int
    public var olderOnServer: Int
    public var annotationsMerged: Int
    public var forgottenApplied: Int
    public var durationMs: Int64
    public var at: Date
    public var error: String?

    enum CodingKeys: String, CodingKey {
        case url, device, reachable, pushed, pulled, unchanged, at, error
        case remoteVaulted = "remote_vaulted"
        case olderOnServer = "older_on_server"
        case annotationsMerged = "annotations_merged"
        case forgottenApplied = "forgotten_applied"
        case durationMs = "duration_ms"
    }
}

public struct SyncManifestEntry: Codable, Sendable, Equatable, Identifiable {
    public var id: String
    public var harness: String
    public var project: String
    public var title: String
    public var originHost: String?
    public var recovered: Bool?
    public var supersededBy: String?
    public var records: Int
    public var archivedBytes: Int64
    public var archiveSize: Int64
    public var archiveSha256: String
    public var companions: Int
    public var firstAt: Date
    public var lastAt: Date
    public var hasVectors: Bool
    public var local: Bool?

    enum CodingKeys: String, CodingKey {
        case id, harness, project, title, records, companions, local
        case originHost = "origin_host"
        case recovered
        case supersededBy = "superseded_by"
        case archivedBytes = "archived_bytes"
        case archiveSize = "archive_size"
        case archiveSha256 = "archive_sha256"
        case firstAt = "first_at"
        case lastAt = "last_at"
        case hasVectors = "has_vectors"
    }
}

public struct SyncControlRequest: Encodable, Sendable {
    public var enabled: Bool?
    public var url: String?
    public var device: String?
    public var pullDays: Int?
    public var token: String?
    public var run: Bool?
    public var pushOnly: Bool?
    public var pullAll: Bool?
    public var sessionId: String?

    public init(
        enabled: Bool? = nil,
        url: String? = nil,
        device: String? = nil,
        pullDays: Int? = nil,
        token: String? = nil,
        run: Bool? = nil,
        pushOnly: Bool? = nil,
        pullAll: Bool? = nil,
        sessionId: String? = nil
    ) {
        self.enabled = enabled
        self.url = url
        self.device = device
        self.pullDays = pullDays
        self.token = token
        self.run = run
        self.pushOnly = pushOnly
        self.pullAll = pullAll
        self.sessionId = sessionId
    }

    enum CodingKeys: String, CodingKey {
        case enabled, url, device, token, run
        case pullDays = "pull_days"
        case pushOnly = "push_only"
        case pullAll = "pull_all"
        case sessionId = "session_id"
    }
}
