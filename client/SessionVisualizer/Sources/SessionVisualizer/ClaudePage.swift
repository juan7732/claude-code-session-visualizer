import SkitKit
import SwiftUI

/// Claude Code on this Mac (mock: `#/claude`): what is set and where it comes
/// from, which experiments this install is in, the cached flags, the projects
/// it knows, memory files and skills. Read-only: the engine reads Claude
/// Code's own files and never copies the account, tokens or ids.
struct ClaudePage: View {
    @Environment(AppStore.self) private var store
    @Environment(WindowState.self) private var window
    @Environment(\.palette) var palette

    var body: some View {
        let state = window.claude
        VStack(alignment: .leading, spacing: 0) {
            VStack(alignment: .leading, spacing: 10) {
                HStack(alignment: .firstTextBaseline, spacing: 14) {
                    Text("Harnesses on this Mac").font(.display(28))
                    Picker("Harness", selection: Binding(get: { state.harness }, set: { state.harness = $0 })) {
                        Text("Claude Code").tag("claude")
                        Text("Antigravity").tag("antigravity")
                    }
                    .pickerStyle(.segmented).labelsHidden().fixedSize()
                }
                if state.harness == "antigravity" {
                    antigravityHeader(state)
                } else {
                    switch store.claude {
                    case .loaded(let snapshot):
                        Text(Self.stamp(snapshot, readAt: store.claudeReadAt)).font(.system(size: 13)).foregroundStyle(palette.muted)
                        HStack(spacing: 12) {
                            Picker("Show", selection: Binding(get: { state.tab }, set: { state.tab = $0 })) {
                                Text("Experiments \(snapshot.experiments.count)").tag(ClaudeTab.experiments)
                                Text("Settings \(snapshot.effective.count)").tag(ClaudeTab.settings)
                                Text("Flags \(snapshot.flags.count)").tag(ClaudeTab.flags)
                                Text("Projects \(snapshot.projects.count)").tag(ClaudeTab.projects)
                                Text("Memory and skills").tag(ClaudeTab.memory)
                                Text("State").tag(ClaudeTab.state)
                            }
                            .pickerStyle(.segmented).labelsHidden().fixedSize()
                            Spacer()
                            filterBox(state)
                        }
                    case .failed(let why):
                        Text(why).foregroundStyle(palette.err)
                    case .loading, nil:
                        ProgressView().controlSize(.small)
                    }
                }
            }
            .frame(maxWidth: Metric.wideColumn, alignment: .leading)
            .padding(.horizontal, 28).padding(.top, 22).padding(.bottom, 12)
            .frame(maxWidth: .infinity)
            if state.harness == "antigravity" {
                if case .loaded(let agSnap) = store.antigravity {
                    ScrollView {
                        LazyVStack(alignment: .leading, spacing: 0) {
                            antigravityList(agSnap, state)
                        }
                        .padding(.horizontal, 14).padding(.vertical, 12)
                        .background { Panel(shadow: palette.shadow.opacity(0.6), radius: 9, y: 6) }
                        .frame(maxWidth: Metric.wideColumn, alignment: .leading)
                        .padding(.horizontal, 28).padding(.bottom, 60)
                        .frame(maxWidth: .infinity)
                    }
                }
            } else if case .loaded(let snapshot) = store.claude {
                ScrollView {
                    // One lazy stack: the flags alone are over a thousand rows.
                    LazyVStack(alignment: .leading, spacing: 0) {
                        list(snapshot, state)
                    }
                    .padding(.horizontal, 14).padding(.vertical, 12)
                    .background { Panel(shadow: palette.shadow.opacity(0.6), radius: 9, y: 6) }
                    .frame(maxWidth: Metric.wideColumn, alignment: .leading)
                    .padding(.horizontal, 28).padding(.bottom, 60)
                    .frame(maxWidth: .infinity)
                }
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .top)
        .background(palette.bg)
        .task {
            await store.loadClaude()
            await store.loadAntigravity()
        }
    }

    private func filterBox(_ state: ClaudeState) -> some View {
        HStack(spacing: 6) {
            Image(systemName: "magnifyingglass").font(.system(size: 11)).foregroundStyle(palette.muted)
            TextField("Filter by name, id or value", text: Binding(get: { state.filter }, set: { state.filter = $0 }))
                .textFieldStyle(.plain).font(.system(size: 12.5))
        }
        .padding(.horizontal, 10).padding(.vertical, 6).frame(width: 260)
        .background(palette.panel, in: RoundedRectangle(cornerRadius: 9, style: .continuous))
    }

    @ViewBuilder private func antigravityHeader(_ state: ClaudeState) -> some View {
        switch store.antigravity {
        case .loaded(let snap):
            Text(Self.antigravityStamp(snap, readAt: store.antigravityReadAt)).font(.system(size: 13)).foregroundStyle(palette.muted)
            HStack(spacing: 12) {
                Picker("Show", selection: Binding(get: { state.agTab }, set: { state.agTab = $0 })) {
                    Text("Daemons & Settings").tag(AntigravityTab.daemons)
                    Text("Plugins \(snap.plugins.count)").tag(AntigravityTab.plugins)
                    Text("MCP Servers \(snap.mcpServers.count)").tag(AntigravityTab.mcp)
                    Text("Projects \(snap.projects.count)").tag(AntigravityTab.projects)
                    Text("Instructions & Skills").tag(AntigravityTab.instructions)
                }
                .pickerStyle(.segmented).labelsHidden().fixedSize()
                Spacer()
                filterBox(state)
            }
        case .failed(let why):
            Text(why).foregroundStyle(palette.err)
        case .loading, nil:
            ProgressView().controlSize(.small)
        }
    }

    static func antigravityStamp(_ snap: AntigravitySnapshot, readAt: Date?) -> String {
        var parts = [
            "\(Format.homeRelative(snap.appDataDir)) & \(Format.homeRelative(snap.configDir))",
            "\(snap.conversations) conversation\(snap.conversations == 1 ? "" : "s") on disk",
            "Read-only (credentials redacted)",
        ]
        if let readAt { parts.append("read " + Format.dateTime(readAt)) }
        return parts.joined(separator: " · ")
    }

    static func stamp(_ snapshot: ClaudeSnapshot, readAt: Date?) -> String {
        var parts = ["What is set, where it comes from, and which experiments this install is in. Read-only"]
        if let readAt { parts.append("read " + Format.dateTime(readAt)) }
        if let flags = snapshot.flagsCachedAt { parts.append("flags cached " + Format.dateTime(flags)) }
        return parts.joined(separator: " · ")
    }

    @ViewBuilder private func list(_ snapshot: ClaudeSnapshot, _ state: ClaudeState) -> some View {
        let needle = state.filter.trimmingCharacters(in: .whitespaces).lowercased()
        switch state.tab {
        case .experiments:
            let rows = snapshot.experiments.filter { ClaudeContent.matches(needle, $0.experimentId, $0.flag, $0.value.compact) }
            HStack {
                Heading("Experiment assignments")
                Spacer()
                Button("copy all as id=variation") { Exporter.copy(snapshot.experiments.map(ClaudeContent.assignment).joined(separator: "\n")) }
                    .buttonStyle(.plain).foregroundStyle(palette.accent).font(.system(size: 12))
            }
            Columns(cells: [("EXPERIMENT ID", nil), ("FLAG IT DRIVES", 260), ("VARIATION", 90), ("VALUE IN EFFECT", 330), ("", 40)], header: true)
            ForEach(Array(rows.enumerated()), id: \.element.experimentId) { index, row in
                Line(index: index) {
                    HStack(spacing: 8) {
                        Text(row.experimentId).font(.system(size: 12, weight: .semibold, design: .monospaced)).lineLimit(1).textSelection(.enabled)
                        if !ClaudeContent.sameName(row.experimentId, row.flag) { Badge(text: "different name", color: palette.warn) }
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                    Text(row.flag).font(.system(size: 12, design: .monospaced)).foregroundStyle(palette.ink2).lineLimit(1).frame(width: 260, alignment: .leading)
                    Text(row.variationId == 0 ? "0 · control" : "\(row.variationId)").font(.system(size: 12.5)).frame(width: 90, alignment: .trailing)
                    ValueText(value: row.value).frame(width: 330, alignment: .leading)
                    Button("copy") { Exporter.copy(ClaudeContent.assignment(row)) }.buttonStyle(.plain).foregroundStyle(palette.accent).font(.system(size: 12)).frame(width: 40, alignment: .trailing)
                }
            }
            Note("These are the assignments Claude Code cached in ~/.claude.json. Variation 0 is the control group. When a session misbehaves, the id and the variation here are what to quote in a report. The app only reads; it cannot change an assignment.")
        case .settings:
            let rows = snapshot.effective.filter { ClaudeContent.matches(needle, $0.key, $0.value.compact, $0.from) }
            Heading("Settings in effect")
            Columns(cells: [("KEY", 300), ("VALUE", nil), ("FROM", 150), ("OVERRIDES", 190)], header: true)
            ForEach(Array(rows.enumerated()), id: \.element.key) { index, row in
                Line(index: index) {
                    Text(row.key).font(.system(size: 12, weight: .semibold, design: .monospaced)).lineLimit(1).frame(width: 300, alignment: .leading).textSelection(.enabled)
                    ValueText(value: row.value).frame(maxWidth: .infinity, alignment: .leading)
                    Text(row.from).font(.system(size: 12.5)).foregroundStyle(palette.ink2).lineLimit(1).frame(width: 150, alignment: .leading)
                    Text(row.also.joined(separator: ", ")).font(.system(size: 12)).foregroundStyle(palette.muted).lineLimit(1).frame(width: 190, alignment: .leading)
                }
            }
            Heading("Layers, lowest precedence first").padding(.top, 14)
            ForEach(Array(snapshot.layers.enumerated()), id: \.element.path) { index, layer in
                Line(index: index) {
                    Badge(text: layer.exists ? "present" : "absent", color: layer.exists ? palette.ok : palette.muted).frame(width: 80, alignment: .leading)
                    Text(layer.name).font(.system(size: 12.5, weight: .semibold)).frame(width: 190, alignment: .leading)
                    Text(Format.homeRelative(layer.path)).font(.system(size: 11.5, design: .monospaced)).foregroundStyle(palette.ink2).lineLimit(1).truncationMode(.middle).frame(maxWidth: .infinity, alignment: .leading)
                    Text(layer.modified.map { Format.dateTime($0) } ?? "").font(.system(size: 12)).foregroundStyle(palette.muted).frame(width: 130, alignment: .trailing)
                }
            }
            Note("Managed policy and command-line flags cannot be read from here.")
        case .flags:
            let rows = snapshot.flags.filter { ClaudeContent.matches(needle, $0.key, $0.value.compact) }
            Heading(needle.isEmpty ? "Cached feature flags" : "\(rows.count) of \(snapshot.flags.count) flags")
            Columns(cells: [("FLAG", 420), ("VALUE", nil)], header: true)
            ForEach(Array(rows.enumerated()), id: \.element.key) { index, row in
                Line(index: index) {
                    HStack(spacing: 8) {
                        Text(row.key).font(.system(size: 12, design: .monospaced)).lineLimit(1).textSelection(.enabled)
                        if row.inExperiment == true { Badge(text: "experiment", color: palette.accent) }
                    }
                    .frame(width: 420, alignment: .leading)
                    ValueText(value: row.value).frame(maxWidth: .infinity, alignment: .leading)
                }
            }
        case .projects:
            let rows = snapshot.projects.filter { ClaudeContent.matches(needle, $0.path, $0.mcpServers.joined(separator: " ")) }
            Heading("Projects Claude Code knows")
            Columns(cells: [("DIRECTORY", nil), ("TRUSTED", 80), ("ALLOWED TOOLS", 110), ("CONNECTORS", 320)], header: true)
            ForEach(Array(rows.enumerated()), id: \.element.path) { index, row in
                Line(index: index) {
                    Text(Format.homeRelative(row.path)).font(.system(size: 12, design: .monospaced)).lineLimit(1).truncationMode(.middle).frame(maxWidth: .infinity, alignment: .leading).textSelection(.enabled)
                    Text(row.trusted ? "yes" : "no").font(.system(size: 12.5)).foregroundStyle(row.trusted ? palette.ink : palette.muted).frame(width: 80, alignment: .leading)
                    Text("\(row.allowedTools)").font(.system(size: 12.5)).monospacedDigit().frame(width: 110, alignment: .leading)
                    Text(row.mcpServers.joined(separator: ", ")).font(.system(size: 12)).foregroundStyle(palette.ink2).lineLimit(1).frame(width: 320, alignment: .leading)
                }
            }
            if !snapshot.connectors.isEmpty {
                Note("Connectors seen across projects: " + snapshot.connectors.joined(separator: ", ") + ".")
            }
        case .memory:
            let files = snapshot.memory.filter { ClaudeContent.matches(needle, $0.path, $0.project ?? "") }
            let written = files.filter { $0.kind != "memory" }, kept = files.filter { $0.kind == "memory" }
            Heading("Instructions people wrote · \(written.count)")
            memoryTable(written, first: "FILE")
            Heading("Notes Claude Code keeps for itself · \(kept.count)").padding(.top, 14)
            memoryTable(kept, first: "NOTE")
            Note("Double-click a file to open it in the application chosen in Settings, or right-click for more. The engine says where each file is, how long and how old; it never sends what a file says. A CLAUDE.md is looked for in each project Claude Code knows; Claude Code's own notes are under ~/.claude/projects/<project>/memory.")
            let skills = snapshot.skills.filter { ClaudeContent.matches(needle, $0.name, $0.path ?? "") }
            Heading("Skills").padding(.top, 14)
            Columns(cells: [("SKILL", 280), ("WHERE", nil), ("USED", 70), ("ON DISK", 80)], header: true)
            ForEach(Array(skills.enumerated()), id: \.element.name) { index, skill in
                Line(index: index) {
                    Text(skill.name).font(.system(size: 12.5, weight: .semibold)).lineLimit(1).frame(width: 280, alignment: .leading)
                    Text(skill.path.map { Format.homeRelative($0) } ?? "").font(.system(size: 11.5, design: .monospaced)).foregroundStyle(palette.ink2).lineLimit(1).truncationMode(.middle).frame(maxWidth: .infinity, alignment: .leading)
                    Text(skill.uses.map { "\($0)×" } ?? "").font(.system(size: 12.5)).monospacedDigit().frame(width: 70, alignment: .trailing)
                    Text(skill.onDisk ? "yes" : "no").font(.system(size: 12.5)).foregroundStyle(skill.onDisk ? palette.ink : palette.muted).frame(width: 80, alignment: .trailing)
                }
            }
        case .state:
            let keys = (snapshot.state ?? [:]).keys.sorted().filter { ClaudeContent.matches(needle, $0, snapshot.state?[$0]?.compact ?? "") }
            Heading("What Claude Code remembers about itself")
            Columns(cells: [("KEY", 340), ("VALUE", nil)], header: true)
            ForEach(Array(keys.enumerated()), id: \.element) { index, key in
                Line(index: index) {
                    Text(key).font(.system(size: 12, design: .monospaced)).lineLimit(1).frame(width: 340, alignment: .leading).textSelection(.enabled)
                    ValueText(value: snapshot.state?[key] ?? .null).frame(maxWidth: .infinity, alignment: .leading)
                }
            }
            let identity = (snapshot.identity ?? [:]).keys.sorted()
            if !identity.isEmpty {
                Heading("Identity").padding(.top, 14)
                ForEach(Array(identity.enumerated()), id: \.element) { index, key in
                    Line(index: index) {
                        Text(key).font(.system(size: 12, design: .monospaced)).frame(width: 340, alignment: .leading)
                        Text(snapshot.identity?[key] ?? "").font(.system(size: 12.5)).foregroundStyle(palette.ink2).frame(maxWidth: .infinity, alignment: .leading)
                    }
                }
                Note("The account, the tokens and the ids are never copied: the engine says only whether each is set.")
            }
        }
    }
}

extension ClaudePage {
    @ViewBuilder fileprivate func memoryTable(_ files: [ClaudeSnapshot.File], first: String) -> some View {
        if files.isEmpty {
            Text("None.").font(.system(size: 12.5)).foregroundStyle(palette.muted).padding(.horizontal, 8).padding(.bottom, 4)
        } else {
            Columns(cells: [(first, nil), ("PROJECT", 260), ("LINES", 70), ("SIZE", 80), ("CHANGED", 130)], header: true)
            ForEach(Array(files.enumerated()), id: \.element.path) { index, file in
                Line(index: index) {
                    Text(file.kind == "memory" ? (file.path.split(separator: "/").last.map(String.init) ?? file.path) : Format.homeRelative(file.path))
                        .font(.system(size: 12, design: .monospaced)).lineLimit(1).truncationMode(.middle).frame(maxWidth: .infinity, alignment: .leading).textSelection(.enabled)
                        .help(file.path)
                    Text(ClaudeContent.projectName(file.project)).font(.system(size: 12.5)).foregroundStyle(palette.ink2).lineLimit(1).truncationMode(.head).frame(width: 260, alignment: .leading)
                    Text("\(file.lines)").font(.system(size: 12.5)).monospacedDigit().frame(width: 70, alignment: .trailing)
                    Text(FilesContent.bytes(file.bytes)).font(.system(size: 12.5)).monospacedDigit().frame(width: 80, alignment: .trailing)
                    Text(Format.dateTime(file.modified)).font(.system(size: 12)).foregroundStyle(palette.muted).frame(width: 130, alignment: .trailing)
                }
                .contentShape(Rectangle())
                .onTapGesture(count: 2) { FileOpener.open(file.path, with: opener) }
                .contextMenu {
                    FileOpener.buttons(file.path, with: opener)
                    Button("Copy Path") { Exporter.copy(file.path) }
                }
            }
        }
    }

    fileprivate var opener: String { FileOpener.setting }

    @ViewBuilder fileprivate func antigravityList(_ snap: AntigravitySnapshot, _ state: ClaudeState) -> some View {
        let needle = state.filter.trimmingCharacters(in: .whitespaces).lowercased()
        switch state.agTab {
        case .daemons:
            Heading("Language-server daemons · \(snap.daemons.count)")
            if snap.daemons.isEmpty {
                Text("No hub_*.json daemon records under \(Format.homeRelative(snap.appDataDir))/daemon.").font(.system(size: 12.5)).foregroundStyle(palette.muted).padding(.horizontal, 8).padding(.bottom, 6)
            } else {
                Columns(cells: [("STATE", 90), ("PID", 80), ("HTTP PORT", 110), ("HTTPS PORT", 110), ("LS VERSION", nil)], header: true)
                ForEach(Array(snap.daemons.enumerated()), id: \.element.id) { index, d in
                    Line(index: index) {
                        Badge(text: d.alive ? "running" : "stopped", color: d.alive ? palette.ok : palette.muted).frame(width: 90, alignment: .leading)
                        Text("\(d.pid)").font(.system(size: 12, design: .monospaced)).frame(width: 80, alignment: .leading)
                        Text(d.httpPort.map { ":\($0)" } ?? "—").font(.system(size: 12, design: .monospaced)).foregroundStyle(palette.ink2).frame(width: 110, alignment: .leading)
                        Text(d.httpsPort.map { ":\($0)" } ?? "—").font(.system(size: 12, design: .monospaced)).foregroundStyle(palette.ink2).frame(width: 110, alignment: .leading)
                        Text(d.lsVersion ?? "—").font(.system(size: 12, design: .monospaced)).frame(maxWidth: .infinity, alignment: .leading)
                    }
                }
            }
            let settingKeys = (snap.settings ?? [:]).keys.sorted().filter {
                ClaudeContent.matches(needle, $0, snap.settings?[$0]?.compact ?? "")
            }
            Heading("Redacted settings" + (snap.settingsPath.map { " · " + Format.homeRelative($0) } ?? "")).padding(.top, 14)
            if settingKeys.isEmpty {
                Text("No settings recorded.").font(.system(size: 12.5)).foregroundStyle(palette.muted).padding(.horizontal, 8)
            } else {
                Columns(cells: [("KEY", 320), ("VALUE", nil)], header: true)
                ForEach(Array(settingKeys.enumerated()), id: \.element) { index, key in
                    Line(index: index) {
                        Text(key).font(.system(size: 12, weight: .semibold, design: .monospaced)).lineLimit(1).frame(width: 320, alignment: .leading).textSelection(.enabled)
                        ValueText(value: snap.settings?[key] ?? .null).frame(maxWidth: .infinity, alignment: .leading)
                    }
                }
            }
            Note("Daemon CSRF tokens, OAuth state, and API keys are never read or copied by skit.")
        case .plugins:
            let rows = snap.plugins.filter {
                ClaudeContent.matches(needle, $0.name, $0.displayName ?? "", $0.description ?? "", $0.skills.joined(separator: " "), $0.mcpServers.joined(separator: " "))
            }
            Heading("Installed plugins · \(rows.count)")
            if rows.isEmpty {
                Text("No plugins found under \(Format.homeRelative(snap.configDir))/plugins.").font(.system(size: 12.5)).foregroundStyle(palette.muted).padding(.horizontal, 8)
            } else {
                Columns(cells: [("PLUGIN", 220), ("STATE", 84), ("PROVIDES", 240), ("DESCRIPTION", nil)], header: true)
                ForEach(Array(rows.enumerated()), id: \.element.id) { index, p in
                    let provides = [
                        p.skills.isEmpty ? nil : "\(p.skills.count) skill\(p.skills.count == 1 ? "" : "s")",
                        p.agents.isEmpty ? nil : "\(p.agents.count) agent\(p.agents.count == 1 ? "" : "s")",
                        p.mcpServers.isEmpty ? nil : "\(p.mcpServers.count) MCP",
                        p.hasRules == true ? "rules" : nil,
                        p.hasHooks == true ? "hooks" : nil,
                    ].compactMap { $0 }.joined(separator: " · ")
                    Line(index: index) {
                        VStack(alignment: .leading, spacing: 1) {
                            Text(p.displayName ?? p.name).font(.system(size: 12.5, weight: .semibold)).lineLimit(1)
                            Text(p.dir + (p.version.map { " · v\($0)" } ?? "")).font(.system(size: 11, design: .monospaced)).foregroundStyle(palette.muted).lineLimit(1)
                        }
                        .frame(width: 220, alignment: .leading)
                        Badge(text: p.disabled == true ? "disabled" : "enabled", color: p.disabled == true ? palette.muted : palette.ok)
                            .frame(width: 84, alignment: .leading)
                        Text(provides.isEmpty ? "—" : provides).font(.system(size: 12)).foregroundStyle(palette.ink2).lineLimit(1).frame(width: 240, alignment: .leading)
                        Text(p.description ?? "").font(.system(size: 12)).foregroundStyle(palette.muted).lineLimit(2).frame(maxWidth: .infinity, alignment: .leading)
                    }
                }
            }
        case .mcp:
            let rows = snap.mcpServers.filter { ClaudeContent.matches(needle, $0.name, $0.scope, $0.program ?? "", $0.url ?? "") }
            Heading("Configured MCP servers · \(rows.count)")
            if rows.isEmpty {
                Text("No MCP servers configured in mcp_config.json.").font(.system(size: 12.5)).foregroundStyle(palette.muted).padding(.horizontal, 8)
            } else {
                Columns(cells: [("SERVER", 240), ("SCOPE", 180), ("TRANSPORT", 90), ("TARGET", nil)], header: true)
                ForEach(Array(rows.enumerated()), id: \.element.id) { index, srv in
                    Line(index: index) {
                        HStack(spacing: 6) {
                            Text(srv.name).font(.system(size: 12, weight: .semibold, design: .monospaced)).lineLimit(1)
                            if srv.disabled == true { Badge(text: "disabled", color: palette.muted) }
                        }
                        .frame(width: 240, alignment: .leading)
                        Text(srv.scope).font(.system(size: 12)).foregroundStyle(palette.ink2).lineLimit(1).frame(width: 180, alignment: .leading)
                        Badge(text: srv.transport, color: palette.plug).frame(width: 90, alignment: .leading)
                        Text(srv.program ?? srv.url ?? "—").font(.system(size: 12, design: .monospaced)).foregroundStyle(palette.muted).lineLimit(1).frame(maxWidth: .infinity, alignment: .leading)
                    }
                }
            }
            Note("Command arguments, environment variables, and HTTP headers are omitted so tokens stay private.")
        case .projects:
            let rows = snap.projects.filter { ClaudeContent.matches(needle, $0.name ?? "", $0.id, $0.folders.joined(separator: " ")) }
            Heading("Projects Antigravity knows · \(rows.count)")
            if rows.isEmpty {
                Text("No project mappings under \(Format.homeRelative(snap.configDir))/projects.").font(.system(size: 12.5)).foregroundStyle(palette.muted).padding(.horizontal, 8)
            } else {
                Columns(cells: [("NAME", 220), ("FOLDERS", nil), ("ID", 260)], header: true)
                ForEach(Array(rows.enumerated()), id: \.element.id) { index, proj in
                    Line(index: index) {
                        Text(proj.name ?? "(unnamed)").font(.system(size: 12.5, weight: .semibold)).lineLimit(1).frame(width: 220, alignment: .leading)
                        Text(proj.folders.map { Format.homeRelative($0) }.joined(separator: ", "))
                            .font(.system(size: 12, design: .monospaced)).foregroundStyle(palette.ink2).lineLimit(2).frame(maxWidth: .infinity, alignment: .leading).textSelection(.enabled)
                        Text(proj.id).font(.system(size: 11, design: .monospaced)).foregroundStyle(palette.muted).lineLimit(1).frame(width: 260, alignment: .leading)
                    }
                }
            }
        case .instructions:
            let inst = snap.instructions.filter { ClaudeContent.matches(needle, $0.path, $0.kind, $0.project ?? "") }
            Heading("Instruction files (GEMINI.md & AGENTS.md) · \(inst.count)")
            if inst.isEmpty {
                Text("None found.").font(.system(size: 12.5)).foregroundStyle(palette.muted).padding(.horizontal, 8)
            } else {
                Columns(cells: [("FILE", nil), ("PROJECT", 260), ("LINES", 70), ("SIZE", 80), ("CHANGED", 130)], header: true)
                ForEach(Array(inst.enumerated()), id: \.element.id) { index, file in
                    Line(index: index) {
                        Text(Format.homeRelative(file.path)).font(.system(size: 12, design: .monospaced)).lineLimit(1).truncationMode(.middle).frame(maxWidth: .infinity, alignment: .leading).textSelection(.enabled)
                        Text(ClaudeContent.projectName(file.project)).font(.system(size: 12.5)).foregroundStyle(palette.ink2).lineLimit(1).frame(width: 260, alignment: .leading)
                        Text("\(file.lines)").font(.system(size: 12.5)).monospacedDigit().frame(width: 70, alignment: .trailing)
                        Text(FilesContent.bytes(file.bytes)).font(.system(size: 12.5)).monospacedDigit().frame(width: 80, alignment: .trailing)
                        Text(Format.dateTime(file.modified)).font(.system(size: 12)).foregroundStyle(palette.muted).frame(width: 130, alignment: .trailing)
                    }
                    .contentShape(Rectangle())
                    .onTapGesture(count: 2) { FileOpener.open(file.path, with: opener) }
                    .contextMenu {
                        FileOpener.buttons(file.path, with: opener)
                        Button("Copy Path") { Exporter.copy(file.path) }
                    }
                }
            }
            let skills = snap.skills.filter { ClaudeContent.matches(needle, $0.name, $0.scope, $0.path) }
            Heading("Skills · \(skills.count)").padding(.top, 14)
            Columns(cells: [("SKILL", 240), ("SCOPE", 160), ("WHERE", nil)], header: true)
            ForEach(Array(skills.enumerated()), id: \.element.id) { index, skill in
                Line(index: index) {
                    Text(skill.name).font(.system(size: 12.5, weight: .semibold)).lineLimit(1).frame(width: 240, alignment: .leading)
                    Badge(text: skill.scope, color: skill.scope == "builtin" ? palette.muted : palette.accent).frame(width: 160, alignment: .leading)
                    Text(Format.homeRelative(skill.path)).font(.system(size: 11.5, design: .monospaced)).foregroundStyle(palette.ink2).lineLimit(1).truncationMode(.middle).frame(maxWidth: .infinity, alignment: .leading)
                }
                .contentShape(Rectangle())
                .onTapGesture(count: 2) { FileOpener.open(skill.path, with: opener) }
                .contextMenu {
                    FileOpener.buttons(skill.path, with: opener)
                    Button("Copy Path") { Exporter.copy(skill.path) }
                }
            }
        }
    }
}

/// What the Claude page matches and writes out.
nonisolated enum ClaudeContent {
    /// Whether any of the texts holds the filter (already lowercased); an empty filter matches everything.
    static func matches(_ needle: String, _ texts: String...) -> Bool {
        needle.isEmpty || texts.contains { $0.lowercased().contains(needle) }
    }

    /// Whose a memory file is: a directory as it is, a slug ("-Users-me-work-tools") by its last word, nothing for the user's own.
    static func projectName(_ project: String?) -> String {
        guard let project, !project.isEmpty else { return "every project" }
        if project.hasPrefix("/") { return Format.homeRelative(project) }
        return project.split(separator: "-").suffix(2).joined(separator: "-")
    }

    /// "tengu_amber_prism=0": what to quote in a report.
    static func assignment(_ experiment: ClaudeSnapshot.Experiment) -> String {
        "\(experiment.experimentId)=\(experiment.variationId)"
    }

    /// An experiment usually carries its flag's name, sometimes with "_experiment" after it.
    /// One that does not is worth a mark: its id says nothing about what it drives.
    static func sameName(_ experiment: String, _ flag: String) -> Bool {
        experiment == flag || experiment == flag + "_experiment"
    }
}

private struct Heading: View {
    @Environment(\.palette) private var palette
    var text: String
    init(_ text: String) { self.text = text }
    var body: some View { Text(text.uppercased()).font(.caps).tracking(0.9).foregroundStyle(palette.muted).padding(.bottom, 8) }
}

private struct Note: View {
    @Environment(\.palette) private var palette
    var text: String
    init(_ text: String) { self.text = text }
    var body: some View {
        Text(text).font(.system(size: 11.5)).foregroundStyle(palette.muted).fixedSize(horizontal: false, vertical: true).padding(.top, 10)
    }
}

/// The headings of a table: a width per column, nil for the one that takes what is left.
private struct Columns: View {
    @Environment(\.palette) private var palette
    var cells: [(String, CGFloat?)]
    var header: Bool

    var body: some View {
        VStack(spacing: 0) {
            HStack(spacing: 10) {
                ForEach(Array(cells.enumerated()), id: \.offset) { _, cell in
                    Text(cell.0).font(.caps).tracking(0.7).foregroundStyle(palette.muted).lineLimit(1)
                        .frame(maxWidth: cell.1 == nil ? .infinity : nil, alignment: .leading)
                        .frame(width: cell.1, alignment: cell.0 == "VARIATION" || ["LINES", "SIZE", "CHANGED", "USED", "ON DISK"].contains(cell.0) ? .trailing : .leading)
                }
            }
            .padding(.horizontal, 8).padding(.bottom, 6)
            Rectangle().fill(palette.line2).frame(height: 1)
        }
    }
}

private struct Line<Content: View>: View {
    @Environment(\.palette) private var palette
    var index: Int
    @ViewBuilder var content: Content

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: 10) { content }
            .padding(.horizontal, 8).padding(.vertical, 6)
            .background(index.isMultiple(of: 2) ? palette.panel2.opacity(0.35) : .clear)
    }
}

/// A value as Claude Code holds it: on or off for a switch, the text or the number, compact JSON for anything larger.
private struct ValueText: View {
    @Environment(\.palette) private var palette
    var value: JSONValue

    var body: some View {
        if let flag = value.bool {
            Badge(text: flag ? "on" : "off", color: flag ? palette.ok : palette.muted)
        } else {
            Text(value.compact).font(.system(size: 11.5, design: .monospaced)).foregroundStyle(palette.ink2).lineLimit(3).textSelection(.enabled)
        }
    }
}
