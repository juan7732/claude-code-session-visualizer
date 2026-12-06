import os
import SkitKit
import SwiftUI

/// One window: the rail, the page, the toolbar over both.
struct RootView: View {
    @Environment(AppStore.self) private var store
    @Environment(\.palette) private var palette
    @State var window = WindowState()
    @AppStorage(SettingsKey.sidebar) private var sidebar = true
    @AppStorage(SettingsKey.inspector) private var inspector = true
    /// Opens the window on a session (Open in New Window).
    var initialSession: String?
    /// Opens the window on a page and a view (snapshots).
    var initialPage: Page?
    var initialView: SessionView?

    private static let links = Logger(subsystem: "dev.sessionkit.SessionVisualizer", category: "links")

    var body: some View {
        HStack(spacing: 0) {
            if sidebar { Rail().zIndex(1).transition(.move(edge: .leading)) }
            page.frame(maxWidth: .infinity, maxHeight: .infinity)
        }
        .background(palette.bg)
        .focusedSceneValue(\.windowState, window)
        .navigationTitle(title)
        .toolbar { toolbar }
        .overlay(alignment: .bottom) { notice }
        .overlay { if window.paletteShown, store.engine == .ready { PaletteView() } }
        .animation(.easeOut(duration: 0.1), value: window.paletteShown)
        .sheet(isPresented: Binding(get: { window.commandLineToolShown }, set: { window.commandLineToolShown = $0 })) {
            Themed { CommandLineToolView { window.commandLineToolShown = false } }
        }
        .alert("Forget Session from Archive?", isPresented: Binding(get: { window.forgetCandidateID != nil }, set: { if !$0 { window.forgetCandidateID = nil } })) {
            Button("Cancel", role: .cancel) { window.forgetCandidateID = nil }
            Button("Forget Session", role: .destructive) {
                guard let target = window.forgetCandidateID else { return }
                window.forgetCandidateID = nil
                Task {
                    if await store.forgetSession(target), window.sessionID == target {
                        window.page = .sessions
                    }
                }
            }
        } message: {
            let target = window.forgetCandidateID ?? ""
            let label = store.session(target)?.title ?? Format.shortID(target)
            Text("Removes “\(label)” from ~/.sessionkit (archived copies, SQLite search index, orphaned vectors, and annotations) and adds its ID to forgotten.json so background sweeps do not re-ingest it. Source files in Claude Code or Antigravity are never touched.")
        }
        // A link from a note or a pull request: skit-visualizer://session/<id>?view=…&action=…
        .onOpenURL { url in
            guard let target = SessionLink.parse(url) else {
                // The log is readable by other processes of this user: it gets the kind of link, never the link.
                Self.links.error("not a session link (scheme \(url.scheme ?? "none", privacy: .public)): \(url.absoluteString, privacy: .private)")
                store.notice = "Not a session link: \(url.absoluteString)"
                return
            }
            Self.links.info("opening session \(Format.shortID(target.session), privacy: .public), view \(target.view?.rawValue ?? "default", privacy: .public), node \(target.key?.kindLabel ?? "none", privacy: .public)")
            window.open(session: target.session, at: target.key, select: true, view: target.view ?? .transcript)
        }
        .task {
            if let initialSession, window.page == .sessions { window.page = .session(initialSession) }
            if let initialPage { window.page = initialPage }
            if initialSession == nil, initialPage == nil, let pending = store.consumePendingMainPage() { window.page = pending }
            if let initialView { window.sessionView = initialView }
            if store.engine != .ready { await store.connect() }
            await Exercise.run(window, store)
        }
        // The store keeps the lists current while a window is open, and keeps loaded what this one shows.
        .task { await store.attend(window) }
        .frame(minWidth: 760, minHeight: 480)
        // Last, so the toolbar's own views (the find field) see the window's state too.
        .environment(window)
    }

    /// The session in front has moved on since its document was read.
    private var behind: Bool { window.sessionID.map { store.isBehind($0) } ?? false }

    @ViewBuilder private var page: some View {
        if store.engine != .ready {
            EngineStateView()
        } else {
            switch window.page {
            case .sessions: SessionsView()
            case .session(let id): SessionPage(id: id)
            case .search: SearchPage()
            case .stats: StatsPage()
            case .claude: ClaudePage()
            case .now: NowPage()
            case .primitives: PrimitivesPage()
            case .artifacts: ArtifactsPage()
            case .compare: ComparePage()
            }
        }
    }

    private var title: String {
        switch window.page {
        case .sessions: window.filterProject.map { Format.projectName(cwd: $0, slug: nil) } ?? "Sessions"
        case .session(let id): store.session(id)?.title ?? Format.shortID(id)
        case .search: "Search"
        case .stats: "Stats"
        case .claude: "Claude"
        case .now: "Now"
        case .primitives: "Primitives"
        case .artifacts: "Artifacts"
        case .compare: "Compare"
        }
    }

    @ToolbarContentBuilder private var toolbar: some ToolbarContent {
        ToolbarItemGroup(placement: .navigation) {
            Button {
                withAnimation(.easeOut(duration: 0.18)) { sidebar.toggle() }
            } label: {
                Label(sidebar ? "Hide Sidebar" : "Show Sidebar", systemImage: "sidebar.leading")
            }
            .help(sidebar ? "Hide Sidebar (⌃⌘S)" : "Show Sidebar (⌃⌘S)")
            // Two plain buttons: a ControlGroup here is moved to the trailing edge.
            Button {
                window.goBack()
            } label: {
                Label("Back", systemImage: "chevron.backward")
            }
            .disabled(!window.canGoBack)
            .help(Self.backHelp(window))
            Button {
                window.goForward()
            } label: {
                Label("Forward", systemImage: "chevron.forward")
            }
            .disabled(!window.canGoForward)
            .help("Forward (⌘])")
            // The app reads a session once. Refresh reads it again; the dot says there is something new to read.
            Button {
                AppActions.refresh(window, store)
            } label: {
                Label("Refresh", systemImage: "arrow.clockwise")
                    .overlay(alignment: .topTrailing) {
                        if behind { Circle().fill(palette.accent).frame(width: 6, height: 6).offset(x: 3, y: -2) }
                    }
            }
            .disabled(store.reloading)
            .help(behind ? "This session has moved on since it was read. Refresh (⌘R)" : "Refresh (⌘R)")
        }
        if let id = window.sessionID {
            ToolbarItem(placement: .principal) {
                Picker("View", selection: Binding(get: { window.sessionView }, set: { window.sessionView = $0 })) {
                    ForEach(SessionView.allCases) { Text($0.title).tag($0) }
                }
                .pickerStyle(.segmented).labelsHidden()
            }
            if window.sessionView == .transcript || window.sessionView == .canvas || window.sessionView == .timeline {
                ToolbarItem(placement: .primaryAction) { FindField(sessionID: id) }
            }
            ToolbarItem(placement: .primaryAction) {
                Button {
                    inspector.toggle()
                } label: {
                    Label(inspector ? "Hide Inspector" : "Show Inspector", systemImage: "rectangle.bottomthird.inset.filled")
                }
                .help(inspector ? "Hide Inspector (⌥⌘I)" : "Show Inspector (⌥⌘I)")
            }
            ToolbarItem(placement: .primaryAction) {
                Menu {
                    SessionActions(id: id)
                } label: {
                    Label("More", systemImage: "ellipsis")
                }
                .help("More")
            }
        }
    }

    /// "Back to the Summary", "Back to Search": where the button leads.
    static func backHelp(_ window: WindowState) -> String {
        let target = window.backTarget
        let place: String = switch target.page {
        case .sessions: "Sessions"
        case .search: "Search"
        case .stats: "Stats"
        case .claude: "Claude"
        case .now: "Now"
        case .primitives: "Primitives"
        case .artifacts: "Artifacts"
        case .compare: "Compare"
        case .session(let id): id == window.sessionID ? "the \(target.view.title)" : "the session you came from"
        }
        return "Back to \(place) (⌘[)"
    }

    @ViewBuilder private var notice: some View {
        if let text = store.notice {
            Text(text).font(.system(size: 12)).lineLimit(2)
                .padding(.horizontal, 12).padding(.vertical, 8)
                .background { Panel(shadow: palette.shadow, radius: 12, y: 6) }
                .padding(.bottom, 18)
                .onTapGesture { store.notice = nil }
                .task(id: text) {
                    try? await Task.sleep(for: .seconds(4))
                    if store.notice == text { store.notice = nil }
                }
                .transition(.opacity)
        }
    }
}

private struct WindowStateKey: FocusedValueKey {
    typealias Value = WindowState
}

extension FocusedValues {
    var windowState: WindowState? {
        get { self[WindowStateKey.self] }
        set { self[WindowStateKey.self] = newValue }
    }
}
