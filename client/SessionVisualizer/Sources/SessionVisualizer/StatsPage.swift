import SkitKit
import SwiftUI

/// The numbers across every session (mock: `#/stats`): totals, a year of days,
/// boards by project, tool, model and time, and one row per session. A click
/// on a project narrows every board; nothing here opens a session. Every
/// figure is the engine's (`skit overview`); the table's rows are the sessions
/// the app already lists.
struct StatsPage: View {
    @Environment(AppStore.self) private var store
    @Environment(WindowState.self) private var window
    @Environment(\.palette) private var palette

    var body: some View {
        let state = window.stats
        let harness = state.harness.queryValue
        let shownKey = AppStore.overviewKey(project: state.project, harness: harness)
        let allKey = AppStore.overviewKey(project: nil, harness: harness)
        let rows = store.sessions.filter {
            (state.project == nil || $0.project == state.project) && state.harness.matches($0.harness)
        }
        ScrollView {
            // A plain stack: boards and at most a few hundred rows, and no lazy stack in another (README, rules).
            VStack(alignment: .leading, spacing: 14) {
                switch (store.overviews[shownKey], store.overviews[allKey]) {
                case (.loaded(let shown), .loaded(let all)):
                    header(shown, all: all, state)
                    boards(shown, all: all, rows: rows, state)
                case (.failed(let why), _), (_, .failed(let why)):
                    Text("The numbers").font(.display(28))
                    Text(why).foregroundStyle(palette.err)
                default:
                    Text("The numbers").font(.display(28))
                    ProgressView().controlSize(.small)
                }
            }
            .frame(maxWidth: Metric.wideColumn, alignment: .leading)
            .padding(.horizontal, 28).padding(.top, 22).padding(.bottom, 60)
            .frame(maxWidth: .infinity)
        }
        .background(palette.bg)
        .task(id: shownKey + "\n\(store.sessions.count)") {
            await store.loadOverview(project: nil, harness: harness)
            if let project = state.project { await store.loadOverview(project: project, harness: harness) }
        }
    }

    private func header(_ shown: Overview, all: Overview, _ state: StatsState) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            Text("The numbers").font(.display(28))
            HStack(spacing: 12) {
                HStack(spacing: 6) {
                    if let project = state.project {
                        Text("Across \(Self.count(shown.sessions, "session")) in").foregroundStyle(palette.muted)
                        Text(Self.name(all.projects.first { $0.project == project })).fontWeight(.semibold)
                        Button("show all") { state.project = nil }.buttonStyle(.plain).foregroundStyle(palette.accent)
                    } else {
                        Text("Across \(Self.count(shown.sessions, "session")) in \(Self.count(all.projects.count, "project")). Click a project to narrow every board; nothing here opens a session.")
                            .foregroundStyle(palette.muted)
                    }
                }
                .font(.system(size: 13))
                Spacer()
                HarnessFilterBar(selection: Binding(get: { state.harness }, set: { state.harness = $0 }))
            }
        }
    }

    @ViewBuilder private func boards(_ shown: Overview, all: Overview, rows: [SessionSummary], _ state: StatsState) -> some View {
        let t = shown.totals
        let priced = t.pricedSessions ?? 0
        HStack(spacing: 12) {
            Figure(value: "\(shown.sessions)", label: "sessions")
            Figure(value: SessionModel.duration(shown.time.seconds), label: "active time")
                .help("In-turn model, tool, and subagent work across these sessions (wall time: \(SessionModel.duration(shown.time.wall)))")
            Figure(value: "\(t.turns)", label: "turns")
            Figure(value: "\(t.actions)", label: "actions")
            Figure(value: "\(t.toolCalls)", label: "tool calls")
            Figure(value: "\(t.toolErrors)", label: "failed calls")
            Figure(value: Format.tokens(t.outputTokens), label: "output tokens")
            Figure(value: Format.money(priced > 0 ? t.costUsd : (t.sessionsWithCost > 0 ? t.cost : nil)), label: "API-equivalent")
                .help(Self.costHelp(t, totalSessions: shown.sessions))
        }
        Card(title: "When the work happened") { YearCalendar(overview: shown, state: state) }.fixedSize(horizontal: false, vertical: true)
        HStack(alignment: .top, spacing: 12) {
            Card(title: "Day-by-day active time") { DailyTimeBoard(overview: shown, state: state) }
            Card(title: "Weekly cadence · hour of day") { ActivityRhythmBoard(overview: shown, state: state) }
        }
        .fixedSize(horizontal: false, vertical: true)
        HStack(alignment: .top, spacing: 12) {
            Card(title: "By project · actions") {
                let most = all.projects.map(\.actions).max() ?? 1
                ForEach(all.projects) { project in
                    BarRow(label: Self.name(project), value: Double(project.actions), of: Double(most), figure: "\(project.actions)", color: palette.accent, on: state.project == project.project) {
                        state.project = state.project == project.project ? nil : project.project
                        state.day = nil
                    }
                    .help("\(Self.count(project.sessions, "session")) · \(project.toolCalls) tool calls, \(project.toolErrors) failed · \(Format.tokens(project.outputTokens)) output")
                }
            }
            Card(title: "Tools · calls and failures") {
                let most = shown.tools.first?.calls ?? 1
                ForEach(shown.tools.prefix(8), id: \.name) { tool in
                    BarRow(label: Self.toolName(tool.name), note: tool.errors > 0 ? "\(tool.errors) failed" : nil, value: Double(tool.calls), of: Double(most), figure: "\(tool.calls)", color: palette.tool)
                }
                if shown.tools.count > 8 { Text("and \(shown.tools.count - 8) more").font(.system(size: 11.5)).foregroundStyle(palette.muted) }
            }
            Card(title: "Where the time went") { TimeBoard(time: shown.time) }
        }
        .fixedSize(horizontal: false, vertical: true)
        HStack(alignment: .top, spacing: 12) {
            Card(title: "Actions by model") {
                let most = shown.models.first?.count ?? 1
                ForEach(shown.models, id: \.name) { model in
                    BarRow(label: model.name.replacingOccurrences(of: "claude-", with: ""), value: Double(model.count), of: Double(most), figure: "\(model.count)", color: palette.accent)
                }
                Text("PROMPT CACHE").font(.caps).tracking(0.9).foregroundStyle(palette.muted).padding(.top, 8)
                HStack(alignment: .firstTextBaseline, spacing: 8) {
                    Text("\(Int((shown.cacheHitRatio * 100).rounded()))%").font(.display(22))
                    Text("of all input was read from the cache · \(Format.tokens(shown.cacheRead)) tokens").font(.system(size: 12)).foregroundStyle(palette.muted)
                }
                if let saved = t.cacheSavedUsd, saved >= 0.01 {
                    Text("\(Format.money(saved)) saved by cache vs uncached input rates").font(.system(size: 12)).foregroundStyle(palette.ok)
                }
                if let unknown = t.unknownCostSessions, unknown > 0 {
                    Text("Pricing unknown for \(Self.count(unknown, "session")) (configure ~/.sessionkit/pricing.json).")
                        .font(.system(size: 11.5)).foregroundStyle(palette.muted)
                }
            }
            Card(title: "Autonomy · actions per prompt") {
                let shaped = rows.filter { ($0.shape?.count ?? 0) > 1 }.sorted { $0.requests > $1.requests }.prefix(4)
                if shaped.isEmpty { Text("No session here has more than one prompt.").font(.system(size: 12)).foregroundStyle(palette.muted) }
                ForEach(Array(shaped)) { row in
                    let shape = row.shape ?? []
                    VStack(alignment: .leading, spacing: 3) {
                        Text("\(row.title) · median \(StatsContent.median(shape)), longest \(shape.max() ?? 0)").font(.system(size: 11)).foregroundStyle(palette.muted).lineLimit(1)
                        Sparkline(values: shape).frame(height: 34)
                    }
                }
            }
            Card(title: "Also in these sessions") {
                let most = Double(max(1, t.subagents, t.compactions, t.systemTurns, t.images, t.apiErrors))
                BarRow(label: "subagents", value: Double(t.subagents), of: most, figure: "\(t.subagents)", color: palette.warn)
                BarRow(label: "compactions", value: Double(t.compactions), of: most, figure: "\(t.compactions)", color: palette.warn)
                BarRow(label: "system-started turns", value: Double(t.systemTurns), of: most, figure: "\(t.systemTurns)", color: palette.ctx)
                BarRow(label: "images", value: Double(t.images), of: most, figure: "\(t.images)", color: palette.plug)
                BarRow(label: "API errors", value: Double(t.apiErrors), of: most, figure: "\(t.apiErrors)", color: palette.err)
            }
        }
        .fixedSize(horizontal: false, vertical: true)
        Card(title: "Every session, one row") { SessionTable(rows: StatsContent.sorted(rows, by: state.sort, ascending: state.ascending), totals: shown, state: state) }
            .fixedSize(horizontal: false, vertical: true)
    }

    static func count(_ n: Int, _ noun: String) -> String { "\(n) \(noun)\(n == 1 ? "" : "s")" }

    static func costHelp(_ t: Overview.Totals, totalSessions: Int) -> String {
        let priced = t.pricedSessions ?? 0
        if priced > 0, let api = t.costUsd {
            var parts = ["API-equivalent value (\(Format.money(api))) from ~/.sessionkit/pricing.json across \(count(priced, "session"))"]
            if let saved = t.cacheSavedUsd, saved >= 0.01 { parts.append("\(Format.money(saved)) saved by cache") }
            if let unknown = t.unknownCostSessions, unknown > 0 { parts.append("\(count(unknown, "session")) with unknown model pricing") }
            if t.sessionsWithCost > 0 { parts.append("Claude Code recorded \(Format.money(t.cost)) over \(count(t.sessionsWithCost, "session"))") }
            return parts.joined(separator: " · ")
        }
        if t.sessionsWithCost > 0 {
            return "Claude Code's own figure, recorded by \(count(t.sessionsWithCost, "session")) of \(totalSessions)"
        }
        return "No session here has a computed cost"
    }

    /// The name a project goes by: the last folder of the directory its sessions start in.
    static func name(_ project: Overview.Project?) -> String {
        guard let project else { return "this project" }
        return Format.projectName(cwd: project.cwd, slug: project.project)
    }

    /// "Google Slides update presentation" for a connector's tool, the name as it is otherwise.
    nonisolated static func toolName(_ name: String) -> String {
        guard name.hasPrefix("mcp__") else { return name }
        return name.dropFirst(5).replacingOccurrences(of: "claude_ai_", with: "").replacingOccurrences(of: "__", with: " · ").replacingOccurrences(of: "_", with: " ")
    }
}

/// What the Stats page orders and sums up for display.
nonisolated enum StatsContent {
    static func median(_ values: [Int]) -> Int {
        guard !values.isEmpty else { return 0 }
        return values.sorted()[values.count / 2]
    }

    static func effectiveCost(_ row: SessionSummary) -> Double? {
        row.costUsd ?? ((row.unknownCostModels ?? []).isEmpty ? row.claudeCodeCostUsd : nil)
    }

    static func sorted(_ rows: [SessionSummary], by column: StatsColumn, ascending: Bool) -> [SessionSummary] {
        func before(_ a: SessionSummary, _ b: SessionSummary) -> Bool {
            switch column {
            case .session: return a.title.localizedCaseInsensitiveCompare(b.title) == .orderedAscending
            case .project: return Format.projectName(cwd: a.cwd, slug: a.project).localizedCaseInsensitiveCompare(Format.projectName(cwd: b.cwd, slug: b.project)) == .orderedAscending
            case .lastActive: return a.lastAt < b.lastAt
            case .turns: return a.turns < b.turns
            case .actions: return a.requests < b.requests
            case .calls: return a.toolCalls < b.toolCalls
            case .failed: return a.toolErrors < b.toolErrors
            case .subagents: return a.subagents < b.subagents
            case .output: return a.usage.outputTokens < b.usage.outputTokens
            case .cache: return a.cacheHitRatio < b.cacheHitRatio
            case .cost: return (effectiveCost(a) ?? -1) < (effectiveCost(b) ?? -1)
            }
        }
        // Ties keep the newest first, whichever way the column runs.
        return rows.sorted { a, b in
            if before(a, b) { return ascending }
            if before(b, a) { return !ascending }
            return a.lastAt > b.lastAt
        }
    }

    /// The weeks of the year that ends this week: each a Sunday-to-Saturday column of day keys ("2026-11-07").
    static func weeks(endingAt today: Date, count: Int = 53, calendar: Calendar) -> [[Date]] {
        let start = calendar.startOfDay(for: today)
        let weekday = calendar.component(.weekday, from: start) // 1 = Sunday
        guard let lastSaturday = calendar.date(byAdding: .day, value: 7 - weekday, to: start) else { return [] }
        return (0..<count).reversed().map { back in
            (0..<7).reversed().compactMap { day in calendar.date(byAdding: .day, value: -(back * 7 + day), to: lastSaturday) }
        }
    }

    /// The calendar the engine counted days in; the Mac's own when the engine could not name its zone.
    static func calendar(in zone: String) -> Calendar {
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = TimeZone(identifier: zone) ?? .current
        calendar.locale = .current
        return calendar
    }

    static func key(_ date: Date, calendar: Calendar) -> String {
        let parts = calendar.dateComponents([.year, .month, .day], from: date)
        return String(format: "%04d-%02d-%02d", parts.year ?? 0, parts.month ?? 0, parts.day ?? 0)
    }

    /// Contiguous calendar days ending at `endingAt` (oldest first), paired with each day's activity (or a zero entry for quiet days).
    static func dailySeries(overview: Overview, endingAt today: Date = Date(), count: Int, calendar: Calendar) -> [(date: Date, day: Overview.Day)] {
        guard count > 0 else { return [] }
        let start = calendar.startOfDay(for: today)
        let byKey = Dictionary(overview.days.map { ($0.day, $0) }, uniquingKeysWith: { a, _ in a })
        return (0..<count).reversed().compactMap { back in
            guard let date = calendar.date(byAdding: .day, value: -back, to: start) else { return nil }
            let k = key(date, calendar: calendar)
            return (date, byKey[k] ?? Overview.Day(day: k))
        }
    }

    /// Human summary of the busiest weekday and local hour in `overview.hours`.
    static func peakCadenceSummary(hours: [Overview.WeekdayHour], useTime: Bool) -> String? {
        guard !hours.isEmpty else { return nil }
        let names = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"]
        var byWeekday = Array(repeating: 0.0, count: 7)
        var byHour = Array(repeating: 0.0, count: 24)
        for cell in hours where (0..<7).contains(cell.weekday) && (0..<24).contains(cell.hour) {
            let weight = useTime && cell.seconds > 0 ? cell.seconds : Double(cell.actions)
            byWeekday[cell.weekday] += weight
            byHour[cell.hour] += weight
        }
        guard let bestDay = byWeekday.enumerated().max(by: { $0.element < $1.element }), bestDay.element > 0,
              let bestHour = byHour.enumerated().max(by: { $0.element < $1.element }), bestHour.element > 0
        else { return nil }
        return "Peak: \(names[bestDay.offset]) · \(hourLabel(bestHour.offset))–\(hourLabel((bestHour.offset + 1) % 24))"
    }

    static func hourLabel(_ hour: Int) -> String {
        let h = ((hour % 24) + 24) % 24
        if h == 0 { return "12a" }
        if h < 12 { return "\(h)a" }
        if h == 12 { return "12p" }
        return "\(h - 12)p"
    }
}

/// One of the figures across the top.
private struct Figure: View {
    @Environment(\.palette) private var palette
    var value: String
    var label: String

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(value).font(.display(24)).lineLimit(1).minimumScaleFactor(0.6)
            Text(label.uppercased()).font(.caps).tracking(0.9).foregroundStyle(palette.muted).lineLimit(1)
        }
        .padding(.horizontal, 14).padding(.vertical, 12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background { Panel(shadow: palette.shadow.opacity(0.6), radius: 9, y: 6) }
        .accessibilityElement(children: .combine)
    }
}

/// A name, a bar as long as its share of the largest, and the figure.
private struct BarRow: View {
    @Environment(\.palette) private var palette
    var label: String
    var note: String?
    var value: Double
    var of: Double
    var figure: String
    var color: Color
    var on = false
    var action: (() -> Void)?
    @State private var hover = false

    var body: some View {
        HStack(spacing: 10) {
            (Text(label) + Text(note.map { "  · " + $0 } ?? "").foregroundStyle(palette.err).font(.system(size: 11)))
                .font(.system(size: 12.5)).lineLimit(1).truncationMode(.middle)
                .frame(maxWidth: .infinity, alignment: .leading)
            GeometryReader { geo in
                Capsule().fill(color).frame(width: value > 0 ? max(3, geo.size.width * value / max(1, of)) : 0, height: 6)
                    .frame(maxHeight: .infinity, alignment: .center)
            }
            .frame(width: 90, height: 14)
            Text(figure).font(.system(size: 12.5, weight: .semibold)).monospacedDigit().frame(width: 52, alignment: .trailing)
        }
        .padding(.horizontal, 6).padding(.vertical, 3)
        .background(on ? palette.accentSoft : hover && action != nil ? palette.panel2.opacity(0.6) : .clear, in: RoundedRectangle(cornerRadius: 7, style: .continuous))
        .contentShape(Rectangle())
        .onHover { hover = $0 }
        .onTapGesture { action?() }
        .accessibilityElement(children: .combine)
        .accessibilityAddTraits(action != nil ? .isButton : [])
    }
}

/// The split of `skit time` across the sessions on show.
private struct TimeBoard: View {
    @Environment(\.palette) private var palette
    var time: TimeTotals

    var body: some View {
        if time.wall <= 0 {
            Text("No session here has a clock to split.").font(.system(size: 12)).foregroundStyle(palette.muted)
        } else {
            VStack(alignment: .leading, spacing: 5) {
                Text("Of \(SessionModel.duration(time.wall)), first record to last, every session").font(.system(size: 12)).foregroundStyle(palette.ink2)
                SplitBar(parts: [(time.waitingForYou, palette.muted2), (time.waitingForBackground, palette.ctx), (time.seconds, palette.ink)], length: 2000, height: 8)
                share("waiting for you", time.waitingForYou, of: time.wall, palette.muted2)
                if time.waitingForBackground > 0 { share("waiting for background work", time.waitingForBackground, of: time.wall, palette.ctx) }
                share("in turns", time.seconds, of: time.wall, palette.ink)
                Text("In turns").font(.system(size: 12)).foregroundStyle(palette.ink2).padding(.top, 4)
                SplitBar(parts: [(time.model, palette.accent), (time.tools, palette.tool), (time.subagents, palette.warn), (time.waiting, palette.ctx)], length: 2000, height: 8)
                share("the model", time.model, of: time.seconds, palette.accent)
                share("tools running", time.tools, of: time.seconds, palette.tool)
                if time.subagents > 0 { share("subagents running", time.subagents, of: time.seconds, palette.warn) }
                if time.waiting > 0 { share("waiting for a hand-back", time.waiting, of: time.seconds, palette.ctx) }
            }
        }
    }

    private func share(_ label: String, _ part: Double, of whole: Double, _ color: Color) -> some View {
        HStack(spacing: 7) {
            RoundedRectangle(cornerRadius: 2).fill(color).frame(width: 9, height: 9)
            Text(label).font(.system(size: 12))
            Spacer(minLength: 8)
            Text(WherePanel.percent(part, of: whole) + " · " + SessionModel.duration(part)).font(.system(size: 11, design: .monospaced)).foregroundStyle(palette.ink2)
        }
    }
}

/// How many actions each prompt started: one bar a prompt.
private struct Sparkline: View {
    @Environment(\.palette) private var palette
    var values: [Int]

    var body: some View {
        Canvas { g, size in
            guard let most = values.max(), most > 0 else { return }
            let step = size.width / CGFloat(values.count)
            let width = max(1, min(14, step - 1))
            var bars = Path()
            for (i, value) in values.enumerated() {
                let tall = max(1, CGFloat(value) / CGFloat(most) * size.height)
                bars.addRect(CGRect(x: CGFloat(i) * step, y: size.height - tall, width: width, height: tall))
            }
            g.fill(bars, with: .color(palette.accent.opacity(0.85)))
        }
        .accessibilityHidden(true)
    }
}

/// A year of days, a column a week: shaded by active in-turn time or action count.
/// A click on a day shows its numbers, time split, and the sessions that were at work.
private struct YearCalendar: View {
    @Environment(AppStore.self) private var store
    @Environment(\.palette) private var palette
    var overview: Overview
    var state: StatsState

    var body: some View {
        let calendar = StatsContent.calendar(in: overview.timezone)
        let weeks = StatsContent.weeks(endingAt: Date(), calendar: calendar)
        let days = Dictionary(overview.days.map { ($0.day, $0) }, uniquingKeysWith: { a, _ in a })
        let hasTime = overview.days.contains { $0.seconds > 0 }
        let useTime = state.metric == .time && hasTime
        let mostTime = max(1.0, overview.days.map(\.seconds).max() ?? 1.0)
        let mostActions = max(1, overview.days.map(\.actions).max() ?? 1)
        let today = StatsContent.key(Date(), calendar: calendar)
        let first = weeks.first?.first.map { StatsContent.key($0, calendar: calendar) } ?? ""
        let activeDays = overview.days.filter { $0.day >= first }
        let yearSeconds = activeDays.map(\.seconds).reduce(0, +)
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 8) {
                Text(
                    "\(StatsPage.count(activeDays.count, "active day")) in the last year"
                        + (yearSeconds > 0 ? " · \(SessionModel.duration(yearSeconds)) active" : "")
                        + " · click a day"
                )
                .font(.system(size: 11.5)).foregroundStyle(palette.muted)
                Spacer()
                HStack(spacing: 3) {
                    ForEach(StatsMetric.allCases) { m in
                        Button {
                            state.metric = m
                        } label: {
                            Text(m.title)
                                .font(.system(size: 10.5, weight: state.metric == m ? .semibold : .regular))
                                .padding(.horizontal, 7).padding(.vertical, 3)
                                .background(state.metric == m ? palette.accentSoft : .clear, in: RoundedRectangle(cornerRadius: 5))
                                .foregroundStyle(state.metric == m ? palette.accent : palette.muted)
                        }
                        .buttonStyle(.plain)
                    }
                }
                .padding(2)
                .background(palette.panel2, in: RoundedRectangle(cornerRadius: 6))
            }
            HStack(alignment: .top, spacing: 6) {
                VStack(alignment: .leading, spacing: 3) {
                    Text(" ").font(.system(size: 9.5)).frame(height: 12)
                    ForEach(0..<7, id: \.self) { row in
                        Text(["", "Mon", "", "Wed", "", "Fri", ""][row]).font(.system(size: 9.5)).foregroundStyle(palette.muted).frame(height: 13)
                    }
                }
                .frame(width: 26, alignment: .leading)
                ForEach(Array(weeks.enumerated()), id: \.offset) { index, week in
                    VStack(spacing: 3) {
                        Text(monthLabel(week, previous: index > 0 ? weeks[index - 1] : nil, calendar: calendar))
                            .font(.system(size: 9.5)).foregroundStyle(palette.muted).fixedSize().frame(width: 13, height: 12, alignment: .leading)
                        ForEach(week, id: \.self) { date in
                            let key = StatsContent.key(date, calendar: calendar)
                            cell(date, key: key, day: days[key], useTime: useTime, mostTime: mostTime, mostActions: mostActions, future: key > today)
                        }
                    }
                    .frame(maxWidth: .infinity)
                }
            }
            if let key = state.day { detail(key, days[key]) }
            if overview.withoutActivity > 0 {
                Text("\(StatsPage.count(overview.withoutActivity, "session")) summarised before days were kept, and gone from disk since: counted in the totals, on no day.")
                    .font(.system(size: 11.5)).foregroundStyle(palette.muted)
            }
        }
    }

    private func cell(_ date: Date, key: String, day: Overview.Day?, useTime: Bool, mostTime: Double, mostActions: Int, future: Bool) -> some View {
        let ratio: Double? = day.flatMap { d in
            let v = useTime ? d.seconds / mostTime : Double(d.actions) / Double(mostActions)
            return (d.actions > 0 || d.seconds > 0) ? min(1, max(0, v)) : nil
        }
        let fill: Color = ratio.map { palette.accent.opacity(0.22 + 0.78 * $0) } ?? palette.panel2.opacity(future ? 0.3 : 1)
        let name = date.formatted(.dateTime.weekday(.abbreviated).month(.abbreviated).day())
        let what: String = day.map { d in
            let timeText = d.seconds > 0 ? " · \(SessionModel.duration(d.seconds)) active" : ""
            return "\(timeText) · \(d.actions) actions · \(StatsPage.count(d.sessions.count, "session"))"
        } ?? (future ? "" : " · quiet day")
        return RoundedRectangle(cornerRadius: 3)
            .fill(fill)
            .overlay { if state.day == key { RoundedRectangle(cornerRadius: 3).strokeBorder(palette.ink, lineWidth: 1.5) } }
            .frame(maxWidth: .infinity).frame(height: 13)
            .contentShape(Rectangle())
            .onTapGesture { if !future { state.day = state.day == key ? nil : key } }
            .help(name + what)
    }

    private func monthLabel(_ week: [Date], previous: [Date]?, calendar: Calendar) -> String {
        guard let first = week.first else { return "" }
        let month = calendar.component(.month, from: first)
        if let before = previous?.first, calendar.component(.month, from: before) == month { return "" }
        return calendar.shortMonthSymbols[month - 1]
    }

    private func detail(_ key: String, _ day: Overview.Day?) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            Rectangle().fill(palette.line).frame(height: 1)
            HStack(spacing: 8) {
                Text(key).font(.system(size: 12.5, weight: .semibold))
                if let day, day.seconds > 0 {
                    Text("\(SessionModel.duration(day.seconds)) active")
                        .font(.system(size: 11.5, weight: .medium, design: .monospaced))
                        .foregroundStyle(palette.accent)
                }
                Spacer()
                Button("close") { state.day = nil }
                    .buttonStyle(.plain).font(.system(size: 11)).foregroundStyle(palette.muted)
            }
            .padding(.top, 4)
            if let day, day.actions > 0 || day.seconds > 0 {
                if day.seconds > 0 {
                    SplitBar(
                        parts: [(day.model, palette.accent), (day.tools, palette.tool), (day.subagents, palette.warn), (day.waiting, palette.ctx)],
                        length: 2000,
                        height: 6
                    )
                    HStack(spacing: 12) {
                        dayChip("model", day.model, palette.accent)
                        dayChip("tools", day.tools, palette.tool)
                        if day.subagents > 0 { dayChip("subagents", day.subagents, palette.warn) }
                        if day.waiting > 0 { dayChip("hand-back wait", day.waiting, palette.ctx) }
                    }
                }
                Text("\(day.actions) actions · \(day.toolCalls) tool calls · \(day.toolErrors) failed · \(Format.tokens(day.outputTokens)) output tokens · \(StatsPage.count(day.sessions.count, "session"))")
                    .font(.system(size: 12.5)).foregroundStyle(palette.ink2)
                Text(day.sessions.map { id in store.session(id)?.title ?? Format.shortID(id) }.joined(separator: " · "))
                    .font(.system(size: 12)).foregroundStyle(palette.muted).lineLimit(2)
            } else {
                Text("Quiet day — no active sessions.").font(.system(size: 12.5)).foregroundStyle(palette.muted)
            }
        }
    }

    private func dayChip(_ label: String, _ seconds: Double, _ color: Color) -> some View {
        HStack(spacing: 5) {
            RoundedRectangle(cornerRadius: 2).fill(color).frame(width: 7, height: 7)
            Text("\(label) \(SessionModel.duration(seconds))")
                .font(.system(size: 11, design: .monospaced)).foregroundStyle(palette.ink2)
        }
    }
}

/// Day-by-day stacked active-time timeline across recent calendar days (including quiet days so gaps stand out).
private struct DailyTimeBoard: View {
    @Environment(\.palette) private var palette
    var overview: Overview
    var state: StatsState

    var body: some View {
        let calendar = StatsContent.calendar(in: overview.timezone)
        // Anchor the timeline at today, or at the latest active day when all sessions are older than the window.
        let latestDayDate: Date = {
            if let lastKey = overview.days.last?.day {
                let parts = lastKey.split(separator: "-").compactMap { Int($0) }
                if parts.count == 3,
                   let d = calendar.date(from: DateComponents(year: parts[0], month: parts[1], day: parts[2]))
                {
                    let nowStart = calendar.startOfDay(for: Date())
                    if let cutoff = calendar.date(byAdding: .day, value: -(state.rangeDays - 1), to: nowStart), d < cutoff {
                        return d
                    }
                }
            }
            return Date()
        }()
        let series = StatsContent.dailySeries(overview: overview, endingAt: latestDayDate, count: state.rangeDays, calendar: calendar)
        let peak = max(1.0, series.map(\.day.seconds).max() ?? 1.0)
        let total = series.map(\.day.seconds).reduce(0, +)
        let activeCount = series.filter { $0.day.seconds > 0 || $0.day.actions > 0 }.count
        let avgActive = activeCount > 0 ? total / Double(activeCount) : 0

        VStack(alignment: .leading, spacing: 10) {
            HStack(spacing: 8) {
                Text("\(StatsPage.count(activeCount, "active day")) of \(series.count)" + (avgActive > 0 ? " · avg \(SessionModel.duration(avgActive))/active day" : ""))
                    .font(.system(size: 11.5)).foregroundStyle(palette.muted)
                Spacer()
                HStack(spacing: 2) {
                    ForEach([14, 30, 90], id: \.self) { span in
                        Button {
                            state.rangeDays = span
                        } label: {
                            Text("\(span)d")
                                .font(.system(size: 10.5, weight: state.rangeDays == span ? .semibold : .regular, design: .monospaced))
                                .padding(.horizontal, 6).padding(.vertical, 2.5)
                                .background(state.rangeDays == span ? palette.accentSoft : .clear, in: RoundedRectangle(cornerRadius: 4))
                                .foregroundStyle(state.rangeDays == span ? palette.accent : palette.muted)
                        }
                        .buttonStyle(.plain)
                    }
                }
                .padding(2)
                .background(palette.panel2, in: RoundedRectangle(cornerRadius: 6))
            }

            if overview.days.isEmpty {
                Text("No daily activity recorded yet.").font(.system(size: 12)).foregroundStyle(palette.muted)
            } else {
                HStack(alignment: .bottom, spacing: series.count > 45 ? 2 : 4) {
                    ForEach(series, id: \.day.day) { entry in
                        let d = entry.day
                        let selected = state.day == d.day
                        VStack(spacing: 0) {
                            Spacer(minLength: 0)
                            if d.seconds > 0 {
                                let barHeight = max(4, CGFloat(d.seconds / peak) * 108)
                                let totalParts = max(0.001, d.model + d.tools + d.subagents + d.waiting)
                                VStack(spacing: 0) {
                                    if d.subagents > 0 {
                                        Rectangle().fill(palette.warn).frame(height: barHeight * CGFloat(d.subagents / totalParts))
                                    }
                                    if d.tools > 0 {
                                        Rectangle().fill(palette.tool).frame(height: barHeight * CGFloat(d.tools / totalParts))
                                    }
                                    Rectangle().fill(palette.accent).frame(height: max(1, barHeight * CGFloat((d.model + d.waiting) / totalParts)))
                                }
                                .clipShape(RoundedRectangle(cornerRadius: 2.5))
                                .overlay {
                                    if selected {
                                        RoundedRectangle(cornerRadius: 2.5).strokeBorder(palette.ink, lineWidth: 1.2)
                                    }
                                }
                            } else {
                                RoundedRectangle(cornerRadius: 1.5)
                                    .fill(selected ? palette.ink : palette.panel2)
                                    .frame(height: 3)
                            }
                        }
                        .frame(maxWidth: .infinity, minHeight: 112, maxHeight: 112, alignment: .bottom)
                        .contentShape(Rectangle())
                        .onTapGesture { state.day = selected ? nil : d.day }
                        .help(barTooltip(entry.date, day: d))
                    }
                }
                HStack {
                    if let first = series.first?.date {
                        Text(first.formatted(.dateTime.month(.abbreviated).day())).font(.system(size: 10, design: .monospaced)).foregroundStyle(palette.muted)
                    }
                    Spacer()
                    HStack(spacing: 10) {
                        legendDot("model", palette.accent)
                        legendDot("tools", palette.tool)
                        legendDot("subagents", palette.warn)
                        legendDot("quiet", palette.panel2)
                    }
                    Spacer()
                    if let last = series.last?.date {
                        Text(last.formatted(.dateTime.month(.abbreviated).day())).font(.system(size: 10, design: .monospaced)).foregroundStyle(palette.muted)
                    }
                }
            }
        }
    }

    private func barTooltip(_ date: Date, day: Overview.Day) -> String {
        let label = date.formatted(.dateTime.weekday(.abbreviated).month(.abbreviated).day())
        guard day.seconds > 0 || day.actions > 0 else { return "\(label) · quiet day (0s active)" }
        return "\(label) · \(SessionModel.duration(day.seconds)) active (model \(SessionModel.duration(day.model)), tools \(SessionModel.duration(day.tools))) · \(day.actions) actions · \(StatsPage.count(day.sessions.count, "session"))"
    }

    private func legendDot(_ label: String, _ color: Color) -> some View {
        HStack(spacing: 4) {
            RoundedRectangle(cornerRadius: 1.5).fill(color).frame(width: 7, height: 7)
            Text(label).font(.system(size: 10)).foregroundStyle(palette.muted)
        }
    }
}

/// 7x24 weekday-by-hour activity heatmap in `overview.timezone`, mapping when you are active and when you are offline.
private struct ActivityRhythmBoard: View {
    @Environment(\.palette) private var palette
    var overview: Overview
    var state: StatsState

    private let dayNames = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"]

    var body: some View {
        let cells = Dictionary(overview.hours.map { ("\($0.weekday)-\($0.hour)", $0) }, uniquingKeysWith: { a, _ in a })
        let hasTime = overview.hours.contains { $0.seconds > 0 }
        let useTime = state.metric == .time && hasTime
        let mostTime = max(1.0, overview.hours.map(\.seconds).max() ?? 1.0)
        let mostActions = max(1, overview.hours.map(\.actions).max() ?? 1)
        let peakSummary = StatsContent.peakCadenceSummary(hours: overview.hours, useTime: useTime)

        VStack(alignment: .leading, spacing: 8) {
            HStack {
                Text(peakSummary ?? "Local hours (\(overview.timezone))")
                    .font(.system(size: 11.5)).foregroundStyle(palette.muted)
                Spacer()
                Text(overview.timezone)
                    .font(.system(size: 10.5, design: .monospaced)).foregroundStyle(palette.muted)
            }

            VStack(spacing: 3) {
                HStack(spacing: 2) {
                    Text("").frame(width: 28)
                    ForEach(0..<24, id: \.self) { hr in
                        Text(hr % 6 == 0 ? StatsContent.hourLabel(hr) : "")
                            .font(.system(size: 9, design: .monospaced))
                            .foregroundStyle(palette.muted)
                            .lineLimit(1)
                            .fixedSize()
                            .frame(maxWidth: .infinity, alignment: .leading)
                    }
                }
                ForEach(0..<7, id: \.self) { wd in
                    HStack(spacing: 2) {
                        Text(dayNames[wd])
                            .font(.system(size: 9.5))
                            .foregroundStyle(palette.muted)
                            .frame(width: 28, alignment: .leading)
                        ForEach(0..<24, id: \.self) { hr in
                            let cell = cells["\(wd)-\(hr)"]
                            let ratio: Double? = cell.flatMap { c in
                                let v = useTime ? c.seconds / mostTime : Double(c.actions) / Double(mostActions)
                                return (c.actions > 0 || c.seconds > 0) ? min(1, max(0, v)) : nil
                            }
                            RoundedRectangle(cornerRadius: 2.5)
                                .fill(ratio.map { palette.accent.opacity(0.20 + 0.80 * $0) } ?? palette.panel2)
                                .frame(maxWidth: .infinity).frame(height: 13)
                                .help(slotTooltip(weekday: wd, hour: hr, cell: cell))
                        }
                    }
                }
            }
        }
    }

    private func slotTooltip(weekday: Int, hour: Int, cell: Overview.WeekdayHour?) -> String {
        let slot = "\(dayNames[weekday]) \(StatsContent.hourLabel(hour))–\(StatsContent.hourLabel((hour + 1) % 24))"
        guard let cell, cell.actions > 0 || cell.seconds > 0 else { return "\(slot) · offline" }
        let active = cell.seconds > 0 ? "\(SessionModel.duration(cell.seconds)) active · " : ""
        return "\(slot) · \(active)\(cell.actions) actions · \(StatsPage.count(cell.sessions, "session"))"
    }
}

/// Every session of the boards, one row each; a click on a heading sorts by it.
private struct SessionTable: View {
    @Environment(AppStore.self) private var store
    @Environment(\.palette) private var palette
    var rows: [SessionSummary]
    /// The engine's sums for the sessions on show: the last row.
    var totals: Overview
    var state: StatsState
    @State private var all = false

    private static let first = 200

    private func width(_ column: StatsColumn) -> CGFloat? {
        switch column {
        case .session: nil
        case .project: 150
        case .lastActive: 104
        case .output, .cost: 74
        default: 58
        }
    }

    var body: some View {
        VStack(spacing: 0) {
            HStack(spacing: 8) {
                ForEach(StatsColumn.allCases) { column in
                    Button {
                        if state.sort == column { state.ascending.toggle() } else { (state.sort, state.ascending) = (column, !column.numeric) }
                    } label: {
                        Text(column.title.uppercased() + (state.sort == column ? (state.ascending ? " ▴" : " ▾") : ""))
                            .font(.caps).tracking(0.7).foregroundStyle(state.sort == column ? palette.ink : palette.muted).lineLimit(1)
                            .frame(maxWidth: width(column) == nil ? .infinity : nil, alignment: column.numeric ? .trailing : .leading)
                            .frame(width: width(column), alignment: column.numeric ? .trailing : .leading)
                            .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .help("Sort by \(column.title.lowercased())")
                }
                Text("SHAPE").font(.caps).tracking(0.7).foregroundStyle(palette.muted).frame(width: 80, alignment: .leading)
            }
            .padding(.horizontal, 8).padding(.bottom, 6)
            Rectangle().fill(palette.line2).frame(height: 1)
            ForEach(Array((all ? rows : Array(rows.prefix(Self.first))).enumerated()), id: \.element.id) { index, row in
                HStack(spacing: 8) {
                    HStack(spacing: 6) {
                        Text(row.title.isEmpty ? Format.shortID(row.id) : row.title).lineLimit(1)
                        HarnessBadge(harness: row.harness, compact: true)
                        if store.isLive(row.id) { Circle().fill(palette.ok).frame(width: 6, height: 6) }
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                    Text(Format.projectName(cwd: row.cwd, slug: row.project)).foregroundStyle(palette.ink2).lineLimit(1).frame(width: width(.project), alignment: .leading)
                    number(Format.ago(row.lastAt), .lastActive)
                    number("\(row.turns)", .turns)
                    number("\(row.requests)", .actions)
                    number("\(row.toolCalls)", .calls)
                    number(row.toolErrors > 0 ? "\(row.toolErrors)" : "", .failed)
                    number(row.subagents > 0 ? "\(row.subagents)" : "", .subagents)
                    number(Format.tokens(row.usage.outputTokens), .output)
                    number(row.requests > 0 ? "\(Int((row.cacheHitRatio * 100).rounded()))%" : "", .cache)
                    number(StatsContent.effectiveCost(row).map { Format.money($0) } ?? "", .cost)
                    Sparkline(values: row.shape ?? []).frame(width: 80, height: 14)
                }
                .font(.system(size: 12.5))
                .padding(.horizontal, 8).padding(.vertical, 6)
                .background(index.isMultiple(of: 2) ? palette.panel2.opacity(0.35) : .clear)
            }
            if !all, rows.count > Self.first {
                Button("Show the other \(rows.count - Self.first) sessions") { all = true }.buttonStyle(.plain).foregroundStyle(palette.accent).padding(.top, 8)
            }
            // The totals are the overview's, so they hold for every session even while only the first rows are listed.
            let t = totals.totals
            Rectangle().fill(palette.line2).frame(height: 1).padding(.top, 2)
            HStack(spacing: 8) {
                Text("Total · \(StatsPage.count(totals.sessions, "session"))").frame(maxWidth: .infinity, alignment: .leading)
                Text("").frame(width: width(.project))
                number("", .lastActive)
                number("\(t.turns)", .turns)
                number("\(t.actions)", .actions)
                number("\(t.toolCalls)", .calls)
                number("\(t.toolErrors)", .failed)
                number("\(t.subagents)", .subagents)
                number(Format.tokens(t.outputTokens), .output)
                number(t.actions > 0 ? "\(Int((totals.cacheHitRatio * 100).rounded()))%" : "", .cache)
                number((t.pricedSessions ?? 0) > 0 ? Format.money(t.costUsd) : (t.sessionsWithCost > 0 ? Format.money(t.cost) : ""), .cost)
                Text("").frame(width: 80)
            }
            .font(.system(size: 12.5, weight: .semibold))
            .padding(.horizontal, 8).padding(.vertical, 7)
            .help(StatsPage.costHelp(t, totalSessions: totals.sessions))
            .accessibilityElement(children: .combine)
        }
    }

    private func number(_ text: String, _ column: StatsColumn) -> some View {
        Text(text).monospacedDigit().lineLimit(1).frame(width: width(column), alignment: .trailing)
    }
}
