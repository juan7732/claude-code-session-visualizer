import AppKit
import Foundation
import Observation
import SkitKit
import UserNotifications

/// Reminders before a session's prompt cache expires: when default reminders are
/// on (Settings › General › Now), every session with a live warm cache is armed
/// unless muted on its card; when default reminders are off, each card opts in.
///
/// The engine says when a cache expires; this keeps one pending notification per
/// armed session in step with that moment, which moves every time the session
/// makes a request, and bounces the Dock icon with a beep when a cache enters
/// its lead window so Focus or ad-hoc signing cannot silence it.
@Observable
final class CacheReminders {
    /// Sessions currently armed for a reminder.
    private(set) var sessions: Set<String>
    /// Sessions muted on their card while default reminders are on.
    private(set) var muted: Set<String>
    /// Sessions explicitly opted in while default reminders are off.
    private var optedIn: Set<String>
    /// What is scheduled now: the moment each session's reminder fires.
    private(set) var scheduled: [String: Date] = [:]
    /// The system said no to notifications; the bell and Dock bounce still work.
    private(set) var denied = false
    /// Sessions already told about, by the expiry they were told of.
    private(set) var told: [String: Date] = [:]

    @ObservationIgnored private let defaults: UserDefaults
    @ObservationIgnored private let keepsNothing: Bool
    @ObservationIgnored private let attention: @MainActor (NowReport.Session, Date) -> Void

    /// A notification needs an application bundle: run from the build
    /// directory there is none, and asking the system then is fatal.
    nonisolated static let available = Bundle.main.bundleURL.pathExtension == "app" && Bundle.main.bundleIdentifier != nil

    init(
        defaults: UserDefaults = .standard,
        keepsNothing: Bool = Snapshot.keepsNothing,
        attention: (@MainActor (NowReport.Session, Date) -> Void)? = nil
    ) {
        self.defaults = defaults
        self.keepsNothing = keepsNothing
        self.attention = attention ?? Self.defaultAttention
        let savedOptedIn = keepsNothing ? [] : Set(defaults.stringArray(forKey: SettingsKey.nowReminders) ?? [])
        let savedMuted = keepsNothing ? [] : Set(defaults.stringArray(forKey: SettingsKey.nowRemindersMuted) ?? [])
        self.optedIn = savedOptedIn
        self.muted = savedMuted
        self.sessions = Self.remindByDefault(in: defaults) ? [] : savedOptedIn
    }

    /// Whether warm prompt caches arm a reminder automatically unless muted.
    static func remindByDefault(in defaults: UserDefaults = .standard) -> Bool {
        defaults.object(forKey: SettingsKey.nowRemindByDefault) as? Bool ?? true
    }

    var remindByDefault: Bool { Self.remindByDefault(in: defaults) }

    /// Minutes before the end at which to tell.
    static var lead: Int { lead(in: .standard) }

    static func lead(in defaults: UserDefaults) -> Int {
        let minutes = defaults.integer(forKey: SettingsKey.nowReminderMinutes)
        return minutes > 0 ? minutes : 5
    }

    var leadMinutes: Int { Self.lead(in: defaults) }

    /// True when the session has a live warm cache (`secondsLeft > 0`, not `.gone`).
    static func isWarm(_ session: NowReport.Session, lead: Int = 5, now: Date) -> Bool {
        guard let cache = session.cache, cache.secondsLeft > 0, let expires = cache.expiresAt else { return false }
        return plan(expires: expires, lead: lead, now: now).state != .gone
    }

    func isOn(_ id: String) -> Bool { sessions.contains(id) }

    func isMuted(_ id: String) -> Bool { muted.contains(id) }

    /// Requests system notification permission when running from an app bundle.
    func requestAuthorization() {
        guard Self.available, !keepsNothing else { return }
        UNUserNotificationCenter.current().requestAuthorization(options: [.alert, .sound]) { granted, _ in
            Task { @MainActor in self.denied = !granted }
        }
    }

    func toggle(_ session: NowReport.Session, now: Date = Date()) {
        if sessions.contains(session.id) {
            sessions.remove(session.id)
            optedIn.remove(session.id)
            if remindByDefault { muted.insert(session.id) }
            cancel(session.id)
        } else {
            muted.remove(session.id)
            if !remindByDefault || session.cache?.implicit == true { optedIn.insert(session.id) }
            sessions.insert(session.id)
            requestAuthorization()
            schedule(session, now: now)
        }
        save()
    }

    /// Brings the pending notifications in step with what the engine just said.
    func sync(_ report: NowReport, now: Date = Date()) {
        let listed = Set(report.sessions.map(\.id))
        var dirty = false
        // A session that left the window is done with: its cache is long gone.
        for id in sessions.subtracting(listed) {
            sessions.remove(id)
            cancel(id)
        }
        for id in optedIn.subtracting(listed) {
            optedIn.remove(id)
            dirty = true
        }
        for id in muted.subtracting(listed) {
            muted.remove(id)
            dirty = true
        }
        let autoArm = remindByDefault
        let lead = leadMinutes
        for session in report.sessions {
            let warm = Self.isWarm(session, lead: lead, now: now)
            let isImplicit = session.cache?.implicit == true
            let isRemote = session.remote == true
            // DECISION: Gemini's implicit server-side cache carries zero write
            // surcharge and has a soft ~1h window rather than a hard cliff, and
            // remote Macs already arm their own local reminders, so default
            // reminders do not auto-bounce the Dock for either unless opted in.
            let shouldArm = (isImplicit || isRemote)
                ? (warm && optedIn.contains(session.id))
                : (autoArm ? (warm && !muted.contains(session.id)) : optedIn.contains(session.id))
            if shouldArm {
                sessions.insert(session.id)
                schedule(session, now: now)
            } else if sessions.remove(session.id) != nil || scheduled[session.id] != nil || told[session.id] != nil {
                cancel(session.id)
            }
        }
        if dirty { save() }
    }

    /// When the reminder for a cache that ends at `expires` is due, and whether that is still ahead.
    nonisolated static func plan(expires: Date, lead minutes: Int, now: Date) -> (fire: Date, state: Plan) {
        let fire = expires.addingTimeInterval(-Double(minutes) * 60)
        if expires <= now { return (fire, .gone) }
        return (fire, fire > now ? .ahead : .due)
    }

    enum Plan: Equatable { case ahead, due, gone }

    private func schedule(_ session: NowReport.Session, now: Date) {
        guard let expires = session.cache?.expiresAt else { return cancel(session.id) }
        let lead = leadMinutes
        let plan = Self.plan(expires: expires, lead: lead, now: now)
        switch plan.state {
        case .gone:
            sessions.remove(session.id)
            cancel(session.id)
        case .due:
            // Already inside the last minutes: tell once for this end.
            guard told[session.id] != expires else { return }
            told[session.id] = expires
            scheduled[session.id] = nil
            post(session, expires: expires, lead: lead, after: nil)
            if !keepsNothing { attention(session, expires) }
        case .ahead:
            guard scheduled[session.id] != plan.fire else { return }
            scheduled[session.id] = plan.fire
            told[session.id] = nil
            post(session, expires: expires, lead: lead, after: plan.fire.timeIntervalSince(now))
        }
    }

    private func cancel(_ id: String) {
        scheduled[id] = nil
        told[id] = nil
        guard Self.available, !keepsNothing else { return }
        UNUserNotificationCenter.current().removePendingNotificationRequests(withIdentifiers: [Self.identifier(id)])
    }

    nonisolated static func identifier(_ id: String) -> String { "cache-" + id }

    /// Builds the notification payload with `.timeSensitive` interruption level.
    nonisolated static func notificationContent(_ session: NowReport.Session, expires: Date, lead: Int, early: Bool) -> UNMutableNotificationContent {
        let content = UNMutableNotificationContent()
        let text = words(session, expires: expires, lead: lead, early: early)
        content.title = text.title
        content.subtitle = text.subtitle
        content.body = text.body
        content.sound = .default
        content.interruptionLevel = .timeSensitive
        content.userInfo = ["session": session.id]
        return content
    }

    /// Bounces the Dock icon and plays the system alert sound when a warm cache enters its lead window.
    static func defaultAttention(_ session: NowReport.Session, _ expires: Date) {
        guard !Snapshot.keepsNothing else { return }
        if let app = NSApp {
            _ = app.requestUserAttention(.criticalRequest)
            NSSound.beep()
        }
    }

    /// One request per session: adding one with the same identifier replaces the one pending.
    private func post(_ session: NowReport.Session, expires: Date, lead: Int, after seconds: TimeInterval?) {
        guard Self.available, !keepsNothing else { return }
        let content = Self.notificationContent(session, expires: expires, lead: lead, early: seconds == nil)
        let trigger = seconds.map { UNTimeIntervalNotificationTrigger(timeInterval: max(1, $0), repeats: false) }
        UNUserNotificationCenter.current().add(UNNotificationRequest(identifier: Self.identifier(session.id), content: content, trigger: trigger))
    }

    /// What the notification says.
    nonisolated static func words(_ session: NowReport.Session, expires: Date, lead: Int, early: Bool) -> (title: String, subtitle: String, body: String) {
        let clock = expires.formatted(date: .omitted, time: .shortened)
        let title = early ? "Prompt cache expires at \(clock)" : "Prompt cache expires in \(lead) minutes"
        let name = session.title.flatMap { $0.isEmpty ? nil : $0 } ?? Format.shortID(session.id)
        var body = "After \(clock) its next prompt pays for the whole context again"
        if let tokens = session.cache?.contextTokens, tokens > 0 { body += " (\(Format.tokens(tokens)) tokens)" }
        return (title, name, body + ".")
    }

    private func save() {
        guard !keepsNothing else { return }
        defaults.set(optedIn.sorted(), forKey: SettingsKey.nowReminders)
        defaults.set(muted.sorted(), forKey: SettingsKey.nowRemindersMuted)
    }
}

/// Shows a reminder even while the app is in front, where the system would otherwise keep it quiet.
final class NotificationPresenter: NSObject, UNUserNotificationCenterDelegate {
    nonisolated func userNotificationCenter(_ center: UNUserNotificationCenter, willPresent notification: UNNotification) async -> UNNotificationPresentationOptions {
        [.banner, .sound, .list]
    }
}
