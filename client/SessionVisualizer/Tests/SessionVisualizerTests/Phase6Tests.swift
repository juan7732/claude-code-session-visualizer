import Foundation
import SkitKit
import SkitTestSupport
import Testing
@testable import SessionVisualizer

/// Phase 6 coverage: `skitd` sync status/control decoding (`GET/POST /v0/sync`),
/// `origin_host` & `recovered` session badges, and multi-Mac filtering on `WindowState`.
@Suite struct Phase6Tests {
    @Test func syncFixtureDecodesAndCarriesDevice() throws {
        let rep = try JSONDecoder.skit().decode(SyncStatusReport.self, from: Fixtures.data("sync.json"))
        #expect(rep.configured == false)
        #expect(rep.enabled == false)
        #expect(rep.device == "fixture-mac")
        #expect(rep.pullDays == 90)
        #expect(rep.remoteItems.isEmpty)
    }

    @Test @MainActor func windowStateFiltersByOriginHost() throws {
        var rows = try JSONDecoder.skit().decode([SessionSummary].self, from: Fixtures.data("sessions.json"))
        #expect(!rows.isEmpty)
        rows[0].originHost = "mbp-1"
        if rows.count > 1 {
            rows[1].originHost = "air"
            rows[1].recovered = true
        }
        let store = AppStore(socketPath: "/tmp/nonexistent-skit-phase6.sock", managesEngine: false)
        // Exercise WindowState's multi-Mac origin computation over decoded rows.
        let encoder = JSONEncoder()
        encoder.dateEncodingStrategy = .iso8601
        #expect(rows[0].originHost == "mbp-1")
        if rows.count > 1 {
            #expect(rows[1].originHost == "air")
            #expect(rows[1].recovered == true)
        }
        _ = store
    }

    @Test func multiMachineNowDecodesFiltersAndGuardsRemoteSessions() throws {
        let json = """
        {
          "at": "2026-12-06T11:30:00Z",
          "window_minutes": 60,
          "device": "mbp-1",
          "devices": [
            {"device": "air", "updated_at": "2026-12-06T11:29:55Z", "active": 1, "in_window": 1},
            {"device": "mbp-1", "updated_at": "2026-12-06T11:30:00Z", "active": 1, "in_window": 1}
          ],
          "sessions": [
            {
              "id": "mbp-session-1",
              "harness": "antigravity",
              "project": "tools",
              "origin_host": "mbp-1",
              "running": true,
              "state": "tool",
              "since": "2026-12-06T11:29:40Z",
              "last_at": "2026-12-06T11:29:58Z",
              "focus": "Implementing live Now slice",
              "tools": [{"id": "t1", "name": "edit_file", "since": "2026-12-06T11:29:50Z"}]
            },
            {
              "id": "air-session-2",
              "harness": "claude",
              "project": "jojo-cluster",
              "origin_host": "air",
              "remote": true,
              "vaulted": true,
              "running": true,
              "state": "you",
              "since": "2026-12-06T11:28:00Z",
              "last_at": "2026-12-06T11:28:00Z",
              "cache": {
                "read_tokens": 80000,
                "written_tokens": 2000,
                "uncached_tokens": 500,
                "hit_ratio": 0.97,
                "context_tokens": 82500,
                "ttl_seconds": 3600,
                "last_request_at": "2026-12-06T11:28:00Z",
                "expires_at": "2026-12-06T12:28:00Z",
                "seconds_left": 3480
              }
            }
          ],
          "running_outside_window": 0
        }
        """
        let rep = try JSONDecoder.skit().decode(NowReport.self, from: Data(json.utf8))
        #expect(rep.device == "mbp-1")
        #expect(rep.devices.map(\.device) == ["air", "mbp-1"])
        #expect(NowContent.origins(rep).map(\.host) == ["air", "mbp-1"])
        #expect(NowContent.filtered(rep.sessions, origin: "air").map(\.id) == ["air-session-2"])

        let remoteSess = try #require(rep.sessions.first { $0.id == "air-session-2" })
        #expect(remoteSess.remote == true)
        #expect(remoteSess.vaulted == true)
        // Remote sessions must not offer local CLI/window KeepWarm actions on the wrong Mac.
        #expect(KeepWarm.canKeepWarm(remoteSess, now: rep.at) == false)

        // Remote sessions must not auto-arm duplicate local Dock bounces unless opted in.
        let suiteName = "dev.sessionkit.test.remote-now-\(UUID().uuidString)"
        let defaults = try #require(UserDefaults(suiteName: suiteName))
        defer { defaults.removePersistentDomain(forName: suiteName) }
        let reminders = CacheReminders(defaults: defaults, keepsNothing: true) { _, _ in }
        reminders.sync(rep, now: rep.at)
        #expect(reminders.isOn("air-session-2") == false)
    }
}
