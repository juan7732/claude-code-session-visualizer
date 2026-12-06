import SkitKit
import SwiftUI

/// One row of the Transcript (mock: Chat+, NOTES iterations 10 and 11).
struct TranscriptRow: View {
    var model: SessionModel
    var item: TranscriptItem

    var body: some View {
        switch item {
        case .gap(_, let seconds): GapRule(seconds: seconds)
        case .compaction(let n): CompactionLine(model: model, index: n)
        case .prompt(let turn): PromptCard(model: model, turn: turn)
        case .systemTurn(let turn): SystemLine(model: model, turn: turn)
        case .action(let n): ActionBlock(model: model, index: n)
        case .event(let n): EventLine(model: model, index: n)
        case .turnEnd(let turn): TurnEndLine(model: model, turn: turn)
        case .work(let turn, let actions): WorkRow(model: model, turn: turn, actions: actions)
        }
    }
}

/// "21m later" between two turns.
private struct GapRule: View {
    @Environment(\.palette) private var palette
    var seconds: TimeInterval

    var body: some View {
        HStack(spacing: 10) {
            Rectangle().fill(palette.line2).frame(height: 1)
            Text("\(SessionModel.duration(seconds)) later").font(.label(11)).foregroundStyle(palette.muted).fixedSize()
            Rectangle().fill(palette.line2).frame(height: 1)
        }
        .padding(.top, 22).padding(.bottom, 14)
        .accessibilityElement(children: .combine)
    }
}

private struct CompactionLine: View {
    @Environment(WindowState.self) private var window
    @Environment(\.palette) private var palette
    var model: SessionModel
    var index: Int

    var body: some View {
        let cut = model.doc.compactions[index]
        let selected = window.selection == .compaction(index)
        HStack(spacing: 8) {
            Image(systemName: "scissors").font(.system(size: 11))
            Text("Context compacted (\(cut.metadata?.trigger ?? "auto")) · \(Format.tokens(cut.metadata?.preTokens ?? 0)) → \(Format.tokens(cut.metadata?.postTokens ?? 0)) · the model continued from a summary")
                .font(.system(size: 12))
            Spacer(minLength: 0)
        }
        .foregroundStyle(palette.warn)
        .padding(.horizontal, 12).padding(.vertical, 8)
        .background(selected ? palette.warn.opacity(0.14) : .clear, in: RoundedRectangle(cornerRadius: Metric.radius, style: .continuous))
        .overlay(RoundedRectangle(cornerRadius: Metric.radius, style: .continuous).strokeBorder(palette.warn, style: StrokeStyle(lineWidth: 1, dash: [4, 3])))
        .focusRing(.compaction(index))
        .padding(.vertical, 14)
        .contentShape(Rectangle())
        .onTapGesture { window.select(.compaction(index), in: model, scroll: false) }
    }
}

/// What the human asked: a card with a dark leading edge.
private struct PromptCard: View {
    @Environment(AppStore.self) private var store
    @Environment(WindowState.self) private var window
    @Environment(\.palette) private var palette
    var model: SessionModel
    var turn: Int

    var body: some View {
        let key = NodeKey.turn(turn)
        let prompt = model.prompt(ofTurn: turn)
        let text = prompt?.text ?? ""
        let long = text.count > 700
        let expanded = window.transcript.open.contains(key)
        let selected = window.selection == key
        VStack(alignment: .leading, spacing: 6) {
            HStack(spacing: 7) {
                Image(systemName: "person.fill").font(.system(size: 10)).foregroundStyle(palette.bg)
                    .frame(width: 18, height: 18).background(palette.ink, in: RoundedRectangle(cornerRadius: 5))
                Text("You").font(.system(size: 12, weight: .semibold))
                Text(who(prompt)).font(.label(11)).foregroundStyle(palette.muted)
                if model.turn(turn)?.rewound == true { Badge(text: "↩ rewound", color: palette.warn) }
            }
            Text(InlineText(palette: palette, query: window.transcript.highlightQuery).attributed(text, markdown: false))
                .font(.system(size: 13.5)).lineSpacing(3).textSelection(.enabled)
                .frame(maxWidth: .infinity, maxHeight: long && !expanded ? 220 : nil, alignment: .topLeading)
                .clipped()
                .mask {
                    if long && !expanded {
                        LinearGradient(stops: [.init(color: .black, location: 0.7), .init(color: .clear, location: 1)], startPoint: .top, endPoint: .bottom)
                    } else {
                        Rectangle()
                    }
                }
            if long {
                Button(expanded ? "Show less" : "Show more") { window.transcript.open.formSymmetricDifference([key]) }
                    .buttonStyle(.plain).font(.system(size: 12)).foregroundStyle(palette.accent)
            }
            NoteChip(sessionID: model.doc.id, key: key)
        }
        .padding(.leading, 14).padding(.trailing, 14).padding(.top, 10).padding(.bottom, 12)
        .background {
            RoundedRectangle(cornerRadius: 16, style: .continuous).fill(selected ? palette.accentSoft : palette.panel)
                .background { Panel(shadow: palette.shadow.opacity(0.5), radius: 9, y: 6) }
        }
        .overlay(alignment: .leading) {
            UnevenRoundedRectangle(topLeadingRadius: 16, bottomLeadingRadius: 16).fill(palette.ink).frame(width: 4)
        }
        .focusRing(key, radius: 16)
        .padding(.top, 6).padding(.bottom, 10)
        .contentShape(Rectangle())
        .onTapGesture { window.select(key, in: model, scroll: false) }
        .nodeMenu(key, model: model)
    }

    private func who(_ prompt: Prompt?) -> String {
        var parts = [prompt.map { $0.at.formatted(date: .omitted, time: .shortened) } ?? "", "turn \(turn)"]
        if let images = prompt?.images, images > 0 { parts.append("\(images) image\(images == 1 ? "" : "s")") }
        return parts.joined(separator: " · ")
    }
}

/// A turn nobody typed: a task notification or a hook made the agent act again.
private struct SystemLine: View {
    @Environment(WindowState.self) private var window
    @Environment(\.palette) private var palette
    var model: SessionModel
    var turn: Int

    var body: some View {
        let key = NodeKey.turn(turn)
        let t = model.turn(turn)
        // The background task this turn picks up, when its first action reads one.
        let task = t?.actionIndexes.compactMap { model.action($0) }.flatMap { model.tools(of: $0) }.compactMap { model.tasksByPickup[$0.id] }.first
        let inferred = t?.inferred == true
        let whoLabel = inferred ? "Resumed turn (inferred)" : SessionModel.originLabel(t?.origin ?? "system")
        let detailText = inferred
            ? "earlier prompt was in the previous session; turn boundary inferred"
            : (task.map { "background task \($0.id) finished\($0.label.map { " (\($0))" } ?? ""), the agent picks it up" } ?? "the agent continued on its own")
        HStack(spacing: 8) {
            Image(systemName: "clock.arrow.circlepath").font(.system(size: 11)).foregroundStyle(palette.ctx)
            (Text(whoLabel).fontWeight(.semibold).foregroundStyle(palette.ink)
                + Text(" · \(t?.startAt.formatted(date: .omitted, time: .shortened) ?? "") · ")
                + Text(detailText))
                .font(.system(size: 12)).foregroundStyle(palette.ink2).lineLimit(2)
            Spacer(minLength: 0)
        }
        .padding(.horizontal, 12).padding(.vertical, 7)
        .background(window.selection == key ? palette.accentSoft : palette.panel2, in: RoundedRectangle(cornerRadius: Metric.radius, style: .continuous))
        .overlay(RoundedRectangle(cornerRadius: Metric.radius, style: .continuous).strokeBorder(palette.line2, style: StrokeStyle(lineWidth: 1, dash: [4, 3])))
        .focusRing(key)
        .padding(.vertical, 10)
        .contentShape(Rectangle())
        .onTapGesture { window.select(key, in: model, scroll: false) }
        .nodeMenu(key, model: model)
    }
}

/// One action: what the model thought, wrote and called.
private struct ActionBlock: View {
    @Environment(AppStore.self) private var store
    @Environment(WindowState.self) private var window
    @Environment(\.palette) private var palette
    @AppStorage(SettingsKey.showThinking) private var showThinking = true
    var model: SessionModel
    var index: Int
    @State private var hover = false

    var body: some View {
        let key = NodeKey.action(index)
        if let action = model.action(index) {
            let state = window.transcript
            // In a folded turn the calls are in the run's line below; the words stay.
            let tools = state.folded.contains(action.turn) ? [] : model.tools(of: action)
            let first = model.turn(action.turn)?.actionIndexes.first == index
            VStack(alignment: .leading, spacing: 0) {
                if first {
                    HStack(spacing: 8) {
                        Text("Claude · \(action.at.formatted(date: .omitted, time: .shortened))").font(.label(11)).foregroundStyle(palette.muted)
                        if action.rewound == true { Badge(text: "↩ rewound", color: palette.warn) }
                        Spacer()
                    }
                    .padding(.top, 10).padding(.bottom, 4)
                }
                ForEach(model.handbacksByAction[index] ?? [], id: \.agentId) { handback in
                    HandbackNote(model: model, handback: handback)
                }
                if action.synthetic == true {
                    Label(action.text.isEmpty ? "Claude Code wrote this, not the model" : SessionModel.firstLine(action.text, max: 200), systemImage: "exclamationmark.triangle")
                        .font(.system(size: 12)).foregroundStyle(action.syntheticKind == "api_error" ? palette.err : palette.muted)
                        .padding(.vertical, 4)
                } else {
                    // What the action wrote was read and split into blocks when the model was built, not here at every redraw.
                    let prose = model.prose(index) ?? SessionModel.Prose()
                    if showThinking, !prose.thinking.isEmpty { thought(prose, state) }
                    if prose.hasWords {
                        MarkdownText(blocks: prose.blocks, query: state.highlightQuery)
                            .padding(.leading, model.said.contains(index) ? 10 : 0)
                            .overlay(alignment: .leading) {
                                if model.said.contains(index) { Rectangle().fill(palette.ink).frame(width: 3) }
                            }
                            .padding(.top, 2).padding(.bottom, 6)
                    }
                }
                if tools.count > 1 {
                    VStack(alignment: .leading, spacing: 0) {
                        Text("\(tools.count) TOOL CALLS IN PARALLEL").font(.caps).tracking(0.9).foregroundStyle(palette.muted).padding(.vertical, 2)
                        ForEach(tools) { ToolRow(model: model, call: $0) }
                    }
                    .padding(.leading, 10)
                    .overlay(alignment: .leading) { Rectangle().fill(palette.line2).frame(width: 2) }
                    .padding(.vertical, 6)
                } else {
                    ForEach(tools) { ToolRow(model: model, call: $0) }
                }
                NoteChip(sessionID: model.doc.id, key: key)
            }
            .padding(.leading, 2).padding(.trailing, 36).padding(.top, 4).padding(.bottom, 2)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(window.selection == key ? palette.accentSoft : (hover ? palette.panel : .clear), in: RoundedRectangle(cornerRadius: Metric.radius, style: .continuous))
            .overlay(alignment: .topTrailing) {
                Text("#\(index)").font(.system(size: 10, design: .monospaced)).foregroundStyle(palette.muted2)
                    .padding(.top, first ? 14 : 6).padding(.trailing, 8)
                    .opacity(hover || first || window.selection == key ? 1 : 0)
            }
            .focusRing(key)
            .padding(.vertical, 2)
            .contentShape(Rectangle())
            .onHover { hover = $0 }
            .onTapGesture { window.select(key, in: model, scroll: false) }
            .nodeMenu(key, model: model)
        }
    }

    private func thought(_ prose: SessionModel.Prose, _ state: TranscriptState) -> some View {
        let open = state.openThoughts.contains(index)
        return HStack(alignment: .firstTextBaseline, spacing: 6) {
            Image(systemName: "bubble.left").font(.system(size: 10))
            Text(InlineText(palette: palette, query: state.highlightQuery).attributed(open ? prose.thinking : prose.thinkingLine, markdown: false))
                .italic().lineSpacing(2).textSelection(.enabled)
            Spacer(minLength: 0)
        }
        .font(.system(size: 12)).foregroundStyle(open ? palette.ink2 : palette.muted)
        .padding(.vertical, 4)
        .contentShape(Rectangle())
        .onTapGesture { state.openThoughts.formSymmetricDifference([index]) }
        .help(open ? "Fold the thinking" : "Show the whole thinking")
    }
}

/// A subagent coming back into the turn that used it.
private struct HandbackNote: View {
    @Environment(WindowState.self) private var window
    @Environment(\.palette) private var palette
    var model: SessionModel
    var handback: Relations.Handback

    var body: some View {
        let sub = model.subagent(handback.agentId)
        HStack(alignment: .firstTextBaseline, spacing: 7) {
            Image(systemName: "arrow.uturn.backward").font(.system(size: 10))
            Text("Subagent “\(sub?.meta?.description ?? handback.agentId)” handed back: \(SessionModel.firstLine(handback.message ?? "done", max: 160))")
                .font(.system(size: 12))
            Button("open") { window.select(.subagent(handback.agentId), in: model) }.buttonStyle(.plain).font(.system(size: 12)).underline()
            Spacer(minLength: 0)
        }
        .foregroundStyle(palette.warn)
        .padding(.horizontal, 10).padding(.vertical, 6)
        .background(palette.warn.opacity(0.14), in: RoundedRectangle(cornerRadius: Metric.radius, style: .continuous))
        .padding(.top, 8).padding(.bottom, 4)
    }
}

/// An API error, or a message Claude Code wrote itself.
private struct EventLine: View {
    @Environment(\.palette) private var palette
    var model: SessionModel
    var index: Int

    var body: some View {
        let event = model.relations.events[index]
        let error = event.kind.contains("api_error")
        HStack(spacing: 8) {
            Image(systemName: error ? "exclamationmark.triangle" : "info.circle").font(.system(size: 11))
            Text((error ? "API error, retried by Claude Code" : "Claude Code") + (event.message.map { " · " + SessionModel.firstLine($0, max: 140) } ?? ""))
                .font(.system(size: 12)).lineLimit(1)
            Spacer(minLength: 6)
            Text(event.at.formatted(date: .omitted, time: .shortened)).font(.label(11))
        }
        .foregroundStyle(error ? palette.err : palette.muted)
        .padding(.horizontal, 12).padding(.vertical, 5)
    }
}

private struct TurnEndLine: View {
    @Environment(\.palette) private var palette
    var model: SessionModel
    var turn: Int

    var body: some View {
        if let t = model.turn(turn) {
            HStack(spacing: 8) {
                Text("↳").foregroundStyle(palette.ink)
                Text("TURN \(turn) ENDED · \(t.actionIndexes.count) ACTION\(t.actionIndexes.count == 1 ? "" : "S") · \(t.toolCalls) TOOL CALL\(t.toolCalls == 1 ? "" : "S") · \(SessionModel.duration(t.duration).uppercased())")
                    .tracking(0.6)
            }
            .font(.caps).foregroundStyle(palette.muted)
            .padding(.top, 6)
        }
    }
}
