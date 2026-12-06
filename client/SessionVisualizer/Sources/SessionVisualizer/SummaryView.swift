import SkitKit
import SwiftUI

/// What a session was about, at a glance (mock: `?view=summary`, the
/// Dashboard): cards over the numbers, then the turns one line each, the map of
/// what they touched, and the hours it was alive. Every row that names a node selects it, and the drawer
/// under the page shows it.
struct SummaryView: View {
    @Environment(AppStore.self) private var store
    @Environment(WindowState.self) private var window
    @Environment(\.palette) private var palette
    @AppStorage(SettingsKey.summaryDigest) private var showDigest = true
    @AppStorage(SettingsKey.summaryHours) private var showHours = true
    @AppStorage(SettingsKey.summaryMap) private var showMap = true
    /// A part of the page a snapshot is taken of ("digest", "map", "hours"): brought to the top once it is there.
    @Environment(\.snapshotSummaryPart) private var snapshotPart
    var session: SessionSummary

    var body: some View {
        let model = store.model(session.id)
        // The numbers of the open session come from /stats, which is computed
        // from the transcript as it is now; the list row may be a little older.
        let stats: SessionSummary = { if case .loaded(let s) = store.stats[session.id] { s } else { session } }()
        ScrollViewReader { proxy in
            ScrollView {
                // A plain stack: see Digest for why nothing on this page is lazy.
                VStack(alignment: .leading, spacing: 0) {
                    SummaryHead(session: session)
                    VStack(spacing: 12) {
                        row {
                            AboutCard(title: "What it is about", text: model?.firstPrompt?.text, model: model, target: model?.firstPrompt.flatMap { p in model?.doc.turns.first { $0.promptIndex == p.index } }.map { .turn($0.index) })
                            AboutCard(title: "Where it ended", text: model?.ending?.text, model: model, target: model?.ending.map { .action($0.index) })
                        }
                        row {
                            SizeCard(stats: stats)
                            OutcomeCard(stats: stats, model: model)
                            ProblemsCard(stats: stats, model: model)
                        }
                        row {
                            ContextCard(sessionID: session.id, live: store.isLive(session.id), model: model)
                            ParallelCard(model: model)
                            OutsideCard(model: model)
                        }
                        row {
                            WhereCard(stats: stats, model: model)
                            HowCard(stats: stats, model: model)
                        }
                    }
                    .padding(.top, 18)
                    if let model {
                        SessionSearchBox(model: model).padding(.top, 22)
                        if let swarm = model.relations.swarm { SwarmCard(model: model, swarm: swarm).padding(.top, 22).id("swarm") }
                        if !model.relations.chapters.isEmpty { ChaptersCard(model: model).padding(.top, 22).id("chapters") }
                        if showDigest { Digest(model: model).padding(.top, 22).id("digest") }
                        if showMap { ArcsMap(model: model, layout: ArcsLayout(model: model)).padding(.top, 22).id("map") }
                        if showHours, let grid = HoursGrid(turns: model.doc.turns) { HoursCard(model: model, grid: grid).padding(.top, 18).id("hours") }
                    } else if case .failed(let why) = store.models[session.id] {
                        Text("Could not read the session: \(why)").font(.system(size: 12)).foregroundStyle(palette.err).padding(.top, 18)
                    }
                    SessionNote(sessionID: session.id).padding(.top, 18)
                }
                .frame(maxWidth: Metric.wideColumn, alignment: .leading)
                .padding(.horizontal, 28).padding(.top, 24).padding(.bottom, 60)
                .frame(maxWidth: .infinity)
            }
            .background(palette.bg)
            .task(id: model == nil) {
                // The parts under the cards are there once the session has been read.
                guard let snapshotPart, model != nil else { return }
                try? await Task.sleep(for: .milliseconds(100))
                proxy.scrollTo(snapshotPart, anchor: .top)
            }
        }
    }

    /// Cards side by side, as wide as each other and as tall as the tallest.
    private func row<Content: View>(@ViewBuilder _ content: () -> Content) -> some View {
        HStack(alignment: .top, spacing: 12) { content() }.fixedSize(horizontal: false, vertical: true)
    }
}

// MARK: Head

/// Title, when and where, pin and tags.
private struct SummaryHead: View {
    @Environment(AppStore.self) private var store
    @Environment(WindowState.self) private var window
    @Environment(\.palette) private var palette
    var session: SessionSummary
    @State private var newTag = ""

    var body: some View {
        let note = store.annotation(session.id)
        let parentID = session.parentSessionId ?? store.model(session.id)?.doc.parentSessionId
        let childIDs = session.childSessionIds ?? store.model(session.id)?.doc.childSessionIds ?? []
        VStack(alignment: .leading, spacing: 0) {
            Text(session.title).font(.display(30)).tracking(-0.3).textSelection(.enabled)
            when.padding(.top, 6)
            if (parentID != nil && parentID?.isEmpty == false) || !childIDs.isEmpty {
                lineageRow(parentID: parentID, childIDs: childIDs).padding(.top, 6)
            }
            tagRow(note).padding(.top, 10)
        }
    }

    private var when: some View {
        HStack(spacing: 8) {
            HarnessBadge(harness: session.harness)
            if let bid = session.battleId, !bid.isEmpty {
                let won = session.winningConversationId == session.id
                Badge(text: won ? "★ Battle winner" : "⚔ Battle", color: won ? palette.ok : palette.plug)
                    .help("Battle \(bid)")
            }
            if store.isLive(session.id) {
                Circle().fill(palette.ok).frame(width: 7, height: 7)
                Text("Live")
            } else {
                Text(session.archivedOnly == true ? "Archived; source gone" : "Archived")
            }
            Text("·")
            Text("\(Format.dateTime(session.firstAt)) → \(Format.dateTime(session.lastAt))")
            Text("·")
            Text(session.duration)
            if let cwd = session.cwd {
                Text("·")
                Text(Format.middleEllipsis(Format.homeRelative(cwd), max: 40)).help(cwd)
            }
            if let cwds = session.cwds, cwds.count > 1 {
                Text("·")
                Text("\(cwds.count) directories").help(cwds.joined(separator: "\n"))
            }
        }
        .font(.label(12)).foregroundStyle(palette.muted).lineLimit(1)
    }

    private func lineageRow(parentID: String?, childIDs: [String]) -> some View {
        HStack(spacing: 8) {
            Image(systemName: "arrow.triangle.branch").font(.system(size: 11)).foregroundStyle(palette.muted)
            if let parentID, !parentID.isEmpty {
                Text("Continued from").foregroundStyle(palette.muted)
                Button(store.session(parentID)?.title ?? Format.shortID(parentID)) {
                    window.open(session: parentID, view: .summary)
                }
                .buttonStyle(.plain).foregroundStyle(palette.accent)
            }
            if !childIDs.isEmpty {
                if parentID != nil, parentID?.isEmpty == false { Text("·").foregroundStyle(palette.muted) }
                Text("Continued in").foregroundStyle(palette.muted)
                ForEach(childIDs, id: \.self) { cid in
                    Button(store.session(cid)?.title ?? Format.shortID(cid)) {
                        window.open(session: cid, view: .summary)
                    }
                    .buttonStyle(.plain).foregroundStyle(palette.accent)
                }
            }
        }
        .font(.label(12)).lineLimit(1)
    }

    private func tagRow(_ note: Annotation) -> some View {
        HStack(spacing: 8) {
            Button {
                Task { await store.togglePin(session.id) }
            } label: {
                Label(note.pinned ? "Pinned" : "Pin", systemImage: note.pinned ? "star.fill" : "star")
                    .font(.system(size: 12)).foregroundStyle(note.pinned ? palette.warn : palette.muted)
            }
            .buttonStyle(.plain)
            ForEach(note.tags, id: \.self) { tag in
                HStack(spacing: 4) {
                    Text("#" + tag)
                    Button {
                        Task { await store.removeTag(session.id, tag) }
                    } label: {
                        Image(systemName: "xmark").font(.system(size: 8, weight: .bold))
                    }
                    .buttonStyle(.plain).help("Remove tag")
                }
                .font(.system(size: 11.5)).foregroundStyle(palette.ink2)
                .padding(.horizontal, 8).padding(.vertical, 2).background(palette.line, in: Capsule())
            }
            TextField("add a tag", text: $newTag)
                .textFieldStyle(.plain).font(.system(size: 12)).frame(width: 90)
                .overlay(alignment: .bottom) { Rectangle().fill(palette.line2).frame(height: 1).offset(y: 3) }
                .onSubmit {
                    let tag = newTag
                    newTag = ""
                    Task { await store.addTag(session.id, tag) }
                }
            Spacer()
            if let bid = session.battleId, !bid.isEmpty {
                Button("Compare Battle") { window.showCompare(session.id, in: store) }
                    .buttonStyle(.plain).font(.system(size: 12)).foregroundStyle(palette.plug)
            }
            Button("Export as Markdown…") { Exporter.saveSession(session, store: store) }
                .buttonStyle(.plain).font(.system(size: 12)).foregroundStyle(palette.accent)
        }
    }
}

// MARK: Search this session

/// "Did we talk about X here?" answered on the page: yes with where, or no
/// with a way to ask every session, by Keyword, Hybrid, or Meaning.
private struct SessionSearchBox: View {
    @Environment(AppStore.self) private var store
    @Environment(WindowState.self) private var window
    @Environment(\.palette) private var palette
    var model: SessionModel
    @State private var hits: [SearchHit] = []
    @State private var failure: String?
    @State private var searched = ""
    @State private var searching = false

    var body: some View {
        let state = window.transcript
        let needle = state.summaryQuery.trimmingCharacters(in: .whitespaces)
        let scopes = SearchMode.scopes(for: state.summaryMode)
        let effectiveKind = scopes.contains(where: { $0.kind == state.summaryKind }) ? state.summaryKind : ""
        let stamp = state.summaryMode + "\n" + needle + "\n" + effectiveKind
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 8) {
                HStack(spacing: 6) {
                    Image(systemName: "magnifyingglass").font(.system(size: 12)).foregroundStyle(palette.muted)
                    TextField(state.summaryMode.isEmpty ? "Search this session" : "Ask about this session in your own words",
                              text: Binding(get: { state.summaryQuery }, set: { state.summaryQuery = $0 }))
                        .textFieldStyle(.plain).font(.system(size: 13))
                        .onSubmit { Task { await search(wait: false) } }
                    if searching { ProgressView().controlSize(.small) }
                }
                .padding(.horizontal, 10).padding(.vertical, 7)
                .background(palette.panel, in: RoundedRectangle(cornerRadius: Metric.radius, style: .continuous))
                .overlay(RoundedRectangle(cornerRadius: Metric.radius, style: .continuous).stroke(palette.line2))
                SearchModePicker(mode: Binding(get: { state.summaryMode }, set: { next in
                    state.summaryMode = next
                    if !SearchMode.scopes(for: next).contains(where: { $0.kind == state.summaryKind }) {
                        state.summaryKind = ""
                    }
                }))
            }
            HStack(spacing: 6) {
                ForEach(scopes, id: \.kind) { kind, label in
                    Chip(title: label, on: effectiveKind == kind) { state.summaryKind = kind }
                }
                if state.summaryMode == SearchMode.meaning {
                    Text("Tool calls use Hybrid or Keyword")
                        .font(.system(size: 11)).foregroundStyle(palette.muted).padding(.leading, 4)
                }
            }
            if needle.count >= 2, searched == stamp { answer(needle, mode: state.summaryMode) }
        }
        .task(id: state.summaryMode + "\n" + state.summaryQuery + "\n" + effectiveKind) { await search(wait: true) }
    }

    private func search(wait: Bool) async {
        let state = window.transcript
        let mode = state.summaryMode
        let scopes = SearchMode.scopes(for: mode)
        let kind = scopes.contains(where: { $0.kind == state.summaryKind }) ? state.summaryKind : ""
        let needle = state.summaryQuery.trimmingCharacters(in: .whitespaces)
        let stamp = mode + "\n" + needle + "\n" + kind
        guard needle.count >= 2 else {
            hits = []
            failure = nil
            searched = ""
            return
        }
        if wait {
            try? await Task.sleep(for: .milliseconds(450))
            if Task.isCancelled { return }
        }
        searching = true
        defer { searching = false }
        let outcome = await store.findResult(needle, in: model.doc.id, kind: kind, mode: mode)
        if Task.isCancelled { return }
        switch outcome {
        case .failure(let error):
            hits = []
            failure = "\(error)"
        case .success(let found):
            failure = nil
            hits = mode.isEmpty ? found.sorted { ($0.at ?? .distantPast) < ($1.at ?? .distantPast) } : found
        }
        searched = stamp
    }

    @ViewBuilder private func answer(_ needle: String, mode: String) -> some View {
        if let failure {
            HStack(spacing: 8) {
                Text(failure).textSelection(.enabled)
                Spacer(minLength: 6)
                if !mode.isEmpty {
                    Button("Use Keyword") { window.transcript.summaryMode = SearchMode.keyword }
                        .buttonStyle(.plain).foregroundStyle(palette.accent).fixedSize()
                }
            }
            .font(.system(size: 12.5)).foregroundStyle(palette.err)
            .padding(.horizontal, 12).padding(.vertical, 9).frame(maxWidth: .infinity, alignment: .leading)
            .background(palette.panel, in: RoundedRectangle(cornerRadius: Metric.radius, style: .continuous))
            .overlay(RoundedRectangle(cornerRadius: Metric.radius, style: .continuous).stroke(palette.err.opacity(0.6)))
        } else if hits.isEmpty {
            let meaning = mode == SearchMode.meaning
            HStack(spacing: 6) {
                if meaning {
                    (Text("Nothing close enough.").fontWeight(.semibold)
                        + Text(" No passage in this session is close in meaning to “\(needle)” (tool calls and results have no vectors)."))
                } else {
                    (Text("No.").fontWeight(.semibold) + Text(" “\(needle)” does not appear in this session."))
                }
                Button("Search all sessions") {
                    window.search.mode = mode
                    window.search.query = needle
                    window.page = .search
                }
                .buttonStyle(.plain).foregroundStyle(palette.accent)
            }
            .font(.system(size: 12.5)).foregroundStyle(palette.muted)
            .padding(.horizontal, 12).padding(.vertical, 9).frame(maxWidth: .infinity, alignment: .leading)
            .background(palette.panel, in: RoundedRectangle(cornerRadius: Metric.radius, style: .continuous))
        } else {
            let turns = Set(hits.map(\.turn).filter { $0 >= 0 }).count
            let summaryText: String = switch mode {
            case SearchMode.meaning:
                " \(hits.count) passage\(hits.count == 1 ? "" : "s") in \(max(1, turns)) turn\(max(1, turns) == 1 ? "" : "s") close to “\(needle)”, nearest first."
            case SearchMode.hybrid:
                " \(hits.count) match\(hits.count == 1 ? "" : "es") in \(max(1, turns)) turn\(max(1, turns) == 1 ? "" : "s") for “\(needle)”, closest in meaning first."
            default:
                " “\(needle)” appears \(hits.count) time\(hits.count == 1 ? "" : "s") in \(max(1, turns)) turn\(max(1, turns) == 1 ? "" : "s")"
                    + (hits.first?.at.map { ", first at \(Format.dateTime($0))." } ?? ".")
            }
            (Text("Yes.").fontWeight(.semibold) + Text(summaryText))
                .font(.system(size: 12.5))
                .padding(.horizontal, 12).padding(.vertical, 9).frame(maxWidth: .infinity, alignment: .leading)
                .background(palette.panel, in: RoundedRectangle(cornerRadius: Metric.radius, style: .continuous))
                .overlay(RoundedRectangle(cornerRadius: Metric.radius, style: .continuous).stroke(palette.ok))
            VStack(spacing: 0) {
                ForEach(Array(hits.prefix(12).enumerated()), id: \.offset) { _, hit in
                    HitLine(hit: hit) {
                        if let key = SessionModel.key(for: hit) { window.reveal(key, in: model, query: needle, mode: mode) }
                    }
                }
            }
            if hits.count > 12 {
                Button("\(hits.count - 12) more in the Transcript") {
                    if let key = hits.first.flatMap(SessionModel.key(for:)) { window.reveal(key, in: model, query: needle, mode: mode) }
                }
                .buttonStyle(.plain).font(.system(size: 12)).foregroundStyle(palette.accent).padding(.leading, 10)
            }
        }
    }
}

/// One match: where, what kind, the words around it.
private struct HitLine: View {
    @Environment(\.palette) private var palette
    var hit: SearchHit
    var action: () -> Void
    @State private var hover = false

    var body: some View {
        HStack(spacing: 10) {
            Text(hit.turn >= 0 ? "turn \(hit.turn)" + (hit.action >= 0 ? " · a\(hit.action)" : "") : "session")
                .font(.system(size: 11, design: .monospaced)).foregroundStyle(palette.muted).frame(width: 96, alignment: .leading)
            Badge(text: SearchKind.label(hit.kind), color: SearchKind.color(hit.kind, palette)).frame(width: 84, alignment: .leading)
            Text(Snippet.attributed(hit.snippet, palette: palette)).font(.system(size: 12)).lineLimit(1)
            Spacer(minLength: 6)
            if (hit.match == "meaning" || hit.match == "both"), let cosine = hit.cosine {
                Text(String(format: "%.2f", cosine))
                    .font(.system(size: 10.5, design: .monospaced)).foregroundStyle(palette.muted)
                    .help("Cosine similarity (1.00 is identical)")
            }
            if let at = hit.at {
                Text(at.formatted(date: .omitted, time: .shortened)).font(.system(size: 11, design: .monospaced)).foregroundStyle(palette.muted)
            }
        }
        .padding(.horizontal, 10).padding(.vertical, 6)
        .background(hover ? palette.panel : .clear, in: RoundedRectangle(cornerRadius: Metric.radius, style: .continuous))
        .contentShape(Rectangle())
        .onHover { hover = $0 }
        .onTapGesture(perform: action)
    }
}

// MARK: Note

/// A note on the session as a whole, kept by the engine.
private struct SessionNote: View {
    @Environment(AppStore.self) private var store
    @Environment(\.palette) private var palette
    var sessionID: String
    @State private var edit = NoteEdit()

    var body: some View {
        Card(title: "Note") {
            TextField("Add a note on this session", text: $edit.text, axis: .vertical)
                .textFieldStyle(.plain).font(.system(size: 13)).lineLimit(1...8)
                .onSubmit { save() }
            if edit.failed {
                Text(edit.status(hint: "")).font(.system(size: 11.5)).foregroundStyle(palette.err)
            }
            if edit.dirty {
                Button(edit.saving ? "Saving…" : "Save") { save() }.buttonStyle(.plain).font(.system(size: 12)).foregroundStyle(palette.accent).disabled(edit.saving)
            }
        }
        .onAppear {
            edit = NoteEdit(saved: store.annotation(sessionID).notes["session"] ?? "", unsaved: store.unsavedNote(sessionID, key: "session"))
        }
        .onDisappear { if edit.dirty { save() } }
    }

    private func save() {
        let (id, value) = (sessionID, edit.text)
        edit.saving = true
        Task {
            let result = await store.setNote(id, key: "session", value)
            if id == sessionID { edit.finish(result) }
        }
    }
}
