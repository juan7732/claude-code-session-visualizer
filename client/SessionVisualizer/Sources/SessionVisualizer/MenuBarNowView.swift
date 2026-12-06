import AppKit
import SkitKit
import SwiftUI

/// Pure formatting and filtering for the macOS menu bar cache timer (#16).
nonisolated enum MenuBarNowContent {
    struct LabelState: Equatable, Sendable {
        var symbol: String
        var text: String?
        var urgent: Bool
    }

    /// Finds the session whose warm prompt cache expires soonest after `now`.
    static func soonestWarmCache(in sessions: [NowReport.Session], now: Date) -> (session: NowReport.Session, expires: Date, secondsLeft: TimeInterval)? {
        var best: (session: NowReport.Session, expires: Date, secondsLeft: TimeInterval)?
        for session in sessions {
            guard let cache = session.cache, cache.ttlSeconds > 0, let expires = cache.expiresAt else { continue }
            let left = expires.timeIntervalSince(now)
            guard left > 0 else { continue }
            if let current = best {
                if expires < current.expires || (expires == current.expires && session.id < current.session.id) {
                    best = (session, expires, left)
                }
            } else {
                best = (session, expires, left)
            }
        }
        return best
    }

    /// Compact countdown for the menu bar (e.g. `45s`, `4m`, `48m`).
    static func shortCountdown(_ seconds: TimeInterval) -> String {
        if seconds < 60 { return "\(max(1, Int(seconds.rounded(.up))))s" }
        let minutes = Int(seconds / 60)
        if minutes <= 60 { return "\(minutes)m" }
        return "\(minutes / 60)h"
    }

    /// What the menu bar item shows: soonest-expiring warm cache countdown, else active session count, else idle bolt.
    static func label(report: NowReport?, liveCount: Int, now: Date, lead: Int) -> LabelState {
        if let report, let soonest = soonestWarmCache(in: report.sessions, now: now) {
            let urgent = soonest.session.cache?.implicit != true && soonest.secondsLeft <= Double(lead) * 60
            return LabelState(symbol: urgent ? "flame.fill" : "flame", text: shortCountdown(soonest.secondsLeft), urgent: urgent)
        }
        let active = report?.sessions.filter(\.running).count ?? liveCount
        if active > 0 {
            return LabelState(symbol: "bolt.fill", text: "\(active)", urgent: false)
        }
        return LabelState(symbol: "bolt", text: nil, urgent: false)
    }

    /// Sessions shown in the menu bar popover: running sessions and closed ones whose cache is still warm.
    static func listed(_ sessions: [NowReport.Session], now: Date) -> [NowReport.Session] {
        NowContent.ordered(sessions.filter { $0.running || KeepWarm.canKeepWarm($0, now: now) })
    }
}

/// Compact menu bar status label: icon + live countdown of the soonest-expiring warm cache, or active session count.
///
/// IMPORTANT: Never place `SwiftUI.TimelineView` (or continuous animations) inside a `MenuBarExtra` `label:`.
/// On macOS, `MenuBarExtraHost`'s `ViewGraphDelegate.requestUpdate(after:)` ignores the future delay and
/// synchronously enqueues `MenuBarExtraController.updateButton(_:)` into the active `UpdateGroup`, causing an
/// infinite main-thread loop inside `applicationDidFinishLaunching`. `AppStore.menuBarLabel` drives updates safely.
struct MenuBarNowLabel: View {
    var store: AppStore

    var body: some View {
        let state = store.menuBarLabel
        HStack(spacing: 3) {
            Image(systemName: state.symbol)
            if let text = state.text {
                Text(text).monospacedDigit()
            }
        }
    }
}

/// `.menuBarExtraStyle(.window)` popover listing active and warm-cache sessions.
struct MenuBarNowView: View {
    @Environment(AppStore.self) private var store
    @Environment(\.palette) private var palette
    @Environment(\.openWindow) private var openWindow
    @Environment(\.dismiss) private var dismiss
    @Environment(\.appearsActive) private var appearsActive
    @State private var clock = Date()

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            header
            switch store.now {
            case .loaded(let report):
                let sessions = MenuBarNowContent.listed(report.sessions, now: clock)
                if sessions.isEmpty {
                    Text("No active sessions or warm prompt caches right now.")
                        .font(.system(size: 12.5))
                        .foregroundStyle(palette.muted)
                        .padding(.vertical, 10)
                } else {
                    ScrollView {
                        VStack(alignment: .leading, spacing: 10) {
                            ForEach(sessions) { session in
                                MenuBarSessionRow(session: session, now: clock) {
                                    openSessionInMainWindow(session.id)
                                }
                            }
                        }
                    }
                    .frame(maxHeight: 420)
                }
            case .failed(let why):
                Text(why).font(.system(size: 12)).foregroundStyle(palette.err)
            case .loading, nil:
                HStack(spacing: 8) {
                    ProgressView().controlSize(.small)
                    Text("Checking active sessions…").font(.system(size: 12)).foregroundStyle(palette.muted)
                }
                .padding(.vertical, 8)
            }
            Divider()
            footer
        }
        .padding(14)
        .frame(width: 390, alignment: .topLeading)
        .background(palette.bg)
        .task(id: appearsActive) {
            clock = Date()
            if store.engine != .ready { await store.connect() }
            if store.engine == .ready, appearsActive || store.now == nil { await store.loadNow() }
            guard appearsActive else { return }
            var ticks = 0
            while !Task.isCancelled {
                try? await Task.sleep(for: .seconds(1))
                guard !Task.isCancelled else { break }
                clock = Date()
                ticks += 1
                if ticks % 3 == 0 {
                    if store.engine != .ready { await store.connect() }
                    if store.engine == .ready { await store.loadNow() }
                }
            }
        }
    }

    private var header: some View {
        HStack(alignment: .firstTextBaseline, spacing: 8) {
            Text("Now").font(.display(18))
            if case .loaded(let report) = store.now {
                let active = report.sessions.filter(\.running).count
                Text(active > 0 ? "\(NowContent.count(active, "active session"))" : "Idle")
                    .font(.system(size: 12))
                    .foregroundStyle(palette.muted)
            }
            Spacer()
            Button {
                Task { await store.loadNow() }
            } label: {
                Image(systemName: "arrow.clockwise").font(.system(size: 11.5))
            }
            .buttonStyle(.plain)
            .foregroundStyle(palette.muted)
            .help("Refresh Now")
        }
    }

    private var footer: some View {
        HStack {
            Button {
                openMainWindowOnNow()
            } label: {
                Label("Open SessionVisualizer on Now", systemImage: "macwindow")
            }
            .buttonStyle(.plain)
            .font(.system(size: 12, weight: .semibold))
            .foregroundStyle(palette.accent)
            Spacer()
        }
    }

    private func openMainWindowOnNow() {
        dismiss()
        if !store.showNowInExistingWindow() {
            store.pendingMainPage = .now
            openWindow(id: "main")
        }
        NSApp.activate()
        for candidate in NSApp.windows where candidate.canBecomeMain && candidate.isVisible {
            candidate.makeKeyAndOrderFront(nil)
            break
        }
    }

    private func openSessionInMainWindow(_ id: String) {
        dismiss()
        if !store.openSessionInExistingWindow(id) {
            store.pendingMainPage = .session(id)
            openWindow(id: "main")
        }
        NSApp.activate()
        for candidate in NSApp.windows where candidate.canBecomeMain && candidate.isVisible {
            candidate.makeKeyAndOrderFront(nil)
            break
        }
    }
}

private struct MenuBarSessionRow: View {
    @Environment(AppStore.self) private var store
    @Environment(\.palette) private var palette
    @Environment(\.dismiss) private var dismiss
    var session: NowReport.Session
    var now: Date
    var openDetails: () -> Void
    @State private var keepingWarm = false

    var body: some View {
        let edge = stateColor
        let activity = NowContent.activity(session)
        let tint = activity.map(activityColor) ?? edge
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 6) {
                if let activity {
                    Image(systemName: NowContent.symbol(activity))
                        .font(.system(size: 10.5, weight: .semibold))
                        .foregroundStyle(tint)
                } else {
                    Circle().fill(tint).frame(width: 7, height: 7)
                }
                Text(NowContent.headline(session))
                    .font(.system(size: 11.5, weight: .semibold))
                    .foregroundStyle(tint)
                    .lineLimit(1)
                Text(NowContent.elapsed(from: session.since, to: now) + (session.state == .closed ? " ago" : ""))
                    .font(.system(size: 11))
                    .monospacedDigit()
                    .foregroundStyle(palette.muted)
                Spacer(minLength: 4)
                Text(NowContent.place(session))
                    .font(.system(size: 11))
                    .foregroundStyle(palette.muted)
                    .lineLimit(1)
                    .truncationMode(.head)
                if session.remote == true, let orig = session.originHost, !orig.isEmpty {
                    Text(orig)
                        .font(.system(size: 10, weight: .semibold, design: .monospaced))
                        .foregroundStyle(palette.ink2)
                        .padding(.horizontal, 5).padding(.vertical, 1.5)
                        .background(palette.panel2, in: RoundedRectangle(cornerRadius: 4, style: .continuous))
                }
                HarnessBadge(harness: session.harness, compact: true)
            }

            Button(action: openDetails) {
                Text(NowContent.title(session))
                    .font(.system(size: 13, weight: .semibold))
                    .foregroundStyle(palette.ink)
                    .lineLimit(1)
                    .frame(maxWidth: .infinity, alignment: .leading)
            }
            .buttonStyle(.plain)
            .help("Open this session in SessionVisualizer")

            if let cache = session.cache {
                cacheBar(cache)
            }

            HStack(spacing: 10) {
                if KeepWarm.canKeepWarm(session, now: now) {
                    let on = store.reminders.isOn(session.id)
                    Button {
                        store.reminders.toggle(session, now: now)
                    } label: {
                        Image(systemName: on ? "bell.fill" : "bell")
                    }
                    .buttonStyle(.plain)
                    .font(.system(size: 11.5))
                    .foregroundStyle(on ? palette.accent : palette.muted)
                    .help(NowContent.reminderHelp(on: on, lead: CacheReminders.lead, available: CacheReminders.available, denied: store.reminders.denied))

                    Button {
                        withAnimation(.easeOut(duration: 0.14)) { keepingWarm.toggle() }
                    } label: {
                        Label("Keep Warm…", systemImage: "flame")
                    }
                    .buttonStyle(.plain)
                    .font(.system(size: 11.5, weight: keepingWarm ? .semibold : .regular))
                    .foregroundStyle(keepingWarm ? palette.accent : palette.ink2)
                }
                Spacer()
                if let host = session.host {
                    Button {
                        dismiss()
                        HostOpener.open(host)
                    } label: {
                        Label(HostContent.title(host), systemImage: "arrow.up.forward.app")
                    }
                    .buttonStyle(.plain)
                    .font(.system(size: 11.5, weight: .semibold))
                    .foregroundStyle(palette.accent)
                    .help(HostContent.help(host))
                }
            }

            if keepingWarm && KeepWarm.canKeepWarm(session, now: now) {
                KeepWarmComposer(session: session, compact: true) {
                    withAnimation(.easeOut(duration: 0.14)) { keepingWarm = false }
                }
            }
        }
        .padding(.horizontal, 12).padding(.vertical, 10)
        .frame(maxWidth: .infinity, alignment: .topLeading)
        .background {
            RoundedRectangle(cornerRadius: 11, style: .continuous).fill(palette.panel)
        }
        .overlay(alignment: .leading) {
            UnevenRoundedRectangle(topLeadingRadius: 11, bottomLeadingRadius: 11, style: .continuous)
                .fill(edge.opacity(session.state == .closed ? 0.35 : 1))
                .frame(width: 3.5)
        }
    }

    private func cacheBar(_ cache: NowReport.Cache) -> some View {
        let state = NowContent.cache(cache, now: now, lead: CacheReminders.lead)
        let tint: Color = switch state.level {
        case .warm: palette.ok
        case .soon: palette.warn
        case .cold, .unknown: palette.muted2
        }
        return VStack(alignment: .leading, spacing: 4) {
            GeometryReader { geo in
                ZStack(alignment: .leading) {
                    Capsule().fill(palette.line2)
                    Capsule().fill(tint).frame(width: max(0, geo.size.width * state.fraction))
                }
            }
            .frame(height: 3.5)
            HStack(spacing: 5) {
                Image(systemName: state.level == .cold ? "snowflake" : "flame")
                    .font(.system(size: 9.5))
                    .foregroundStyle(tint)
                Text(state.text)
                    .font(.system(size: 11))
                    .monospacedDigit()
                    .foregroundStyle(state.level == .soon ? palette.warn : palette.ink2)
                    .lineLimit(1)
                Spacer(minLength: 4)
                Text(Format.tokens(cache.contextTokens) + " ctx")
                    .font(.system(size: 10.5))
                    .foregroundStyle(palette.muted)
                    .lineLimit(1)
            }
        }
    }

    private var stateColor: Color {
        switch session.state {
        case .model, .background: palette.accent
        case .tool: session.maybeWaitingForPermission == true ? palette.warn : palette.accent
        case .blocked: palette.err
        case .you: palette.warn
        case .closed, .unknown: palette.muted
        }
    }

    private func activityColor(_ activity: NowContent.Activity) -> Color {
        switch activity {
        case .thinking, .skill: palette.accent
        case .command, .other: palette.tool
        case .reading, .searching: Color(hex: 0x1F9BB3)
        case .editing: Color(hex: 0x3F7FE0)
        case .web, .connector: palette.plug
        case .subagent: Color(hex: 0x8E5BD9)
        case .permission: palette.warn
        }
    }
}
