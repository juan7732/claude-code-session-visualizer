import SkitKit
import SwiftUI

/// What the Canvas of one session remembers while the window shows it.
@Observable
final class CanvasState {
    var camera = Camera()
    /// Turns collapsed to one pill.
    var closed: Set<Int> = []
    var showSubagents = true
    var showTasks = true
    /// The size of the drawing view, and the extent of what is laid out: what Fit needs.
    var viewSize = CGSize.zero
    var bounds = CGRect.zero
    /// The session whose saved camera has been applied.
    var cameraFor: String?
    /// Bumped to centre the camera on the selection or the keyboard's node.
    var focusRequests = 0
    /// The Score is showing: fitting means its rows, not the Braid's width.
    var score = false

    func zoom(by factor: CGFloat) {
        camera.zoom(by: factor, at: CGPoint(x: viewSize.width / 2, y: viewSize.height / 2))
    }

    func actualSize() {
        camera.zoom(by: 1 / camera.scale, at: CGPoint(x: viewSize.width / 2, y: viewSize.height / 2))
    }

    func fitWidth() { if score { camera.fitRows(bounds, in: viewSize) } else { camera.fitWidth(bounds, in: viewSize) } }
    func fitAll() { camera.fitAll(bounds, in: viewSize) }
}

// MARK: The bar

struct CanvasBar: View {
    @Environment(WindowState.self) private var window
    @Environment(\.palette) private var palette
    var model: SessionModel
    @Binding var layoutName: String
    @State private var optionsShown = false

    private var isScore: Bool { layoutName == "score" }

    var body: some View {
        let canvas = window.canvas
        let hits = window.transcript.hits.count
        HStack(spacing: 8) {
            Picker("Layout", selection: $layoutName) {
                Text("Braid").tag("braid")
                Text("Score").tag("score")
            }
            .pickerStyle(.segmented).labelsHidden().fixedSize()
            .help("Braid: reading order, top to bottom. Score: time, left to right, a row for each who was working.")
            if !model.doc.subagents.isEmpty {
                KindPill(symbol: "person.2", label: "Subagents", count: model.doc.subagents.count, color: palette.warn, on: canvas.showSubagents) { canvas.showSubagents.toggle() }
            }
            if !model.relations.tasks.isEmpty {
                KindPill(symbol: "clock.arrow.circlepath", label: "Background", count: model.relations.tasks.count, color: palette.ctx, on: canvas.showTasks) { canvas.showTasks.toggle() }
            }
            Spacer(minLength: 8)
            if hits > 0 { Text("\(hits) match\(hits == 1 ? "" : "es")").font(.system(size: 11.5)).foregroundStyle(palette.muted) }
            HStack(spacing: 2) {
                Button { canvas.zoom(by: 1 / 1.25) } label: { Image(systemName: "minus") }.help("Zoom out (⌘−)")
                Text("\(Int((canvas.camera.scale * 100).rounded()))%").font(.system(size: 11.5)).monospacedDigit().frame(width: 44)
                Button { canvas.zoom(by: 1.25) } label: { Image(systemName: "plus") }.help("Zoom in (⌘+)")
            }
            Button(isScore ? "Fit Rows" : "Fit Width") { canvas.fitWidth() }.help(isScore ? "Every row in view, from where the canvas is (⇧⌘0)" : "Fit the width (⇧⌘0)")
            Button("All") { canvas.fitAll() }.help("Show the whole session")
            Button("Focus") { canvas.focusRequests += 1 }.disabled(window.selection == nil && window.transcript.focus == nil).help("Centre on the selection (F)")
            if !isScore {
                let turns = model.doc.turns.filter { !$0.actionIndexes.isEmpty }.map(\.index)
                Button(canvas.closed.isEmpty ? "Collapse All" : "Expand All") {
                    canvas.closed = canvas.closed.isEmpty ? Set(turns) : []
                }
                .help("Collapse every turn to one line, or show them all")
            }
            Button { optionsShown.toggle() } label: { Image(systemName: "gearshape") }
                .help("Canvas options")
                .popover(isPresented: $optionsShown, arrowEdge: .bottom) { CanvasOptions().pickerStyle(.segmented).padding(14).frame(width: 360) }
        }
        .buttonStyle(.borderless).font(.system(size: 12))
        .padding(.horizontal, 14).padding(.vertical, 7)
        .background(palette.bg)
    }
}

private struct KindPill: View {
    @Environment(\.palette) private var palette
    var symbol: String
    var label: String
    var count: Int
    var color: Color
    var on: Bool
    var action: () -> Void

    var body: some View {
        Button(action: action) {
            HStack(spacing: 6) {
                Image(systemName: symbol).font(.system(size: 10)).foregroundStyle(on ? color : palette.muted)
                Text(label).font(.system(size: 12, weight: .semibold))
                Text("\(count)").font(.system(size: 11, design: .monospaced)).foregroundStyle(palette.muted)
            }
            .foregroundStyle(on ? palette.ink : palette.muted)
            .padding(.horizontal, 10).padding(.vertical, 3)
            .background(on ? palette.panel : .clear, in: Capsule())
            .overlay(Capsule().stroke(palette.line2))
            .opacity(on ? 1 : 0.7)
        }
        .buttonStyle(.plain)
        .help(on ? "Hide \(label.lowercased())" : "Show \(label.lowercased())")
    }
}

/// The ⚙ of the Canvas, and its Settings tab: the layout, what is behind it,
/// where the minimap is, and what each layout adds.
struct CanvasOptions: View {
    @AppStorage(SettingsKey.canvasLayout) private var layout = "braid"
    @AppStorage(SettingsKey.canvasBackground) private var background = "dots"
    @AppStorage(SettingsKey.canvasMinimap) private var minimap = "left"
    @AppStorage(SettingsKey.canvasLegend) private var legend = true
    @AppStorage(SettingsKey.canvasNotes) private var resultNotes = true
    @AppStorage(SettingsKey.scoreScale) private var scoreScale = 1.8
    @AppStorage(SettingsKey.scoreFiles) private var scoreFiles = true

    var body: some View {
        Form {
            Picker("Layout", selection: $layout) {
                Text("Braid").tag("braid")
                Text("Score").tag("score")
            }
            Text(layout == "score" ? "Time runs left to right; rows are who was working." : "Reading order, top to bottom; results feed the next step.")
                .font(.footnote).foregroundStyle(.secondary)
            Picker("Background", selection: $background) {
                Text("Dots").tag("dots")
                Text("Lines").tag("lines")
                Text("Grid").tag("grid")
                Text("Blank").tag("blank")
            }
            Picker("Minimap", selection: $minimap) {
                Text("Left").tag("left")
                Text("Right").tag("right")
                Text("Off").tag("off")
            }
            Toggle("Legend", isOn: $legend)
            if layout == "score" {
                Picker("Time scale", selection: $scoreScale) {
                    Text("Tight").tag(1.0)
                    Text("Normal").tag(1.8)
                    Text("Wide").tag(3.2)
                }
                Toggle("Rows for files that kept coming back", isOn: $scoreFiles)
            } else {
                Toggle("What came back, on the arrows", isOn: $resultNotes)
            }
        }
    }
}

struct Legend: View {
    @Environment(\.palette) private var palette
    var score = false

    var body: some View {
        VStack(alignment: .leading, spacing: 5) {
            if score {
                row(palette.ink, "prompt: where a turn began")
                row(palette.accent, "action: solid = the model working, light = its tools running")
                row(palette.tool, "tool call, one lane for each that ran at the same time")
                row(palette.warn, "subagent, with its steps; arrows = spawn and hand-back")
                row(palette.ctx, "background command, from launch to where it was read", dashed: true)
                row(palette.ink2, "file touched; filled = written")
            } else {
                row(palette.accent, "the chain: results feed the next step")
                row(palette.warn, "spawn → subagent strand → hand-back")
                row(palette.ctx, "background command and where it was read", dashed: true)
                row(palette.tool, "chips: several tool calls in one step; dashed = still running after it")
            }
        }
        .font(.system(size: 11)).foregroundStyle(palette.ink2)
        .padding(.horizontal, 12).padding(.vertical, 9)
        .background { Panel(shadow: palette.shadow.opacity(0.5), radius: 8, y: 4) }
        .allowsHitTesting(false)
        .accessibilityHidden(true)
    }

    private func row(_ color: Color, _ text: String, dashed: Bool = false) -> some View {
        HStack(spacing: 7) {
            if dashed {
                Rectangle().fill(.clear).frame(width: 14, height: 2).overlay { Line().stroke(color, style: StrokeStyle(lineWidth: 2, dash: [3, 3])) }
            } else {
                RoundedRectangle(cornerRadius: 2).fill(color).frame(width: 14, height: 8)
            }
            Text(text)
        }
    }

    // Nonisolated for the same reason as the Ledger's Hatch: Swift 6.4 and a Shape's path.
    nonisolated private struct Line: Shape {
        func path(in rect: CGRect) -> Path {
            var path = Path()
            path.move(to: CGPoint(x: 0, y: rect.midY))
            path.addLine(to: CGPoint(x: rect.maxX, y: rect.midY))
            return path
        }
    }
}

/// The whole canvas in a corner, the part on screen framed. A click or a drag
/// moves the camera there.
struct Minimap: View {
    struct Mark {
        var rect: CGRect
        var color: Color
    }

    @Environment(WindowState.self) private var window
    @Environment(\.palette) private var palette
    var bounds: CGRect
    var marks: [Mark]

    /// What the minimap draws: every node of the layout on show, in its kind's colour.
    static func map(isScore: Bool, score: ScoreLayout?, layout: CanvasLayout?, palette: Palette) -> (bounds: CGRect, marks: [Mark])? {
        if isScore {
            guard let score else { return nil }
            return (score.bounds, score.nodes.compactMap { node in
                switch node.kind {
                case .turn, .touch: nil
                case .prompt: Mark(rect: node.rect, color: palette.ink)
                case .action: Mark(rect: node.rect, color: palette.accent)
                case .tool: Mark(rect: node.rect, color: palette.tool.opacity(0.6))
                case .strand, .step: Mark(rect: node.rect, color: palette.warn)
                case .task: Mark(rect: node.rect, color: palette.ctx)
                }
            })
        }
        guard let layout else { return nil }
        return (layout.bounds, layout.nodes.map { node in
            let color: Color = switch node.kind {
            case .prompt: palette.ink
            case .step, .summary: palette.accent
            case .strand: palette.warn
            }
            return Mark(rect: node.rect, color: color)
        })
    }

    var body: some View {
        let canvas = window.canvas
        // The map takes the shape of what it shows: the Braid is tall, the Score long.
        let aspect = bounds.width / max(1, bounds.height)
        let size = aspect > 1.6 ? CGSize(width: 240, height: max(60, min(130, 240 / aspect))) : aspect > 0.6 ? CGSize(width: 200, height: 200 / aspect) : CGSize(width: 120, height: 220)
        let scale = min(size.width / max(1, bounds.width), size.height / max(1, bounds.height))
        let origin = CGPoint(x: (size.width - bounds.width * scale) / 2 - bounds.minX * scale, y: (size.height - bounds.height * scale) / 2 - bounds.minY * scale)
        Canvas { context, _ in
            for mark in marks {
                let rect = CGRect(x: origin.x + mark.rect.minX * scale, y: origin.y + mark.rect.minY * scale,
                                  width: max(1.5, mark.rect.width * scale), height: max(1.5, mark.rect.height * scale))
                context.fill(Path(rect), with: .color(mark.color.opacity(0.85)))
            }
            let visible = canvas.camera.visible(in: canvas.viewSize)
            let frame = CGRect(x: origin.x + visible.minX * scale, y: origin.y + visible.minY * scale,
                               width: max(6, visible.width * scale), height: max(6, visible.height * scale))
            context.fill(Path(roundedRect: frame, cornerRadius: 3), with: .color(palette.accent.opacity(0.14)))
            context.stroke(Path(roundedRect: frame, cornerRadius: 3), with: .color(palette.accent), lineWidth: 1)
        }
        .frame(width: size.width, height: size.height)
        .background { Panel(shadow: palette.shadow.opacity(0.5), radius: 8, y: 4) }
        .clipShape(RoundedRectangle(cornerRadius: Metric.radius, style: .continuous))
        .contentShape(Rectangle())
        .gesture(DragGesture(minimumDistance: 0).onChanged { value in
            // The point under the pointer becomes the middle of the view.
            let x = (value.location.x - origin.x) / scale, y = (value.location.y - origin.y) / scale
            canvas.camera.x = canvas.viewSize.width / 2 - x * canvas.camera.scale
            canvas.camera.y = canvas.viewSize.height / 2 - y * canvas.camera.scale
        })
        .help("Click or drag to move")
        .accessibilityHidden(true)
    }
}
