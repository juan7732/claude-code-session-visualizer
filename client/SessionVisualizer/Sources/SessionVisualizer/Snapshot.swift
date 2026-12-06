import AppKit
import SkitKit
import SwiftUI

#if DEBUG
/// `SessionVisualizer --snapshot out.png [--page sessions|session:<id>|search|stats|claude|primitives|now]
/// [--view summary|…] [--appearance light|dark|oled] [--size 1500x940] [--socket path] [--flyout]
/// [--select action:6|turn:0|tool:<id>|subagent:<id>|step:<agent>:<n>|compaction:0|work:1|file:<path>|outside:<kind:name>]
/// [--tab details|io|note] [--query text] [--palette]
/// [--open-calls] [--fold] [--where] [--files-tab files|context|images] [--lightbox N] [--claude-tab memory|flags|…]
/// [--page primitives --primitives-kind skill|agent|… --primitives-select <name> --primitives-days 7|30|90 --primitives-unused]
/// [--page now --now-minutes 1440] [--view summary --summary-part digest|map|hours]`
///
/// Renders one state of the app to a PNG and exits, without showing a window:
/// the way a view is held against its mock (plan, "Judged against the mock").
/// It only attaches to an engine that is already serving; it never installs anything.
struct SnapshotRequest {
    var output: String
    var page: Page = .sessions
    var view: SessionView = .summary
    var appearance = "light"
    var size = CGSize(width: 1500, height: 940)
    var socket: String?
    var flyout = false
    /// A node to select (opens the drawer) and scroll to.
    var select: NodeKey?
    var tab: InspectorTab?
    var query: String?
    /// Opens every tool row of the selected node's turn.
    var openCalls = false
    /// Folds every turn's tool calls.
    var fold = false
    /// Opens the ⌘K palette, with `query` typed into it.
    var palette = false
    /// On the Search page: the scope chosen after the first results arrived.
    var kind: String?
    /// On the Search page: "meaning" searches by what the text says.
    var mode: String?
    /// On the Search page: every session's hits shown, whatever the setting.
    var unfold = false
    /// On the Canvas: the zoom (1 is 100 %), turns collapsed, and "all" or "width" to fit.
    var zoom: Double?
    var collapse = false
    var fit: String?
    /// On the Timeline: the "Where the time went" panel open.
    var whereTime = false
    /// On the Files view: the list on show, and an image open large.
    var filesTab: FilesTab?
    var lightbox: Int?
    /// On the Summary: the part under the cards to bring to the top of the picture.
    var summaryPart: String?

    init?(arguments: [String]) {
        guard let at = arguments.firstIndex(of: "--snapshot"), at + 1 < arguments.count else { return nil }
        output = arguments[at + 1]
        func value(_ flag: String) -> String? {
            guard let i = arguments.firstIndex(of: flag), i + 1 < arguments.count else { return nil }
            return arguments[i + 1]
        }
        if let page = value("--page") {
            switch page {
            case "search": self.page = .search
            case "stats": self.page = .stats
            case "claude", "harnesses": self.page = .claude
            case "primitives": self.page = .primitives
            case "artifacts": self.page = .artifacts
            case "now": self.page = .now
            case "compare": self.page = .compare
            case let s where s.hasPrefix("session:"): self.page = .session(String(s.dropFirst("session:".count)))
            default: self.page = .sessions
            }
        }
        if let view = value("--view").flatMap(SessionView.init(rawValue:)) { self.view = view }
        if let appearance = value("--appearance") { self.appearance = appearance }
        if let size = value("--size")?.split(separator: "x").compactMap({ Double($0) }), size.count == 2 {
            self.size = CGSize(width: size[0], height: size[1])
        }
        socket = value("--socket")
        flyout = arguments.contains("--flyout")
        if let select = value("--select"), let colon = select.firstIndex(of: ":") {
            let id = String(select[select.index(after: colon)...])
            switch select[..<colon] {
            case "action": self.select = Int(id).map { .action($0) }
            case "turn": self.select = Int(id).map { .turn($0) }
            case "compaction": self.select = Int(id).map { .compaction($0) }
            case "work": self.select = Int(id).map { .work($0) }
            case "tool": self.select = .tool(id)
            case "subagent": self.select = .subagent(id)
            case "file": self.select = .file(id)
            case "outside": self.select = .outside(id)
            case "step":
                // step:<agent id>:<n>
                if let cut = id.lastIndex(of: ":"), let n = Int(id[id.index(after: cut)...]) { self.select = .step(agent: String(id[..<cut]), index: n) }
            default: break
            }
        }
        tab = value("--tab").flatMap(InspectorTab.init(rawValue:))
        query = value("--query")
        openCalls = arguments.contains("--open-calls")
        fold = arguments.contains("--fold")
        palette = arguments.contains("--palette")
        kind = value("--kind")
        mode = value("--mode")
        unfold = arguments.contains("--unfold")
        zoom = value("--zoom").flatMap(Double.init)
        collapse = arguments.contains("--collapse")
        fit = value("--fit")
        whereTime = arguments.contains("--where")
        filesTab = value("--files-tab").flatMap(FilesTab.init(rawValue:))
        lightbox = value("--lightbox").flatMap(Int.init)
        summaryPart = value("--summary-part")
    }
}
#endif

/// `SessionVisualizer --measure <session id> [--socket path]`: how long opening a
/// session takes, step by step, without a window. "Measure before you tune."
enum Measure {
    static func run(arguments: [String]) -> Never? {
        guard let at = arguments.firstIndex(of: "--measure"), at + 1 < arguments.count else { return nil }
        let id = arguments[at + 1]
        let socket = arguments.firstIndex(of: "--socket").flatMap { $0 + 1 < arguments.count ? arguments[$0 + 1] : nil }
        let http = UnixHTTP(socketPath: socket ?? EngineLocator().socketPath)
        func ms(_ start: Date) -> String { String(format: "%7.1f ms", Date().timeIntervalSince(start) * 1000) }
        do {
            for pass in ["first", "again"] {
                var t = Date()
                let raw = try http.send(method: "GET", path: "/v0/sessions/\(id)")
                print("\(pass): document fetched  \(ms(t))  \(raw.body.count / 1024) kB")
                t = Date()
                let doc = try JSONDecoder.skit().decode(SessionDocument.self, from: raw.body)
                print("\(pass): document decoded  \(ms(t))  \(doc.turns.count) turns, \(doc.actions.count) actions, \(doc.toolCalls.count) tool calls")
                t = Date()
                let rel = try http.send(method: "GET", path: "/v0/sessions/\(id)/relations")
                print("\(pass): relations fetched \(ms(t))  \(rel.body.count / 1024) kB")
                t = Date()
                let relations = try JSONDecoder.skit().decode(Relations.self, from: rel.body)
                print("\(pass): relations decoded \(ms(t))")
                t = Date()
                let model = SessionModel(doc: doc, relations: relations)
                print("\(pass): model built       \(ms(t))  \(model.items.count) rows")
            }
        } catch {
            print("measure: \(error)")
            exit(1)
        }
        exit(0)
    }
}

/// `SessionVisualizer --measure-canvas <session id> [--score] [--socket path] [--size 1500x900]`: what a
/// frame of the Canvas costs. Builds the Braid of the session, then draws it
/// offscreen along a pan at each level of detail and through a zoom, and prints
/// milliseconds per frame. A frame at 60 a second has 16.7 ms.
enum MeasureCanvas {
    static func run(arguments: [String]) -> Never? {
        guard let at = arguments.firstIndex(of: "--measure-canvas"), at + 1 < arguments.count else { return nil }
        let id = arguments[at + 1]
        func value(_ flag: String) -> String? { arguments.firstIndex(of: flag).flatMap { $0 + 1 < arguments.count ? arguments[$0 + 1] : nil } }
        var size = CGSize(width: 1500, height: 900)
        if let parts = value("--size")?.split(separator: "x").compactMap({ Double($0) }), parts.count == 2 { size = CGSize(width: parts[0], height: parts[1]) }
        let http = UnixHTTP(socketPath: value("--socket") ?? EngineLocator().socketPath)
        func ms(_ start: Date) -> Double { Date().timeIntervalSince(start) * 1000 }
        do {
            let doc = try JSONDecoder.skit().decode(SessionDocument.self, from: http.send(method: "GET", path: "/v0/sessions/\(id)").body)
            let relations = try JSONDecoder.skit().decode(Relations.self, from: http.send(method: "GET", path: "/v0/sessions/\(id)/relations").body)
            let model = SessionModel(doc: doc, relations: relations)
            var t = Date()
            let content = BraidContent(model: model)
            let contentMs = ms(t)
            t = Date()
            let layout = CanvasLayout(content: content)
            let layoutMs = ms(t)
            t = Date()
            let collapsed = CanvasLayout(content: content, closed: Set(doc.turns.map(\.index)))
            print(String(format: "%d turns, %d actions, %d tool calls, %d subagents", doc.turns.count, doc.actions.count, doc.toolCalls.count, doc.subagents.count))
            print(String(format: "content (every text broken into lines)  %7.1f ms", contentMs))
            print(String(format: "layout, every turn open                 %7.1f ms   %d nodes, %d edges, %d notes, %.0f × %.0f points", layoutMs, layout.nodes.count, layout.edges.count, layout.notes.count, layout.bounds.width, layout.bounds.height))
            print(String(format: "layout, every turn collapsed            %7.1f ms   %d nodes, %.0f points tall", ms(t), collapsed.nodes.count, collapsed.bounds.height))

            _ = NSApplication.shared
            if arguments.contains("--score") {
                measureScore(model: model, size: size)
                exit(0)
            }
            let view = BraidCanvasNSView(frame: CGRect(origin: .zero, size: size))
            view.content = content
            view.layout = layout
            let window = NSWindow(contentRect: CGRect(origin: .zero, size: size), styleMask: [.borderless], backing: .buffered, defer: false)
            window.contentView = view
            guard let bitmap = view.bitmapImageRepForCachingDisplay(in: view.bounds) else {
                print("measure: no bitmap")
                exit(1)
            }
            print(String(format: "drawing %d × %d pixels, light and dark:", bitmap.pixelsWide, bitmap.pixelsHigh))
            func run(_ name: String, frames: Int, camera: (Int) -> Camera) {
                var times: [Double] = []
                for frame in 0..<frames {
                    view.camera = camera(frame)
                    let start = Date()
                    view.cacheDisplay(in: view.bounds, to: bitmap)
                    times.append(ms(start))
                }
                times.sort()
                print(String(format: "  %@  median %5.1f ms   95th %5.1f ms   worst %5.1f ms", name.padding(toLength: 44, withPad: " ", startingAt: 0),
                             times[times.count / 2], times[min(times.count - 1, times.count * 95 / 100)], times[times.count - 1]))
            }
            let height = layout.bounds.height
            for palette in [Palette.light, Palette.dark] {
                view.colors = CanvasColors(palette)
                for (name, scale) in [("near, 100 %, a pan down the session", 1.0), ("near, 80 %", 0.8), ("mid, 50 %", 0.5), ("far, 25 %", 0.25), ("far, 10 %", 0.1)] {
                    run(name, frames: 180) { frame in
                        Camera(x: 60, y: 40 - (height * scale - size.height) * CGFloat(frame) / 179, scale: scale)
                    }
                }
                run("zoom from 6 % to 200 % at the middle", frames: 180) { frame in
                    var camera = Camera()
                    camera.fitAll(layout.bounds, in: size)
                    camera.zoom(by: pow(2.0 / 0.06, CGFloat(frame) / 179) * 0.06 / camera.scale, at: CGPoint(x: size.width / 2, y: size.height / 2))
                    return camera
                }
            }
        } catch {
            print("measure: \(error)")
            exit(1)
        }
        exit(0)
    }
}

extension MeasureCanvas {
    /// `--measure-canvas <id> --score`: the Score's layout and frames, along a pan through time at each level of detail.
    static func measureScore(model: SessionModel, size: CGSize) {
        func ms(_ start: Date) -> Double { Date().timeIntervalSince(start) * 1000 }
        var t = Date()
        let layout = ScoreLayout(model: model)
        print(String(format: "score layout (axis, rows, every label broken into lines)  %7.1f ms   %d nodes, %d edges, %d idle bands, %.0f × %.0f points",
                     ms(t), layout.nodes.count, layout.edges.count, layout.bands.count, layout.bounds.width, layout.bounds.height))
        let view = ScoreCanvasNSView(frame: CGRect(origin: .zero, size: size))
        view.layout = layout
        let window = NSWindow(contentRect: CGRect(origin: .zero, size: size), styleMask: [.borderless], backing: .buffered, defer: false)
        window.contentView = view
        guard let bitmap = view.bitmapImageRepForCachingDisplay(in: view.bounds) else {
            print("measure: no bitmap")
            exit(1)
        }
        print(String(format: "drawing %d × %d pixels, light and dark:", bitmap.pixelsWide, bitmap.pixelsHigh))
        for palette in [Palette.light, Palette.dark] {
            view.colors = CanvasColors(palette)
            for (name, scale) in [("near, 130 %, a pan through the session", 1.3), ("near, 80 %", 0.8), ("mid, 50 %", 0.5), ("far, 25 %", 0.25), ("far, 8 %", 0.08)] {
                var times: [Double] = []
                for frame in 0..<180 {
                    view.camera = Camera(x: 130 - max(0, layout.bounds.width * scale - size.width) * CGFloat(frame) / 179, y: 70, scale: scale)
                    t = Date()
                    view.cacheDisplay(in: view.bounds, to: bitmap)
                    times.append(ms(t))
                }
                times.sort()
                print(String(format: "  %@  median %5.1f ms   95th %5.1f ms   worst %5.1f ms", name.padding(toLength: 44, withPad: " ", startingAt: 0),
                             times[times.count / 2], times[times.count * 95 / 100], times[times.count - 1]))
            }
        }
    }
}

enum Snapshot {
    #if DEBUG
    /// This process renders one picture and exits: it reads and writes none of
    /// what a person's own windows remember (where a canvas was left).
    static let active = CommandLine.arguments.contains("--snapshot")
    /// A run that is not a person's: a snapshot, or the live exercise. It writes
    /// nothing a person's own windows remember (the exercise pans a canvas, and
    /// once left its camera in the real settings).
    static let keepsNothing = active || ProcessInfo.processInfo.environment["SKIT_EXERCISE"] != nil
    #else
    // The app that ships has neither mode: every run is a person's.
    static let active = false
    static let keepsNothing = false
    #endif
}

#if DEBUG
extension Snapshot {
    static func run(_ request: SnapshotRequest) -> Never {
        let app = NSApplication.shared
        app.setActivationPolicy(.accessory)
        // Settings for this run only: the argument domain is never written to disk.
        var settings: [String: Any] = [SettingsKey.oled: request.appearance == "oled", SettingsKey.sidebar: true]
        // --set summary.digest=false: a setting for this picture only.
        var arguments = CommandLine.arguments[...]
        while let at = arguments.firstIndex(of: "--set"), at + 1 < arguments.endIndex {
            let pair = arguments[at + 1].split(separator: "=", maxSplits: 1).map(String.init)
            if pair.count == 2 {
                let value: Any = pair[1] == "true" ? true : pair[1] == "false" ? false : Int(pair[1]).map { $0 as Any } ?? pair[1]
                settings[pair[0]] = value
            }
            arguments = arguments[(at + 2)...]
        }
        UserDefaults.standard.setVolatileDomain(settings, forName: UserDefaults.argumentDomain)

        let store = AppStore(socketPath: request.socket, managesEngine: false)
        let state = WindowState()
        let root = Themed { RootView(window: state, initialPage: request.page, initialView: request.view) }
            .environment(store)
            .environment(\.snapshotFlyout, request.flyout)
            .environment(\.snapshotSummaryPart, request.summaryPart)
        // A real toolbar blurs the page that has scrolled under it; drawn offscreen there is no blur and the
        // page's text shows through. For a picture of a scrolled page the page ends where the toolbar begins.
        let scrolled = request.summaryPart != nil
        let window = OffscreenWindow(contentRect: CGRect(origin: .zero, size: request.size),
                                     styleMask: scrolled ? [.titled, .closable, .miniaturizable, .resizable] : [.titled, .closable, .miniaturizable, .resizable, .fullSizeContentView],
                                     backing: .buffered, defer: false)
        let appearance = NSAppearance(named: request.appearance == "light" ? .aqua : .darkAqua)
        app.appearance = appearance
        window.appearance = appearance
        window.toolbarStyle = .unified
        window.contentView = NSHostingView(rootView: root)
        window.setFrame(CGRect(origin: CGPoint(x: -20_000, y: -20_000), size: request.size), display: true)
        window.orderFrontRegardless()

        Task {
            await store.connect()
            if case .session(let id) = request.page {
                // Wait for what the page asks for: the numbers, and for the Transcript the document.
                for _ in 0..<300 {
                    let statsReady: Bool = if case .loading = store.stats[id] ?? .loading { false } else { true }
                    let modelReady: Bool = if case .loading = store.models[id] ?? .loading { false } else { true }
                    if statsReady && modelReady { break }
                    try? await Task.sleep(for: .milliseconds(100))
                }
                if let model = store.model(id) {
                    if let query = request.query {
                        if request.view == .summary { state.transcript.summaryQuery = query } else { state.transcript.query = query }
                    }
                    if request.fold { for turn in model.doc.turns where turn.toolCalls > 0 { state.setFolded(turn.index, true, in: model) } }
                    if let key = request.select {
                        if let tab = request.tab { state.inspectorTab = tab }
                        state.select(key, in: model)
                        if request.openCalls, let turn = model.turnIndex(of: key).flatMap({ model.turn($0) }) {
                            for call in turn.actionIndexes.compactMap({ model.action($0) }).flatMap({ model.tools(of: $0) }) {
                                state.transcript.open.insert(.tool(call.id))
                            }
                        }
                    }
                    if request.view == .canvas {
                        // The canvas lays its text out off the main thread, then takes its first camera.
                        for _ in 0..<100 where state.canvas.cameraFor == nil { try? await Task.sleep(for: .milliseconds(50)) }
                        if request.collapse { state.canvas.closed = Set(model.doc.turns.filter { !$0.actionIndexes.isEmpty }.map(\.index)) }
                        try? await Task.sleep(for: .milliseconds(200))
                        if let zoom = request.zoom { state.canvas.zoom(by: zoom / state.canvas.camera.scale) }
                        if request.fit == "all" { state.canvas.fitAll() } else if request.fit == "width" { state.canvas.fitWidth() }
                        if request.select != nil, request.fit == nil { state.canvas.focusRequests += 1 }
                    }
                    if request.view == .files {
                        if let tab = request.filesTab { state.files.tab = tab }
                        if let query = request.query { state.files.filter = query }
                        for _ in 0..<100 where store.images[id] == nil || store.images[id] == .loading { try? await Task.sleep(for: .milliseconds(50)) }
                        state.files.lightbox = request.lightbox
                        try? await Task.sleep(for: .milliseconds(1200)) // the pictures
                    }
                    if request.view == .timeline {
                        // The split is a request of its own.
                        for _ in 0..<100 where store.times[id] == nil || store.times[id] == .loading { try? await Task.sleep(for: .milliseconds(50)) }
                        state.timeline.whereShown = request.whereTime
                    }
                    try? await Task.sleep(for: .milliseconds(900)) // scrolling, the drawer, the results
                }
            }
            if request.page == .claude, let tab = CommandLine.arguments.firstIndex(of: "--claude-tab").flatMap({ $0 + 1 < CommandLine.arguments.count ? ClaudeTab(rawValue: CommandLine.arguments[$0 + 1]) : nil }) {
                state.claude.tab = tab
                try? await Task.sleep(for: .milliseconds(800))
            }
            if request.page == .primitives {
                // --primitives-kind agent --primitives-select Explore --primitives-days 30 --primitives-unused --query text
                func flag(_ name: String) -> String? {
                    CommandLine.arguments.firstIndex(of: name).flatMap { $0 + 1 < CommandLine.arguments.count ? CommandLine.arguments[$0 + 1] : nil }
                }
                if let kind = flag("--primitives-kind") { state.primitives.kind = kind }
                if let days = flag("--primitives-days").flatMap(Int.init), let period = PrimitivesPeriod(rawValue: days) { state.primitives.period = period }
                state.primitives.unusedOnly = CommandLine.arguments.contains("--primitives-unused")
                if let name = flag("--primitives-select") { state.primitives.selected[state.primitives.kind] = name }
                if let query = request.query { state.primitives.filter = query }
                for _ in 0..<100 where store.primitives[state.primitives.period.rawValue] == nil || store.primitives[state.primitives.period.rawValue] == .loading {
                    try? await Task.sleep(for: .milliseconds(100))
                }
                try? await Task.sleep(for: .milliseconds(900))
            }
            if request.page == .now {
                // --now-minutes 1440: every session of the last day.
                if let i = CommandLine.arguments.firstIndex(of: "--now-minutes"), i + 1 < CommandLine.arguments.count, let minutes = Int(CommandLine.arguments[i + 1]) {
                    store.nowMinutes = minutes
                }
                for _ in 0..<100 where store.now == nil || store.now == .loading { try? await Task.sleep(for: .milliseconds(100)) }
                try? await Task.sleep(for: .milliseconds(600))
            }
            if request.page == .compare {
                // --page compare --select is not used here: the pair is the two most recent sessions that did anything.
                state.showCompare(in: store)
                for _ in 0..<200 where [state.compare.first, state.compare.second].compactMap({ $0 }).contains(where: { store.model($0) == nil }) {
                    try? await Task.sleep(for: .milliseconds(100))
                }
                try? await Task.sleep(for: .milliseconds(600))
            }
            if request.page == .search, let query = request.query {
                if let mode = request.mode { state.search.mode = mode }
                state.search.query = query
                // The search, then the preview's session.
                for _ in 0..<80 where state.search.searched.isEmpty { try? await Task.sleep(for: .milliseconds(100)) }
                try? await Task.sleep(for: .milliseconds(2500))
                if let kind = request.kind {
                    // The way a person does it: results first, then a click on a scope.
                    state.search.kind = kind
                    try? await Task.sleep(for: .milliseconds(2500))
                }
                if request.unfold { state.search.setAllFolded(false) }
            }
            if request.palette {
                state.paletteShown = true
                try? await Task.sleep(for: .milliseconds(1200))
            }
            if CommandLine.arguments.contains("--scroll-through") { await scrollThrough(window) }
            try? await Task.sleep(for: .milliseconds(600))
            let ok = write(window, to: request.output)
            if store.engine != .ready { FileHandle.standardError.write(Data("snapshot: engine state \(store.engine)\n".utf8)) }
            exit(ok ? 0 : 1)
        }
        app.run()
        exit(0)
    }

    /// `--scroll-through`: scrolls the page's scroll view from top to bottom the
    /// way a hand would, a notch a frame, and says where it is on stderr. A
    /// view that locks up while being scrolled stops the count, and the
    /// process can be sampled from outside.
    static func scrollThrough(_ window: NSWindow) async {
        func scrollViews(_ view: NSView) -> [NSScrollView] {
            (view as? NSScrollView).map { [$0] } ?? [] + view.subviews.flatMap(scrollViews)
        }
        guard let root = window.contentView,
              let scroll = scrollViews(root).max(by: { ($0.documentView?.frame.height ?? 0) < ($1.documentView?.frame.height ?? 0) })
        else {
            FileHandle.standardError.write(Data("scroll-through: no scroll view\n".utf8))
            return
        }
        if ProcessInfo.processInfo.environment["SKIT_EXERCISE_WHEEL"] != nil { return await wheelThrough(window, scroll) }
        var y: CGFloat = 0
        var steps = 0
        let hover = ProcessInfo.processInfo.environment["SKIT_EXERCISE_HOVER"] != nil
        while steps < 4000 {
            let height = scroll.documentView?.frame.height ?? 0
            let limit = max(0, height - scroll.contentView.bounds.height)
            scroll.contentView.scroll(to: CGPoint(x: 0, y: y))
            scroll.reflectScrolledClipView(scroll.contentView)
            if hover {
                // A pointer resting on the page while it scrolls under it: rows enter and leave it.
                let point = CGPoint(x: window.frame.width * 0.45, y: window.frame.height * 0.4)
                if let event = NSEvent.mouseEvent(with: .mouseMoved, location: point, modifierFlags: [], timestamp: ProcessInfo.processInfo.systemUptime,
                                                  windowNumber: window.windowNumber, context: nil, eventNumber: steps, clickCount: 0, pressure: 0) {
                    window.sendEvent(event)
                }
            }
            if steps % 10 == 0 { FileHandle.standardError.write(Data(String(format: "scroll-through: y %.0f of %.0f\n", y, limit).utf8)) }
            if y >= limit { break }
            y = min(limit, y + 90)
            steps += 1
            try? await Task.sleep(for: .milliseconds(16))
        }
        FileHandle.standardError.write(Data("scroll-through: reached the end after \(steps) steps\n".utf8))
    }

    /// `SKIT_EXERCISE_WHEEL`: scrolls with scroll events that have a phase (a gesture begins, moves,
    /// ends), as a trackpad sends them, with the pointer put on the page and left there. Setting the
    /// scroll position, as `scrollThrough` does, never froze the Transcript of a short session; this did
    /// (2026-11-12).
    ///
    ///   SKIT_EXERCISE_WHEEL=1            down to the end
    ///   SKIT_EXERCISE_WHEEL=updown       down, turning back now and then
    ///   SKIT_EXERCISE_WHEEL=fuzz:<seed>  gestures of any size in both directions, the pointer moved to
    ///                                    another row now and then; the same seed scrolls the same way
    ///   SKIT_EXERCISE_GESTURES=<n>       how many gestures a fuzz makes (500)
    static func wheelThrough(_ window: NSWindow, _ scroll: NSScrollView) async {
        var point = CGPoint(x: window.frame.width * 0.45, y: window.frame.height * 0.4)
        func send(_ dy: Int32, phase: Int64) {
            guard let cg = CGEvent(scrollWheelEvent2Source: nil, units: .pixel, wheelCount: 1, wheel1: dy, wheel2: 0, wheel3: 0) else { return }
            cg.setIntegerValueField(.scrollWheelEventIsContinuous, value: 1)
            cg.setIntegerValueField(.scrollWheelEventScrollPhase, value: phase)
            let onScreen = window.convertPoint(toScreen: point)
            cg.location = CGPoint(x: onScreen.x, y: (NSScreen.screens.first?.frame.height ?? 0) - onScreen.y)
            cg.setIntegerValueField(.mouseEventWindowUnderMousePointer, value: Int64(window.windowNumber))
            cg.setIntegerValueField(.mouseEventWindowUnderMousePointerThatCanHandleThisEvent, value: Int64(window.windowNumber))
            if let event = NSEvent(cgEvent: cg) { window.sendEvent(event) }
        }
        func rest() {
            if let event = NSEvent.mouseEvent(with: .mouseMoved, location: point, modifierFlags: [], timestamp: ProcessInfo.processInfo.systemUptime,
                                              windowNumber: window.windowNumber, context: nil, eventNumber: 0, clickCount: 0, pressure: 0) {
                window.sendEvent(event)
            }
        }
        func place() -> (y: CGFloat, limit: CGFloat) {
            (scroll.contentView.bounds.origin.y, max(0, (scroll.documentView?.frame.height ?? 0) - scroll.contentView.bounds.height))
        }
        rest()
        let mode = ProcessInfo.processInfo.environment["SKIT_EXERCISE_WHEEL"] ?? ""
        if mode.hasPrefix("fuzz") {
            var seed = UInt64(mode.split(separator: ":").last.flatMap { UInt64($0) } ?? 1) &* 2654435761 &+ 1
            func next(_ n: Int) -> Int {
                seed = seed &* 6364136223846793005 &+ 1442695040888963407
                return Int((seed >> 33) % UInt64(max(1, n)))
            }
            let gestures = Int(ProcessInfo.processInfo.environment["SKIT_EXERCISE_GESTURES"] ?? "") ?? 500
            for gesture in 0..<gestures {
                if next(5) == 0 {
                    point = CGPoint(x: window.frame.width * (0.3 + 0.5 * CGFloat(next(100)) / 100), y: window.frame.height * (0.08 + 0.75 * CGFloat(next(100)) / 100))
                    rest()
                }
                // Mostly small moves, sometimes a throw; down a little more often than up.
                let size = [3, 8, 20, 45, 90, 160, 400][next(7)]
                let dy = Int32(next(100) < 58 ? -size : size)
                send(dy, phase: 1)
                for _ in 0..<(2 + next(9)) {
                    send(dy, phase: 2)
                    try? await Task.sleep(for: .milliseconds(next(4) == 0 ? 2 : 16))
                }
                send(0, phase: 4)
                try? await Task.sleep(for: .milliseconds(10 + next(60)))
                let at = place()
                FileHandle.standardError.write(Data(String(format: "scroll-through: fuzz, gesture %d, y %.0f of %.0f\n", gesture, at.y, at.limit).utf8))
            }
            FileHandle.standardError.write(Data("scroll-through: reached the end after \(gestures) gestures\n".utf8))
            return
        }
        var steps = 0, still = 0, last: CGFloat = -1
        while steps < 12000 {
            // One gesture: it begins, moves ten times, ends. Every seventh goes back up when asked.
            let dy: Int32 = mode == "updown" && (steps / 12) % 7 == 6 ? 70 : -90
            send(dy, phase: 1)
            for _ in 0..<10 {
                send(dy, phase: 2)
                steps += 1
                try? await Task.sleep(for: .milliseconds(16))
            }
            send(0, phase: 4)
            steps += 2
            try? await Task.sleep(for: .milliseconds(40))
            let at = place()
            FileHandle.standardError.write(Data(String(format: "scroll-through: wheel, y %.0f of %.0f, step %d\n", at.y, at.limit, steps).utf8))
            if at.y >= at.limit - 1 { break }
            still = at.y == last ? still + 1 : 0
            if still > 20 {
                FileHandle.standardError.write(Data("scroll-through: the wheel does not move the page\n".utf8))
                break
            }
            last = at.y
        }
        FileHandle.standardError.write(Data("scroll-through: reached the end after \(steps) steps\n".utf8))
    }

    private static func write(_ window: NSWindow, to path: String) -> Bool {
        // The frame view holds the title bar and toolbar as well as the content.
        guard let view = window.contentView?.superview ?? window.contentView,
              let bitmap = view.bitmapImageRepForCachingDisplay(in: view.bounds)
        else { return false }
        view.cacheDisplay(in: view.bounds, to: bitmap)
        guard let png = bitmap.representation(using: .png, properties: [:]) else { return false }
        return (try? png.write(to: URL(fileURLWithPath: path))) != nil
    }
}

/// A window that may sit off every screen: AppKit otherwise pulls it back on.
/// It never takes the keyboard: a snapshot with a focused field would otherwise
/// receive what the person is typing elsewhere.
private final class OffscreenWindow: NSWindow {
    override func constrainFrameRect(_ frameRect: NSRect, to screen: NSScreen?) -> NSRect { frameRect }
    override var canBecomeKey: Bool { false }
    override var canBecomeMain: Bool { false }
}

#endif

private struct SnapshotFlyoutKey: EnvironmentKey {
    static let defaultValue = false
}

private struct SnapshotSummaryPartKey: EnvironmentKey {
    static let defaultValue: String? = nil
}

extension EnvironmentValues {
    /// Snapshots cannot hover: this opens the rail's flyout for them.
    var snapshotFlyout: Bool {
        get { self[SnapshotFlyoutKey.self] }
        set { self[SnapshotFlyoutKey.self] = newValue }
    }

    /// A snapshot of a part of the Summary that is below the first screen: the page scrolls to it.
    var snapshotSummaryPart: String? {
        get { self[SnapshotSummaryPartKey.self] }
        set { self[SnapshotSummaryPartKey.self] = newValue }
    }
}
