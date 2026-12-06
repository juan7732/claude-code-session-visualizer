import ImageIO
import SkitKit
import SwiftUI

struct ContextKindList: View {
    @Environment(WindowState.self) private var window
    @Environment(\.palette) private var palette
    var model: SessionModel
    var blocks: [FilesContent.ContextBlock]

    var body: some View {
        let state = window.files
        let kinds = FilesContent.kinds(blocks)
        ScrollView {
            VStack(spacing: 2) {
                FilesListRow(selected: state.contextKind == nil, symbol: "square.stack.3d.up", title: "Everything", facts: "\(blocks.count) block\(blocks.count == 1 ? "" : "s")", detail: nil) {
                    state.contextKind = nil
                }
                ForEach(kinds, id: \.name) { kind in
                    FilesListRow(selected: state.contextKind == kind.name, symbol: "text.badge.plus", title: kind.name, facts: "\(kind.count) block\(kind.count == 1 ? "" : "s")", detail: nil) {
                        state.contextKind = kind.name
                    }
                }
            }
            .padding(.horizontal, 8).padding(.bottom, 20)
        }
    }
}

struct ImageList: View {
    @Environment(WindowState.self) private var window
    var images: [SessionImage]

    var body: some View {
        ScrollView {
            LazyVStack(spacing: 2) {
                ForEach(images) { image in
                    FilesListRow(selected: window.files.lightbox == image.index, symbol: image.place == "prompt" ? "person.crop.rectangle" : "wrench.adjustable",
                                 title: "Image \(image.index + 1)", facts: "turn \(image.turn) · \(FilesContent.place(image)) · \(image.size > 0 ? FilesContent.bytes(image.size) : "not on disk")",
                                 detail: Format.dateTime(image.at)) {
                        window.files.lightbox = image.index
                    }
                }
            }
            .padding(.horizontal, 8).padding(.bottom, 20)
        }
    }
}

/// What Claude Code added to the prompts: one card per injected block.
struct ContextGallery: View {
    @Environment(WindowState.self) private var window
    @Environment(\.palette) private var palette
    var model: SessionModel
    var blocks: [FilesContent.ContextBlock]

    var body: some View {
        let turnsCount = Set(blocks.filter { $0.turn >= 0 }.map(\.turn)).count
        let attachmentCount = blocks.filter { $0.source == "attachment" }.count
        let promptBlockCount = blocks.count - attachmentCount
        ScrollView {
            LazyVStack(alignment: .leading, spacing: 12) {
                VStack(alignment: .leading, spacing: 4) {
                    Text("Injected context").font(.display(20))
                    Text(blocks.isEmpty
                         ? "No injected blocks or attachments in this session."
                         : summarySubtitle(promptBlocks: promptBlockCount, attachments: attachmentCount, turns: turnsCount))
                        .font(.system(size: 12.5)).foregroundStyle(palette.ink2)
                }
                ForEach(blocks) { block in
                    VStack(alignment: .leading, spacing: 6) {
                        HStack(spacing: 8) {
                            Badge(text: block.source == "attachment" ? "attachment" : "prompt",
                                  color: block.source == "attachment" ? palette.ctx : palette.muted)
                            Text(block.kind.uppercased()).font(.caps).tracking(0.9).foregroundStyle(palette.muted)
                            if let filename = block.filename, !filename.isEmpty {
                                Text(Format.homeRelative(filename)).font(.system(size: 11, design: .monospaced)).foregroundStyle(palette.muted).lineLimit(1).truncationMode(.middle)
                            }
                            Spacer()
                            if let act = block.action, act >= 0 {
                                Button("turn \(max(0, block.turn)) · action \(act)") { window.reveal(.action(act), in: model) }
                                    .buttonStyle(.plain).foregroundStyle(palette.accent).font(.system(size: 12))
                            } else if block.turn >= 0 {
                                Button("turn \(block.turn)") { window.reveal(.turn(block.turn), in: model) }
                                    .buttonStyle(.plain).foregroundStyle(palette.accent).font(.system(size: 12))
                            }
                            Text(block.at.formatted(date: .omitted, time: .shortened)).font(.system(size: 11)).foregroundStyle(palette.muted)
                        }
                        Text(block.text.count > 900 ? String(block.text.prefix(900)) + "…" : block.text)
                            .font(.system(size: 11.5, design: .monospaced)).foregroundStyle(palette.ink2).lineSpacing(2).textSelection(.enabled)
                            .frame(maxWidth: .infinity, alignment: .leading)
                        if block.text.count > 900 {
                            Text("\(block.text.count - 900) more characters").font(.system(size: 11)).foregroundStyle(palette.muted)
                        }
                    }
                    .padding(12)
                    .background(palette.panel, in: RoundedRectangle(cornerRadius: Metric.radius, style: .continuous))
                }
            }
            .frame(maxWidth: 900, alignment: .leading)
            .padding(.horizontal, 28).padding(.top, 18).padding(.bottom, 60)
            .frame(maxWidth: .infinity, alignment: .leading)
        }
    }

    private func summarySubtitle(promptBlocks: Int, attachments: Int, turns: Int) -> String {
        var parts: [String] = []
        if promptBlocks > 0 {
            parts.append("\(promptBlocks) prompt block\(promptBlocks == 1 ? "" : "s")")
        }
        if attachments > 0 {
            parts.append("\(attachments) attachment\(attachments == 1 ? "" : "s") between actions")
        }
        return parts.joined(separator: " and ") + (turns > 0 ? " across \(turns) turn\(turns == 1 ? "" : "s")." : ".")
    }
}

/// The session's pictures: pasted into a prompt, or returned by a tool.
struct ImageGallery: View {
    @Environment(WindowState.self) private var window
    @Environment(\.palette) private var palette
    var model: SessionModel
    var images: Loadable<[SessionImage]>?

    var body: some View {
        ScrollView {
            LazyVGrid(columns: [GridItem(.adaptive(minimum: 220, maximum: 320), spacing: 14)], alignment: .leading, spacing: 14) {
                switch images {
                case .loaded(let list):
                    ForEach(list) { image in
                        Button {
                            window.files.lightbox = image.index
                        } label: {
                            VStack(alignment: .leading, spacing: 6) {
                                Picture(sessionID: model.doc.id, index: image.index)
                                    .frame(height: 160).frame(maxWidth: .infinity)
                                    .background(palette.panel2, in: RoundedRectangle(cornerRadius: 9, style: .continuous))
                                    .clipShape(RoundedRectangle(cornerRadius: 9, style: .continuous))
                                Text("Image \(image.index + 1)").font(.system(size: 12.5, weight: .semibold))
                                Text("turn \(image.turn) · \(FilesContent.place(image)) · \(image.size > 0 ? FilesContent.bytes(image.size) : "not on disk")").font(.system(size: 11.5)).foregroundStyle(palette.muted)
                            }
                            .padding(10)
                            .background(palette.panel, in: RoundedRectangle(cornerRadius: Metric.radius, style: .continuous))
                            .contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)
                        .accessibilityLabel("Image \(image.index + 1), turn \(image.turn)")
                    }
                case .failed(let why):
                    Text(why).foregroundStyle(palette.err)
                case .loading, nil:
                    ProgressView().controlSize(.small)
                }
            }
            .padding(.horizontal, 28).padding(.top, 18).padding(.bottom, 60)
            if case .loaded(let list) = images, list.isEmpty {
                Text("No images in this session.").foregroundStyle(palette.muted).padding(.top, 60)
            }
        }
    }
}

/// One image of the session, fetched when it comes on screen. In the grid it is
/// a thumbnail, made once off the main thread and kept: decoding every
/// full-size picture again each time another one arrived made a session with
/// two hundred images crawl (Juan, 2026-11-10).
private struct Picture: View {
    @Environment(AppStore.self) private var store
    @Environment(\.palette) private var palette
    var sessionID: String
    var index: Int
    /// The picture itself, for the lightbox; otherwise a thumbnail.
    var full = false
    @State private var image: NSImage?
    @State private var failure: String?

    var body: some View {
        Group {
            if let image {
                Image(nsImage: image).resizable().aspectRatio(contentMode: .fit)
            } else if let failure {
                Label(failure, systemImage: "photo").font(.system(size: 11.5)).foregroundStyle(palette.muted).padding(8)
            } else {
                ProgressView().controlSize(.small)
            }
        }
        .task(id: Pictures.key(sessionID, index, full: full)) {
            let key = Pictures.key(sessionID, index, full: full)
            if let kept = Pictures.cache.object(forKey: key as NSString) {
                image = kept
                return
            }
            (image, failure) = (nil, nil)
            // A few at a time: a grid that comes on screen asks for dozens at once.
            await Pictures.gate.enter()
            defer { Task { await Pictures.gate.leave() } }
            if Task.isCancelled { return }
            do {
                let data = try await store.client.image(session: sessionID, index)
                if Task.isCancelled { return }
                let side = full ? Pictures.fullSide : Pictures.thumbnailSide
                guard let made = await Task.detached(priority: .userInitiated, operation: { Pictures.decode(data, maxSide: side) }).value else {
                    failure = "Not an image the Mac can draw"
                    return
                }
                Pictures.cache.setObject(made, forKey: key as NSString, cost: Int(made.size.width * made.size.height * 4))
                image = made
            } catch {
                let raw = "\(error)"
                failure = raw.contains("no payload in this transcript")
                    ? "Screenshot file is no longer on disk (Antigravity transcripts store metadata only)"
                    : raw
            }
        }
    }
}

/// The pictures already decoded, and the gate that keeps a screenful from being fetched all at once.
enum Pictures {
    static let thumbnailSide = 640
    /// The longest side the lightbox decodes to.
    ///
    /// DECISION: a fixed 8192 pixels, not the screen's size. A transcript's image is whatever a tool
    /// returned, and a small file can declare a picture of a billion pixels; undecoded size is not a
    /// bound. 8192 keeps every screenshot whole (Copy puts on the pasteboard what was decoded) and
    /// holds one decoded picture to 256 MB at the very worst.
    nonisolated static let fullSide = 8192
    static let cache: NSCache<NSString, NSImage> = {
        let cache = NSCache<NSString, NSImage>()
        cache.totalCostLimit = 256 << 20
        return cache
    }()
    static let gate = Gate(limit: 4)

    nonisolated static func key(_ sessionID: String, _ index: Int, full: Bool) -> String {
        "\(sessionID)/\(index)/\(full ? "full" : "thumb")"
    }

    /// The image, no longer than `maxSide` pixels on its long side (a smaller one is left as it is), decoded now and not at first draw.
    nonisolated static func decode(_ data: Data, maxSide: Int) -> NSImage? {
        guard let source = CGImageSourceCreateWithData(data as CFData, nil) else { return nil }
        let options: [CFString: Any] = [kCGImageSourceCreateThumbnailFromImageAlways: true, kCGImageSourceCreateThumbnailWithTransform: true, kCGImageSourceShouldCacheImmediately: true,
                                        kCGImageSourceThumbnailMaxPixelSize: maxSide]
        guard let made = CGImageSourceCreateThumbnailAtIndex(source, 0, options as CFDictionary) else { return nil }
        return NSImage(cgImage: made, size: NSSize(width: made.width, height: made.height))
    }

    /// Lets `limit` callers through at a time; the rest wait their turn.
    actor Gate {
        private var free: Int
        private var waiting: [CheckedContinuation<Void, Never>] = []

        init(limit: Int) { free = limit }

        func enter() async {
            if free > 0 {
                free -= 1
                return
            }
            await withCheckedContinuation { waiting.append($0) }
        }

        func leave() {
            if waiting.isEmpty { free += 1 } else { waiting.removeFirst().resume() }
        }
    }
}

/// One image large, over the view: ← and → step, esc closes.
struct Lightbox: View {
    @Environment(AppStore.self) private var store
    @Environment(WindowState.self) private var window
    @Environment(\.palette) private var palette
    var model: SessionModel
    var image: SessionImage
    var images: [SessionImage]
    @FocusState private var keyboard: Bool

    var body: some View {
        ZStack {
            Color.black.opacity(0.72).onTapGesture { window.files.lightbox = nil }
            VStack(spacing: 12) {
                Picture(sessionID: model.doc.id, index: image.index, full: true)
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
                HStack(spacing: 14) {
                    Button { step(-1) } label: { Image(systemName: "chevron.left") }.disabled(images.first?.index == image.index).help("Previous image (←)")
                    Text("Image \(image.index + 1) of \(images.count) · turn \(image.turn) · \(FilesContent.place(image)) · \(image.mediaType) · \(FilesContent.bytes(image.size))")
                        .font(.system(size: 12.5)).foregroundStyle(.white)
                    Button { step(1) } label: { Image(systemName: "chevron.right") }.disabled(images.last?.index == image.index).help("Next image (→)")
                    Button("Show in Transcript") {
                        window.files.lightbox = nil
                        window.reveal(image.toolId.flatMap { model.toolsByID[$0] }.map { .action($0.action) } ?? .turn(image.turn), in: model)
                    }
                    Button("Copy") {
                        if let picture = Pictures.cache.object(forKey: Pictures.key(model.doc.id, image.index, full: true) as NSString) {
                            NSPasteboard.general.clearContents()
                            NSPasteboard.general.writeObjects([picture])
                        }
                    }
                    Button { window.files.lightbox = nil } label: { Image(systemName: "xmark") }.help("Close (esc)")
                }
                .buttonStyle(.bordered).controlSize(.small)
                .padding(.horizontal, 14).padding(.vertical, 8)
                .background(.black.opacity(0.55), in: Capsule())
                .environment(\.colorScheme, .dark)
            }
            .padding(28)
        }
        .focusable().focusEffectDisabled().focused($keyboard)
        .onAppear { keyboard = true }
        .onKeyPress(phases: .down) { press in
            switch press.key {
            case .escape: window.files.lightbox = nil
            case .leftArrow: step(-1)
            case .rightArrow: step(1)
            default: return .ignored
            }
            return .handled
        }
        .transition(.opacity)
    }

    private func step(_ by: Int) {
        guard let at = images.firstIndex(where: { $0.index == image.index }), images.indices.contains(at + by) else { return }
        window.files.lightbox = images[at + by].index
    }
}

nonisolated extension FilesContent {
    struct ContextBlock: Identifiable, Equatable, Sendable {
        var id: Int
        var turn: Int
        var action: Int? = nil
        var at: Date
        var kind: String
        var text: String
        var source: String = "prompt"
        var role: String? = nil
        var filename: String? = nil
    }

    /// The blocks injected into prompts and `attachment` records between actions, in chronological order.
    static func context(of model: SessionModel, attachments: [SessionAttachment] = []) -> [ContextBlock] {
        var raw: [ContextBlock] = []
        for turn in model.doc.turns {
            guard let prompt = model.prompt(ofTurn: turn.index) else { continue }
            for block in prompt.context {
                let text = block.text ?? ""
                let (kind, body) = named(text, type: block.type)
                raw.append(ContextBlock(id: raw.count, turn: turn.index, at: prompt.at, kind: kind, text: body, source: "prompt"))
            }
        }
        for att in attachments {
            let label = att.kind.replacingOccurrences(of: "_", with: " ")
            let (_, body) = named(att.text, type: label)
            raw.append(ContextBlock(
                id: raw.count,
                turn: att.turn,
                action: att.action >= 0 ? att.action : nil,
                at: att.at,
                kind: label,
                text: body.isEmpty ? att.text : body,
                source: "attachment",
                role: att.role,
                filename: att.filename
            ))
        }
        if !attachments.isEmpty {
            raw.sort { a, b in
                if a.at != b.at { return a.at < b.at }
                return a.id < b.id
            }
            for i in raw.indices { raw[i].id = i }
        }
        return raw
    }

    /// `<system-reminder>…</system-reminder>` is a "system reminder": the tag names the block, and is not shown twice.
    static func named(_ text: String, type: String) -> (kind: String, body: String) {
        let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard trimmed.hasPrefix("<"), let close = trimmed.firstIndex(of: ">") else { return (type, trimmed) }
        let tag = String(trimmed[trimmed.index(after: trimmed.startIndex)..<close])
        guard !tag.isEmpty, tag.allSatisfy({ $0.isLetter || $0.isNumber || $0 == "-" || $0 == "_" }) else { return (type, trimmed) }
        var body = String(trimmed[trimmed.index(after: close)...])
        if body.hasSuffix("</\(tag)>") { body.removeLast(tag.count + 3) }
        return (tag.replacingOccurrences(of: "_", with: " ").replacingOccurrences(of: "-", with: " "), body.trimmingCharacters(in: .whitespacesAndNewlines))
    }

    static func kinds(_ blocks: [ContextBlock]) -> [(name: String, count: Int)] {
        var counts: [String: Int] = [:]
        for block in blocks { counts[block.kind, default: 0] += 1 }
        return counts.map { (name: $0.key, count: $0.value) }.sorted { $0.count != $1.count ? $0.count > $1.count : $0.name < $1.name }
    }

    static func place(_ image: SessionImage) -> String {
        if image.agent != nil { return image.place == "prompt" ? "given to a subagent" : "from a subagent's tool" }
        return image.place == "prompt" ? "in your prompt" : "from a tool"
    }

    /// 950 B, 75 kB, 1.3 MB.
    static func bytes(_ n: Int) -> String {
        if n >= 1_000_000 { return String(format: "%.1f MB", Double(n) / 1_000_000) }
        if n >= 1_000 { return "\(Int((Double(n) / 1_000).rounded())) kB" }
        return "\(n) B"
    }
}
