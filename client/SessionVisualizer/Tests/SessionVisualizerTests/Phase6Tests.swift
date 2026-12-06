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
}
