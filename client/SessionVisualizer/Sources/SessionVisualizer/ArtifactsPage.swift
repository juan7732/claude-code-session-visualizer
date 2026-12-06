import AppKit
import SkitKit
import SwiftUI

/// Global gallery of Antigravity deliverables (`brain/<id>/*`): plans, architecture
/// docs, Mermaid diagrams, HTML widgets, and generated images across every session (#19).
struct ArtifactsPage: View {
    @Environment(AppStore.self) private var store
    @Environment(WindowState.self) private var window
    @Environment(\.palette) private var palette

    static let kinds: [(kind: String, label: String)] = [
        ("", "All"),
        ("markdown", "Markdown"),
        ("image", "Images"),
        ("html", "HTML"),
        ("data", "Data"),
    ]

    var body: some View {
        let state = window.artifacts
        let items = filtered(state)
        let chosen = items.first { $0.id == state.selected } ?? items.first
        HStack(spacing: 0) {
            VStack(alignment: .leading, spacing: 0) {
                HStack(spacing: 6) {
                    Image(systemName: "magnifyingglass").font(.system(size: 12)).foregroundStyle(palette.muted)
                    TextField("Filter deliverables, summaries, or sessions", text: Binding(get: { state.query }, set: { state.query = $0 }))
                        .textFieldStyle(.plain).font(.system(size: 13))
                }
                .padding(.horizontal, 10).padding(.vertical, 7)
                .background(palette.panel, in: RoundedRectangle(cornerRadius: Metric.radius, style: .continuous))
                .overlay(RoundedRectangle(cornerRadius: Metric.radius, style: .continuous).stroke(palette.line2))
                .padding(.horizontal, 14).padding(.top, 12).padding(.bottom, 8)

                FlowLayout(spacing: 5) {
                    ForEach(Self.kinds, id: \.kind) { option in
                        Chip(title: option.label, on: state.kind == option.kind) { state.kind = option.kind }
                    }
                }
                .padding(.horizontal, 14).padding(.bottom, 8)

                switch store.artifactsGallery {
                case .loading, nil:
                    Text("Loading deliverables…").foregroundStyle(palette.muted).frame(maxWidth: .infinity, maxHeight: .infinity)
                case .failed(let why):
                    Text(why).font(.system(size: 12)).foregroundStyle(palette.err).padding(16).frame(maxWidth: .infinity, maxHeight: .infinity)
                case .loaded:
                    if items.isEmpty {
                        Text(state.query.isEmpty && state.kind.isEmpty
                             ? "No Antigravity deliverables indexed yet. Deliverables created under brain/<id>/* appear here automatically."
                             : "No deliverable matches the filter.")
                            .font(.system(size: 12.5)).foregroundStyle(palette.muted)
                            .padding(18).frame(maxWidth: .infinity, maxHeight: .infinity)
                    } else {
                        ScrollView {
                            LazyVStack(spacing: 3) {
                                ForEach(items) { item in
                                    ArtifactListCard(item: item, showSession: true, selected: item.id == chosen?.id) {
                                        state.selected = item.id
                                    }
                                }
                            }
                            .padding(.horizontal, 10).padding(.bottom, 20)
                        }
                    }
                }
            }
            .frame(width: 410)
            Rectangle().fill(palette.line).frame(width: 1)
            Group {
                if let chosen {
                    ArtifactReader(item: chosen, inSessionModel: nil).id(chosen.id)
                } else {
                    Text("Pick a deliverable to read it.")
                        .foregroundStyle(palette.muted)
                        .frame(maxWidth: .infinity, maxHeight: .infinity)
                }
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
        }
        .background(palette.bg)
        .task { await store.loadArtifactsGallery() }
    }

    private func filtered(_ state: ArtifactsState) -> [ArtifactItem] {
        guard case .loaded(let all) = store.artifactsGallery else { return [] }
        let q = state.query.trimmingCharacters(in: .whitespaces).lowercased()
        return all.filter { item in
            if !state.kind.isEmpty && item.kind != state.kind { return false }
            if !q.isEmpty {
                let hay = (item.name + "\n" + (item.summary ?? "") + "\n" + item.sessionTitle + "\n" + item.project).lowercased()
                if !hay.contains(q) { return false }
            }
            return true
        }
    }
}

/// Per-session artifact list shown inside `FilesView` when the `Artifacts` tab is chosen.
struct SessionArtifactList: View {
    @Environment(\.palette) private var palette
    var items: [ArtifactItem]
    @Binding var selected: String?

    var body: some View {
        if items.isEmpty {
            Text("No deliverables.").foregroundStyle(palette.muted).frame(maxWidth: .infinity, maxHeight: .infinity)
        } else {
            let active = selected ?? items.first?.name
            ScrollView {
                LazyVStack(spacing: 3) {
                    ForEach(items) { item in
                        ArtifactListCard(item: item, showSession: false, selected: item.name == active) {
                            selected = item.name
                        }
                    }
                }
                .padding(.horizontal, 10).padding(.bottom, 16)
            }
        }
    }
}

private struct ArtifactListCard: View {
    @Environment(\.palette) private var palette
    var item: ArtifactItem
    var showSession: Bool
    var selected: Bool
    var action: () -> Void
    @State private var hover = false

    static func symbol(for kind: String) -> String {
        switch kind {
        case "markdown": "doc.richtext"
        case "image": "photo"
        case "html": "globe"
        case "data": "curlybraces"
        default: "doc"
        }
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            HStack(spacing: 7) {
                Image(systemName: Self.symbol(for: item.kind))
                    .font(.system(size: 11.5)).foregroundStyle(palette.accent).frame(width: 15)
                Text(item.name).font(.system(size: 12.5, weight: .semibold)).lineLimit(1)
                if item.hasMermaid == true {
                    Badge(text: "Mermaid", color: palette.plug)
                }
                Spacer(minLength: 4)
                Text(ByteCountFormatter.string(fromByteCount: item.bytes, countStyle: .file))
                    .font(.system(size: 10.5, design: .monospaced)).foregroundStyle(palette.muted)
            }
            if let summary = item.summary, !summary.isEmpty {
                Text(summary.replacingOccurrences(of: "\n", with: " "))
                    .font(.system(size: 11.5)).foregroundStyle(palette.ink2).lineLimit(2)
            }
            if showSession {
                HStack(spacing: 6) {
                    Text(item.sessionTitle).lineLimit(1)
                    Spacer(minLength: 4)
                    Text(Format.ago(item.updatedAt))
                }
                .font(.system(size: 11)).foregroundStyle(palette.muted)
            }
        }
        .padding(.horizontal, 10).padding(.vertical, 8)
        .background(selected ? palette.accentSoft : (hover ? palette.panel : .clear),
                    in: RoundedRectangle(cornerRadius: Metric.radius, style: .continuous))
        .contentShape(Rectangle())
        .onHover { hover = $0 }
        .onTapGesture(perform: action)
    }
}

/// Rich deliverable reader: ArtifactMetadata summary banner, rendered Markdown,
/// Mermaid indicator, image preview, and jump-to-session/action controls.
struct ArtifactReader: View {
    @Environment(AppStore.self) private var store
    @Environment(WindowState.self) private var window
    @Environment(\.palette) private var palette
    @Environment(\.colorScheme) private var colorScheme
    var item: ArtifactItem
    /// Non-nil when shown inside a session's own `FilesView`.
    var inSessionModel: SessionModel?
    @State private var loaded: Loadable<ArtifactContent> = .loading
    @State private var parsedBlocks: [MarkdownBlock] = []
    @State private var previewImage: NSImage?
    @State private var showRaw = false

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 14) {
                header
                if let summary = item.summary, !summary.isEmpty {
                    VStack(alignment: .leading, spacing: 4) {
                        HStack(spacing: 6) {
                            Text("SUMMARY").font(.caps).tracking(0.9).foregroundStyle(palette.muted)
                            if item.requestFeedback == true { Badge(text: "Feedback requested", color: palette.warn) }
                            if item.hasMermaid == true { Badge(text: "Mermaid diagram", color: palette.plug) }
                        }
                        Text(summary).font(.system(size: 12.5)).foregroundStyle(palette.ink2).textSelection(.enabled)
                    }
                    .padding(12).frame(maxWidth: .infinity, alignment: .leading)
                    .background(palette.panel, in: RoundedRectangle(cornerRadius: Metric.radius, style: .continuous))
                    .overlay(RoundedRectangle(cornerRadius: Metric.radius, style: .continuous).stroke(palette.line))
                }
                contentBody
            }
            .padding(.horizontal, 28).padding(.top, 20).padding(.bottom, 60)
            .frame(maxWidth: 920, alignment: .leading)
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .task(id: item.id) {
            loaded = .loading
            parsedBlocks = []
            previewImage = nil
            let fetched = await store.readArtifact(session: item.session, name: item.name)
            if case .loaded(let doc) = fetched, item.kind == "markdown", let text = doc.text {
                parsedBlocks = await Task.detached(priority: .userInitiated) {
                    MarkdownBlock.parse(text)
                }.value
            }
            loaded = fetched
            if item.kind == "image" {
                if let data = await store.readArtifactData(session: item.session, name: item.name) {
                    previewImage = await Task.detached(priority: .userInitiated) {
                        NSImage(data: data)
                    }.value
                }
            }
        }
    }

    private var header: some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack(alignment: .firstTextBaseline, spacing: 10) {
                Text(item.name).font(.display(22)).textSelection(.enabled)
                HarnessBadge(harness: item.harness ?? "antigravity", compact: true)
                Spacer()
                if item.kind == "markdown" {
                    Chip(title: showRaw ? "Rendered" : "Raw Markdown", on: showRaw) { showRaw.toggle() }
                } else if item.kind == "html" {
                    Chip(title: showRaw ? "Rendered HTML" : "HTML Source", on: showRaw) { showRaw.toggle() }
                }
                if let inSessionModel {
                    if item.lastAction >= 0 {
                        Button("Open Action #\(item.lastAction)") {
                            window.reveal(.action(item.lastAction), in: inSessionModel)
                        }
                        .buttonStyle(.borderedProminent)
                    }
                } else {
                    Button(item.lastAction >= 0 ? "Open at Action #\(item.lastAction)" : "Open Session") {
                        window.open(session: item.session, at: item.lastAction >= 0 ? .action(item.lastAction) : nil,
                                    view: item.lastAction >= 0 ? .transcript : .summary)
                    }
                    .buttonStyle(.borderedProminent)
                }
            }
            HStack(spacing: 8) {
                Text(item.sessionTitle)
                Text("·")
                Text(ByteCountFormatter.string(fromByteCount: item.bytes, countStyle: .file))
                if item.writes > 0 {
                    Text("·")
                    Text("\(item.writes) write\(item.writes == 1 ? "" : "s")")
                }
                Text("·")
                Text(Format.dateTime(item.updatedAt))
            }
            .font(.system(size: 12)).foregroundStyle(palette.muted)
        }
    }

    @ViewBuilder private var contentBody: some View {
        switch loaded {
        case .loading:
            Text("Reading deliverable…").foregroundStyle(palette.muted)
        case .failed(let why):
            Text(why).font(.system(size: 12.5)).foregroundStyle(palette.err)
        case .loaded(let doc):
            if !doc.exists {
                Text("This deliverable is no longer on disk (\(doc.reason ?? "missing")).")
                    .font(.system(size: 12.5)).foregroundStyle(palette.muted)
            } else if item.kind == "image" {
                if let previewImage {
                    Image(nsImage: previewImage)
                        .resizable()
                        .scaledToFit()
                        .frame(maxWidth: 860, maxHeight: 640)
                        .clipShape(RoundedRectangle(cornerRadius: Metric.radius, style: .continuous))
                        .overlay(RoundedRectangle(cornerRadius: Metric.radius, style: .continuous).stroke(palette.line))
                } else if let text = doc.text {
                    Pre(text: text)
                } else {
                    Text("Loading image…").foregroundStyle(palette.muted)
                }
            } else if let text = doc.text {
                if item.kind == "markdown", !showRaw {
                    MarkdownText(blocks: parsedBlocks, query: "")
                        .padding(16)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .background { Panel(shadow: palette.shadow.opacity(0.5), radius: 9, y: 5) }
                } else if item.kind == "html", !showRaw {
                    HTMLArtifactView(html: text, isDark: colorScheme == .dark)
                        .frame(minHeight: 540)
                        .clipShape(RoundedRectangle(cornerRadius: Metric.radius, style: .continuous))
                        .overlay(RoundedRectangle(cornerRadius: Metric.radius, style: .continuous).stroke(palette.line))
                } else {
                    Pre(text: text)
                }
                if doc.truncated == true {
                    Text("Truncated at 2 MB for preview.").font(.system(size: 11.5)).foregroundStyle(palette.muted)
                }
            }
        }
    }
}
