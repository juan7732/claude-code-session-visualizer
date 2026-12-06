import CoreGraphics
import Foundation
import SkitKit
import SkitTestSupport
import Testing
@testable import SessionVisualizer

/// Slice D Core (#18, #19, #20): Chapters on Timeline & Score, Artifacts index &
/// reader in AppStore, Swarm peer-board lanes on Braid & Score, and Battle Mode
/// auto-pairing on ComparePage.
@Suite struct Phase2Tests {
    @Test func chaptersProjectOntoTimelineAndScoreRuler() throws {
        let decoder = JSONDecoder.skit()
        let doc = try decoder.decode(SessionDocument.self, from: Fixtures.data("document.json"))
        var rel = try decoder.decode(Relations.self, from: Fixtures.data("relations.json"))

        let span0 = try #require(rel.spans.first)
        let spanLast = try #require(rel.spans.last)
        rel.chapters = [
            Relations.Chapter(
                index: 0, kind: "steps", title: "Inspect codebase", status: "done",
                startTurn: 0, endTurn: 0, startAction: 0, endAction: 2,
                startAt: span0.start, endAt: span0.toolsEnd, seconds: 6,
                actions: 3, toolCalls: 3, inputTokens: 100, outputTokens: 50, cacheReadTokens: 200,
                costUsd: 0.05, focus: ["Reading files"]
            ),
            Relations.Chapter(
                index: 1, kind: "steps", title: "Ship patch", status: "in_progress",
                startTurn: 0, endTurn: 1, startAction: 3, endAction: 5,
                startAt: spanLast.start, endAt: spanLast.end, seconds: 4,
                actions: 3, toolCalls: 1, inputTokens: 120, outputTokens: 60, cacheReadTokens: 300,
                costUsd: 0.06, focus: ["Running tests"]
            ),
            Relations.Chapter(
                index: 2, kind: "steps", title: "Future step", status: "pending",
                startTurn: -1, endTurn: -1, startAction: -1, endAction: -1,
                startAt: nil, endAt: nil, seconds: 0,
                actions: 0, toolCalls: 0, inputTokens: 0, outputTokens: 0, cacheReadTokens: 0
            ),
        ]

        let model = SessionModel(doc: doc, relations: rel)
        let timeline = TimelineContent(model: model)
        // Pending chapters (`startAction == -1`) are omitted from time-axis bars; active/done chapters map cleanly.
        #expect(timeline.chapters.count == 2)
        #expect(timeline.chapters[0].title == "Inspect codebase" && timeline.chapters[0].status == "done")
        #expect(timeline.chapters[1].title == "Ship patch" && timeline.chapters[1].from <= timeline.chapters[1].to)

        let score = ScoreLayout(model: model)
        #expect(score.chapters.count == 2)
        #expect(score.rulerHeight == SC.ruler + 20)
        #expect(score.chapters[0].startAction == 0 && score.chapters[1].startAction == 3)
    }

    @Test func artifactsGalleryAndReaderLoadFromEngine() async throws {
        let itemJSON = """
        [{"session":"ag-1","harness":"antigravity","project":"-Users-me-work","session_title":"Swarm plan","name":"architecture.md","kind":"markdown","media_type":"text/markdown","bytes":42,"updated_at":"2026-12-05T12:00:00Z","summary":"Architecture notes","user_facing":true,"request_feedback":false,"has_mermaid":true,"writes":1,"first_turn":0,"last_turn":0,"last_action":0}]
        """
        let contentJSON = """
        {"session":"ag-1","name":"architecture.md","kind":"markdown","media_type":"text/markdown","bytes":42,"updated_at":"2026-12-05T12:00:00Z","summary":"Architecture notes","user_facing":true,"request_feedback":false,"has_mermaid":true,"writes":1,"first_turn":0,"last_turn":0,"last_action":0,"exists":true,"reason":"archived","text":"# Architecture\\n```mermaid\\ngraph LR\\nA-->B\\n```\\n"}
        """
        let base = Fake.responder()
        let server = try StubServer(path: StubServer.freshPath(), concurrent: false) { req in
            let line = req.prefix { $0 != "\r" }
            if line.hasPrefix("GET /v0/artifacts") { return StubServer.http(200, Data(itemJSON.utf8)) }
            if line.hasPrefix("GET /v0/sessions/ag-1/artifacts/architecture.md") { return StubServer.http(200, Data(contentJSON.utf8)) }
            if line.hasPrefix("GET /v0/sessions/ag-1/artifacts") { return StubServer.http(200, Data(itemJSON.utf8)) }
            return base(req)
        }
        let store = StoreTests.store(server)
        await store.connect()
        await store.loadArtifactsGallery()
        guard case .loaded(let gallery) = store.artifactsGallery else {
            Issue.record("expected artifactsGallery to load")
            return
        }
        #expect(gallery.count == 1)
        #expect(gallery[0].hasMermaid == true && gallery[0].summary == "Architecture notes")

        await store.loadSessionArtifacts("ag-1")
        guard case .loaded(let perSession) = store.sessionArtifacts["ag-1"] else {
            Issue.record("expected sessionArtifacts to load")
            return
        }
        #expect(perSession.count == 1 && perSession[0].id == "ag-1/architecture.md")

        let read = await store.readArtifact(session: "ag-1", name: "architecture.md")
        guard case .loaded(let doc) = read else {
            Issue.record("expected readArtifact to load")
            return
        }
        #expect(doc.exists && doc.reason == "archived" && doc.text?.contains("mermaid") == true)
    }

    @Test func swarmPeerBoardEdgesRenderInBraidAndScore() throws {
        let decoder = JSONDecoder.skit()
        var doc = try decoder.decode(SessionDocument.self, from: Fixtures.data("document.json"))
        var rel = try decoder.decode(Relations.self, from: Fixtures.data("relations.json"))

        // Attach a second subagent on the same spawn call (like a sharded `swarm(action:"add", tasks:[...])`)
        // and add a peer-to-peer `@mention` edge between the two workers plus a coordinator follow-up post.
        let sub1 = try #require(doc.subagents.first)
        var sub2 = sub1
        sub2.agentId = "worker-b"
        sub2.meta?.agentType = "slice-b"
        sub2.meta?.description = "Slice B worker"
        doc.subagents.append(sub2)

        let postTime = sub1.session?.firstAt.addingTimeInterval(1) ?? doc.firstAt
        rel.swarm = Relations.Swarm(
            title: "Slice Swarm",
            goal: .init(title: "Ship Slices", line: "Parallel execution"),
            threads: [.init(id: "t1", title: "Core", tasks: ["slice-a", "slice-b"])],
            members: [
                .init(name: "slice-a", agentId: sub1.agentId, model: "carbon", posts: 1),
                .init(name: "slice-b", agentId: sub2.agentId, model: "neon", posts: 1),
            ],
            posts: [
                .init(seq: 1, from: "slice-a", agentId: sub1.agentId, action: 0, turn: 0, at: postTime, mentions: ["slice-b"], text: "@slice-b types ready"),
                .init(seq: 2, from: "coordinator", action: 4, turn: 1, at: postTime.addingTimeInterval(2), mentions: ["slice-b"], text: "@slice-b wrap up"),
            ],
            edges: [
                .init(seq: 1, from: "slice-a", fromAgentId: sub1.agentId, fromAction: 0, to: "slice-b", toAgentId: sub2.agentId, at: postTime, summary: "@slice-b types ready"),
                .init(seq: 2, from: "coordinator", fromAction: 4, to: "slice-b", toAgentId: sub2.agentId, at: postTime.addingTimeInterval(2), summary: "@slice-b wrap up"),
            ],
            screenshots: [
                .init(from: "slice-b", agentId: sub2.agentId, action: 1, at: postTime, path: "/tmp/shot.png", caption: "Verified UI"),
            ]
        )

        let model = SessionModel(doc: doc, relations: rel)
        // Both sharded workers are indexed on the single spawn tool call.
        #expect(model.spawnedByTool[sub1.toolUseId ?? ""]?.count == 2)

        let braid = CanvasLayout(content: BraidContent(model: model))
        let boardEdges = braid.edges.filter { $0.kind == .board }
        #expect(boardEdges.count == 2, "one peer-to-peer edge and one coordinator follow-up edge")

        let score = ScoreLayout(model: model)
        #expect(score.edges.filter { $0.kind == .board }.count == 2)
    }

    @Test func battleModeGroupsArmsAndAutoPairsInCompare() async throws {
        let armA = """
        {"id":"arm-a","harness":"antigravity","project":"p","title":"Neon arm","cwd":"/w","battle_id":"battle-99","winning_conversation_id":"arm-b",
         "first_at":"2026-12-05T10:00:00Z","last_at":"2026-12-05T10:05:00Z","duration":"5m 00s","prompts":1,"turns":1,"system_turns":0,"requests":4,"tool_calls":3,"tool_errors":1,
         "images":0,"compactions":0,"api_errors":0,"subagents":0,"branches":0,
         "usage":{"input_tokens":100,"output_tokens":400,"cache_creation_input_tokens":0,"cache_read_input_tokens":0},"cache_hit_ratio":0,"models":[],"tools":[]}
        """
        let armB = """
        {"id":"arm-b","harness":"antigravity","project":"p","title":"Carbon arm","cwd":"/w","battle_id":"battle-99","winning_conversation_id":"arm-b",
         "first_at":"2026-12-05T10:00:01Z","last_at":"2026-12-05T10:06:00Z","duration":"5m 59s","prompts":1,"turns":1,"system_turns":0,"requests":5,"tool_calls":4,"tool_errors":0,
         "images":0,"compactions":0,"api_errors":0,"subagents":0,"branches":0,
         "usage":{"input_tokens":120,"output_tokens":500,"cache_creation_input_tokens":0,"cache_read_input_tokens":0},"cache_hit_ratio":0,"models":[],"tools":[]}
        """
        let solo = Fake.row("solo", cwd: "/w", last: "2026-12-05T11:00:00Z", turns: 2)
        let sessionsJSON = "[\(armA),\(armB),\(solo)]"

        let decoder = JSONDecoder.skit()
        let sessions = try decoder.decode([SessionSummary].self, from: Data(sessionsJSON.utf8))
        let groups = CompareContent.battleGroups(in: sessions)
        #expect(groups.count == 1)
        // Winning arm ("arm-b") is placed first.
        #expect(groups[0].battleId == "battle-99" && groups[0].first.id == "arm-b" && groups[0].second.id == "arm-a" && groups[0].winnerId == "arm-b")

        let measures = CompareContent.measures(groups[0].first, groups[0].second, modelA: nil, modelB: nil, statsA: nil, statsB: nil)
        #expect(measures.first?.label == "Battle outcome")
        #expect(measures.first?.a == "★ Winner" && measures.first?.b == "Contender")

        let base = Fake.responder()
        let server = try StubServer(path: StubServer.freshPath(), concurrent: false) { req in
            if req.hasPrefix("GET /v0/sessions ") { return StubServer.http(200, Data(sessionsJSON.utf8)) }
            return base(req)
        }
        let store = StoreTests.store(server)
        await store.connect()
        let window = WindowState()
        // Calling showCompare on the losing arm auto-pairs both battle arms with the winner first.
        window.showCompare("arm-a", in: store)
        #expect(window.page == .compare)
        #expect(window.compare.first == "arm-b" && window.compare.second == "arm-a")
    }
}
