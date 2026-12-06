import AppKit
import Foundation
import SkitKit
import SkitTestSupport
import Testing
import UserNotifications
@testable import SessionVisualizer

/// The Now page: what a card says, in what order the cards stand, when a reminder is due,
/// and how the app learns that an open session has moved on.
@Suite struct NowTests {
    private static func report(_ json: String) throws -> NowReport { try JSONDecoder.skit().decode(NowReport.self, from: Data(json.utf8)) }

    /// One session of each state, at 12:00:00.
    private static let all = #"""
    {"at":"2026-11-10T12:00:00Z","window_minutes":60,"running_outside_window":2,"sessions":[
     {"id":"tool","project":"-Users-me-work","cwd":"/Users/me/work","title":"Fixing the build","running":true,"name":"work-3","entrypoint":"claude-vscode","pid":30,"process_status":"busy",
      "state":"tool","since":"2026-11-10T11:59:48Z","tools":[{"id":"t1","name":"Bash","summary":"Run the tests","since":"2026-11-10T11:59:48Z"}],"last_prompt":"Fix the build","last_at":"2026-11-10T11:59:48Z",
      "cache":{"read_tokens":900,"written_tokens":90,"uncached_tokens":10,"hit_ratio":0.9,"context_tokens":412000,"ttl_seconds":3600,"last_request_at":"2026-11-10T11:59:40Z","expires_at":"2026-11-10T12:59:40Z","seconds_left":3580}},
     {"id":"model","project":"-Users-me-work","running":true,"pid":10,"entrypoint":"cli","state":"model","since":"2026-11-10T11:59:20Z","last_at":"2026-11-10T11:59:20Z"},
     {"id":"you","project":"-Users-me-other","cwd":"/Users/me/other","title":"Notes","running":true,"pid":20,"state":"you","since":"2026-11-10T11:55:52Z","said":"See [the plan](docs/plan.md) and `make test`.","last_at":"2026-11-10T11:55:52Z",
      "cache":{"read_tokens":1,"written_tokens":1,"uncached_tokens":1,"hit_ratio":0.5,"context_tokens":3000,"ttl_seconds":300,"last_request_at":"2026-11-10T11:55:50Z","expires_at":"2026-11-10T12:00:50Z","seconds_left":50}},
     {"id":"blocked","project":"-Users-me-work","running":true,"pid":40,"state":"blocked","since":"2026-11-10T11:59:00Z","waiting_for":"approve Bash","tools":[{"id":"t2","name":"Bash","since":"2026-11-10T11:58:59Z"}],"last_at":"2026-11-10T11:58:59Z"},
     {"id":"background","project":"-Users-me-work","running":true,"pid":50,"state":"background","since":"2026-11-10T11:57:00Z","subagents_running":2,"said":"Two reviewers are at it.","last_at":"2026-11-10T11:57:00Z"},
     {"id":"closed-old","project":"-Users-me-work","running":false,"state":"closed","since":"2026-11-10T11:10:00Z","last_at":"2026-11-10T11:10:00Z",
      "cache":{"read_tokens":1,"written_tokens":1,"uncached_tokens":1,"hit_ratio":1,"context_tokens":513000,"ttl_seconds":300,"last_request_at":"2026-11-10T11:09:50Z","expires_at":"2026-11-10T11:14:50Z","seconds_left":0}},
     {"id":"closed-new","project":"-Users-me-work","running":false,"state":"closed","since":"2026-11-10T11:40:00Z","last_at":"2026-11-10T11:40:00Z"},
     {"id":"later","project":"-Users-me-work","running":true,"pid":60,"state":"compacting","since":"2026-11-10T11:59:00Z","last_at":"2026-11-10T11:59:00Z",
      "cache":{"read_tokens":0,"written_tokens":0,"uncached_tokens":5,"hit_ratio":0,"context_tokens":5,"ttl_seconds":0,"last_request_at":"2026-11-10T11:59:00Z","seconds_left":0}}]}
    """#

    @Test func whatACardSays() throws {
        let report = try Self.report(Self.all)
        func session(_ id: String) throws -> NowReport.Session { try #require(report.sessions.first { $0.id == id }) }
        let tool = try session("tool"), model = try session("model"), you = try session("you"), blocked = try session("blocked")
        let background = try session("background"), closed = try session("closed-new"), later = try session("later")
        #expect(NowContent.headline(tool) == "Running a command" && NowContent.detail(tool) == "Bash  Run the tests" && NowContent.activity(tool) == .command)
        #expect(NowContent.headline(model) == "Thinking" && NowContent.detail(model) == nil && NowContent.activity(model) == .thinking)
        #expect(NowContent.activity(you) == nil && NowContent.activity(blocked) == nil && NowContent.activity(closed) == nil)
        // What it last said, without Markdown's marks.
        #expect(NowContent.headline(you) == "Waiting for you" && NowContent.detail(you) == "See the plan and make test.")
        #expect(NowContent.headline(blocked) == "Needs you: approve Bash" && NowContent.detail(blocked) == "Bash")
        #expect(NowContent.headline(background) == "Waiting for 2 subagents" && NowContent.detail(background) == "Two reviewers are at it.")
        #expect(NowContent.headline(closed) == "Closed" && NowContent.detail(closed) == "Nothing has been asked in it yet.")
        // A state from a newer engine is shown, not refused.
        #expect(later.state == .unknown && NowContent.headline(later) == "At work")
        // The kind of work changes the words, the icon and the hue.
        var doing = tool
        for (name, words, kind) in [("Read", "Reading a file", NowContent.Activity.reading), ("Grep", "Searching the files", .searching), ("Edit", "Editing a file", .editing),
                                    ("Write", "Writing a file", .editing), ("Agent", "A subagent is running", .subagent), ("WebSearch", "Searching the web", .web),
                                    ("mcp__claude_ai_Google_Slides__update", "Using Google Slides", .connector), ("Skill", "Loading a skill", .skill), ("NewTool", "Running NewTool", .other)] {
            doing.tools[0].name = name
            #expect(NowContent.headline(doing) == words && NowContent.activity(doing) == kind, "\(name)")
        }
        // Several calls at once: one kind is that kind, a mix is a number.
        doing.tools[0].name = "Read"
        doing.tools.append(doing.tools[0])
        #expect(NowContent.headline(doing) == "Reading a file (2 at once)")
        doing.tools[1].name = "Bash"
        #expect(NowContent.headline(doing) == "Running 2 tools" && NowContent.activity(doing) == .reading)
        // A file tool that has been out too long: a guess at a permission prompt, said as one, and counted as the person's move.
        var waiting = tool
        waiting.tools[0].name = "Edit"
        waiting.maybeWaitingForPermission = true
        #expect(NowContent.headline(waiting) == "Editing a file, or waiting for your permission" && NowContent.activity(waiting) == .permission)
        #expect(NowContent.symbol(.permission) == "hand.raised" && NowContent.symbol(.command) == "terminal")
        // While the model works, the call it has just had back.
        var after = model
        after.lastTool = tool.tools[0]
        #expect(NowContent.headline(after) == "Thinking it over" && NowContent.detail(after) == "after Bash  Run the tests")
        after.lastTool?.failed = true
        #expect(NowContent.detail(after) == "after Bash  Run the tests  (it failed)")
        #expect(NowContent.toolName("mcp__claude_ai_Google_Slides__update") == "Google Slides · update")

        #expect(NowContent.title(tool) == "Fixing the build" && NowContent.title(model) == "model" && NowContent.place(tool) == "work · VS Code" && NowContent.place(model).hasSuffix("terminal"))
        #expect(NowContent.place(closed) == Format.projectName(cwd: nil, slug: "-Users-me-work"))
        #expect(NowContent.stamp(report) == "8 sessions at work in the last hour: 1 needs you inside a turn, 1 waiting for you, 3 working, 2 closed. 2 more are open and quiet for longer.")
        #expect(NowContent.needsYou(.loaded(report)) == 2 && NowContent.needsYou(nil) == 0 && NowContent.needsYou(.loading) == 0)
        let empty = try Self.report(#"{"at":"2026-11-10T12:00:00Z","window_minutes":240,"running_outside_window":1,"sessions":[]}"#)
        #expect(NowContent.stamp(empty) == "Nothing was at work in the last 4 hours." && NowContent.nothing(empty).contains("1 session is open and quiet"))
        #expect(NowContent.span(1440) == "the last day" && NowContent.span(45) == "the last 45 minutes")
    }

    @Test func cardsKeepTheirPlaces() throws {
        // Running ones in the order their processes started, whatever moved last; then the closed ones, the latest first.
        let ordered = NowContent.ordered(try Self.report(Self.all).sessions).map(\.id)
        #expect(ordered == ["model", "you", "tool", "blocked", "background", "later", "closed-new", "closed-old"])
    }

    @Test func clocksAndTheCache() throws {
        let report = try Self.report(Self.all)
        let now = report.at
        #expect(NowContent.elapsed(from: now.addingTimeInterval(-12), to: now) == "12s")
        #expect(NowContent.elapsed(from: now.addingTimeInterval(-248), to: now) == "4m 08s")
        #expect(NowContent.elapsed(from: now.addingTimeInterval(-11280), to: now) == "3h 08m")
        #expect(NowContent.elapsed(from: now.addingTimeInterval(-190800), to: now) == "2d 5h")
        #expect(NowContent.elapsed(from: now.addingTimeInterval(5), to: now) == "0s")

        func cache(_ id: String) throws -> NowReport.Cache { try #require(report.sessions.first { $0.id == id }?.cache) }
        let toolCache = try cache("tool"), youCache = try cache("you"), oldCache = try cache("closed-old"), laterCache = try cache("later")
        let warm = NowContent.cache(toolCache, now: now, lead: 5)
        #expect(warm.level == .warm && warm.text == "Warm for 59m 40s" && warm.note == "90% from cache · 412k context" && abs(warm.fraction - 3580.0 / 3600) < 0.001)
        // Inside the last minutes; and the same cache a little later.
        let soon = NowContent.cache(youCache, now: now, lead: 5)
        #expect(soon.level == .soon && soon.text == "Warm for 50s" && abs(soon.fraction - 50.0 / 300) < 0.001)
        #expect(NowContent.cache(youCache, now: now.addingTimeInterval(60), lead: 5).level == .cold)
        let cold = NowContent.cache(oldCache, now: now, lead: 5)
        #expect(cold.level == .cold && cold.fraction == 0 && cold.text == "Cache expired 45m 10s ago" && cold.note == "the next prompt pays for 513k")
        let unknown = NowContent.cache(laterCache, now: now, lead: 5)
        #expect(unknown.level == .unknown && unknown.text == "Cache: lifetime not known")
        #expect(NowContent.cacheHelp(toolCache).contains("live an hour") && NowContent.cacheHelp(youCache).contains("five minutes") && NowContent.cacheHelp(laterCache).contains("not known"))
    }

    @Test func aReminderIsDueBeforeTheEnd() throws {
        let now = Date(timeIntervalSince1970: 1_800_000_000)
        let ahead = CacheReminders.plan(expires: now.addingTimeInterval(3600), lead: 5, now: now)
        #expect(ahead.state == .ahead && ahead.fire == now.addingTimeInterval(3300))
        #expect(CacheReminders.plan(expires: now.addingTimeInterval(200), lead: 5, now: now).state == .due)
        #expect(CacheReminders.plan(expires: now, lead: 5, now: now).state == .gone)
        #expect(CacheReminders.plan(expires: now.addingTimeInterval(601), lead: 10, now: now).state == .ahead)
        #expect(CacheReminders.identifier("abc") == "cache-abc")

        let all = try Self.report(Self.all)
        let session = try #require(all.sessions.first { $0.id == "tool" })
        let expires = try #require(session.cache?.expiresAt)
        let words = CacheReminders.words(session, expires: expires, lead: 5, early: false)
        #expect(words.title == "Prompt cache expires in 5 minutes" && words.subtitle == "Fixing the build" && words.body.contains("412k tokens"))
        #expect(CacheReminders.words(session, expires: now, lead: 5, early: true).title.hasPrefix("Prompt cache expires at "))
        #expect(NowContent.reminderHelp(on: false, lead: 5, available: true, denied: false).contains("5 minutes left"))
        #expect(NowContent.reminderHelp(on: true, lead: 5, available: false, denied: false).contains("installed app"))
        #expect(NowContent.reminderHelp(on: true, lead: 5, available: true, denied: true).contains("System Settings"))

        // The bell is kept per session, and a session that left the window takes its bell with it.
        // (No notification is asked of the system here: tests have no application bundle.)
        let suiteName = "sk-now-\(UUID().uuidString)"
        let defaults = try #require(UserDefaults(suiteName: suiteName))
        defer { defaults.removePersistentDomain(forName: suiteName) }
        let reminders = CacheReminders(defaults: defaults, keepsNothing: false, attention: { _, _ in })
        #expect(!CacheReminders.available && !reminders.isOn("tool"))
        reminders.toggle(session, now: all.at)
        #expect(reminders.isOn("tool") && reminders.scheduled["tool"] == expires.addingTimeInterval(-300))
        let none = try Self.report(#"{"at":"2026-11-10T13:30:00Z","window_minutes":60,"running_outside_window":0,"sessions":[]}"#)
        reminders.sync(none)
        #expect(!reminders.isOn("tool") && reminders.scheduled.isEmpty)
    }

    @Test func defaultRemindersAutoArmWarmCachesAndRespectPerCardMute() throws {
        let suiteName = "sk-auto-\(UUID().uuidString)"
        let defaults = try #require(UserDefaults(suiteName: suiteName))
        defer { defaults.removePersistentDomain(forName: suiteName) }

        #expect(CacheReminders.remindByDefault(in: defaults), "default reminders are on out of the box")
        let all = try Self.report(Self.all)
        let tool = try #require(all.sessions.first { $0.id == "tool" })
        let toolExpires = try #require(tool.cache?.expiresAt)

        var alerts: [String] = []
        let reminders = CacheReminders(defaults: defaults, keepsNothing: false) { session, _ in
            alerts.append(session.id)
        }
        reminders.sync(all, now: all.at)

        // Warm caches ("tool" ahead, "you" due) auto-arm; cold/unknown/missing caches do not.
        #expect(reminders.isOn("tool") && reminders.isOn("you"))
        #expect(!reminders.isOn("closed-old") && !reminders.isOn("later") && !reminders.isOn("model") && !reminders.isOn("closed-new"))
        #expect(reminders.scheduled["tool"] == toolExpires.addingTimeInterval(-300))
        #expect(alerts == ["you"], "session already inside its lead window alerts on first sync")

        // Clicking the bell on an auto-armed card mutes it and persists across polls and restarts.
        reminders.toggle(tool, now: all.at)
        #expect(!reminders.isOn("tool") && reminders.isMuted("tool") && reminders.scheduled["tool"] == nil)
        reminders.sync(all, now: all.at.addingTimeInterval(3))
        #expect(!reminders.isOn("tool") && reminders.isMuted("tool"))

        let reloaded = CacheReminders(defaults: defaults, keepsNothing: false, attention: { _, _ in })
        reloaded.sync(all, now: all.at.addingTimeInterval(6))
        #expect(!reloaded.isOn("tool") && reloaded.isMuted("tool") && reloaded.isOn("you"))

        // Clicking the bell again unmutes and re-arms the session.
        reminders.toggle(tool, now: all.at.addingTimeInterval(6))
        #expect(reminders.isOn("tool") && !reminders.isMuted("tool") && reminders.scheduled["tool"] == toolExpires.addingTimeInterval(-300))

        // Turning default reminders off in Settings disarms auto-armed sessions and switches the bell to opt-in.
        defaults.set(false, forKey: SettingsKey.nowRemindByDefault)
        reminders.sync(all, now: all.at.addingTimeInterval(9))
        #expect(!reminders.isOn("tool") && !reminders.isOn("you") && reminders.scheduled.isEmpty)
        reminders.toggle(tool, now: all.at.addingTimeInterval(9))
        #expect(reminders.isOn("tool"))
        reminders.toggle(tool, now: all.at.addingTimeInterval(10))
        #expect(!reminders.isOn("tool"))

        // Notification payload carries .timeSensitive interruption level.
        let content = CacheReminders.notificationContent(tool, expires: toolExpires, lead: 5, early: false)
        #expect(content.interruptionLevel == .timeSensitive && content.userInfo["session"] as? String == "tool")
    }

    @Test func dueAttentionFiresOncePerExpiryAndNeverInSnapshots() throws {
        let suiteName = "sk-due-\(UUID().uuidString)"
        let defaults = try #require(UserDefaults(suiteName: suiteName))
        defer { defaults.removePersistentDomain(forName: suiteName) }

        let all = try Self.report(Self.all)
        let base = all.at
        let firstExpiry = base.addingTimeInterval(600) // 10m out
        func makeReport(at: Date, expires: Date) throws -> NowReport {
            var r = all
            r.at = at
            var s = try #require(all.sessions.first { $0.id == "tool" })
            s.id = "s1"
            s.cache?.expiresAt = expires
            s.cache?.secondsLeft = max(0, Int(expires.timeIntervalSince(at)))
            r.sessions = [s]
            return r
        }

        var fired: [(String, Date)] = []
        let reminders = CacheReminders(defaults: defaults, keepsNothing: false) { session, expires in
            fired.append((session.id, expires))
        }

        // 10m left (lead 5m): ahead, scheduled, not alerted yet.
        reminders.sync(try makeReport(at: base, expires: firstExpiry), now: base)
        #expect(fired.isEmpty && reminders.scheduled["s1"] == firstExpiry.addingTimeInterval(-300))

        // 4m left: enters .due -> fires attention once.
        let dueAt = firstExpiry.addingTimeInterval(-240)
        reminders.sync(try makeReport(at: dueAt, expires: firstExpiry), now: dueAt)
        #expect(fired.count == 1 && fired[0].0 == "s1" && fired[0].1 == firstExpiry)

        // Subsequent polls inside the same expiry window do not re-fire.
        reminders.sync(try makeReport(at: dueAt.addingTimeInterval(3), expires: firstExpiry), now: dueAt.addingTimeInterval(3))
        reminders.sync(try makeReport(at: dueAt.addingTimeInterval(60), expires: firstExpiry), now: dueAt.addingTimeInterval(60))
        #expect(fired.count == 1)

        // A new request pushes expiry out by an hour -> ahead again, then fires once when the new expiry becomes due.
        let secondExpiry = firstExpiry.addingTimeInterval(3600)
        let refreshedAt = dueAt.addingTimeInterval(70)
        reminders.sync(try makeReport(at: refreshedAt, expires: secondExpiry), now: refreshedAt)
        #expect(fired.count == 1 && reminders.scheduled["s1"] == secondExpiry.addingTimeInterval(-300))

        let secondDueAt = secondExpiry.addingTimeInterval(-180)
        reminders.sync(try makeReport(at: secondDueAt, expires: secondExpiry), now: secondDueAt)
        #expect(fired.count == 2 && fired[1].1 == secondExpiry)

        // Snapshot / exercise mode suppresses attention alerts while still arming in memory.
        var snapshotFired = 0
        let snapshotReminders = CacheReminders(defaults: defaults, keepsNothing: true) { _, _ in snapshotFired += 1 }
        snapshotReminders.sync(try makeReport(at: dueAt, expires: firstExpiry), now: dueAt)
        #expect(snapshotReminders.isOn("s1") && snapshotFired == 0)
    }

    @Test func menuBarLabelAndPopoverSelection() throws {
        let all = try Self.report(Self.all)
        let now = all.at

        // Soonest warm cache in `all` is "you" (50s left, inside 5m lead).
        let urgent = MenuBarNowContent.label(report: all, liveCount: 5, now: now, lead: 5)
        #expect(urgent == .init(symbol: "flame.fill", text: "50s", urgent: true))

        // At +60s, "you" has expired; "tool" has 58m 40s left (not urgent).
        let calm = MenuBarNowContent.label(report: all, liveCount: 5, now: now.addingTimeInterval(60), lead: 5)
        #expect(calm == .init(symbol: "flame", text: "58m", urgent: false))

        // At +55m, "tool" has 4m 40s left (inside 5m lead -> "4m" urgent).
        let fourMin = MenuBarNowContent.label(report: all, liveCount: 5, now: now.addingTimeInterval(55 * 60), lead: 5)
        #expect(fourMin == .init(symbol: "flame.fill", text: "4m", urgent: true))

        // After every cache has expired, falls back to active running session count, then idle bolt.
        let activeOnly = MenuBarNowContent.label(report: all, liveCount: 5, now: now.addingTimeInterval(7200), lead: 5)
        #expect(activeOnly == .init(symbol: "bolt.fill", text: "6", urgent: false))
        let empty = try Self.report(#"{"at":"2026-11-10T12:00:00Z","window_minutes":60,"running_outside_window":0,"sessions":[]}"#)
        #expect(MenuBarNowContent.label(report: empty, liveCount: 0, now: now, lead: 5) == .init(symbol: "bolt", text: nil, urgent: false))

        // Popover lists running sessions plus closed sessions that still have a warm cache, excluding cold closed ones.
        var warmClosed = try #require(all.sessions.first { $0.id == "closed-old" })
        warmClosed.id = "closed-warm"
        warmClosed.cache?.expiresAt = now.addingTimeInterval(900)
        warmClosed.cache?.secondsLeft = 900
        let listed = MenuBarNowContent.listed(all.sessions + [warmClosed], now: now).map(\.id)
        #expect(listed.contains("closed-warm") && !listed.contains("closed-old") && !listed.contains("closed-new"))

        // Bringing the main window forward on Now navigates an open window or queues `.now` when none is open.
        let store = AppStore(locator: EngineLocator(environment: [:], homeDirectory: "/nonexistent"), socketPath: "/nonexistent/skit.sock", managesEngine: false)
        #expect(!store.hasOpenWindow && !store.showNowInExistingWindow())
        store.pendingMainPage = .now
        #expect(store.consumePendingMainPage() == .now && store.consumePendingMainPage() == nil)
        let window = WindowState()
        store.register(window)
        defer { store.unregister(window) }
        #expect(store.hasOpenWindow && store.showNowInExistingWindow() && window.page == .now)
    }

    @Test func keepWarmModesArgumentsAndExecution() async throws {
        #expect(KeepWarm.defaultMessage == "I need a little bit more time to review this")
        #expect(KeepWarm.arguments(sessionID: "sess-42", message: KeepWarm.defaultMessage) == [
            "--resume", "sess-42", "-p", "I need a little bit more time to review this",
        ])

        // Binary lookup order: ~/.local/bin, /opt/homebrew/bin, /usr/local/bin, then PATH.
        let candidates = KeepWarm.binaryCandidates(homeDirectory: "/Users/test", environment: ["PATH": "/custom/bin:/opt/homebrew/bin"])
        #expect(candidates == [
            "/Users/test/.local/bin/claude",
            "/opt/homebrew/bin/claude",
            "/usr/local/bin/claude",
            "/custom/bin/claude",
        ])
        let found = KeepWarm.findClaude(homeDirectory: "/Users/test", environment: ["PATH": "/custom/bin"]) { $0 == "/custom/bin/claude" }
        #expect(found == "/custom/bin/claude")

        let all = try Self.report(Self.all)
        let now = all.at
        let liveTool = try #require(all.sessions.first { $0.id == "tool" })
        let coldClosed = try #require(all.sessions.first { $0.id == "closed-old" })
        #expect(KeepWarm.canKeepWarm(liveTool, now: now) && !KeepWarm.canKeepWarm(coldClosed, now: now))

        func decodeHost(_ json: String) throws -> NowReport.Host { try JSONDecoder.skit().decode(NowReport.Host.self, from: Data(json.utf8)) }
        let vscode = try decodeHost(#"{"kind":"editor","app":"Visual Studio Code","app_path":"/Applications/Visual Studio Code.app","open":"/w","folders":["/w"],"sure":true}"#)
        let terminal = try decodeHost(#"{"kind":"terminal","app":"Terminal","app_path":"/System/Applications/Utilities/Terminal.app","sure":true}"#)

        // Closed session + CLI available -> Send via Claude CLI (with cwd only when the directory exists).
        var closedWarm = coldClosed
        closedWarm.cwd = "/existing/project"
        closedWarm.cache?.expiresAt = now.addingTimeInterval(1200)
        let cliMode = KeepWarm.mode(for: closedWarm, claudeBinary: "/opt/homebrew/bin/claude") { $0 == "/existing/project" }
        #expect(cliMode == .sendViaCLI(binary: "/opt/homebrew/bin/claude", workingDirectory: "/existing/project"))
        #expect(KeepWarm.confirmTitle(for: cliMode) == "Send via Claude CLI")

        let cliMissingDir = KeepWarm.mode(for: closedWarm, claudeBinary: "/opt/homebrew/bin/claude") { _ in false }
        #expect(cliMissingDir == .sendViaCLI(binary: "/opt/homebrew/bin/claude", workingDirectory: nil))

        // Closed session without claude CLI -> Copy Message.
        let noCLIMode = KeepWarm.mode(for: closedWarm, claudeBinary: nil) { _ in true }
        #expect(noCLIMode == .copyAndOpen(host: nil) && KeepWarm.confirmTitle(for: noCLIMode) == "Copy Message")

        // Live session -> Copy & Open in <Host> even when claude CLI is installed.
        var liveInVSCode = liveTool
        liveInVSCode.host = vscode
        let liveEditorMode = KeepWarm.mode(for: liveInVSCode, claudeBinary: "/opt/homebrew/bin/claude") { _ in true }
        #expect(liveEditorMode == .copyAndOpen(host: vscode) && KeepWarm.confirmTitle(for: liveEditorMode) == "Copy & Open in VS Code")

        var liveInTerminal = liveTool
        liveInTerminal.host = terminal
        let liveTermMode = KeepWarm.mode(for: liveInTerminal, claudeBinary: "/opt/homebrew/bin/claude") { _ in true }
        #expect(liveTermMode == .copyAndOpen(host: terminal) && KeepWarm.confirmTitle(for: liveTermMode) == "Copy & Open in Terminal")

        // Performing copyAndOpen copies the edited text and opens the host; blank messages are rejected.
        var copiedText: String?
        var openedHost: NowReport.Host?
        let blankOutcome = await KeepWarm.perform(mode: liveEditorMode, sessionID: "tool", message: "   ", copyText: { copiedText = $0 }, openHost: { openedHost = $0; return true })
        #expect(blankOutcome == .failed("Enter a message before confirming.") && copiedText == nil && openedHost == nil)

        let copyOutcome = await KeepWarm.perform(mode: liveEditorMode, sessionID: "tool", message: "  Hold on five minutes  ", copyText: { copiedText = $0 }, openHost: { openedHost = $0; return true })
        #expect(copyOutcome == .copied(openedHost: true, hostName: "VS Code"))
        #expect(copiedText == "Hold on five minutes" && openedHost == vscode)

        // Performing sendViaCLI executes `claude --resume <id> -p <msg>` in workingDirectory with CLAUDECODE cleared.
        let dir = FileManager.default.temporaryDirectory.appendingPathComponent("sk-keepwarm-\(UUID().uuidString)")
        try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: dir) }
        let recordFile = dir.appendingPathComponent("recorded.txt")
        let shim = dir.appendingPathComponent("claude")
        try Data("""
        #!/bin/sh
        printf '%s\\n%s\\n%s\\n' "$PWD" "$*" "${CLAUDECODE:-unset}" > "\(recordFile.path)"
        """.utf8).write(to: shim)
        try FileManager.default.setAttributes([.posixPermissions: 0o755], ofItemAtPath: shim.path)

        let sent = await KeepWarm.runCLI(binary: shim.path, sessionID: "sess-99", message: KeepWarm.defaultMessage, workingDirectory: dir.path, baseEnvironment: ["CLAUDECODE": "1", "PATH": "/usr/bin:/bin"])
        #expect(sent == .sent)
        let lines = try String(contentsOf: recordFile, encoding: .utf8).split(separator: "\n").map(String.init)
        #expect(lines.count == 3)
        #expect((lines[0] as NSString).standardizingPath == (dir.path as NSString).standardizingPath)
        #expect(lines[1] == "--resume sess-99 -p I need a little bit more time to review this")
        #expect(lines[2] == "unset")
    }

    @Test func backToWhereASessionRuns() throws {
        func host(_ json: String) throws -> NowReport.Host { try JSONDecoder.skit().decode(NowReport.Host.self, from: Data(json.utf8)) }
        let window = try host(#"{"kind":"editor","app":"Visual Studio Code","app_path":"/Applications/Visual Studio Code.app","open":"/w/pair.code-workspace","folders":["/w/a","/w/b"],"sure":true}"#)
        #expect(HostContent.title(window) == "Open in VS Code" && HostContent.target(window) == "/w/pair.code-workspace")
        #expect(HostContent.help(window) == "Brings the VS Code window that runs this session to the front (pair.code-workspace).")
        // Chosen by its folder: said so.
        let guessed = try host(#"{"kind":"editor","app":"Cursor","open":"/w/a","folders":["/w/a"],"sure":false}"#)
        #expect(HostContent.title(guessed) == "Open in Cursor" && HostContent.help(guessed).contains("did not say which window"))
        // A window on several folders that no workspace file names: the application is all that can be raised.
        let unnamed = try host(#"{"kind":"editor","app":"Visual Studio Code","folders":["/w/a","/w/b"],"sure":true}"#)
        #expect(HostContent.target(unnamed) == nil && HostContent.help(unnamed).contains("cannot be raised by itself"))
        // A terminal: its application comes forward; a folder is never opened in it.
        let terminal = try host(#"{"kind":"terminal","app":"Terminal","app_path":"/System/Applications/Utilities/Terminal.app","open":"/w/a","sure":true}"#)
        #expect(HostContent.title(terminal) == "Show Terminal" && HostContent.target(terminal) == nil && HostContent.help(terminal).contains("cannot be told from outside"))
        #expect(terminal.folders.isEmpty && HostContent.short("Visual Studio Code - Insiders") == "VS Code Insiders" && HostContent.short("iTerm2") == "iTerm2")
        // An application that is not on this Mac is not opened.
        let missing = try host(#"{"kind":"terminal","app":"No Such Terminal","app_path":"/Applications/No Such Terminal.app","sure":true}"#)
        #expect(HostOpener.application(missing) == nil && !HostOpener.open(missing))
    }

    /// The app reads a session once; the engine's look at what is at work says when it has moved on, and Refresh reads it again.
    @Test func anOpenSessionThatMovedOnIsNoticedAndReadAgain() async throws {
        let moved = Counter()
        let server = try StubServer { request in
            let line = request.prefix { $0 != "\r" }
            func json(_ text: String) -> Data { StubServer.http(200, Data(text.utf8)) }
            if line.hasPrefix("GET /v0 ") { return json(Fake.routes) }
            if line.hasPrefix("GET /v0/status ") { return json(Fake.status) }
            if line.hasPrefix("GET /v0/sessions ") { return json(Fake.sessions) }
            if line.hasPrefix("GET /v0/annotations ") { return json("{}") }
            if line.hasPrefix("GET /v0/sessions/aaa/relations ") { return StubServer.http(200, (try? Fixtures.data("relations.json")) ?? Data()) }
            if line.hasPrefix("GET /v0/sessions/aaa ") {
                moved.documents += 1
                return StubServer.http(200, (try? Fixtures.data("document.json")) ?? Data())
            }
            if line.hasPrefix("GET /v0/now") {
                // The fixture's document ends at 10:01:04; the session is said to have gone on a minute later.
                let last = moved.documents > 1 ? "2026-11-08T10:01:04Z" : "2026-11-08T10:02:04Z"
                return json(#"{"at":"2026-11-08T10:03:00Z","window_minutes":60,"running_outside_window":0,"sessions":[{"id":"aaa","project":"p","running":true,"pid":7,"state":"model","since":"\#(last)","last_at":"\#(last)"}]}"#)
            }
            return StubServer.http(404, Data(#"{"error":"no route"}"#.utf8))
        }
        let store = StoreTests.store(server)
        await store.connect()
        await store.loadModel("aaa")
        #expect(!store.isBehind("aaa"), "nothing is known of what is at work yet")
        await store.loadNow()
        #expect(store.isBehind("aaa") && store.nowSession("aaa")?.state == .model && !store.isBehind("bbb"))

        await store.reload(page: .session("aaa"))
        #expect(moved.documents == 2 && store.model("aaa") != nil && !store.isBehind("aaa") && !store.reloading)
        // Any other page: the list and what is at work are read again, no session is.
        await store.reload(page: .now)
        #expect(moved.documents == 2)
    }

    @Test func antigravityImplicitCacheRemindersFocusAndKeepWarm() throws {
        let json = #"""
        {"at":"2026-11-10T12:00:00Z","window_minutes":60,"running_outside_window":0,"sessions":[
         {"id":"ag-live","harness":"antigravity","project":"-Users-me-work","cwd":"/Users/me/work","title":"Build unified viewer","running":true,"entrypoint":"antigravity","pid":77,"process_status":"CASCADE_RUN_STATUS_RUNNING",
          "state":"tool","since":"2026-11-10T11:58:00Z","focus":"Running full verification suite","tools":[{"id":"c1","name":"run_command","summary":"go test ./...","since":"2026-11-10T11:58:00Z"}],"last_at":"2026-11-10T11:58:00Z",
          "host":{"kind":"editor","app":"Antigravity","app_path":"/Applications/Antigravity.app","open":"/Users/me/work","folders":["/Users/me/work"],"sure":true},
          "cache":{"read_tokens":45000,"written_tokens":0,"uncached_tokens":5000,"hit_ratio":0.9,"context_tokens":50000,"ttl_seconds":3600,"implicit":true,"last_request_at":"2026-11-10T11:03:00Z","expires_at":"2026-11-10T12:03:00Z","seconds_left":180}},
         {"id":"ag-closed","harness":"antigravity","project":"-Users-me-work","cwd":"/Users/me/work","title":"Earlier run","running":false,"state":"closed","since":"2026-11-10T11:30:00Z","last_at":"2026-11-10T11:30:00Z",
          "host":{"kind":"editor","app":"Antigravity","app_path":"/Applications/Antigravity.app","open":"/Users/me/work","folders":["/Users/me/work"],"sure":true},
          "cache":{"read_tokens":20000,"written_tokens":0,"uncached_tokens":2000,"hit_ratio":0.91,"context_tokens":22000,"ttl_seconds":3600,"implicit":true,"last_request_at":"2026-11-10T11:30:00Z","expires_at":"2026-11-10T12:30:00Z","seconds_left":1800}}
        ]}
        """#
        let report = try Self.report(json)
        let now = report.at
        let live = try #require(report.sessions.first { $0.id == "ag-live" })
        let closed = try #require(report.sessions.first { $0.id == "ag-closed" })

        // Harness filter and badge metadata.
        #expect(HarnessFilter.all.matches(live.harness) && HarnessFilter.antigravity.matches(live.harness) && !HarnessFilter.claude.matches(live.harness))
        #expect(HarnessFilter.claude.matches(nil) && !HarnessFilter.antigravity.matches("claude"))
        #expect(NowContent.stamp(report, filter: .claude) == "Nothing was at work in the last hour.")
        #expect(NowContent.stamp(report, filter: .antigravity) == "2 sessions at work in the last hour: 1 working, 1 closed.")

        // Antigravity tool mapping, focus phrase, and Open in Antigravity host.
        #expect(NowContent.headline(live) == "Running a command" && NowContent.activity(live) == .command)
        #expect(NowContent.focusLine(live) == "Running full verification suite" && NowContent.focusLine(closed) == nil)
        #expect(NowContent.place(live) == "work")
        let host = try #require(live.host)
        #expect(HostContent.title(host) == "Open in Antigravity" && HostContent.target(host) == "/Users/me/work")

        // Implicit cache wording: never pretends there is a strict countdown or surcharge cliff.
        let implicitCache = try #require(live.cache)
        let bar = NowContent.cache(implicitCache, now: now, lead: 5)
        #expect(bar.level == .warm && bar.text == "Implicit cache · ~3m 00s" && bar.note == "90% from cache · 50k context")
        #expect(NowContent.cacheHelp(implicitCache).contains("implicit prompt caching") && NowContent.cacheHelp(implicitCache).contains("zero cache-creation write surcharge"))

        // CacheReminders does NOT auto-arm or auto-bounce Dock for implicit caches even inside the lead window,
        // unless manually belled on that specific card.
        let suiteName = "sk-ag-\(UUID().uuidString)"
        let defaults = try #require(UserDefaults(suiteName: suiteName))
        defer { defaults.removePersistentDomain(forName: suiteName) }
        var fired: [String] = []
        let reminders = CacheReminders(defaults: defaults, keepsNothing: false) { session, _ in fired.append(session.id) }
        reminders.sync(report, now: now)
        #expect(!reminders.isOn("ag-live") && !reminders.isOn("ag-closed") && fired.isEmpty)

        // Manual bell opt-in on an implicit cache card arms and alerts as requested.
        reminders.toggle(live, now: now)
        #expect(reminders.isOn("ag-live") && fired == ["ag-live"])

        // KeepWarm never offers `Send via Claude CLI` for Antigravity, even when closed and `claude` is installed.
        let closedMode = KeepWarm.mode(for: closed, claudeBinary: "/opt/homebrew/bin/claude") { _ in true }
        #expect(closedMode == .copyAndOpen(host: host) && KeepWarm.confirmTitle(for: closedMode) == "Copy & Open in Antigravity")
    }

    @Test func storeMenuBarLabelUpdatesWithoutTimelineView() async throws {
        let fixedNow = Date().addingTimeInterval(45)
        let expiresISO = ISO8601DateFormatter().string(from: fixedNow)
        let nowISO = ISO8601DateFormatter().string(from: Date())
        let server = try StubServer { request in
            let line = request.prefix { $0 != "\r" }
            func json(_ text: String) -> Data { StubServer.http(200, Data(text.utf8)) }
            if line.hasPrefix("GET /v0 ") { return json(Fake.routes) }
            if line.hasPrefix("GET /v0/status ") { return json(Fake.status) }
            if line.hasPrefix("GET /v0/sessions ") { return json(Fake.sessions) }
            if line.hasPrefix("GET /v0/annotations ") { return json("{}") }
            if line.hasPrefix("GET /v0/now") {
                return json(#"{"at":"\#(nowISO)","window_minutes":60,"running_outside_window":0,"sessions":[{"id":"aaa","project":"p","running":true,"pid":7,"state":"you","since":"\#(nowISO)","last_at":"\#(nowISO)","cache":{"read_tokens":100,"written_tokens":10,"uncached_tokens":5,"hit_ratio":0.9,"context_tokens":50000,"ttl_seconds":300,"last_request_at":"\#(nowISO)","expires_at":"\#(expiresISO)","seconds_left":45}}]}"#)
            }
            return StubServer.http(404, Data(#"{"error":"no route"}"#.utf8))
        }
        let suiteName = "sk-menubar-\(UUID().uuidString)"
        let defaults = try #require(UserDefaults(suiteName: suiteName))
        defer { defaults.removePersistentDomain(forName: suiteName) }
        defaults.set(Onboarding.version, forKey: SettingsKey.onboardingSeen)
        defaults.set(true, forKey: SettingsKey.nowMenuBar)

        let store = StoreTests.store(server)
        #expect(store.menuBarLabel == .init(symbol: "bolt", text: nil, urgent: false))

        store.startMenuBarLoop(defaults: defaults)
        defer { store.stopMenuBarLoop() }

        for _ in 0..<40 {
            if store.menuBarLabel.symbol == "flame.fill" { break }
            try await Task.sleep(for: .milliseconds(25))
        }
        #expect(store.engine == .ready && store.menuBarLabel.symbol == "flame.fill" && store.menuBarLabel.urgent)

        // Advancing past expiry switches the label to active session count without TimelineView.
        store.refreshMenuBarLabel(now: fixedNow.addingTimeInterval(10), lead: 5)
        #expect(store.menuBarLabel == .init(symbol: "bolt.fill", text: "1", urgent: false))
    }
}

/// Counts what the stub was asked, from its own thread.
nonisolated final class Counter: @unchecked Sendable {
    private let lock = NSLock()
    private var count = 0
    var documents: Int {
        get { lock.withLock { count } }
        set { lock.withLock { count = newValue } }
    }
}
