import SkitKit
import SwiftUI

/// The inspector: a drawer under every view of a session that shows the
/// selected node (NOTES, iteration 11: the bottom drawer, Juan's pick).
struct Drawer: View {
    @Environment(AppStore.self) private var store
    @Environment(WindowState.self) private var window
    @Environment(\.palette) private var palette
    @AppStorage(SettingsKey.inspectorHeight) private var height = 280.0
    var model: SessionModel
    var key: NodeKey
    @State private var dragStart: Double?

    var body: some View {
        let tabs = availableTabs
        let tab = tabs.contains(window.inspectorTab) ? window.inspectorTab : .details
        VStack(spacing: 0) {
            grip
            header(tabs: tabs, tab: tab)
            Rectangle().fill(palette.line).frame(height: 1)
            ScrollView {
                Group {
                    switch tab {
                    case .details: DrawerDetails(model: model, key: key)
                    case .io: DrawerIO(model: model, calls: calls, step: step)
                    case .note: DrawerNote(sessionID: model.doc.id, key: key).id(key)
                    }
                }
                .padding(.horizontal, 14).padding(.top, 12).padding(.bottom, 24)
                .frame(maxWidth: .infinity, alignment: .topLeading)
            }
        }
        .frame(height: height)
        .background(palette.panel2)
        .overlay(alignment: .top) { Rectangle().fill(palette.line).frame(height: 1) }
    }

    /// The tool calls the "Input and result" tab shows: the selected one, or the action's.
    private var calls: [ToolCall] {
        switch key {
        case .tool(let id): model.toolsByID[id].map { [$0] } ?? []
        case .action(let n): model.action(n).map { model.tools(of: $0) } ?? []
        case .work(let first): model.calls(inRun: first)
        case .step(let agent, let index): model.tools(ofStep: index, agent: agent)
        default: []
        }
    }

    /// The subagent step whose calls those are, when the selection is one.
    private var step: (agent: String, index: Int)? {
        if case .step(let agent, let index) = key { (agent, index) } else { nil }
    }

    private var availableTabs: [InspectorTab] {
        calls.isEmpty ? [.details, .note] : [.details, .io, .note]
    }

    private var grip: some View {
        Rectangle().fill(.clear).frame(height: 6)
            .overlay { Capsule().fill(palette.line2).frame(width: 36, height: 3) }
            .contentShape(Rectangle())
            .gesture(DragGesture(minimumDistance: 1, coordinateSpace: .global)
                .onChanged { value in
                    if dragStart == nil { dragStart = height }
                    height = min(640, max(140, (dragStart ?? height) - value.translation.height))
                }
                .onEnded { _ in dragStart = nil })
            .onHover { inside in if inside { NSCursor.resizeUpDown.push() } else { NSCursor.pop() } }
            .help("Drag to resize")
    }

    private func header(tabs: [InspectorTab], tab: InspectorTab) -> some View {
        let siblings = model.siblings(of: key)
        let position = siblings.firstIndex(of: key)
        return HStack(spacing: 8) {
            Picker("Tab", selection: Binding(get: { tab }, set: { window.inspectorTab = $0 })) {
                ForEach(tabs) { Text($0.title).tag($0) }
            }
            .pickerStyle(.segmented).labelsHidden().fixedSize()
            Badge(text: key.kindLabel, color: palette.accent)
            crumbs
            Spacer(minLength: 8)
            if window.sessionView != .transcript, model.itemID(for: key) != nil {
                Button("Show in Transcript") {
                    window.sessionView = .transcript
                    window.select(key, in: model)
                }
                .buttonStyle(.plain).font(.system(size: 12)).foregroundStyle(palette.accent)
            }
            actionDots
            Button { step(siblings, position, -1) } label: { Image(systemName: "chevron.left") }
                .disabled(position.map { $0 <= 0 } ?? true).help("Previous")
            Button { step(siblings, position, 1) } label: { Image(systemName: "chevron.right") }
                .disabled(position.map { $0 >= siblings.count - 1 } ?? true).help("Next")
            Button { window.selection = nil } label: { Image(systemName: "xmark") }.help("Close (esc)")
        }
        .buttonStyle(.borderless)
        .padding(.horizontal, 10).padding(.vertical, 6)
    }

    private func step(_ siblings: [NodeKey], _ position: Int?, _ by: Int) {
        guard let position, siblings.indices.contains(position + by) else { return }
        window.select(siblings[position + by], in: model)
    }

    /// turn › action › tool, each a way back up.
    private var crumbs: some View {
        HStack(spacing: 5) {
            ForEach(Array(path.enumerated()), id: \.offset) { i, crumb in
                if i > 0 { Text("›").foregroundStyle(palette.muted) }
                if crumb.key == key {
                    Text(crumb.label).fontWeight(.semibold)
                } else {
                    Button(crumb.label) { window.select(crumb.key, in: model) }.buttonStyle(.plain).foregroundStyle(palette.accent)
                }
            }
        }
        .font(.system(size: 12)).lineLimit(1)
    }

    private var path: [(label: String, key: NodeKey)] {
        switch key {
        case .turn(let n): return [("Turn \(n)", key)]
        case .action(let n):
            guard let action = model.action(n) else { return [] }
            return [("Turn \(action.turn)", .turn(action.turn)), ("Action \(n)", key)]
        case .tool(let id):
            guard let call = model.toolsByID[id] else { return [] }
            return [("Turn \(call.turn)", .turn(call.turn)), ("Action \(call.action)", .action(call.action)), (call.displayName, key)]
        case .subagent(let id):
            guard let call = model.subagent(id)?.toolUseId.flatMap({ model.toolsByID[$0] }) else { return [("Subagent", key)] }
            return [("Turn \(call.turn)", .turn(call.turn)), ("Action \(call.action)", .action(call.action)), ("Subagent", key)]
        case .compaction(let n): return [("Compaction \(n + 1)", key)]
        case .step(let agent, let index):
            guard let call = model.subagent(agent)?.toolUseId.flatMap({ model.toolsByID[$0] }) else { return [("Subagent", .subagent(agent)), ("Step \(index)", key)] }
            return [("Turn \(call.turn)", .turn(call.turn)), ("Action \(call.action)", .action(call.action)), ("Subagent", .subagent(agent)), ("Step \(index)", key)]
        case .file(let path): return [((path as NSString).lastPathComponent, key)]
        case .outside(let id): return [(model.outsideByID[id]?.name ?? id, key)]
        case .work(let first):
            guard let turn = model.action(first)?.turn else { return [] }
            let count = model.calls(inRun: first).count
            return [("Turn \(turn)", .turn(turn)), ("\(count) tool call\(count == 1 ? "" : "s")", key)]
        }
    }

    /// One dot per action of the turn; the current one filled.
    @ViewBuilder private var actionDots: some View {
        let current: Int? = switch key {
        case .action(let n): n
        case .tool(let id): model.toolsByID[id]?.action
        default: nil
        }
        if let current, let turn = model.action(current).flatMap({ model.turn($0.turn) }), turn.actionIndexes.count > 1, turn.actionIndexes.count <= 40 {
            HStack(spacing: 3) {
                ForEach(turn.actionIndexes, id: \.self) { index in
                    Circle().fill(index == current ? palette.accent : palette.muted2).frame(width: 6, height: 6)
                        .onTapGesture { window.select(.action(index), in: model) }
                        .help("Action \(index)")
                }
            }
        }
    }
}

// MARK: Note

/// A note on the selected node, kept by the engine in annotations.json.
private struct DrawerNote: View {
    @Environment(AppStore.self) private var store
    @Environment(\.palette) private var palette
    var sessionID: String
    var key: NodeKey
    @State private var edit = NoteEdit()

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            TextEditor(text: $edit.text)
                .font(.system(size: 13)).scrollContentBackground(.hidden)
                .padding(8).frame(minHeight: 110)
                .background(palette.panel, in: RoundedRectangle(cornerRadius: Metric.radius, style: .continuous))
            HStack {
                Text(edit.status(hint: "Add a note. It is saved with the session, on this Mac."))
                    .font(.system(size: 11.5)).foregroundStyle(edit.failed ? palette.err : palette.muted).lineLimit(2)
                Spacer()
                Button("Save") { save() }.disabled(!edit.dirty || edit.saving).keyboardShortcut("s", modifiers: .command)
            }
        }
        .onAppear {
            edit = NoteEdit(saved: store.annotation(sessionID).notes[key.noteKey] ?? "", unsaved: store.unsavedNote(sessionID, key: key.noteKey))
        }
        .onDisappear { if edit.dirty { save() } }
    }

    private func save() {
        let (id, noteKey, value) = (sessionID, key.noteKey, edit.text)
        edit.saving = true
        Task {
            let result = await store.setNote(id, key: noteKey, value)
            // The answer is for the note it was asked about. (Gone from the screen, the store has kept what failed.)
            if id == sessionID, noteKey == key.noteKey { edit.finish(result) }
        }
    }
}
