import SkitKit
import SwiftUI

/// What the session touched (mock: `?view=files`): every file with the turns
/// that touched it and what each touch did; the context Claude Code added to
/// the prompts; the images that were pasted in or came back from a tool.
struct FilesView: View {
    @Environment(AppStore.self) private var store
    @Environment(WindowState.self) private var window
    @Environment(\.palette) private var palette
    @AppStorage(SettingsKey.inspector) private var inspector = true
    var model: SessionModel
    @FocusState private var filtering: Bool

    private var id: String { model.doc.id }

    var body: some View {
        let state = window.files
        let files = FilesContent.files(of: model, matching: state.filter)
        let attachments: [SessionAttachment] = if case .loaded(let list) = store.sessionAttachments[id] { list } else { [] }
        let blocks = FilesContent.context(of: model, attachments: attachments)
        let images: [SessionImage] = if case .loaded(let list) = store.images[id] { list } else { [] }
        let artifacts: [ArtifactItem] = if case .loaded(let list) = store.sessionArtifacts[id] { list } else { [] }
        let showsArtifactsTab = !artifacts.isEmpty || model.doc.summary.harness == "antigravity"
        HStack(spacing: 0) {
            VStack(spacing: 0) {
                Picker("Show", selection: Binding(get: { state.tab }, set: { state.tab = $0 })) {
                    Text("Files \(model.relations.files.count)").tag(FilesTab.files)
                    if showsArtifactsTab { Text("Artifacts \(artifacts.count)").tag(FilesTab.artifacts) }
                    Text("Context \(blocks.count)").tag(FilesTab.context)
                    Text("Images \(model.doc.summary.images)").tag(FilesTab.images)
                }
                .pickerStyle(.segmented).labelsHidden()
                .padding(.horizontal, 14).padding(.top, 12).padding(.bottom, 8)
                switch state.tab {
                case .files: fileList(files, state)
                case .artifacts: SessionArtifactList(items: artifacts, selected: Binding(get: { state.selectedArtifact }, set: { state.selectedArtifact = $0 }))
                case .context: ContextKindList(model: model, blocks: blocks)
                case .images: ImageList(images: images)
                }
            }
            .frame(width: 400)
            Rectangle().fill(palette.line).frame(width: 1)
            Group {
                switch state.tab {
                case .files:
                    if let file = current(files, state) { FileDetail(model: model, file: file).id(file.path) } else { nothing("This session touched no file the engine can see.") }
                case .artifacts:
                    if let item = artifacts.first(where: { $0.name == state.selectedArtifact }) ?? artifacts.first {
                        ArtifactReader(item: item, inSessionModel: model).id(item.id)
                    } else {
                        nothing("No deliverables under brain/\(Format.shortID(id))/ in this session.")
                    }
                case .context:
                    ContextGallery(model: model, blocks: blocks.filter { state.contextKind == nil || $0.kind == state.contextKind })
                case .images:
                    ImageGallery(model: model, images: store.images[id])
                }
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
        }
        .background(palette.bg)
        .overlay {
            if let index = state.lightbox, let image = images.first(where: { $0.index == index }) {
                Lightbox(model: model, image: image, images: images)
            }
        }
        .task(id: id) {
            await store.loadImages(id)
            await store.loadSessionArtifacts(id)
            await store.loadSessionAttachments(id)
        }
        // A link to a file, or a file chosen on the Summary's map: show it here.
        .onChange(of: window.selection, initial: true) { _, key in
            if case .file(let path) = key, model.filesByPath[path] != nil {
                state.tab = .files
                if state.selected != path { state.selectedTurn = nil }
                state.selected = path
            }
        }
    }

    private func current(_ files: [Relations.FileTouched], _ state: FilesState) -> Relations.FileTouched? {
        state.selected.flatMap { model.filesByPath[$0] } ?? files.first
    }

    private func nothing(_ text: String) -> some View {
        Text(text).foregroundStyle(palette.muted).frame(maxWidth: .infinity, maxHeight: .infinity)
    }

    private func fileList(_ files: [Relations.FileTouched], _ state: FilesState) -> some View {
        VStack(spacing: 0) {
            HStack(spacing: 6) {
                Image(systemName: "magnifyingglass").font(.system(size: 11)).foregroundStyle(palette.muted)
                TextField("Filter files", text: Binding(get: { state.filter }, set: { state.filter = $0 }))
                    .textFieldStyle(.plain).font(.system(size: 12.5)).focused($filtering)
                    .onKeyPress(.escape) {
                        state.filter = ""
                        filtering = false
                        return .handled
                    }
            }
            .padding(.horizontal, 10).padding(.vertical, 6)
            .background(palette.panel, in: RoundedRectangle(cornerRadius: 9, style: .continuous))
            .padding(.horizontal, 14).padding(.bottom, 6)
            if files.isEmpty {
                nothing(state.filter.isEmpty ? "No files." : "No file matches.")
            } else {
                let chosen = current(files, state)?.path
                ScrollView {
                    LazyVStack(spacing: 2) {
                        ForEach(files, id: \.path) { file in
                            FilesListRow(selected: file.path == chosen, symbol: "doc", title: FilesContent.name(file.path),
                                         facts: FilesContent.facts(file), detail: Format.middleEllipsis(Format.homeRelative(file.path), max: 52)) {
                                if state.selected != file.path { state.selectedTurn = nil }
                                state.selected = file.path
                                if window.selection != nil { window.selection = .file(file.path) }
                            }
                            .contextMenu {
                                Button("Inspect") {
                                    inspector = true
                                    state.selected = file.path
                                    window.selection = .file(file.path)
                                }
                                Button("Copy Path") { Exporter.copy(file.path) }
                                Button("Copy Link") {
                                    if let url = SessionLink.url(session: id, view: .files, key: .file(file.path)) { Exporter.copy(url.absoluteString) }
                                }
                            }
                        }
                    }
                    .padding(.horizontal, 8).padding(.bottom, 20)
                }
            }
        }
    }
}

/// A row of the left-hand lists: a glyph, a name with its facts beside it, a quieter line under them.
struct FilesListRow: View {
    @Environment(\.palette) private var palette
    var selected: Bool
    var symbol: String
    var title: String
    var facts: String
    var detail: String?
    var action: () -> Void
    @State private var hover = false

    var body: some View {
        Button(action: action) {
            HStack(alignment: .top, spacing: 9) {
                Image(systemName: symbol).font(.system(size: 12)).foregroundStyle(palette.muted).frame(width: 16).padding(.top, 2)
                VStack(alignment: .leading, spacing: 2) {
                    (Text(title).font(.system(size: 12.5, weight: .semibold)) + Text("  " + facts).font(.system(size: 11.5)).foregroundStyle(palette.muted))
                        .lineLimit(2)
                    if let detail {
                        Text(detail).font(.system(size: 10.5, design: .monospaced)).foregroundStyle(palette.muted).lineLimit(1)
                    }
                }
                Spacer(minLength: 0)
            }
            .padding(.horizontal, 8).padding(.vertical, 7)
            .background(selected ? palette.panel : hover ? palette.panel2.opacity(0.6) : .clear, in: RoundedRectangle(cornerRadius: 9, style: .continuous))
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .onHover { hover = $0 }
    }
}

/// One file: where in the session it was touched, the file as it is now, and
/// each touch with the command or edit that made it and what came back.
private struct FileDetail: View {
    @Environment(AppStore.self) private var store
    @Environment(WindowState.self) private var window
    @Environment(\.palette) private var palette
    @AppStorage(SettingsKey.inspector) private var inspector = true
    var model: SessionModel
    var file: Relations.FileTouched
    @State private var all = false
    @State private var sessionFile: Loadable<SessionFileView> = .loading

    private static let first = 40

    var body: some View {
        let name = file.path.split(separator: "/").last.map(String.init) ?? file.path
        let state = window.files
        VStack(alignment: .leading, spacing: 12) {
            VStack(alignment: .leading, spacing: 4) {
                HStack(alignment: .firstTextBaseline, spacing: 10) {
                    Text(FilesContent.name(file.path)).font(.display(20))
                    Text(Format.homeRelative(file.path)).font(.system(size: 11.5, design: .monospaced)).foregroundStyle(palette.muted).lineLimit(1).truncationMode(.middle)
                        .textSelection(.enabled)
                }
                HStack(spacing: 10) {
                    Text("\(file.touches.count) touch\(file.touches.count == 1 ? "" : "es"), \(file.writes) write\(file.writes == 1 ? "" : "s"), across \(file.turns) turn\(file.turns == 1 ? "" : "s")")
                        .foregroundStyle(palette.ink2)
                    Button("Inspect") {
                        inspector = true
                        window.selection = .file(file.path)
                    }
                    .buttonStyle(.plain).foregroundStyle(palette.accent)
                    Spacer()
                    Picker("Show", selection: Binding(get: { state.showsTouches }, set: { state.showsTouches = $0 })) {
                        Text("The file").tag(false)
                        Text("Touches \(file.touches.count)").tag(true)
                    }
                    .pickerStyle(.segmented).labelsHidden().fixedSize()
                }
                .font(.system(size: 12.5))
            }
            TurnStrip(marks: FilesContent.strip(file, turns: model.doc.turns.count))
                .help("One mark per turn of the session: green where a turn wrote the file, grey where it only read it.")
            if state.showsTouches {
                touches(name)
            } else {
                FilePane(model: model, file: file, sessionFile: sessionFile)
            }
        }
        .padding(.horizontal, 28).padding(.top, 18).padding(.bottom, state.showsTouches ? 0 : 18)
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .task(id: file.path + "\n" + model.doc.id) {
            sessionFile = .loading
            sessionFile = await store.readSessionFile(session: model.doc.id, path: file.path)
        }
    }

    /// What the session did to the file, a card a touch.
    private func touches(_ name: String) -> some View {
        let shown = all ? file.touches : Array(file.touches.prefix(Self.first))
        let diffsByTool: [String: SessionFileView.TouchDiff] = if case .loaded(let sv) = sessionFile {
            Dictionary(sv.touches.map { ($0.toolId, $0) }, uniquingKeysWith: { a, _ in a })
        } else {
            [:]
        }
        return ScrollView {
            // A plain stack: a file has tens of touches, not thousands.
            VStack(alignment: .leading, spacing: 12) {
                ForEach(Array(shown.enumerated()), id: \.offset) { _, touch in
                    TouchCard(model: model, touch: touch, touchDiff: diffsByTool[touch.toolId], name: name)
                }
                if file.touches.count > shown.count {
                    Button("Show the other \(file.touches.count - shown.count) touches") { all = true }.buttonStyle(.plain).foregroundStyle(palette.accent)
                }
            }
            .frame(maxWidth: 900, alignment: .leading)
            .padding(.bottom, 60)
            .frame(maxWidth: .infinity, alignment: .leading)
        }
    }
}

/// The session's turns as one line of marks: which wrote the file, which read it.
private struct TurnStrip: View {
    @Environment(\.palette) private var palette
    var marks: [FilesContent.Mark]

    var body: some View {
        Canvas { g, size in
            guard !marks.isEmpty else { return }
            let gap: CGFloat = marks.count > 120 ? 1 : 2
            let width = max(1, (size.width - gap * CGFloat(marks.count - 1)) / CGFloat(marks.count))
            for (i, mark) in marks.enumerated() {
                let touched = mark != .none
                let rect = CGRect(x: CGFloat(i) * (width + gap), y: touched ? 0 : 3.5, width: width, height: touched ? 10 : 3)
                g.fill(Path(roundedRect: rect, cornerRadius: min(1.5, width / 2)), with: .color(mark == .wrote ? palette.ok : mark == .read ? palette.muted : palette.line2))
            }
        }
        .frame(height: 10)
        .accessibilityHidden(true)
    }
}

private struct TouchCard: View {
    @Environment(WindowState.self) private var window
    @Environment(\.palette) private var palette
    var model: SessionModel
    var touch: Relations.FileTouched.Touch
    var touchDiff: SessionFileView.TouchDiff?
    var name: String

    var body: some View {
        let call = model.toolsByID[touch.toolId]
        let diffText = touchDiff?.diff?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 8) {
                Badge(text: touch.mode, color: touch.mode == "write" ? palette.ok : palette.muted)
                Text(call?.displayName ?? touch.tool).font(.system(size: 12.5, weight: .semibold)).fixedSize()
                if let added = touchDiff?.linesAdded, let removed = touchDiff?.linesRemoved, added > 0 || removed > 0 {
                    HStack(spacing: 4) {
                        if added > 0 { Text("+\(added)").foregroundStyle(palette.ok) }
                        if removed > 0 { Text("-\(removed)").foregroundStyle(palette.err) }
                    }
                    .font(.system(size: 11, weight: .semibold, design: .monospaced))
                    .fixedSize()
                }
                Text(call.map { $0.input?["description"]?.string ?? $0.input?["toolSummary"]?.string ?? ($0.family == .file ? "" : SessionModel.firstLine($0.label, max: 120)) } ?? "")
                    .font(.system(size: 12.5)).foregroundStyle(palette.ink2).lineLimit(1)
                Spacer(minLength: 8)
                if touchDiff?.hasSnapshot == true {
                    Button("File at turn \(touch.turn)") {
                        window.files.selectedTurn = touch.turn
                        window.files.showsTouches = false
                    }
                    .buttonStyle(.plain).foregroundStyle(palette.accent).font(.system(size: 11.5))
                    .help("Show the reconstructed file after turn \(touch.turn)")
                }
                Button("turn \(touch.turn) · action \(touch.action)") { window.reveal(.action(touch.action), in: model) }
                    .buttonStyle(.plain).foregroundStyle(palette.accent).font(.system(size: 12)).help("Show in the Transcript")
                Text(NowLine.offset(touch.at, from: model.doc.turns.first?.startAt ?? model.doc.firstAt))
                    .font(.system(size: 10.5, design: .monospaced)).foregroundStyle(palette.muted).fixedSize()
            }
            if !diffText.isEmpty {
                UnifiedDiffView(diff: diffText)
            } else if let call {
                Pre(text: FilesContent.excerpt(of: FilesContent.source(call), around: name), query: name, limit: 4000)
            }
            if let call, let head = call.resultHead, !head.isEmpty || call.isError {
                Text((call.isError ? "✕ " : "→ ") + (head.isEmpty ? "failed" : head))
                    .font(.system(size: 11, design: .monospaced)).foregroundStyle(call.isError ? palette.err : palette.muted).lineLimit(2)
            }
        }
        .padding(12)
        .background(palette.panel, in: RoundedRectangle(cornerRadius: Metric.radius, style: .continuous))
        .contextMenu {
            if touchDiff?.hasSnapshot == true {
                Button("View File After Turn \(touch.turn)") {
                    window.files.selectedTurn = touch.turn
                    window.files.showsTouches = false
                }
            }
            Button("Inspect the Call") {
                UserDefaults.standard.set(true, forKey: SettingsKey.inspector)
                window.selection = .tool(touch.toolId)
            }
            Button("Show in Transcript") { window.reveal(.action(touch.action), in: model) }
            Button("Show on the Canvas") {
                window.transcript.focus = .action(touch.action)
                window.sessionView = .canvas
            }
        }
    }
}

/// Unified diff renderer coloring `+`, `-`, and `@@` lines cleanly inside a TouchCard.
private struct UnifiedDiffView: View {
    @Environment(\.palette) private var palette
    var diff: String
    @State private var expanded = false

    private static let previewLines = 60

    var body: some View {
        let allLines = diff.split(separator: "\n", omittingEmptySubsequences: false).map(String.init)
        let shown = expanded ? allLines : Array(allLines.prefix(Self.previewLines))
        VStack(alignment: .leading, spacing: 0) {
            ForEach(Array(shown.enumerated()), id: \.offset) { _, line in
                let kind = classify(line)
                Text(line.isEmpty ? " " : line)
                    .font(.system(size: 11.5, design: .monospaced))
                    .foregroundStyle(foreground(kind))
                    .textSelection(.enabled)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(.horizontal, 10)
                    .padding(.vertical, 1.5)
                    .background(background(kind))
            }
            if allLines.count > shown.count {
                Button("Show \(allLines.count - shown.count) more diff lines") { expanded = true }
                    .buttonStyle(.plain)
                    .font(.system(size: 11))
                    .foregroundStyle(palette.accent)
                    .padding(.horizontal, 10)
                    .padding(.vertical, 6)
            }
        }
        .padding(.vertical, 6)
        .background(palette.bg, in: RoundedRectangle(cornerRadius: 8, style: .continuous))
        .overlay {
            RoundedRectangle(cornerRadius: 8, style: .continuous).strokeBorder(palette.line, lineWidth: 1)
        }
    }

    private enum LineKind { case header, hunk, added, removed, context }

    private func classify(_ line: String) -> LineKind {
        if line.hasPrefix("--- ") || line.hasPrefix("+++ ") { return .header }
        if line.hasPrefix("@@ ") { return .hunk }
        if line.hasPrefix("+") { return .added }
        if line.hasPrefix("-") { return .removed }
        return .context
    }

    private func foreground(_ kind: LineKind) -> Color {
        switch kind {
        case .header, .hunk: palette.muted
        case .added: palette.ok
        case .removed: palette.err
        case .context: palette.ink2
        }
    }

    private func background(_ kind: LineKind) -> Color {
        switch kind {
        case .added: palette.ok.opacity(0.10)
        case .removed: palette.err.opacity(0.10)
        case .hunk: palette.panel2.opacity(0.55)
        case .header, .context: .clear
        }
    }
}

/// What the Files view lists, from what the engine served: an order, a few words, an excerpt.
nonisolated enum FilesContent {
    enum Mark: Equatable, Sendable { case none, read, wrote }

    /// The files, most written first, then most touched; narrowed to the ones whose path holds `filter`.
    static func files(of model: SessionModel, matching filter: String) -> [Relations.FileTouched] {
        let needle = filter.trimmingCharacters(in: .whitespaces).lowercased()
        return model.relations.files
            .filter { needle.isEmpty || $0.path.lowercased().contains(needle) }
            .sorted { a, b in
                if a.writes != b.writes { return a.writes > b.writes }
                if a.touches.count != b.touches.count { return a.touches.count > b.touches.count }
                return a.path < b.path
            }
    }

    /// "agent/CLAUDE.md": the file and the folder it is in.
    static func name(_ path: String) -> String {
        path.split(separator: "/").suffix(2).joined(separator: "/")
    }

    static func facts(_ file: Relations.FileTouched) -> String {
        (file.writes > 0 ? "\(file.writes) written · " : "") + "\(file.touches.count) touch\(file.touches.count == 1 ? "" : "es") · \(file.turns) turn\(file.turns == 1 ? "" : "s")"
    }

    /// One mark per turn of the session.
    static func strip(_ file: Relations.FileTouched, turns: Int) -> [Mark] {
        var marks = [Mark](repeating: .none, count: max(0, turns))
        for touch in file.touches where marks.indices.contains(touch.turn) {
            if touch.mode == "write" { marks[touch.turn] = .wrote } else if marks[touch.turn] == .none { marks[touch.turn] = .read }
        }
        return marks
    }

    /// What a call did to a file, as the model wrote it: the command, the content, the replacement.
    static func source(_ call: ToolCall) -> String {
        call.input?.firstString("command", "content", "new_string") ?? call.input?.pretty ?? ""
    }

    /// The part of a long command or file around the first mention of `name`: a little before, more after.
    static func excerpt(of source: String, around name: String, before: Int = 200, after: Int = 1400) -> String {
        guard source.count > before + after, !name.isEmpty, let found = source.range(of: name) else {
            return source.count > before + after ? String(source.prefix(before + after)) + "…" : source
        }
        let start = source.index(found.lowerBound, offsetBy: -before, limitedBy: source.startIndex) ?? source.startIndex
        let end = source.index(found.lowerBound, offsetBy: after, limitedBy: source.endIndex) ?? source.endIndex
        return (start > source.startIndex ? "…" : "") + source[start..<end] + (end < source.endIndex ? "…" : "")
    }
}
