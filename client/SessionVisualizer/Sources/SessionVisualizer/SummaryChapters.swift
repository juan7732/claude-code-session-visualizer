import SkitKit
import SwiftUI

/// Explicit chapters extracted from `update_steps`, `update_focus`, or `TodoWrite` (#18):
/// status, duration bar, actions, output tokens, API-equivalent cost, and click-to-jump.
struct ChaptersCard: View {
    @Environment(WindowState.self) private var window
    @Environment(\.palette) private var palette
    var model: SessionModel

    var body: some View {
        let chapters = model.relations.chapters
        let maxSeconds = max(1, chapters.map(\.seconds).max() ?? 1)
        let doneCount = chapters.filter { $0.status == "done" }.count
        VStack(alignment: .leading, spacing: 8) {
            HStack(alignment: .firstTextBaseline) {
                Text("CHAPTERS").font(.caps).tracking(0.9).foregroundStyle(palette.muted)
                Text("\(doneCount) of \(chapters.count) done").font(.label(11.5)).foregroundStyle(palette.muted)
                Spacer()
                Text("bar = active model + tool time").font(.system(size: 11)).foregroundStyle(palette.muted)
            }
            VStack(spacing: 0) {
                ForEach(chapters) { chapter in
                    ChapterRow(chapter: chapter, maxSeconds: maxSeconds, selected: chapter.startAction >= 0 && window.selection == .action(chapter.startAction)) {
                        guard chapter.startAction >= 0 else { return }
                        window.select(.action(chapter.startAction), in: model)
                    } reveal: {
                        guard chapter.startAction >= 0 else { return }
                        window.reveal(.action(chapter.startAction), in: model)
                    }
                    if chapter.index != chapters.last?.index {
                        Rectangle().fill(palette.line).frame(height: 1).padding(.leading, 28)
                    }
                }
            }
            .background(palette.panel, in: RoundedRectangle(cornerRadius: Metric.radius, style: .continuous))
            .overlay(RoundedRectangle(cornerRadius: Metric.radius, style: .continuous).stroke(palette.line))
        }
    }
}

private struct ChapterRow: View {
    @Environment(\.palette) private var palette
    var chapter: Relations.Chapter
    var maxSeconds: Double
    var selected: Bool
    var select: () -> Void
    var reveal: () -> Void
    @State private var hover = false

    private var statusLook: (symbol: String, color: Color) {
        switch chapter.status {
        case "done": ("checkmark.circle.fill", palette.ok)
        case "in_progress": ("play.circle.fill", palette.accent)
        case "failed": ("xmark.circle.fill", palette.err)
        case "skipped": ("minus.circle", palette.muted)
        default: ("circle", palette.muted)
        }
    }

    var body: some View {
        let look = statusLook
        let started = chapter.startAction >= 0
        HStack(alignment: .center, spacing: 10) {
            Image(systemName: look.symbol)
                .font(.system(size: 12.5))
                .foregroundStyle(look.color)
                .frame(width: 16)
            VStack(alignment: .leading, spacing: 2) {
                Text(chapter.title)
                    .font(.system(size: 12.5, weight: chapter.status == "in_progress" ? .semibold : .regular))
                    .foregroundStyle(started ? palette.ink : palette.muted)
                    .lineLimit(1)
                if !chapter.focus.isEmpty, chapter.kind != "focus" {
                    Text(chapter.focus.joined(separator: " → "))
                        .font(.system(size: 11))
                        .foregroundStyle(palette.muted)
                        .lineLimit(1)
                }
            }
            Spacer(minLength: 8)
            if started {
                let sharePct = Int((min(1, chapter.seconds / maxSeconds) * 100).rounded())
                GeometryReader { geo in
                    let w = max(3, geo.size.width * CGFloat(min(1, chapter.seconds / maxSeconds)))
                    ZStack(alignment: .leading) {
                        Capsule().fill(palette.line).frame(height: 5)
                        Capsule().fill(look.color.opacity(0.85)).frame(width: w, height: 5)
                    }
                    .frame(maxHeight: .infinity)
                }
                .frame(width: 72, height: 12)
                .help("Active duration relative to the longest chapter (\(sharePct)%), colored by step status (\(chapter.status.replacingOccurrences(of: "_", with: " ")))")
                HStack(spacing: 10) {
                    Text(SessionModel.duration(chapter.seconds) + " active").frame(width: 84, alignment: .trailing)
                    Text("\(chapter.actions) action\(chapter.actions == 1 ? "" : "s")").frame(width: 72, alignment: .trailing)
                    Text("out " + Format.tokens(chapter.outputTokens)).frame(width: 64, alignment: .trailing)
                    if let cost = chapter.costUsd {
                        Text(Format.money(cost)).frame(width: 48, alignment: .trailing)
                    }
                }
                .font(.system(size: 11, design: .monospaced))
                .foregroundStyle(palette.muted)
            } else {
                Text(chapter.status).font(.system(size: 11, design: .monospaced)).foregroundStyle(palette.muted)
            }
        }
        .padding(.horizontal, 12).padding(.vertical, 8)
        .background(selected ? palette.accentSoft : (hover && started ? palette.bg.opacity(0.55) : .clear))
        .contentShape(Rectangle())
        .onHover { hover = $0 }
        .onTapGesture(count: 2, perform: reveal)
        .onTapGesture(perform: select)
        .help(started
              ? "\(SessionModel.duration(chapter.seconds)) of active model + tool time across \(chapter.actions) action\(chapter.actions == 1 ? "" : "s") (#\(chapter.startAction)–#\(chapter.endAction)) · Click to inspect, double-click to open in Transcript"
              : "Pending step (no actions recorded yet)")
    }
}

/// Antigravity `/swarm` overview card (#20): coordinator `plan.json` goal and
/// outcome threads, worker roster with model/post counts, peer `@mention` count,
/// and `Screenshot:` timeline markers.
struct SwarmCard: View {
    @Environment(WindowState.self) private var window
    @Environment(\.palette) private var palette
    var model: SessionModel
    var swarm: Relations.Swarm

    var body: some View {
        let peerCount = swarm.edges.filter { $0.fromAgentId != nil && $0.toAgentId != nil }.count
        VStack(alignment: .leading, spacing: 8) {
            HStack(alignment: .firstTextBaseline, spacing: 8) {
                Text("SWARM").font(.caps).tracking(0.9).foregroundStyle(palette.muted)
                if let title = swarm.title, !title.isEmpty {
                    Text(title).font(.system(size: 12.5, weight: .semibold)).foregroundStyle(palette.ink)
                }
                Text("· \(swarm.members.count) worker\(swarm.members.count == 1 ? "" : "s") · \(swarm.posts.count) board post\(swarm.posts.count == 1 ? "" : "s")"
                    + (peerCount > 0 ? " · \(peerCount) peer @mention\(peerCount == 1 ? "" : "s")" : ""))
                    .font(.label(11.5)).foregroundStyle(palette.muted)
                Spacer()
                Button("Open Canvas") { window.sessionView = .canvas }
                    .buttonStyle(.plain).font(.system(size: 12)).foregroundStyle(palette.accent)
            }
            VStack(alignment: .leading, spacing: 12) {
                if let goal = swarm.goal {
                    VStack(alignment: .leading, spacing: 2) {
                        Text(goal.title).font(.system(size: 13, weight: .medium))
                        if let line = goal.line, !line.isEmpty {
                            Text(line).font(.system(size: 12)).foregroundStyle(palette.muted)
                        }
                    }
                }
                if !swarm.threads.isEmpty {
                    HStack(alignment: .top, spacing: 8) {
                        ForEach(swarm.threads) { thread in
                            VStack(alignment: .leading, spacing: 4) {
                                Text(thread.title).font(.system(size: 12, weight: .semibold))
                                if let g = thread.goal, !g.isEmpty {
                                    Text(g).font(.system(size: 11.5)).foregroundStyle(palette.muted).lineLimit(2)
                                }
                                if !thread.tasks.isEmpty {
                                    Text(thread.tasks.map { "@" + $0 }.joined(separator: "  "))
                                        .font(.system(size: 11, design: .monospaced)).foregroundStyle(palette.plug)
                                }
                            }
                            .padding(9)
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .background(palette.panel2.opacity(0.45), in: RoundedRectangle(cornerRadius: 6, style: .continuous))
                        }
                    }
                }
                if !swarm.members.isEmpty {
                    VStack(spacing: 0) {
                        ForEach(Array(swarm.members.enumerated()), id: \.element.id) { idx, member in
                            SwarmMemberRow(member: member, selected: member.agentId.map { window.selection == .subagent($0) } ?? false) {
                                if let aid = member.agentId {
                                    window.select(.subagent(aid), in: model)
                                } else if let spawn = member.spawn, !spawn.toolId.isEmpty {
                                    window.select(.action(spawn.action), in: model)
                                }
                            }
                            if idx + 1 < swarm.members.count {
                                Rectangle().fill(palette.line).frame(height: 1)
                            }
                        }
                    }
                    .overlay(RoundedRectangle(cornerRadius: 6, style: .continuous).stroke(palette.line))
                }
                if !swarm.screenshots.isEmpty {
                    VStack(alignment: .leading, spacing: 4) {
                        Text("SCREENSHOTS").font(.caps).tracking(0.8).foregroundStyle(palette.muted)
                        ForEach(Array(swarm.screenshots.enumerated()), id: \.offset) { _, shot in
                            HStack(spacing: 8) {
                                Image(systemName: "camera.viewfinder").font(.system(size: 11)).foregroundStyle(palette.plug)
                                Text("@" + shot.from).font(.system(size: 11, design: .monospaced)).foregroundStyle(palette.ink2)
                                if let cap = shot.caption, !cap.isEmpty {
                                    Text(cap).font(.system(size: 12)).lineLimit(1)
                                }
                                Spacer(minLength: 8)
                                Text(Format.middleEllipsis(Format.homeRelative(shot.path), max: 42))
                                    .font(.system(size: 11, design: .monospaced)).foregroundStyle(palette.muted)
                                    .help(shot.path)
                            }
                        }
                    }
                }
            }
            .padding(12)
            .background(palette.panel, in: RoundedRectangle(cornerRadius: Metric.radius, style: .continuous))
            .overlay(RoundedRectangle(cornerRadius: Metric.radius, style: .continuous).stroke(palette.line))
        }
    }
}

private struct SwarmMemberRow: View {
    @Environment(\.palette) private var palette
    var member: Relations.Swarm.Member
    var selected: Bool
    var action: () -> Void
    @State private var hover = false

    var body: some View {
        let summary = (member.task?.isEmpty == false ? member.task : member.brief) ?? ""
        HStack(spacing: 10) {
            Text("@" + member.name)
                .font(.system(size: 12, weight: .medium, design: .monospaced))
                .foregroundStyle(palette.warn)
                .frame(width: 110, alignment: .leading)
                .lineLimit(1)
            if let m = member.model, !m.isEmpty {
                Badge(text: m, color: palette.accent)
            }
            if let ws = member.workspace, !ws.isEmpty, ws != "inherit" {
                Badge(text: ws, color: palette.ctx)
            }
            Text(summary).font(.system(size: 12)).foregroundStyle(palette.ink2).lineLimit(1)
            Spacer(minLength: 8)
            if member.killed == true {
                Text("ended").font(.system(size: 10.5, design: .monospaced)).foregroundStyle(palette.muted)
            }
            Text("\(member.posts) post\(member.posts == 1 ? "" : "s")")
                .font(.system(size: 11, design: .monospaced)).foregroundStyle(palette.muted)
        }
        .padding(.horizontal, 10).padding(.vertical, 7)
        .background(selected ? palette.accentSoft : (hover ? palette.bg.opacity(0.55) : .clear))
        .contentShape(Rectangle())
        .onHover { hover = $0 }
        .onTapGesture(perform: action)
    }
}
