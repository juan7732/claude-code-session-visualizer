import Foundation
import SkitKit
import SkitTestSupport
import Testing
@testable import SessionVisualizer

/// Phase 3 (#14, #6, #5): Single-session archive deletion (`forgetSession`),
/// resumed turn cuts & continuation lineage, and per-turn file snapshots,
/// unified diffs, session-wide attachments, and `--kind file` search scopes.
@Suite struct Phase3Tests {
    @Test func forgetSessionPurgesStoreStateAndUpdatesNotice() async throws {
        let forgetJSON = """
        {"id":"aaa","harness":"claude","project":"p","title":"Session aaa","removed_files":3,"removed_bytes":1024,"removed_index":true,"pruned_vectors":2,"removed_annotation":true,"source_exists":false,"forgotten":true}
        """
        let base = Fake.responder()
        let server = try StubServer(path: StubServer.freshPath(), concurrent: false) { req in
            let line = req.prefix { $0 != "\r" }
            if line.hasPrefix("DELETE /v0/sessions/aaa ") {
                return StubServer.http(200, Data(forgetJSON.utf8))
            }
            return base(req)
        }
        let store = StoreTests.store(server)
        await store.connect()
        await store.togglePin("aaa")
        await store.loadModel("aaa")
        #expect(store.session("aaa") != nil)
        #expect(store.model("aaa") != nil)
        #expect(store.annotation("aaa").pinned)

        let ok = await store.forgetSession("aaa")
        #expect(ok)
        #expect(store.session("aaa") == nil)
        #expect(store.model("aaa") == nil)
        #expect(!store.annotation("aaa").pinned)
        #expect(store.notice?.contains("Forgot") == true)
    }

    @Test func resumedSessionLineageAndInferredTurnsDecodeCleanly() throws {
        let decoder = JSONDecoder.skit()
        var doc = try decoder.decode(SessionDocument.self, from: Fixtures.data("document.json"))
        let rel = try decoder.decode(Relations.self, from: Fixtures.data("relations.json"))

        doc.parentSessionId = "parent-0000-1111"
        doc.childSessionIds = ["child-2222-3333"]
        doc.summary.parentSessionId = "parent-0000-1111"
        doc.summary.childSessionIds = ["child-2222-3333"]
        doc.summary.inferredTurns = 1
        doc.turns[0].inferred = true
        doc.turns[0].origin = "resumed"
        doc.turns[0].promptIndex = nil

        let model = SessionModel(doc: doc, relations: rel)
        #expect(model.doc.parentSessionId == "parent-0000-1111")
        #expect(model.doc.childSessionIds == ["child-2222-3333"])
        #expect(model.doc.turns[0].inferred == true)
        #expect(model.doc.summary.inferredTurns == 1)

        let braid = BraidContent(model: model)
        #expect(braid.turns[0].card.tip.contains("turn boundary inferred"))
    }

    @Test func attachmentsMergeWithPromptContextAndSessionFileLoadsDiffs() async throws {
        let decoder = JSONDecoder.skit()
        let doc = try decoder.decode(SessionDocument.self, from: Fixtures.data("document.json"))
        let rel = try decoder.decode(Relations.self, from: Fixtures.data("relations.json"))
        let model = SessionModel(doc: doc, relations: rel)

        let attachments = try decoder.decode([SessionAttachment].self, from: Fixtures.data("attachments.json"))
        let merged = FilesContent.context(of: model, attachments: attachments)
        // 1 prompt-injected block (`ide_opened_file`) + 3 session-wide `attachment` records = 4 chronological context items.
        #expect(merged.count == 4)
        #expect(merged.filter { $0.source == "attachment" }.count == 3)
        #expect(merged.filter { $0.source == "prompt" }.count == 1)
        #expect(merged.contains { $0.kind == "compact file reference" && $0.filename == "/Xxxxx/xxxx/xxxx/notes.md" })

        // SearchKind exposes `"file"` in Keyword and Hybrid modes, and omits it in Meaning mode.
        #expect(SearchMode.scopes(for: SearchMode.keyword).contains { $0.kind == "file" && $0.label == "Files" })
        #expect(SearchMode.scopes(for: SearchMode.hybrid).contains { $0.kind == "file" })
        #expect(!SearchMode.scopes(for: SearchMode.meaning).contains { $0.kind == "file" })

        // AppStore loads attachments and sessionFile over /v0.
        let attRaw = try Fixtures.data("attachments.json")
        let sfRaw = try Fixtures.data("session-file.json")
        let base = Fake.responder()
        let server = try StubServer(path: StubServer.freshPath(), concurrent: false) { req in
            let line = req.prefix { $0 != "\r" }
            if line.hasPrefix("GET /v0/sessions/aaa/attachments ") { return StubServer.http(200, attRaw) }
            if line.hasPrefix("GET /v0/sessions/aaa/file?path=") { return StubServer.http(200, sfRaw) }
            return base(req)
        }
        let store = StoreTests.store(server)
        await store.connect()
        await store.loadSessionAttachments("aaa")
        guard case .loaded(let loadedAtts) = store.sessionAttachments["aaa"] else {
            Issue.record("expected sessionAttachments to load")
            return
        }
        #expect(loadedAtts.count == 3)

        let sfRes = await store.readSessionFile(session: "aaa", path: "plan.md")
        guard case .loaded(let sf) = sfRes else {
            Issue.record("expected readSessionFile to load")
            return
        }
        #expect(sf.snapshots.count == 1 && sf.touches.first?.linesAdded == 1)
    }
}
