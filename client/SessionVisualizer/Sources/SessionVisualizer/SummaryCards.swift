import SkitKit
import SwiftUI

/// The first prompt, or the last thing the agent said: four lines, more on request.
struct AboutCard: View {
    @Environment(WindowState.self) private var window
    @Environment(\.palette) private var palette
    var title: String
    var text: String?
    var model: SessionModel?
    /// Where the text is in the transcript.
    var target: NodeKey?
    @State private var expanded = false

    var body: some View {
        Card(title: title) {
            if let text = text?.trimmingCharacters(in: .whitespacesAndNewlines), !text.isEmpty {
                Text(text).font(.system(size: 12.5)).lineSpacing(2).foregroundStyle(palette.ink2)
                    .lineLimit(expanded ? nil : 4).textSelection(.enabled)
                    .frame(maxWidth: .infinity, alignment: .leading)
                HStack(spacing: 14) {
                    if text.count > 280 || text.contains("\n") {
                        Button(expanded ? "Show less" : "Show more") { expanded.toggle() }
                    }
                    if let target, let model {
                        Button("Read it in the Transcript") { window.reveal(target, in: model) }
                    }
                }
                .buttonStyle(.plain).font(.system(size: 12)).foregroundStyle(palette.accent)
            } else {
                Text(model == nil ? "Reading the session…" : "Nothing was said.").font(.system(size: 12.5)).foregroundStyle(palette.muted)
            }
        }
    }
}

struct SizeCard: View {
    var stats: SessionSummary

    var body: some View {
        Card(title: "Size") {
            Big("\(stats.prompts) prompt\(stats.prompts == 1 ? "" : "s")")
            Facts(rows: rows)
        }
    }

    private var rows: [(String, String)] {
        var rows: [(String, String)] = []
        let turns = stats.turns + stats.systemTurns
        rows.append(("Turns", stats.systemTurns > 0 ? "\(turns) · \(stats.systemTurns) by the system" : "\(turns)"))
        rows.append(("Actions", "\(stats.requests)"))
        rows.append(("Tool calls", "\(stats.toolCalls)"))
        rows.append(("Output", Format.tokens(stats.usage.outputTokens) + " tokens"))
        rows.append(("Wall", stats.duration))
        if let inTurns = stats.inTurns { rows.append(("In turns", inTurns)) }
        rows.append(contentsOf: SessionValue.summaryRows(stats))
        if let actions = stats.rewoundActions, actions > 0 {
            rows.append(("Rewound", "\(stats.rewoundTurns ?? 0) turns · \(actions) actions, included above"))
        }
        return rows
    }
}

/// Formats API-equivalent value, prompt-cache savings, and Claude Code's own cost figure.
nonisolated enum SessionValue {
    static func summaryRows(_ stats: SessionSummary) -> [(String, String)] {
        if let api = stats.costUsd {
            var rows: [(String, String)] = []
            if let cc = stats.claudeCodeCostUsd, abs(api - cc) >= 0.01 {
                rows.append(("API-equivalent", "\(Format.money(api)) · Claude Code \(Format.money(cc))"))
            } else {
                rows.append(("API-equivalent", Format.money(api)))
            }
            if let saved = stats.cacheSavedUsd, saved >= 0.01 {
                rows.append(("Saved by cache", Format.money(saved)))
            }
            return rows
        }
        if let unknown = stats.unknownCostModels, !unknown.isEmpty {
            let models = unknown.joined(separator: ", ")
            if let cc = stats.claudeCodeCostUsd {
                return [("API-equivalent", "unknown (\(models)) · Claude Code \(Format.money(cc))")]
            }
            return [("API-equivalent", "unknown (\(models))")]
        }
        if let cc = stats.claudeCodeCostUsd {
            return [("Cost", Format.money(cc) + " · Claude Code's figure")]
        }
        return [("API-equivalent", "not recorded")]
    }
}

/// What the session left behind: the files it wrote and the commits it made.
struct OutcomeCard: View {
    @Environment(WindowState.self) private var window
    @Environment(\.palette) private var palette
    var stats: SessionSummary
    var model: SessionModel?

    var body: some View {
        Card(title: "Outcome") {
            if let model {
                let written = model.relations.files.filter { $0.writes > 0 }
                Big("\(written.count) file\(written.count == 1 ? "" : "s") written")
                VStack(spacing: 0) {
                    ForEach(written.prefix(5)) { file in
                        ItemRow(symbol: "doc", color: palette.ink2, label: Self.shortPath(file.path), trailing: "\(file.writes)w", truncation: .middle, help: file.path) {
                            window.select(.file(file.path), in: model, scroll: false)
                        }
                    }
                    if written.count > 5 {
                        ItemRow(symbol: "ellipsis", color: palette.muted, label: "\(written.count - 5) more", trailing: nil) {
                            window.select(.file(written[5].path), in: model, scroll: false)
                        }
                    }
                    if let last = model.relations.commits.last {
                        let n = model.relations.commits.count
                        ItemRow(symbol: "point.topleft.down.to.point.bottomright.curvepath", color: palette.ok,
                                label: "\(n) commit\(n == 1 ? "" : "s") · " + (last.subject.isEmpty ? (last.sha ?? "no message read") : last.subject), trailing: last.sha,
                                help: "Each `git commit` the agent ran that did not fail. The last one is shown.") {
                            window.select(.tool(last.call.toolId), in: model, scroll: false)
                        }
                    }
                }
                if (stats.linesAdded ?? 0) + (stats.linesRemoved ?? 0) > 0 {
                    Text("+\(stats.linesAdded ?? 0) −\(stats.linesRemoved ?? 0) lines · Claude Code's figure").font(.system(size: 11.5)).foregroundStyle(palette.muted)
                }
            } else {
                Waiting()
            }
        }
    }

    /// The last two components: enough to tell two files of the same name apart.
    static func shortPath(_ path: String) -> String {
        let parts = path.split(separator: "/")
        return parts.suffix(2).joined(separator: "/")
    }
}

struct ProblemsCard: View {
    @Environment(WindowState.self) private var window
    @Environment(\.palette) private var palette
    var stats: SessionSummary
    var model: SessionModel?

    var body: some View {
        Card(title: "Problems") {
            let failed = stats.toolErrors
            Big(failed > 0 ? "\(failed) failed call\(failed == 1 ? "" : "s")" : "Nothing failed").foregroundStyle(failed > 0 ? palette.err : palette.ok)
            if let model {
                let calls = model.failedCalls
                VStack(spacing: 0) {
                    ForEach(calls.prefix(4)) { call in
                        ItemRow(symbol: call.family.symbol, color: palette.err,
                                label: "\(call.displayName) · turn \(call.turn) · " + (call.resultHead ?? ""),
                                trailing: model.retriedBy[call.id] != nil ? "retried" : nil) {
                            window.select(.tool(call.id), in: model, scroll: false)
                        }
                    }
                    if calls.count > 4 {
                        ItemRow(symbol: "ellipsis", color: palette.muted, label: "\(calls.count - 4) more", trailing: nil) {
                            window.select(.tool(calls[4].id), in: model, scroll: false)
                        }
                    }
                    if stats.apiErrors > 0 {
                        ItemRow(symbol: "exclamationmark.triangle", color: palette.err,
                                label: "\(stats.apiErrors) API error\(stats.apiErrors == 1 ? "" : "s"), retried by Claude Code", trailing: nil, action: nil)
                    }
                }
                if failed > calls.count {
                    Text("\(failed - calls.count) of the failed calls were inside subagents.").font(.system(size: 11.5)).foregroundStyle(palette.muted)
                }
            }
        }
    }
}

/// How full the context got, against the window set in Settings.
struct ContextCard: View {
    @Environment(AppStore.self) private var store
    @Environment(WindowState.self) private var window
    @Environment(\.palette) private var palette
    @AppStorage(SettingsKey.contextWindow) private var limit = 1_000_000
    var sessionID: String
    var live: Bool
    var model: SessionModel?

    var body: some View {
        Card(title: "Context") {
            switch store.stats[sessionID] {
            case .loaded(let stats):
                let peak = (stats.context ?? []).map(\.tokens).max() ?? 0
                let share = Double(peak) / Double(max(1, limit))
                Big("\(Format.tokens(peak)) peak")
                Gauge(share: share).help("\(peak) tokens of \(limit)")
                Text(Self.caption(share: share, limit: limit, live: live, compacted: stats.compactions > 0))
                    .font(.system(size: 11.5)).foregroundStyle(palette.muted).fixedSize(horizontal: false, vertical: true)
                Grid(alignment: .leading, horizontalSpacing: 12, verticalSpacing: 3) {
                    GridRow {
                        Text("Compactions").foregroundStyle(palette.muted)
                        compactions(stats)
                    }
                    GridRow {
                        Text("Cache hit").foregroundStyle(palette.muted)
                        Text("\(Int((stats.cacheHitRatio * 100).rounded()))%")
                    }
                    GridRow {
                        Text("Models").foregroundStyle(palette.muted)
                        Text(stats.models.map { $0.name.replacingOccurrences(of: "claude-", with: "") }.joined(separator: ", "))
                    }
                    if stats.images > 0 {
                        GridRow {
                            Text("Images").foregroundStyle(palette.muted)
                            Text("\(stats.images)")
                        }
                    }
                }
                .font(.system(size: 12))
            case .failed(let why):
                Big("Could not load")
                Text(why).font(.system(size: 12)).foregroundStyle(palette.err).textSelection(.enabled)
            case .loading, nil:
                Big("…").foregroundStyle(palette.muted)
                Waiting()
            }
        }
    }

    /// "73% of a 1.0M window (your setting)". The transcript does not record
    /// the window, so the number it is measured against is the human's.
    static func caption(share: Double, limit: Int, live: Bool, compacted: Bool) -> String {
        let window = Format.tokens(limit)
        if share > 1 { return "More than the \(window) window in Settings: this session ran on a larger one." }
        return "\(Int((share * 100).rounded()))% of a \(window) window (your setting)" + (live && share > 0.6 && !compacted ? " · a compaction is getting close" : "")
    }

    @ViewBuilder private func compactions(_ stats: SessionSummary) -> some View {
        let list = stats.compactionList ?? []
        if list.isEmpty {
            Text("none")
        } else {
            HStack(spacing: 8) {
                ForEach(Array(list.enumerated()), id: \.offset) { index, cut in
                    Button("\(Format.tokens(cut.preTokens)) → \(Format.tokens(cut.postTokens))") {
                        if let model { window.select(.compaction(index), in: model, scroll: false) }
                    }
                    .buttonStyle(.plain).foregroundStyle(palette.accent).disabled(model == nil)
                }
            }
        }
    }
}

/// The share of the window that was in use at the peak.
private struct Gauge: View {
    @Environment(\.palette) private var palette
    var share: Double

    var body: some View {
        GeometryReader { geo in
            ZStack(alignment: .leading) {
                Capsule().fill(palette.line)
                Capsule().fill(share > 0.85 ? palette.err : share > 0.6 ? palette.warn : palette.accent)
                    .frame(width: max(3, geo.size.width * min(1, max(0, share))))
            }
        }
        .frame(height: 6)
        .accessibilityLabel("\(Int((min(1, share) * 100).rounded())) percent of the context window")
    }
}

/// Subagents and background commands: what ran beside the main thread.
struct ParallelCard: View {
    @Environment(WindowState.self) private var window
    @Environment(\.palette) private var palette
    var model: SessionModel?

    var body: some View {
        Card(title: "Parallel work") {
            if let model {
                let subs = model.doc.subagents, tasks = model.relations.tasks
                if subs.isEmpty && tasks.isEmpty {
                    Text("none").font(.system(size: 12)).foregroundStyle(palette.muted)
                } else {
                    VStack(spacing: 0) {
                        ForEach(subs.prefix(8)) { sub in
                            let steps = sub.session?.actions.count ?? 0
                            ItemRow(symbol: "person.2", color: palette.warn, label: "subagent · " + (sub.meta?.description ?? sub.agentId), trailing: "\(steps) step\(steps == 1 ? "" : "s")") {
                                window.select(.subagent(sub.agentId), in: model, scroll: false)
                            }
                        }
                        ForEach(tasks.prefix(max(0, 8 - subs.count))) { task in
                            ItemRow(symbol: "clock.arrow.circlepath", color: palette.ctx, label: "background · " + (task.label ?? task.id), trailing: task.pickups.isEmpty ? "never read" : "read") {
                                window.select(.tool(task.launch.toolId), in: model, scroll: false)
                            }
                        }
                    }
                    if subs.count + tasks.count > 8 {
                        Text("\(subs.count) subagent\(subs.count == 1 ? "" : "s") and \(tasks.count) background task\(tasks.count == 1 ? "" : "s") in all.")
                            .font(.system(size: 11.5)).foregroundStyle(palette.muted)
                    }
                }
            } else {
                Waiting()
            }
        }
    }
}

/// What the session reached beyond the machine.
struct OutsideCard: View {
    @Environment(WindowState.self) private var window
    @Environment(\.palette) private var palette
    var model: SessionModel?

    var body: some View {
        Card(title: "Outside") {
            if let model {
                let services = model.relations.outside
                if services.isEmpty {
                    Text("none").font(.system(size: 12)).foregroundStyle(palette.muted)
                } else {
                    VStack(spacing: 0) {
                        ForEach(services.prefix(8)) { service in
                            ItemRow(symbol: Self.symbol(service.kind), color: palette.plug, label: service.name, trailing: "\(service.calls.count) call\(service.calls.count == 1 ? "" : "s")") {
                                window.select(.outside(service.id), in: model, scroll: false)
                            }
                        }
                        if services.count > 8 {
                            ItemRow(symbol: "ellipsis", color: palette.muted, label: "\(services.count - 8) more", trailing: nil) {
                                window.select(.outside(services[8].id), in: model, scroll: false)
                            }
                        }
                    }
                }
            } else {
                Waiting()
            }
        }
    }

    static func symbol(_ kind: String) -> String {
        switch kind {
        case "connector": "puzzlepiece.extension"
        case "skill": "sparkles"
        case "search": "magnifyingglass"
        default: "globe"
        }
    }
}

struct WhereCard: View {
    @Environment(\.palette) private var palette
    var stats: SessionSummary
    var model: SessionModel?

    var body: some View {
        Card(title: "Where it worked") {
            let cwds = stats.cwds ?? stats.cwd.map { [$0] } ?? []
            if cwds.isEmpty {
                Text("not recorded").font(.system(size: 12)).foregroundStyle(palette.muted)
            } else {
                VStack(spacing: 0) {
                    ForEach(cwds, id: \.self) { cwd in
                        ItemRow(symbol: "folder", color: palette.ink2, label: Format.homeRelative(cwd), trailing: cwd == stats.cwd ? "started here" : nil, mono: true, truncation: .middle, help: cwd, action: nil)
                    }
                }
            }
        }
    }
}

struct HowCard: View {
    var stats: SessionSummary
    var model: SessionModel?

    var body: some View {
        Card(title: "How it ran") { Facts(rows: rows) }
    }

    private var rows: [(String, String)] {
        let isAG = (stats.harness ?? model?.doc.harness) == "antigravity"
        let entry: String = model.map { $0.doc.entrypoints.isEmpty ? (isAG ? "Antigravity" : "—") : $0.doc.entrypoints.joined(separator: ", ") } ?? "…"
        let versions = stats.claudeCodeVersions ?? []
        let blocks = stats.injectedBlocks ?? 0, attachments = stats.attachments ?? 0
        return [
            ("Entry", entry),
            (isAG ? "Antigravity" : "Claude Code", versions.isEmpty ? "—" : versions.joined(separator: ", ")),
            ("Branch", stats.gitBranch ?? "—"),
            ("Forks", stats.branches > 0 ? "\(stats.branches) branch point\(stats.branches == 1 ? "" : "s") in the transcript" : "none"),
            ("Injected", "\(blocks) context block\(blocks == 1 ? "" : "s") · \(attachments) attachment\(attachments == 1 ? "" : "s")"),
        ]
    }
}

// MARK: Parts

/// The large figure at the top of a card.
private struct Big: View {
    var text: String
    init(_ text: String) { self.text = text }
    var body: some View { Text(text).font(.display(24)).tracking(-0.2).lineLimit(1).minimumScaleFactor(0.7) }
}

private struct Waiting: View {
    @Environment(\.palette) private var palette
    var body: some View { Text("Reading the session…").font(.system(size: 12)).foregroundStyle(palette.muted) }
}

/// A row of a card's list: an icon, a label, a figure at the right. With an
/// action it is a way to the node it names.
private struct ItemRow: View {
    @Environment(\.palette) private var palette
    var symbol: String
    var color: Color
    var label: String
    var trailing: String?
    var mono = false
    /// A path keeps both ends; a sentence keeps its start.
    var truncation = Text.TruncationMode.tail
    var help: String?
    var action: (() -> Void)?
    @State private var hover = false

    var body: some View {
        HStack(spacing: 8) {
            Image(systemName: symbol).font(.system(size: 10)).foregroundStyle(color).frame(width: 14)
            Text(label).font(.system(size: 12, design: mono ? .monospaced : .default)).foregroundStyle(palette.ink2).lineLimit(1).truncationMode(truncation)
            Spacer(minLength: 6)
            if let trailing { Text(trailing).font(.system(size: 10.5, design: .monospaced)).foregroundStyle(palette.muted).fixedSize() }
        }
        .padding(.vertical, 4.5)
        .background(hover && action != nil ? palette.panel2 : .clear)
        .overlay(alignment: .bottom) { Rectangle().fill(palette.line).frame(height: 1) }
        .contentShape(Rectangle())
        .onHover { hover = $0 }
        .onTapGesture { action?() }
        .help(help ?? label)
        .accessibilityAddTraits(action != nil ? .isButton : [])
    }
}
