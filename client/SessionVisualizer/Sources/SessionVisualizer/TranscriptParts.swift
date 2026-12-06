import SkitKit
import SwiftUI

/// One tool call: what it was for and what came back, on one line; its input
/// and full result when opened.
struct ToolRow: View {
    @Environment(AppStore.self) private var store
    @Environment(WindowState.self) private var window
    @Environment(\.palette) private var palette
    @AppStorage(SettingsKey.compactTools) private var compact = true
    var model: SessionModel
    var call: ToolCall
    @State private var hover = false

    var body: some View {
        let key = NodeKey.tool(call.id)
        let state = window.transcript
        let open = state.open.contains(key)
        let sub = model.subagentsByTool[call.id]
        let launched = model.tasksByLaunch[call.id]
        let inline = InlineText(palette: palette, query: state.query)
        VStack(alignment: .leading, spacing: 0) {
            HStack(spacing: 8) {
                Image(systemName: call.family.symbol).font(.system(size: 10, weight: .semibold)).foregroundStyle(.white)
                    .frame(width: 18, height: 18).background(palette.color(call.family), in: RoundedRectangle(cornerRadius: 5))
                Text(call.displayName).font(.system(size: 12.5, weight: .semibold)).fixedSize()
                Text(inline.attributed(call.label, markdown: false)).font(.system(size: 12.5)).foregroundStyle(palette.ink2).lineLimit(1)
                    .frame(maxWidth: .infinity, alignment: .leading)
                // What came back keeps its room; the label gives way and truncates.
                if compact && !open { outcome(sub: sub, launched: launched, inline: inline).lineLimit(1).truncationMode(.tail).frame(maxWidth: 300, alignment: .trailing).layoutPriority(1) }
                if let task = model.tasksByPickup[call.id] {
                    Badge(text: "task \(task.id)", color: palette.ctx).help("Reads the background task launched in turn \(task.launch.turn)")
                }
                if call.isError { Badge(text: "failed", color: palette.err) }
                if model.retryOf[call.id] != nil { Badge(text: "retry", color: palette.ink2) }
                if !call.paired { Badge(text: "no result", color: palette.muted) }
                Text(call.duration.map(SessionModel.duration) ?? "…").font(.system(size: 10.5, design: .monospaced)).foregroundStyle(palette.muted).fixedSize()
            }
            .padding(.horizontal, 10).padding(.vertical, 6)
            .background(hover ? palette.panel2 : .clear)
            .contentShape(Rectangle())
            .onHover { hover = $0 }
            .onTapGesture { toggle(key, state) }

            if !compact || open {
                if let launched {
                    resultNote(icon: "clock.arrow.circlepath", color: palette.ctx, mono: false,
                               text: "started in the background" + (launched.pickups.first.map { " · read back in turn \($0.turn), \(SessionModel.duration($0.at.timeIntervalSince(call.at))) later" } ?? " · never read"))
                } else if sub == nil, let head = call.resultHead, !head.isEmpty || call.isError {
                    resultNote(icon: nil, color: call.isError ? palette.err : palette.muted, mono: true,
                               text: (call.isError ? "✕ " : "→ ") + (head.isEmpty ? "failed" : head))
                }
            }
            if let sub { StrandView(model: model, sub: sub, open: open) }
            if open { detail }
        }
        .background(palette.panel, in: RoundedRectangle(cornerRadius: Metric.radius, style: .continuous))
        .clipShape(RoundedRectangle(cornerRadius: Metric.radius, style: .continuous))
        .overlay {
            RoundedRectangle(cornerRadius: Metric.radius, style: .continuous)
                .strokeBorder(window.selection == key ? palette.accent : (call.isError ? palette.err.opacity(0.5) : .clear), lineWidth: window.selection == key ? 2 : 1)
        }
        .focusRing(key)
        .padding(.vertical, 4)
        .nodeMenu(key, model: model)
        .accessibilityElement(children: .combine)
        .accessibilityLabel("\(call.displayName), \(call.label)\(call.isError ? ", failed" : "")")
    }

    private func toggle(_ key: NodeKey, _ state: TranscriptState) {
        state.open.formSymmetricDifference([key])
        state.focus = key
        if state.open.contains(key) { Task { await store.loadAction(model.doc.id, call.action) } }
    }

    /// What came back, in the row's trailing slot.
    @ViewBuilder private func outcome(sub: Subagent?, launched: Relations.BackgroundTask?, inline: InlineText) -> some View {
        if let sub {
            Label("subagent · \(sub.session?.actions.count ?? 0) steps", systemImage: "person.2").font(.system(size: 11)).foregroundStyle(palette.warn)
        } else if let launched {
            Label("background" + (launched.pickups.first.map { " → turn \($0.turn)" } ?? ""), systemImage: "clock.arrow.circlepath")
                .font(.system(size: 11)).foregroundStyle(palette.ctx)
        } else if let head = call.resultHead, !head.isEmpty || call.isError {
            Text(inline.attributed((call.isError ? "✕ " : "→ ") + (head.isEmpty ? "failed" : head), markdown: false))
                .font(.system(size: 11, design: .monospaced)).foregroundStyle(call.isError ? palette.err : palette.muted)
        }
    }

    private func resultNote(icon: String?, color: Color, mono: Bool, text: String) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 6) {
            if let icon { Image(systemName: icon).font(.system(size: 10)) }
            Text(text).font(mono ? .system(size: 11, design: .monospaced) : .system(size: 11.5)).lineLimit(2)
            Spacer(minLength: 0)
        }
        .foregroundStyle(color)
        .padding(.leading, 36).padding(.trailing, 10).padding(.bottom, 7)
    }

    /// The input as given and the result as it came back, loaded on demand.
    private var detail: some View {
        VStack(alignment: .leading, spacing: 4) {
            Text("INPUT").font(.caps).tracking(0.9).foregroundStyle(palette.muted)
            Pre(text: call.inputText, query: window.transcript.highlightQuery)
            switch store.actionDetails[model.doc.id]?[call.action] {
            case .loaded(let detail):
                let result = detail.toolCalls.first { $0.id == call.id }
                Text("RESULT" + (result?.resultSource.map { $0 == "transcript" ? "" : " · SPILLED TO A FILE" } ?? "")).font(.caps).tracking(0.9).foregroundStyle(palette.muted).padding(.top, 4)
                Pre(text: result?.result.flatMap { $0.isEmpty ? nil : $0 } ?? (call.paired ? "(empty)" : "(no result recorded)"), query: window.transcript.highlightQuery)
            case .failed(let why):
                Text(why).font(.system(size: 12)).foregroundStyle(palette.err)
            case .loading, nil:
                Text("Reading the result…").font(.system(size: 12)).foregroundStyle(palette.muted)
            }
        }
        .padding(.horizontal, 10).padding(.bottom, 10)
        .task { await store.loadAction(model.doc.id, call.action) }
    }
}

/// A subagent's run under the call that spawned it: one line closed, its steps open.
private struct StrandView: View {
    @Environment(WindowState.self) private var window
    @Environment(\.palette) private var palette
    var model: SessionModel
    var sub: Subagent
    var open: Bool

    var body: some View {
        let key = NodeKey.subagent(sub.agentId)
        let steps = model.steps(of: sub)
        let handback = model.relations.handbacks.first { $0.agentId == sub.agentId }
        let seconds = sub.session.map { $0.lastAt.timeIntervalSince($0.firstAt) } ?? 0
        VStack(alignment: .leading, spacing: 3) {
            HStack(spacing: 7) {
                Image(systemName: "person.2").font(.system(size: 11)).foregroundStyle(palette.warn)
                (Text("Subagent").fontWeight(.semibold).foregroundStyle(palette.ink)
                    + Text(" · \(sub.meta?.model ?? "") · \(sub.meta?.description ?? sub.agentId) · \(steps.count) steps · \(SessionModel.duration(seconds))"
                        + (handback.map { " · handed back into action \($0.action)" } ?? "")))
                    .font(.system(size: 12)).foregroundStyle(palette.ink2).lineLimit(1)
                Spacer(minLength: 0)
            }
            if open {
                ForEach(steps, id: \.index) { step in
                    // A step is a node of its own: a click inspects it.
                    let stepKey = NodeKey.step(agent: sub.agentId, index: step.index)
                    HStack(spacing: 8) {
                        Text("\(step.index)").font(.system(size: 10, design: .monospaced)).foregroundStyle(palette.muted).frame(width: 18, alignment: .trailing)
                        Image(systemName: step.family?.symbol ?? "text.bubble").font(.system(size: 10)).foregroundStyle(step.family.map(palette.color) ?? palette.muted).frame(width: 14)
                        Text(step.title).font(.system(size: 12)).lineLimit(1)
                        Spacer(minLength: 6)
                        Text(SessionModel.duration(step.seconds)).font(.system(size: 10.5, design: .monospaced)).foregroundStyle(palette.muted)
                    }
                    .padding(.vertical, 2).padding(.horizontal, 4)
                    .background(window.selection == stepKey ? palette.accentSoft : .clear, in: RoundedRectangle(cornerRadius: 6, style: .continuous))
                    .contentShape(Rectangle())
                    .onTapGesture { window.select(stepKey, in: model, scroll: false) }
                    .accessibilityAddTraits(.isButton)
                }
            } else {
                Label(SessionModel.firstLine(handback?.message ?? (sub.meta?.finished == false ? "working…" : "done"), max: 150), systemImage: "arrow.uturn.backward")
                    .font(.system(size: 11.5)).foregroundStyle(palette.warn).lineLimit(1)
            }
        }
        .padding(.horizontal, 10).padding(.vertical, 6)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(palette.warn.opacity(0.12), in: RoundedRectangle(cornerRadius: Metric.radius, style: .continuous))
        .overlay {
            RoundedRectangle(cornerRadius: Metric.radius, style: .continuous)
                .strokeBorder(window.selection == key ? palette.accent : palette.warn.opacity(0.4), lineWidth: window.selection == key ? 2 : 1)
        }
        .focusRing(key)
        .padding(.leading, 36).padding(.trailing, 10).padding(.top, 2).padding(.bottom, 8)
        .contentShape(Rectangle())
        .onTapGesture { window.select(key, in: model, scroll: false) }
    }
}

/// A run of tool calls folded into one line: how many, of what, whether any
/// failed, how long it took. A click shows them again.
struct WorkRow: View {
    @Environment(WindowState.self) private var window
    @Environment(\.palette) private var palette
    var model: SessionModel
    var turn: Int
    var actions: [Int]
    @State private var hover = false

    var body: some View {
        if let first = actions.first {
            let key = NodeKey.work(first)
            let calls = model.calls(inRun: first)
            let failed = calls.filter(\.isError).count
            VStack(alignment: .leading, spacing: 4) {
                // The run opens the agent's reply when nothing was said before it.
                if model.turn(turn)?.actionIndexes.first == first, model.prose(first)?.hasWords == false {
                    Text("Claude · \(model.action(first)?.at.formatted(date: .omitted, time: .shortened) ?? "")")
                        .font(.label(11)).foregroundStyle(palette.muted).padding(.top, 10)
                }
                HStack(spacing: 8) {
                    Image(systemName: "chevron.right").font(.system(size: 9, weight: .semibold)).foregroundStyle(palette.muted)
                    Text("\(calls.count) tool call\(calls.count == 1 ? "" : "s")").font(.system(size: 12.5, weight: .semibold)).fixedSize()
                    ForEach(Self.tally(calls), id: \.name) { entry in
                        HStack(spacing: 4) {
                            Image(systemName: entry.family.symbol).font(.system(size: 9)).foregroundStyle(palette.color(entry.family))
                            Text(entry.count > 1 ? "\(entry.name) \(entry.count)" : entry.name).font(.system(size: 11.5)).foregroundStyle(palette.ink2)
                        }
                        .fixedSize()
                    }
                    Spacer(minLength: 6)
                    if failed > 0 { Badge(text: "\(failed) failed", color: palette.err) }
                    if actions.count > 1 { Text("\(actions.count) steps").font(.system(size: 11)).foregroundStyle(palette.muted).fixedSize() }
                    Text(SessionModel.duration(Self.seconds(model, actions, calls))).font(.system(size: 10.5, design: .monospaced)).foregroundStyle(palette.muted).fixedSize()
                }
                .lineLimit(1)
                .padding(.horizontal, 10).padding(.vertical, 6)
                .background(hover ? palette.panel2 : palette.panel, in: RoundedRectangle(cornerRadius: Metric.radius, style: .continuous))
                .overlay {
                    RoundedRectangle(cornerRadius: Metric.radius, style: .continuous)
                        .strokeBorder(window.selection == key ? palette.accent : (failed > 0 ? palette.err.opacity(0.5) : .clear), lineWidth: window.selection == key ? 2 : 1)
                }
                .focusRing(key)
            }
            .padding(.vertical, 4)
            .contentShape(Rectangle())
            .onHover { hover = $0 }
            .onTapGesture { window.setFolded(turn, false, in: model) }
            .nodeMenu(key, model: model)
            .help("Show these tool calls")
            .accessibilityElement(children: .combine)
            .accessibilityLabel("\(calls.count) tool calls, folded\(failed > 0 ? ", \(failed) failed" : "")")
        }
    }

    /// The tools of the run by how often they were called, the four most used.
    private static func tally(_ calls: [ToolCall]) -> [(name: String, family: ToolFamily, count: Int)] {
        var counts: [String: (ToolFamily, Int)] = [:]
        for call in calls { counts[call.displayName, default: (call.family, 0)].1 += 1 }
        return counts.map { (name: $0.key, family: $0.value.0, count: $0.value.1) }
            .sorted { $0.count != $1.count ? $0.count > $1.count : $0.name < $1.name }
            .prefix(4).map { $0 }
    }

    /// From the first action of the run to the last result that came back.
    private static func seconds(_ model: SessionModel, _ actions: [Int], _ calls: [ToolCall]) -> TimeInterval {
        guard let start = actions.first.flatMap({ model.action($0) })?.at else { return 0 }
        let end = calls.compactMap(\.endedAt).max() ?? actions.last.flatMap { model.spans[$0]?.end } ?? start
        return max(0, end.timeIntervalSince(start))
    }
}

// MARK: Small parts

struct Badge: View {
    var text: String
    var color: Color

    var body: some View {
        Text(text).font(.system(size: 10.5, weight: .semibold)).foregroundStyle(color)
            .padding(.horizontal, 7).padding(.vertical, 1)
            .background(color.opacity(0.14), in: Capsule()).fixedSize()
    }
}

/// Preformatted text: a command, a file, a result.
struct Pre: View {
    @Environment(\.palette) private var palette
    var text: String
    var query = ""
    /// Results can be megabytes; a row shows the start and says how much more there is.
    var limit = 6000

    /// Longer than this, what is shown is drawn by a text view of its own.
    ///
    /// DECISION: SwiftUI lays a `Text` out whole, and the inspector shows a result up to 200,000
    /// characters: seconds of a stuck window for one click. The `NSTextView` the file viewer uses
    /// lays out what is on screen. It scrolls by itself, so it has a height of its own; the line is
    /// drawn above what a transcript row shows (6,000), which keeps scrolling panes out of the
    /// Transcript's own scroll.
    static let longAbove = 8000
    static let longHeight: CGFloat = 420

    var body: some View {
        let shown = Self.cut(text, limit: limit)
        Group {
            if shown.utf8.count > Self.longAbove {
                CodeView(text: Self.styled(shown, query: query, palette: palette), background: NSColor(palette.panel2))
                    .frame(height: Self.longHeight)
                    .clipShape(RoundedRectangle(cornerRadius: Metric.radius, style: .continuous))
            } else {
                Text(InlineText(palette: palette, query: query).attributed(shown, markdown: false))
                    .font(.system(size: 11, design: .monospaced)).lineSpacing(2).textSelection(.enabled)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(.horizontal, 10).padding(.vertical, 9)
                    .background(palette.panel2, in: RoundedRectangle(cornerRadius: Metric.radius, style: .continuous))
            }
        }
    }

    /// The text, or its first `limit` characters and how many more there are.
    nonisolated static func cut(_ text: String, limit: Int) -> String {
        // A text has at most as many characters as bytes, and its bytes are counted without reading it.
        if text.utf8.count <= limit { return text }
        let count = text.count
        return count > limit ? String(text.prefix(limit)) + "\n… \(count - limit) more characters" : text
    }

    /// The same look as the short form, for the text view: monospaced, the find query marked.
    static func styled(_ text: String, query: String, palette: Palette) -> NSAttributedString {
        let paragraph = NSMutableParagraphStyle()
        paragraph.lineSpacing = 2
        let out = NSMutableAttributedString(string: text, attributes: [
            .font: NSFont.monospacedSystemFont(ofSize: 11, weight: .regular), .foregroundColor: NSColor(palette.ink), .paragraphStyle: paragraph,
        ])
        let needle = query.trimmingCharacters(in: .whitespaces)
        guard needle.count >= 2 else { return out }
        let whole = text as NSString
        var from = 0
        while from < whole.length {
            let found = whole.range(of: needle, options: .caseInsensitive, range: NSRange(location: from, length: whole.length - from))
            if found.location == NSNotFound { break }
            out.addAttribute(.backgroundColor, value: NSColor(palette.warn).withAlphaComponent(0.35), range: found)
            from = found.location + max(1, found.length)
        }
        return out
    }
}

/// "✎ Note" under a row that has one.
struct NoteChip: View {
    @Environment(AppStore.self) private var store
    @Environment(\.palette) private var palette
    var sessionID: String
    var key: NodeKey

    var body: some View {
        if let note = store.annotation(sessionID).notes[key.noteKey], !note.isEmpty {
            Label("Note", systemImage: "pencil").font(.label(11)).foregroundStyle(palette.warn)
                .padding(.horizontal, 8).padding(.vertical, 1)
                .background(palette.warn.opacity(0.14), in: Capsule())
                .padding(.top, 6)
                .help(note)
        }
    }
}

private struct FocusRing: ViewModifier {
    @Environment(WindowState.self) private var window
    @Environment(\.palette) private var palette
    var key: NodeKey
    var radius: CGFloat

    func body(content: Content) -> some View {
        content.overlay {
            if window.transcript.focus == key {
                RoundedRectangle(cornerRadius: radius, style: .continuous).strokeBorder(palette.accent.opacity(0.7), style: StrokeStyle(lineWidth: 1.5, dash: [5, 3]))
            }
        }
    }
}

private struct NodeMenu: ViewModifier {
    @Environment(AppStore.self) private var store
    @Environment(WindowState.self) private var window
    @AppStorage(SettingsKey.inspector) private var inspector = true
    var key: NodeKey
    var model: SessionModel

    func body(content: Content) -> some View {
        content.contextMenu {
            Button("Inspect") {
                inspector = true
                window.select(key, in: model, scroll: false)
            }
            Button("Add a Note…") {
                inspector = true
                window.inspectorTab = .note
                window.select(key, in: model, scroll: false)
            }
            if let turn = model.turnIndex(of: key), (model.turn(turn)?.toolCalls ?? 0) > 0 {
                let folded = window.transcript.folded.contains(turn)
                Button(folded ? "Show This Turn's Tool Calls" : "Fold This Turn's Tool Calls") { window.setFolded(turn, !folded, in: model) }
            }
            Divider()
            if let turn = model.turnIndex(of: key) {
                Button("Copy Turn as Markdown") { Exporter.copyTurn(turn, of: model.doc.id, store: store) }
            }
            Button("Copy Link") {
                if let url = SessionLink.url(session: model.doc.id, view: .transcript, key: key) { Exporter.copy(url.absoluteString) }
            }
            if case .tool(let id) = key, let call = model.toolsByID[id] {
                Divider()
                Button("Copy Input") { Exporter.copy(call.inputText) }
            }
            if case .action(let n) = key, let action = model.action(n), !action.text.isEmpty {
                Divider()
                Button("Copy Text") { Exporter.copy(action.text) }
            }
            if case .turn(let n) = key, let prompt = model.prompt(ofTurn: n) {
                Divider()
                Button("Copy Prompt") { Exporter.copy(prompt.text) }
            }
        }
    }
}

extension View {
    /// The dashed ring that shows where the keyboard is.
    func focusRing(_ key: NodeKey, radius: CGFloat = Metric.radius) -> some View {
        modifier(FocusRing(key: key, radius: radius))
    }

    /// The same actions on every node: inspect, note, copy.
    func nodeMenu(_ key: NodeKey, model: SessionModel) -> some View {
        modifier(NodeMenu(key: key, model: model))
    }
}
