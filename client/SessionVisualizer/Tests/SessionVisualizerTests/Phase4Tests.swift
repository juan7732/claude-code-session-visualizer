import Foundation
import SkitKit
import SkitTestSupport
import Testing
@testable import SessionVisualizer

/// Phase 4 coverage: native Mermaid & offline HTML artifact previews (#22),
/// Harnesses page (#23), Stats daily active time & hourly cadence (#24),
/// and Primitives multi-harness filtering & weekly cadence (#8).
@Suite struct Phase4Tests {
    @Test func mermaidFlowchartAndSequenceParsing() {
        let flowchart = """
        flowchart TD
          subgraph Core["Core Engine"]
            A["Ingest (zstd)"] --> B{Valid?}
          end
          B -->|yes| C([SQLite Index])
          B -.->|no| D((Skip))
        """
        let parsed = MermaidParser.parse(flowchart)
        guard case .graph(let graph) = parsed else {
            Issue.record("expected flowchart graph, got \(parsed)")
            return
        }
        #expect(graph.direction == .td)
        #expect(graph.nodes.count == 4)
        #expect(graph.subgraphs.first?.title == "Core Engine")
        #expect(graph.edges.count == 3)
        #expect(graph.edges.contains { $0.from == "B" && $0.to == "D" && $0.stroke == .dashed && $0.label == "no" })

        let seq = """
        sequenceDiagram
          participant App as MCP App
          participant Host as Antigravity
          App->>Host: ui/initialize
          Host-->>App: hostContext + styles
        """
        guard case .sequence(let sequence) = MermaidParser.parse(seq) else {
            Issue.record("expected sequenceDiagram")
            return
        }
        #expect(sequence.participants.map(\.label) == ["MCP App", "Antigravity"])
        #expect(sequence.steps.count == 2)
    }

    @Test func markdownSplitsMermaidFenceAndHTMLWrapsOfflineCSP() {
        let md = "Intro paragraph.\n\n```mermaid\ngraph LR\n  X --> Y\n```\n"
        let blocks = MarkdownBlock.parse(md)
        #expect(blocks.contains {
            if case .mermaid(let src) = $0 { return src.contains("X --> Y") }
            return false
        })

        let wrapped = HTMLArtifactView.wrappedDocument("<h1>Report</h1>", isDark: true)
        #expect(wrapped.contains("Content-Security-Policy") && wrapped.contains("default-src 'none'"))
        #expect(wrapped.contains("color-scheme: dark") && wrapped.contains("<h1>Report</h1>"))
    }

    @Test func statsDailySeriesAndWeeklyHourCadence() throws {
        let overview = try JSONDecoder.skit().decode(Overview.self, from: Fixtures.data("overview.json"))
        let cal = StatsContent.calendar(in: overview.timezone)
        let end = try #require(cal.date(from: DateComponents(year: 2026, month: 11, day: 10)))
        let series = StatsContent.dailySeries(overview: overview, endingAt: end, count: 7, calendar: cal)
        #expect(series.count == 7)
        #expect(series.first?.day.day == "2026-11-04" && series.last?.day.day == "2026-11-10")
        #expect(series.contains { $0.day.seconds > 0 })

        let summary = StatsContent.peakCadenceSummary(
            hours: [
                .init(weekday: 4, hour: 14, actions: 12, seconds: 900, sessions: 2),
                .init(weekday: 1, hour: 9, actions: 3, seconds: 120, sessions: 1),
            ],
            useTime: true
        )
        #expect(summary == "Peak: Thu · 2p–3p")
    }

    @Test func primitivesMultiHarnessFilterBuiltInFoldAndWeeklyBars() throws {
        let report = try JSONDecoder.skit().decode(PrimitivesReport.self, from: Fixtures.data("primitives.json"))
        // Explore is built-in; explorer (from the Antigravity fixture) is an Antigravity agent use.
        let allAgents = PrimitivesContent.rows(report, kind: "agent", harness: .all, filter: "", unusedOnly: false, hideBuiltIns: false)
        let withoutBuiltIns = PrimitivesContent.rows(report, kind: "agent", harness: .all, filter: "", unusedOnly: false, hideBuiltIns: true)
        #expect(allAgents.contains { $0.name == "Explore" })
        #expect(!withoutBuiltIns.contains { $0.name == "Explore" })

        let agAgents = PrimitivesContent.rows(report, kind: "agent", harness: .antigravity, filter: "", unusedOnly: false, hideBuiltIns: false)
        #expect(agAgents.allSatisfy { PrimitivesContent.harnesses(of: $0).contains("antigravity") })

        let days = try JSONDecoder.skit().decode(
            [PrimitivesReport.DayUse].self,
            from: Data(#"[{"day":"2026-11-01","calls":2},{"day":"2026-11-09","calls":5}]"#.utf8)
        )
        let forcedWeekly = PrimitivesContent.bars(days, granularity: .weekly)
        #expect(forcedWeekly.weekly && forcedWeekly.values == [2, 5])
    }
}
