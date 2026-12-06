import SkitKit
import SwiftUI

/// One row per turn: what was asked, what the agent said when it stopped, what it wrote.
///
/// The rows are a plain stack, not a lazy one, and the page around them is
/// plain too. A lazy stack re-estimates its height as rows come and go; with a
/// row that changes under a resting pointer (the hover highlight) that became a
/// loop on the main thread while scrolling, and the window froze (found
/// 2026-11-10). A very long session shows its first rows and offers the rest.
struct Digest: View {
    @Environment(WindowState.self) private var window
    @Environment(\.palette) private var palette
    var model: SessionModel
    @State private var showAll = false

    /// How many lines are laid out before the rest is asked for.
    static let firstLines = 300

    var body: some View {
        let all = Self.lines(model)
        let lines = showAll ? all[...] : all.prefix(Self.firstLines)
        VStack(alignment: .leading, spacing: 6) {
            Text("WHAT HAPPENED, WHEN").font(.caps).tracking(0.9).foregroundStyle(palette.muted)
            VStack(alignment: .leading, spacing: 0) {
                ForEach(lines) { line in
                    switch line {
                    case .gap(_, let seconds):
                        Text("\(SessionModel.duration(seconds)) later").font(.label(11)).foregroundStyle(palette.muted)
                            .padding(.leading, 92).padding(.vertical, 2)
                    case .compaction(let index):
                        let cut = model.doc.compactions[index]
                        Label("context compacted · \(Format.tokens(cut.metadata?.preTokens ?? 0)) → \(Format.tokens(cut.metadata?.postTokens ?? 0))", systemImage: "scissors")
                            .font(.label(11)).foregroundStyle(palette.warn)
                            .padding(.leading, 92).padding(.vertical, 2)
                            .contentShape(Rectangle())
                            .onTapGesture { window.select(.compaction(index), in: model, scroll: false) }
                    case .turn(let index):
                        DigestRow(model: model, index: index)
                    }
                }
                if lines.count < all.count {
                    Button("Show the other \(all.count - lines.count) lines") { showAll = true }
                        .buttonStyle(.plain).font(.system(size: 12)).foregroundStyle(palette.accent)
                        .padding(.leading, 92).padding(.vertical, 8)
                }
            }
            .padding(4)
            .background { Panel(shadow: palette.shadow.opacity(0.6), radius: 9, y: 6) }
        }
    }

    enum Line: Identifiable, Hashable {
        case gap(beforeTurn: Int, seconds: TimeInterval)
        case compaction(Int)
        case turn(Int)

        var id: String {
            switch self {
            case .gap(let turn, _): "g\(turn)"
            case .compaction(let n): "c\(n)"
            case .turn(let n): "t\(n)"
            }
        }
    }

    /// The turns in order, with a line where more than an hour passed and one where the context was cut.
    nonisolated static func lines(_ model: SessionModel) -> [Line] {
        var out: [Line] = []
        var nextCompaction = 0
        let cuts = model.doc.compactions
        for (i, turn) in model.doc.turns.enumerated() {
            if i > 0 {
                let gap = turn.startAt.timeIntervalSince(model.doc.turns[i - 1].endAt)
                if gap > 3600 { out.append(.gap(beforeTurn: turn.index, seconds: gap)) }
            }
            while nextCompaction < cuts.count, cuts[nextCompaction].at <= turn.startAt {
                out.append(.compaction(nextCompaction))
                nextCompaction += 1
            }
            out.append(.turn(turn.index))
        }
        while nextCompaction < cuts.count {
            out.append(.compaction(nextCompaction))
            nextCompaction += 1
        }
        return out
    }
}

private struct DigestRow: View {
    @Environment(WindowState.self) private var window
    @Environment(\.palette) private var palette
    var model: SessionModel
    var index: Int
    @State private var hover = false

    var body: some View {
        if let turn = model.turn(index) {
            let said = model.lastSaid(inTurn: index).map { SessionModel.firstLine($0.text, max: 170) } ?? ""
            HStack(alignment: .top, spacing: 12) {
                Text(turn.startAt.formatted(date: .omitted, time: .shortened))
                    .font(.system(size: 11, design: .monospaced)).foregroundStyle(palette.muted).frame(width: 70, alignment: .leading).padding(.top, 2)
                VStack(alignment: .leading, spacing: 3) {
                    if let prompt = model.prompt(ofTurn: index), turn.isHuman {
                        (Text("\(index)  ").font(.system(size: 11, weight: .semibold)).foregroundStyle(palette.muted)
                            + Text(SessionModel.firstLine(prompt.text, max: 130)).font(.system(size: 13)))
                            .lineLimit(1)
                        if !said.isEmpty { got(said) }
                        arts(turn)
                    } else {
                        Label(SessionModel.originLabel(turn.origin).lowercased() + (said.isEmpty ? "" : ": " + said), systemImage: "clock.arrow.circlepath")
                            .font(.system(size: 12)).foregroundStyle(palette.muted).lineLimit(1)
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                VStack(alignment: .trailing, spacing: 1) {
                    Text("\(turn.actionIndexes.count) action\(turn.actionIndexes.count == 1 ? "" : "s")" + (turn.isHuman ? " · \(turn.toolCalls) call\(turn.toolCalls == 1 ? "" : "s")" : ""))
                    if turn.isHuman {
                        Text(SessionModel.duration(turn.duration))
                        if turn.rewound { Text("rewound") }
                    }
                }
                .font(.label(11)).foregroundStyle(palette.muted).frame(width: 150, alignment: .trailing)
            }
            .padding(.horizontal, 10).padding(.vertical, turn.isHuman ? 9 : 4)
            .background(hover ? palette.panel2 : .clear, in: RoundedRectangle(cornerRadius: Metric.radius, style: .continuous))
            .contentShape(Rectangle())
            .onHover { hover = $0 }
            .onTapGesture { window.reveal(.turn(index), in: model) }
            .help("Read turn \(index) in the Transcript")
            .accessibilityElement(children: .combine)
            .accessibilityAddTraits(.isButton)
        }
    }

    private func got(_ said: String) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 6) {
            Image(systemName: "text.bubble").font(.system(size: 10)).foregroundStyle(palette.ink)
            Text(said).font(.system(size: 12.5)).foregroundStyle(palette.ink2).lineLimit(1)
        }
    }

    /// The files the turn wrote, and how many of its calls failed.
    @ViewBuilder private func arts(_ turn: Turn) -> some View {
        let files = model.writtenByTurn[turn.index] ?? []
        let failed = turn.actionIndexes.compactMap { model.action($0) }.flatMap { model.tools(of: $0) }.filter(\.isError).count
        if !files.isEmpty || failed > 0 {
            HStack(spacing: 4) {
                ForEach(files.prefix(5), id: \.self) { path in
                    Text((path as NSString).lastPathComponent).font(.system(size: 10.5, design: .monospaced)).foregroundStyle(palette.ink2)
                        .padding(.horizontal, 6).background(palette.panel2, in: RoundedRectangle(cornerRadius: 4))
                        .help(path)
                        .onTapGesture { window.select(.file(path), in: model, scroll: false) }
                }
                if files.count > 5 { chip("+\(files.count - 5)", palette.ink2) }
                if failed > 0 { chip("\(failed) failed", palette.err) }
            }
            .lineLimit(1).padding(.top, 2)
        }
    }

    private func chip(_ text: String, _ color: Color) -> some View {
        Text(text).font(.system(size: 10.5, design: .monospaced)).foregroundStyle(color)
            .padding(.horizontal, 6).background(palette.panel2, in: RoundedRectangle(cornerRadius: 4))
    }
}

// MARK: When this session was alive

/// The minutes the agent was working, by day and hour of the day, in local time.
nonisolated struct HoursGrid: Equatable, Sendable {
    struct Day: Equatable, Sendable, Identifiable {
        var start: Date
        /// Minutes inside turns, by hour of the day.
        var minutes: [Int: Double] = [:]
        /// The turns that started in each hour.
        var turns: [Int: [Int]] = [:]
        var id: Date { start }
        var activeMinutes: Int { Int(minutes.values.reduce(0, +).rounded()) }
        var turnCount: Int { turns.values.reduce(0) { $0 + $1.count } }
    }

    var days: [Day]
    /// The hours shown: from an hour before the first active one to an hour after the last.
    var hours: ClosedRange<Int>

    init?(turns: [Turn], calendar: Calendar = .current) {
        var days: [Date: Day] = [:]
        for turn in turns {
            let day = calendar.startOfDay(for: turn.startAt)
            days[day, default: Day(start: day)].turns[calendar.component(.hour, from: turn.startAt), default: []].append(turn.index)
            // Walk the turn hour by hour: a long one is spread over the hours it covered.
            var at = turn.startAt
            while at < turn.endAt {
                let hourStart = calendar.dateInterval(of: .hour, for: at)?.end ?? at.addingTimeInterval(3600)
                let until = min(turn.endAt, hourStart)
                let key = calendar.startOfDay(for: at)
                days[key, default: Day(start: key)].minutes[calendar.component(.hour, from: at), default: 0] += until.timeIntervalSince(at) / 60
                at = until
            }
        }
        let used = days.values.flatMap { Array($0.minutes.keys) + Array($0.turns.keys) }
        guard let first = used.min(), let last = used.max() else { return nil }
        self.days = days.values.sorted { $0.start < $1.start }
        self.hours = max(0, first - 1)...min(23, last + 1)
    }
}

struct HoursCard: View {
    @Environment(WindowState.self) private var window
    @Environment(\.palette) private var palette
    var model: SessionModel
    var grid: HoursGrid

    var body: some View {
        Card(title: "When this session was alive") {
            VStack(alignment: .leading, spacing: 3) {
                ForEach(grid.days) { day in
                    (Text(day.start.formatted(.dateTime.weekday(.abbreviated).month(.abbreviated).day())).foregroundStyle(palette.ink2)
                        + Text(" · \(day.activeMinutes) min · \(day.turnCount) turn\(day.turnCount == 1 ? "" : "s")").foregroundStyle(palette.muted))
                        .font(.system(size: 11.5)).padding(.top, 6)
                    HStack(spacing: 3) {
                        ForEach(Array(grid.hours), id: \.self) { hour in cell(day, hour) }
                    }
                }
                HStack(spacing: 3) {
                    ForEach(Array(grid.hours), id: \.self) { hour in
                        Text(hour % 3 == 0 ? String(format: "%02d", hour) : " ").font(.system(size: 10, design: .monospaced)).foregroundStyle(palette.muted)
                            .frame(maxWidth: .infinity, alignment: .leading)
                    }
                }
                .padding(.top, 2)
            }
        }
    }

    private func cell(_ day: HoursGrid.Day, _ hour: Int) -> some View {
        let minutes = day.minutes[hour] ?? 0
        let turns = day.turns[hour] ?? []
        return RoundedRectangle(cornerRadius: 4, style: .continuous)
            .fill(palette.panel2)
            .overlay { RoundedRectangle(cornerRadius: 4, style: .continuous).fill(palette.accent.opacity(minutes > 0 ? min(1, minutes / 60 + 0.1) : 0)) }
            .overlay(alignment: .leading) {
                HStack(spacing: 2) {
                    ForEach(0..<min(3, turns.count), id: \.self) { _ in Circle().fill(palette.ink).frame(width: 5, height: 5) }
                }
                .padding(.leading, 3)
            }
            .frame(maxWidth: .infinity).frame(height: 18)
            .contentShape(Rectangle())
            .onTapGesture { if let first = turns.first { window.reveal(.turn(first), in: model) } }
            .help(String(format: "%02d:00 · %d active minute%@ · %d turn%@ started", hour, Int(minutes.rounded()), Int(minutes.rounded()) == 1 ? "" : "s", turns.count, turns.count == 1 ? "" : "s"))
    }
}
