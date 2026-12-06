import SkitKit
import SwiftUI

/// Find in this session (⌘F): the engine's search over this session in Keyword,
/// Hybrid, or Meaning mode, shared across Transcript, Canvas, and Timeline.
struct FindField: View {
    @Environment(AppStore.self) private var store
    @Environment(WindowState.self) private var window
    @Environment(\.palette) private var palette
    var sessionID: String
    @FocusState private var focused: Bool
    @State private var searching = false
    /// The stamp (`mode\nquery`) the current hits belong to.
    @State private var searched = ""
    /// Actions whose match came from a thinking block, unfolded when stepped onto.
    @State private var thoughtActions: Set<Int> = []

    private var needle: String { window.transcript.query.trimmingCharacters(in: .whitespaces) }

    var body: some View {
        let state = window.transcript
        let stamp = state.mode + "\n" + needle
        HStack(spacing: 6) {
            Image(systemName: "magnifyingglass").font(.system(size: 11)).foregroundStyle(palette.muted)
            TextField(state.mode.isEmpty ? "Find in this session" : "Find by meaning", text: Binding(get: { state.query }, set: { state.query = $0 }))
                .textFieldStyle(.plain).font(.system(size: 12.5)).frame(width: state.query.isEmpty && !focused ? 120 : 175)
                .focused($focused)
                .onSubmit {
                    // Return does not wait for the pause after typing.
                    if searched == stamp { step(1) } else { Task { await search(state.query, mode: state.mode, wait: false) } }
                }
                .onKeyPress(.escape) {
                    state.query = ""
                    state.findFailure = nil
                    focused = false
                    return .handled
                }
            SearchModePicker(mode: Binding(get: { state.mode }, set: { state.mode = $0 }), controlSize: .small)
            if needle.count >= 2 {
                statusLabel(state)
                Button { step(-1) } label: { Image(systemName: "chevron.up") }.disabled(state.hits.isEmpty).help("Previous match")
                Button { step(1) } label: { Image(systemName: "chevron.down") }.disabled(state.hits.isEmpty).help("Next match (Return)")
            }
        }
        .buttonStyle(.borderless)
        .padding(.horizontal, 8).padding(.vertical, 4)
        // Again when the session arrives: a hit opened from the Search page asks before it has loaded.
        .task(id: state.mode + "\n" + state.query + (store.model(sessionID) == nil ? "\n…" : "")) {
            await search(state.query, mode: state.mode, wait: searched.hasPrefix(state.mode + "\n"))
        }
        .onChange(of: state.findRequests) { focused = true }
        .help("Find in this session (⌘F)")
    }

    @ViewBuilder private func statusLabel(_ state: TranscriptState) -> some View {
        if searching {
            Text("…").font(.system(size: 11)).foregroundStyle(palette.muted).monospacedDigit().fixedSize()
        } else if let failure = state.findFailure {
            Text(SearchMode.compactFailureLabel(failure))
                .font(.system(size: 11)).foregroundStyle(palette.err).fixedSize()
                .help(failure)
        } else if state.hits.isEmpty {
            let meaning = state.mode == SearchMode.meaning
            Text(meaning ? "none close" : "none")
                .font(.system(size: 11)).foregroundStyle(palette.muted).fixedSize()
                .help(meaning ? "Nothing in this session passed the meaning threshold. Tool calls and results have no vectors — switch to Hybrid or Keyword to search tool output." : "No matches in this session")
        } else {
            Text("\(state.hitIndex + 1) of \(state.hits.count)")
                .font(.system(size: 11)).foregroundStyle(palette.muted).monospacedDigit().fixedSize()
        }
    }

    /// Searches once the typing has paused: every keystroke would otherwise
    /// search for a half-word and move the transcript under the typist.
    private func search(_ query: String, mode: String, wait: Bool = true) async {
        let state = window.transcript
        let needle = query.trimmingCharacters(in: .whitespaces)
        let stamp = mode + "\n" + needle
        guard needle.count >= 2 else {
            state.hits = []
            state.findFailure = nil
            thoughtActions = []
            searched = ""
            return
        }
        if stamp == searched { return }
        if wait {
            try? await Task.sleep(for: .milliseconds(mode.isEmpty ? 650 : 450))
            if Task.isCancelled { return }
        }
        searching = true
        defer { searching = false }
        let outcome = await store.findResult(needle, in: sessionID, mode: mode)
        guard !Task.isCancelled, let model = store.model(sessionID) else { return }
        switch outcome {
        case .failure(let error):
            let message = "\(error)"
            state.hits = []
            state.findFailure = message
            thoughtActions = []
            searched = stamp
            store.notice = message
        case .success(let found):
            state.findFailure = nil
            thoughtActions = Set(found.filter { $0.kind == "thinking" && $0.action >= 0 }.map(\.action))
            // Reading order in Keyword mode; nearest-first relevance order in Meaning and Hybrid.
            let order = model.focusOrder(folded: [])
            state.hits = SearchMode.orderedNodes(from: found, in: order, byReadingOrder: mode.isEmpty)
            // A hit opened from the Summary, Palette, or Search page starts on that hit.
            state.hitIndex = state.startAt.flatMap { state.hits.firstIndex(of: $0) } ?? 0
            state.startAt = nil
            searched = stamp
            show()
        }
    }

    private func step(_ by: Int) {
        let state = window.transcript
        guard !state.hits.isEmpty else { return }
        state.hitIndex = (state.hitIndex + by + state.hits.count) % state.hits.count
        show()
    }

    private func show() {
        let state = window.transcript
        guard state.hits.indices.contains(state.hitIndex), let model = store.model(sessionID) else { return }
        let key = state.hits[state.hitIndex]
        // A match inside folded tool calls shows them again.
        if let turn = model.turnIndex(of: key), state.folded.contains(turn), model.isHiddenWhenFolded(key) {
            window.setFolded(turn, false, in: model)
        }
        if case .action(let index) = key, thoughtActions.contains(index) {
            state.openThoughts.insert(index)
        }
        state.focus = key
        if case .subagent(let id) = key, let tool = model.subagent(id)?.toolUseId { state.open.insert(.tool(tool)) }
        state.scrollTarget = model.itemID(for: key)
        if window.selection != nil { window.selection = key }
    }
}

/// What can be done to a session, shared by the toolbar's More menu and the Session menu.
struct SessionActions: View {
    @Environment(AppStore.self) private var store
    @Environment(WindowState.self) private var window
    @Environment(\.openWindow) private var openWindow
    var id: String

    var body: some View {
        // A session that is running: back to the window or the terminal it runs in.
        if let host = store.nowSession(id)?.host {
            Button(HostContent.title(host)) { HostOpener.open(host) }
            Divider()
        }
        Button(store.annotation(id).pinned ? "Unpin" : "Pin") { Task { await store.togglePin(id) } }
        Button("Open in New Window") { openWindow(value: id) }
        Divider()
        Button("Copy Link") { AppActions.copyLink(window, store) }
        Button("Copy Session ID") { Exporter.copy(id) }
        Button("Export as Markdown…") { if let session = store.session(id) { Exporter.saveSession(session, store: store) } }
        Divider()
        Button("Archive Now") { Task { await store.archiveNow(id) } }
        Button("Forget from Archive…", role: .destructive) { window.forgetCandidateID = id }
    }
}
