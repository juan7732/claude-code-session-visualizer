import AppKit
import SwiftUI

// MARK: - Native Offline Mermaid Diagram Parser & Renderer (#22)

/// Parsed representation of a Mermaid diagram (`flowchart`/`graph`, `stateDiagram`,
/// `erDiagram`/`classDiagram`, or `sequenceDiagram`) rendered locally in SwiftUI
/// `Canvas` with zero network requests and full Light/Dark theme awareness.
nonisolated enum MermaidDiagram: Equatable, Sendable {
    case graph(MermaidGraph)
    case sequence(MermaidSequence)
    case unsupported(kind: String)
}

nonisolated struct MermaidGraph: Equatable, Sendable {
    enum Direction: String, Equatable, Sendable { case td, lr, bt, rl }
    enum Shape: Equatable, Sendable { case rect, rounded, pill, diamond, circle }
    enum Stroke: Equatable, Sendable { case solid, dashed, thick }

    struct Node: Identifiable, Equatable, Sendable {
        var id: String
        var label: String
        var shape: Shape
        var subgraph: String?
    }

    struct Edge: Equatable, Sendable {
        var from: String
        var to: String
        var label: String?
        var stroke: Stroke
        var directed: Bool
    }

    struct Subgraph: Identifiable, Equatable, Sendable {
        var id: String
        var title: String
        var nodeIDs: [String]
    }

    var direction: Direction
    var nodes: [Node]
    var edges: [Edge]
    var subgraphs: [Subgraph]
}

nonisolated struct MermaidSequence: Equatable, Sendable {
    struct Participant: Identifiable, Equatable, Sendable {
        var id: String
        var label: String
        var isActor: Bool
    }

    struct Step: Equatable, Sendable {
        enum Kind: Equatable, Sendable {
            case message(from: String, to: String, text: String, dashed: Bool)
            case note(over: [String], text: String)
            case divider(title: String)
        }
        var kind: Kind
    }

    var participants: [Participant]
    var steps: [Step]
}

nonisolated enum MermaidParser {
    static func parse(_ raw: String) -> MermaidDiagram {
        let lines = raw
            .replacingOccurrences(of: "\r\n", with: "\n")
            .components(separatedBy: "\n")
            .map { $0.trimmingCharacters(in: .whitespaces) }
            .filter { !$0.isEmpty && !$0.hasPrefix("%%") }
        guard let first = lines.first else { return .unsupported(kind: "empty") }
        let lower = first.lowercased()

        if lower.hasPrefix("sequencediagram") {
            return .sequence(parseSequence(Array(lines.dropFirst())))
        }
        if lower.hasPrefix("flowchart") || lower.hasPrefix("graph") {
            let parts = first.split(whereSeparator: \.isWhitespace).map(String.init)
            let dirToken = parts.count > 1 ? parts[1].uppercased() : "TD"
            let dir: MermaidGraph.Direction = switch dirToken {
            case "LR": .lr
            case "RL": .rl
            case "BT": .bt
            default: .td
            }
            return .graph(parseGraph(Array(lines.dropFirst()), direction: dir))
        }
        if lower.hasPrefix("statediagram") {
            return .graph(parseStateDiagram(Array(lines.dropFirst())))
        }
        if lower.hasPrefix("erdiagram") || lower.hasPrefix("classdiagram") {
            return .graph(parseRelationalDiagram(Array(lines.dropFirst())))
        }
        let kind = first.split(whereSeparator: \.isWhitespace).first.map(String.init) ?? "diagram"
        return .unsupported(kind: kind)
    }

    private static func cleanLabel(_ s: String) -> String {
        var out = s.trimmingCharacters(in: .whitespaces)
        if (out.hasPrefix("\"") && out.hasSuffix("\"")) || (out.hasPrefix("'") && out.hasSuffix("'")) {
            if out.count >= 2 { out = String(out.dropFirst().dropLast()) }
        }
        out = out
            .replacingOccurrences(of: "<br/>", with: "\n", options: .caseInsensitive)
            .replacingOccurrences(of: "<br />", with: "\n", options: .caseInsensitive)
            .replacingOccurrences(of: "<br>", with: "\n", options: .caseInsensitive)
            .replacingOccurrences(of: "&quot;", with: "\"")
            .replacingOccurrences(of: "&amp;", with: "&")
            .replacingOccurrences(of: "&lt;", with: "<")
            .replacingOccurrences(of: "&gt;", with: ">")
        return out
    }

    private static func parseGraph(_ lines: [String], direction initialDirection: MermaidGraph.Direction) -> MermaidGraph {
        var direction = initialDirection
        var nodeMap: [String: MermaidGraph.Node] = [:]
        var nodeOrder: [String] = []
        var edges: [MermaidGraph.Edge] = []
        var subgraphs: [MermaidGraph.Subgraph] = []
        var subgraphStack: [Int] = []

        func upsertNode(id: String, label: String?, shape: MermaidGraph.Shape?) {
            let cleanID = id.trimmingCharacters(in: .whitespaces)
            guard !cleanID.isEmpty else { return }
            let sgID = subgraphStack.last.map { subgraphs[$0].id }
            if var existing = nodeMap[cleanID] {
                if let label, !label.isEmpty { existing.label = label }
                if let shape { existing.shape = shape }
                if existing.subgraph == nil, let sgID { existing.subgraph = sgID }
                nodeMap[cleanID] = existing
            } else {
                nodeOrder.append(cleanID)
                nodeMap[cleanID] = MermaidGraph.Node(
                    id: cleanID,
                    label: (label?.isEmpty == false) ? label! : cleanID,
                    shape: shape ?? .rect,
                    subgraph: sgID
                )
            }
            if let top = subgraphStack.last, !subgraphs[top].nodeIDs.contains(cleanID) {
                subgraphs[top].nodeIDs.append(cleanID)
            }
        }

        for rawLine in lines {
            // Ignore styling directives (`classDef`, `class`, `style`, `linkStyle`, `click`).
            let firstWord = rawLine.split(whereSeparator: \.isWhitespace).first?.lowercased() ?? ""
            if ["classdef", "class", "style", "linkstyle", "click"].contains(firstWord) {
                continue
            }
            if firstWord == "direction" {
                let parts = rawLine.split(whereSeparator: \.isWhitespace)
                if parts.count > 1, subgraphStack.isEmpty {
                    switch parts[1].uppercased() {
                    case "LR": direction = .lr
                    case "RL": direction = .rl
                    case "BT": direction = .bt
                    default: direction = .td
                    }
                }
                continue
            }
            if firstWord == "subgraph" {
                let rest = String(rawLine.dropFirst("subgraph".count)).trimmingCharacters(in: .whitespaces)
                let (sgID, sgTitle) = parseSubgraphHeader(rest, index: subgraphs.count)
                subgraphs.append(MermaidGraph.Subgraph(id: sgID, title: sgTitle, nodeIDs: []))
                subgraphStack.append(subgraphs.count - 1)
                continue
            }
            if rawLine == "end" {
                _ = subgraphStack.popLast()
                continue
            }

            for stmt in splitStatements(rawLine) {
                let chain = splitEdgeChain(stmt)
                if chain.segments.isEmpty {
                    for spec in splitAmpersandNodes(stmt) {
                        let parsed = parseNodeSpec(spec)
                        upsertNode(id: parsed.id, label: parsed.label, shape: parsed.shape)
                    }
                    continue
                }
                var prevIDs: [String] = []
                for spec in splitAmpersandNodes(chain.firstNode) {
                    let parsed = parseNodeSpec(spec)
                    upsertNode(id: parsed.id, label: parsed.label, shape: parsed.shape)
                    if !parsed.id.isEmpty { prevIDs.append(parsed.id) }
                }
                for seg in chain.segments {
                    var nextIDs: [String] = []
                    for spec in splitAmpersandNodes(seg.targetNode) {
                        let parsed = parseNodeSpec(spec)
                        upsertNode(id: parsed.id, label: parsed.label, shape: parsed.shape)
                        if !parsed.id.isEmpty { nextIDs.append(parsed.id) }
                    }
                    for f in prevIDs {
                        for t in nextIDs {
                            edges.append(MermaidGraph.Edge(
                                from: f,
                                to: t,
                                label: seg.label.map(cleanLabel),
                                stroke: seg.stroke,
                                directed: seg.directed
                            ))
                        }
                    }
                    prevIDs = nextIDs
                }
            }
        }

        let orderedNodes = nodeOrder.compactMap { nodeMap[$0] }
        return MermaidGraph(direction: direction, nodes: orderedNodes, edges: edges, subgraphs: subgraphs.filter { !$0.nodeIDs.isEmpty })
    }

    private static func parseStateDiagram(_ lines: [String]) -> MermaidGraph {
        var rewritten: [String] = []
        for ln in lines {
            if ln.lowercased().hasPrefix("direction ") || ln.lowercased().hasPrefix("state ") || ln == "}" || ln.hasPrefix("note ") {
                if ln.lowercased().hasPrefix("direction ") { rewritten.append(ln) }
                continue
            }
            var s = ln.replacingOccurrences(of: "[*]", with: "start_end((●))")
            if let colon = s.range(of: ":") {
                let lhs = String(s[..<colon.lowerBound]).trimmingCharacters(in: .whitespaces)
                let rhs = cleanLabel(String(s[colon.upperBound...]))
                if lhs.contains("-->") {
                    s = lhs.replacingOccurrences(of: "-->", with: "-->|\"\(rhs)\"|")
                }
            }
            rewritten.append(s)
        }
        return parseGraph(rewritten, direction: .td)
    }

    private static func parseRelationalDiagram(_ lines: [String]) -> MermaidGraph {
        var nodes: [String: MermaidGraph.Node] = [:]
        var order: [String] = []
        var edges: [MermaidGraph.Edge] = []
        var insideBlock = false

        func ensure(_ id: String) {
            let clean = id.trimmingCharacters(in: CharacterSet.alphanumerics.union(CharacterSet(charactersIn: "_-")).inverted)
            guard !clean.isEmpty else { return }
            if nodes[clean] == nil {
                order.append(clean)
                nodes[clean] = MermaidGraph.Node(id: clean, label: clean, shape: .rect, subgraph: nil)
            }
        }

        let relArrows = ["||--o{", "}o--||", "||--|{", "}|--||", "||--||", "}o--o{", "<|--", "--|>", "*--", "o--", "..|>", "<|..", "-->", "<--", "..>", "--"]
        for ln in lines {
            if insideBlock {
                if ln.contains("}") { insideBlock = false }
                continue
            }
            if ln.hasSuffix("{") {
                let head = ln.dropLast().trimmingCharacters(in: .whitespaces)
                if let tok = head.split(whereSeparator: \.isWhitespace).last {
                    ensure(String(tok))
                }
                insideBlock = true
                continue
            }
            var matched = false
            for arrow in relArrows {
                if let r = ln.range(of: arrow) {
                    let left = String(ln[..<r.lowerBound]).trimmingCharacters(in: .whitespaces)
                    var right = String(ln[r.upperBound...]).trimmingCharacters(in: .whitespaces)
                    var label: String?
                    if let colon = right.range(of: ":") {
                        label = cleanLabel(String(right[colon.upperBound...]))
                        right = String(right[..<colon.lowerBound]).trimmingCharacters(in: .whitespaces)
                    }
                    let fromID = left.split(whereSeparator: \.isWhitespace).last.map(String.init) ?? left
                    let toID = right.split(whereSeparator: \.isWhitespace).first.map(String.init) ?? right
                    ensure(fromID)
                    ensure(toID)
                    if !fromID.isEmpty, !toID.isEmpty {
                        edges.append(MermaidGraph.Edge(
                            from: fromID, to: toID, label: label,
                            stroke: arrow.contains("..") ? .dashed : .solid,
                            directed: arrow.contains(">") || arrow.contains("{")
                        ))
                    }
                    matched = true
                    break
                }
            }
            if !matched, ln.lowercased().hasPrefix("class ") {
                let parts = ln.split(whereSeparator: \.isWhitespace)
                if parts.count >= 2 { ensure(String(parts[1])) }
            }
        }
        return MermaidGraph(direction: .lr, nodes: order.compactMap { nodes[$0] }, edges: edges, subgraphs: [])
    }

    private static func parseSequence(_ lines: [String]) -> MermaidSequence {
        var participants: [MermaidSequence.Participant] = []
        var byID: [String: Int] = [:]
        var steps: [MermaidSequence.Step] = []

        func ensure(_ rawID: String, label: String? = nil, isActor: Bool = false) -> String {
            let id = rawID.trimmingCharacters(in: .whitespaces)
            guard !id.isEmpty else { return "" }
            if let idx = byID[id] {
                if let label, !label.isEmpty { participants[idx].label = cleanLabel(label) }
                if isActor { participants[idx].isActor = true }
            } else {
                byID[id] = participants.count
                participants.append(MermaidSequence.Participant(id: id, label: cleanLabel(label ?? id), isActor: isActor))
            }
            return id
        }

        let arrows = ["-->>+", "-->>-", "-->>", "->>+", "->>-", "->>", "-->", "->", "--x", "-x", "--)", "-)"]
        for ln in lines {
            let low = ln.lowercased()
            if low == "end" || low.hasPrefix("activate ") || low.hasPrefix("deactivate ") || low.hasPrefix("autonumber") {
                continue
            }
            if low.hasPrefix("participant ") || low.hasPrefix("actor ") {
                let isActor = low.hasPrefix("actor ")
                let rest = String(ln.dropFirst(isActor ? 6 : 12)).trimmingCharacters(in: .whitespaces)
                if let asRange = rest.range(of: " as ", options: .caseInsensitive) {
                    let id = String(rest[..<asRange.lowerBound]).trimmingCharacters(in: .whitespaces)
                    let lbl = String(rest[asRange.upperBound...]).trimmingCharacters(in: .whitespaces)
                    _ = ensure(id, label: lbl, isActor: isActor)
                } else {
                    _ = ensure(rest, isActor: isActor)
                }
                continue
            }
            if low.hasPrefix("note ") {
                if let colon = ln.range(of: ":") {
                    let head = String(ln[..<colon.lowerBound])
                    let body = cleanLabel(String(ln[colon.upperBound...]))
                    let whoPart = head.replacingOccurrences(of: "(?i)^note\\s+(?:over|left of|right of)\\s+", with: "", options: .regularExpression)
                    let targets = whoPart.split(separator: ",").map { ensure(String($0)) }.filter { !$0.isEmpty }
                    if !targets.isEmpty {
                        steps.append(.init(kind: .note(over: targets, text: body)))
                    }
                }
                continue
            }
            if low.hasPrefix("loop ") || low.hasPrefix("alt ") || low.hasPrefix("else ") || low.hasPrefix("opt ") || low.hasPrefix("par ") {
                steps.append(.init(kind: .divider(title: ln)))
                continue
            }
            for arrow in arrows {
                if let r = ln.range(of: arrow) {
                    let left = String(ln[..<r.lowerBound]).trimmingCharacters(in: .whitespaces)
                    let rightAndMsg = String(ln[r.upperBound...]).trimmingCharacters(in: .whitespaces)
                    let toRaw: String
                    let msg: String
                    if let colon = rightAndMsg.range(of: ":") {
                        toRaw = String(rightAndMsg[..<colon.lowerBound]).trimmingCharacters(in: CharacterSet.whitespaces.union(CharacterSet(charactersIn: "+-")))
                        msg = cleanLabel(String(rightAndMsg[colon.upperBound...]))
                    } else {
                        toRaw = rightAndMsg.trimmingCharacters(in: CharacterSet.whitespaces.union(CharacterSet(charactersIn: "+-")))
                        msg = ""
                    }
                    let from = ensure(left)
                    let to = ensure(toRaw)
                    if !from.isEmpty, !to.isEmpty {
                        steps.append(.init(kind: .message(from: from, to: to, text: msg, dashed: arrow.hasPrefix("--"))))
                    }
                    break
                }
            }
        }
        return MermaidSequence(participants: participants, steps: steps)
    }

    private static func parseSubgraphHeader(_ rest: String, index: Int) -> (id: String, title: String) {
        if rest.isEmpty { return ("sg_\(index)", "Group \(index + 1)") }
        if let open = rest.firstIndex(of: "["), let close = rest.lastIndex(of: "]"), open < close {
            let id = String(rest[..<open]).trimmingCharacters(in: .whitespaces)
            let title = cleanLabel(String(rest[rest.index(after: open)..<close]))
            return (id.isEmpty ? "sg_\(index)" : id, title.isEmpty ? id : title)
        }
        let cleaned = cleanLabel(rest)
        return ("sg_\(index)", cleaned)
    }

    private static func splitStatements(_ line: String) -> [String] {
        var out: [String] = []
        var cur = ""
        var inQuote = false
        for ch in line {
            if ch == "\"" { inQuote.toggle() }
            if ch == ";", !inQuote {
                let s = cur.trimmingCharacters(in: .whitespaces)
                if !s.isEmpty { out.append(s) }
                cur = ""
            } else {
                cur.append(ch)
            }
        }
        let tail = cur.trimmingCharacters(in: .whitespaces)
        if !tail.isEmpty { out.append(tail) }
        return out
    }

    private struct EdgeSegment {
        var label: String?
        var stroke: MermaidGraph.Stroke
        var directed: Bool
        var targetNode: String
    }

    private static func splitEdgeChain(_ stmt: String) -> (firstNode: String, segments: [EdgeSegment]) {
        // Scan outside quotes/brackets for Mermaid connectors (`-.->`, `==>`, `-->`, `---`, `-.-`, `===`, `-- text -->`, `-. text .->`).
        let chars = Array(stmt)
        let n = chars.count
        var i = 0
        var inQuote = false
        var bracketDepth = 0
        var parenDepth = 0
        var braceDepth = 0

        struct FoundOp {
            var range: Range<Int>
            var label: String?
            var stroke: MermaidGraph.Stroke
            var directed: Bool
        }
        var ops: [FoundOp] = []

        func starts(_ s: String, at pos: Int) -> Bool {
            let arr = Array(s)
            guard pos + arr.count <= n else { return false }
            for k in 0..<arr.count where chars[pos + k] != arr[k] { return false }
            return true
        }

        while i < n {
            let c = chars[i]
            if c == "\"" {
                inQuote.toggle()
                i += 1
                continue
            }
            if !inQuote {
                switch c {
                case "[": bracketDepth += 1; i += 1; continue
                case "]": bracketDepth = max(0, bracketDepth - 1); i += 1; continue
                case "(": parenDepth += 1; i += 1; continue
                case ")": parenDepth = max(0, parenDepth - 1); i += 1; continue
                case "{": braceDepth += 1; i += 1; continue
                case "}": braceDepth = max(0, braceDepth - 1); i += 1; continue
                default: break
                }
            }
            if !inQuote && bracketDepth == 0 && parenDepth == 0 && braceDepth == 0 {
                // Check inline labeled forms first: `-- label -->` or `-. label .->` or `== label ==>`.
                if starts("-- ", at: i), !starts("-->", at: i), !starts("---", at: i) {
                    if let endRel = findInlineCloser("-->", in: chars, from: i + 3) {
                        let lbl = String(chars[(i + 3)..<endRel])
                        ops.append(FoundOp(range: i..<(endRel + 3), label: lbl, stroke: .solid, directed: true))
                        i = endRel + 3
                        continue
                    }
                }
                if starts("-. ", at: i), let endRel = findInlineCloser(".->", in: chars, from: i + 3) {
                    let lbl = String(chars[(i + 3)..<endRel])
                    ops.append(FoundOp(range: i..<(endRel + 3), label: lbl, stroke: .dashed, directed: true))
                    i = endRel + 3
                    continue
                }
                let tokens: [(String, MermaidGraph.Stroke, Bool)] = [
                    ("-.->", .dashed, true),
                    ("-..->", .dashed, true),
                    ("==>", .thick, true),
                    ("-->", .solid, true),
                    ("---", .solid, false),
                    ("-.-", .dashed, false),
                    ("===", .thick, false),
                ]
                var matchedToken = false
                for (tok, stroke, dir) in tokens where starts(tok, at: i) {
                    var end = i + tok.count
                    var pipeLabel: String?
                    while end < n, chars[end] == " " { end += 1 }
                    if end < n, chars[end] == "|" {
                        var closePipe = end + 1
                        while closePipe < n, chars[closePipe] != "|" { closePipe += 1 }
                        if closePipe < n {
                            pipeLabel = String(chars[(end + 1)..<closePipe])
                            end = closePipe + 1
                        }
                    }
                    ops.append(FoundOp(range: i..<end, label: pipeLabel, stroke: stroke, directed: dir))
                    i = end
                    matchedToken = true
                    break
                }
                if matchedToken { continue }
            }
            i += 1
        }

        guard !ops.isEmpty else { return (stmt, []) }
        let first = String(chars[0..<ops[0].range.lowerBound]).trimmingCharacters(in: .whitespaces)
        var segs: [EdgeSegment] = []
        for idx in ops.indices {
            let start = ops[idx].range.upperBound
            let end = idx + 1 < ops.count ? ops[idx + 1].range.lowerBound : n
            let target = String(chars[start..<end]).trimmingCharacters(in: .whitespaces)
            segs.append(EdgeSegment(label: ops[idx].label, stroke: ops[idx].stroke, directed: ops[idx].directed, targetNode: target))
        }
        return (first, segs)
    }

    private static func findInlineCloser(_ closer: String, in chars: [Character], from: Int) -> Int? {
        let target = Array(closer)
        var pos = from
        while pos + target.count <= chars.count {
            var ok = true
            for k in 0..<target.count where chars[pos + k] != target[k] { ok = false; break }
            if ok { return pos }
            pos += 1
        }
        return nil
    }

    private static func splitAmpersandNodes(_ raw: String) -> [String] {
        var out: [String] = []
        var cur = ""
        var inQuote = false
        var depth = 0
        for ch in raw {
            if ch == "\"" { inQuote.toggle() }
            if !inQuote {
                if "[({".contains(ch) { depth += 1 }
                if "])}".contains(ch) { depth = max(0, depth - 1) }
            }
            if ch == "&", !inQuote, depth == 0 {
                let s = cur.trimmingCharacters(in: .whitespaces)
                if !s.isEmpty { out.append(s) }
                cur = ""
            } else {
                cur.append(ch)
            }
        }
        let s = cur.trimmingCharacters(in: .whitespaces)
        if !s.isEmpty { out.append(s) }
        return out
    }

    private static func parseNodeSpec(_ raw: String) -> (id: String, label: String?, shape: MermaidGraph.Shape?) {
        var s = raw.trimmingCharacters(in: .whitespaces)
        if let classIdx = s.range(of: ":::") {
            s = String(s[..<classIdx.lowerBound]).trimmingCharacters(in: .whitespaces)
        }
        guard !s.isEmpty else { return ("", nil, nil) }

        let delimiters: [(open: String, close: String, shape: MermaidGraph.Shape)] = [
            ("([", "])", .pill),
            ("((", "))", .circle),
            ("[(", ")]", .rounded),
            ("{{", "}}", .diamond),
            ("[", "]", .rect),
            ("(", ")", .rounded),
            ("{", "}", .diamond),
        ]
        for d in delimiters {
            if let openRange = s.range(of: d.open), s.hasSuffix(d.close), openRange.upperBound <= s.index(s.endIndex, offsetBy: -d.close.count) {
                let id = String(s[..<openRange.lowerBound]).trimmingCharacters(in: .whitespaces)
                let closeStart = s.index(s.endIndex, offsetBy: -d.close.count)
                let inner = cleanLabel(String(s[openRange.upperBound..<closeStart]))
                if !id.isEmpty {
                    return (id, inner, d.shape)
                }
            }
        }
        return (cleanLabel(s), nil, nil)
    }
}

/// Interactive native Mermaid diagram card with `Diagram | Source` toggle.
struct MermaidDiagramView: View {
    @Environment(\.palette) private var palette
    let source: String
    private let parsed: MermaidDiagram
    @State private var showSource = false

    init(source: String) {
        self.source = source
        self.parsed = MermaidParser.parse(source)
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 8) {
                Image(systemName: "point.3.connected.trianglepath.dotted")
                    .font(.system(size: 11.5)).foregroundStyle(palette.plug)
                Text("MERMAID DIAGRAM").font(.caps).tracking(0.9).foregroundStyle(palette.muted)
                Spacer()
                Chip(title: showSource ? "Diagram" : "Source", on: showSource) { showSource.toggle() }
                Button {
                    Exporter.copy(source)
                } label: {
                    Image(systemName: "doc.on.doc").font(.system(size: 11))
                }
                .buttonStyle(.plain).foregroundStyle(palette.muted).help("Copy Mermaid source")
            }
            if showSource {
                Pre(text: source, limit: 20_000)
            } else {
                switch parsed {
                case .graph(let graph) where !graph.nodes.isEmpty:
                    MermaidGraphCanvas(graph: graph)
                case .sequence(let seq) where !seq.participants.isEmpty:
                    MermaidSequenceCanvas(seq: seq)
                case .graph, .sequence, .unsupported:
                    Pre(text: source, limit: 20_000)
                }
            }
        }
        .padding(12)
        .background(palette.panel2.opacity(0.45), in: RoundedRectangle(cornerRadius: 10, style: .continuous))
        .overlay(RoundedRectangle(cornerRadius: 10, style: .continuous).stroke(palette.line))
    }
}

private struct MermaidGraphCanvas: View {
    @Environment(\.palette) private var palette
    let graph: MermaidGraph
    private let laid: Layout

    fileprivate struct Layout {
        var size: CGSize
        var rects: [String: CGRect]
        var subgraphRects: [(title: String, rect: CGRect)]
    }

    init(graph: MermaidGraph) {
        self.graph = graph
        self.laid = Self.computeLayout(for: graph)
    }

    private static func computeLayout(for graph: MermaidGraph) -> Layout {
        let horizontal = graph.direction == .lr || graph.direction == .rl
        let reversed = graph.direction == .bt || graph.direction == .rl

        // Longest-path rank assignment (cycle-safe via visited set).
        var ranks: [String: Int] = Dictionary(uniqueKeysWithValues: graph.nodes.map { ($0.id, 0) })
        let count = max(1, graph.nodes.count)
        for _ in 0..<min(count, 24) {
            var changed = false
            for e in graph.edges where e.from != e.to {
                let rFrom = ranks[e.from] ?? 0
                let rTo = ranks[e.to] ?? 0
                if rTo < rFrom + 1 {
                    ranks[e.to] = min(count, rFrom + 1)
                    changed = true
                }
            }
            if !changed { break }
        }
        let maxRank = ranks.values.max() ?? 0
        if reversed {
            for (k, v) in ranks { ranks[k] = maxRank - v }
        }

        var layers: [[MermaidGraph.Node]] = Array(repeating: [], count: maxRank + 1)
        for node in graph.nodes {
            let r = min(maxRank, max(0, ranks[node.id] ?? 0))
            layers[r].append(node)
        }

        // Size each node from its multi-line label.
        var nodeSizes: [String: CGSize] = [:]
        for node in graph.nodes {
            let lines = node.label.components(separatedBy: "\n")
            let longest = lines.map(\.count).max() ?? 4
            let w = min(280, max(96, CGFloat(longest) * 7.4 + 28))
            let h = max(38, CGFloat(lines.count) * 16 + 18)
            nodeSizes[node.id] = CGSize(width: w, height: h)
        }

        let pad: CGFloat = 28
        let layerGap: CGFloat = horizontal ? 74 : 56
        let siblingGap: CGFloat = 24

        // Compute primary-axis spans per layer and cross-axis max span.
        var layerCrossSpan: [CGFloat] = []
        var layerPrimaryMax: [CGFloat] = []
        for layer in layers {
            if layer.isEmpty {
                layerCrossSpan.append(0)
                layerPrimaryMax.append(0)
                continue
            }
            if horizontal {
                let hSum = layer.reduce(CGFloat(0)) { $0 + (nodeSizes[$1.id]?.height ?? 40) } + CGFloat(max(0, layer.count - 1)) * siblingGap
                let wMax = layer.map { nodeSizes[$0.id]?.width ?? 120 }.max() ?? 120
                layerCrossSpan.append(hSum)
                layerPrimaryMax.append(wMax)
            } else {
                let wSum = layer.reduce(CGFloat(0)) { $0 + (nodeSizes[$1.id]?.width ?? 120) } + CGFloat(max(0, layer.count - 1)) * siblingGap
                let hMax = layer.map { nodeSizes[$0.id]?.height ?? 40 }.max() ?? 40
                layerCrossSpan.append(wSum)
                layerPrimaryMax.append(hMax)
            }
        }

        let maxCross = max(240, layerCrossSpan.max() ?? 240)
        var rects: [String: CGRect] = [:]
        var primaryCursor = pad

        for idx in layers.indices {
            let layer = layers[idx]
            guard !layer.isEmpty else { continue }
            var crossCursor = pad + (maxCross - layerCrossSpan[idx]) / 2
            for node in layer {
                let sz = nodeSizes[node.id] ?? CGSize(width: 120, height: 40)
                if horizontal {
                    let x = primaryCursor + (layerPrimaryMax[idx] - sz.width) / 2
                    rects[node.id] = CGRect(x: x, y: crossCursor, width: sz.width, height: sz.height)
                    crossCursor += sz.height + siblingGap
                } else {
                    let y = primaryCursor + (layerPrimaryMax[idx] - sz.height) / 2
                    rects[node.id] = CGRect(x: crossCursor, y: y, width: sz.width, height: sz.height)
                    crossCursor += sz.width + siblingGap
                }
            }
            primaryCursor += layerPrimaryMax[idx] + layerGap
        }

        var sgRects: [(String, CGRect)] = []
        for sg in graph.subgraphs {
            let memberRects = sg.nodeIDs.compactMap { rects[$0] }
            guard var union = memberRects.first else { continue }
            for r in memberRects.dropFirst() { union = union.union(r) }
            sgRects.append((sg.title, union.insetBy(dx: -12, dy: -16).offsetBy(dx: 0, dy: -4)))
        }

        let totalW = horizontal ? max(320, primaryCursor - layerGap + pad) : maxCross + pad * 2
        let totalH = horizontal ? maxCross + pad * 2 : max(140, primaryCursor - layerGap + pad)
        return Layout(size: CGSize(width: totalW, height: totalH), rects: rects, subgraphRects: sgRects)
    }

    var body: some View {
        let horizontal = graph.direction == .lr || graph.direction == .rl
        ScrollView([.horizontal, .vertical], showsIndicators: true) {
            Canvas { ctx, _ in
                for sg in laid.subgraphRects {
                    let path = Path(roundedRect: sg.rect, cornerRadius: 8)
                    ctx.fill(path, with: .color(palette.bg.opacity(0.55)))
                    ctx.stroke(path, with: .color(palette.line2), style: StrokeStyle(lineWidth: 1, dash: [4, 3]))
                    ctx.draw(
                        Text(sg.title).font(.system(size: 10.5, weight: .semibold)).foregroundStyle(palette.muted),
                        at: CGPoint(x: sg.rect.minX + 8, y: sg.rect.minY + 4),
                        anchor: .topLeading
                    )
                }

                for edge in graph.edges {
                    guard let fromRect = laid.rects[edge.from], let toRect = laid.rects[edge.to] else { continue }
                    let (start, end, c1, c2) = endpoints(from: fromRect, to: toRect, horizontal: horizontal)
                    var path = Path()
                    path.move(to: start)
                    path.addCurve(to: end, control1: c1, control2: c2)
                    let style = switch edge.stroke {
                    case .solid: StrokeStyle(lineWidth: 1.4)
                    case .dashed: StrokeStyle(lineWidth: 1.4, dash: [5, 4])
                    case .thick: StrokeStyle(lineWidth: 2.4)
                    }
                    ctx.stroke(path, with: .color(palette.muted), style: style)
                    if edge.directed {
                        drawArrowhead(&ctx, tip: end, from: c2, color: palette.muted)
                    }
                    if let lbl = edge.label, !lbl.isEmpty {
                        let mid = bezierMidpoint(start, c1, c2, end)
                        let pillW: CGFloat = min(180, CGFloat(lbl.count) * 6.4 + 12)
                        let pill = CGRect(x: mid.x - pillW / 2, y: mid.y - 9, width: pillW, height: 18)
                        ctx.fill(Path(roundedRect: pill, cornerRadius: 5), with: .color(palette.panel))
                        ctx.stroke(Path(roundedRect: pill, cornerRadius: 5), with: .color(palette.line), lineWidth: 1)
                        ctx.draw(Text(lbl).font(.system(size: 10, design: .monospaced)).foregroundStyle(palette.ink2), at: mid, anchor: .center)
                    }
                }

                for node in graph.nodes {
                    guard let rect = laid.rects[node.id] else { continue }
                    let shapePath = nodePath(rect: rect, shape: node.shape)
                    ctx.fill(shapePath, with: .color(palette.panel))
                    ctx.stroke(shapePath, with: .color(palette.accent.opacity(0.65)), lineWidth: 1.25)
                    ctx.draw(
                        Text(node.label)
                            .font(.system(size: 11.5, weight: .medium))
                            .foregroundStyle(palette.ink),
                        in: rect.insetBy(dx: 8, dy: 6)
                    )
                }
            }
            .frame(width: laid.size.width, height: laid.size.height)
        }
        .frame(maxHeight: min(520, laid.size.height + 12))
    }

    private func nodePath(rect: CGRect, shape: MermaidGraph.Shape) -> Path {
        switch shape {
        case .rect:
            return Path(roundedRect: rect, cornerRadius: 7)
        case .rounded:
            return Path(roundedRect: rect, cornerRadius: 12)
        case .pill, .circle:
            return Path(roundedRect: rect, cornerRadius: rect.height / 2)
        case .diamond:
            var p = Path()
            p.move(to: CGPoint(x: rect.midX, y: rect.minY))
            p.addLine(to: CGPoint(x: rect.maxX, y: rect.midY))
            p.addLine(to: CGPoint(x: rect.midX, y: rect.maxY))
            p.addLine(to: CGPoint(x: rect.minX, y: rect.midY))
            p.closeSubpath()
            return p
        }
    }

    private func endpoints(from a: CGRect, to b: CGRect, horizontal: Bool) -> (CGPoint, CGPoint, CGPoint, CGPoint) {
        if a == b {
            let s = CGPoint(x: a.maxX, y: a.midY - 6)
            let e = CGPoint(x: a.maxX, y: a.midY + 6)
            return (s, e, CGPoint(x: a.maxX + 28, y: a.midY - 18), CGPoint(x: a.maxX + 28, y: a.midY + 18))
        }
        if horizontal {
            let forward = b.midX >= a.midX
            let s = CGPoint(x: forward ? a.maxX : a.minX, y: a.midY)
            let e = CGPoint(x: forward ? b.minX : b.maxX, y: b.midY)
            let dx = max(24, abs(e.x - s.x) * 0.45) * (forward ? 1 : -1)
            return (s, e, CGPoint(x: s.x + dx, y: s.y), CGPoint(x: e.x - dx, y: e.y))
        } else {
            let downward = b.midY >= a.midY
            let s = CGPoint(x: a.midX, y: downward ? a.maxY : a.minY)
            let e = CGPoint(x: b.midX, y: downward ? b.minY : b.maxY)
            let dy = max(20, abs(e.y - s.y) * 0.45) * (downward ? 1 : -1)
            return (s, e, CGPoint(x: s.x, y: s.y + dy), CGPoint(x: e.x, y: e.y - dy))
        }
    }
}

private struct MermaidSequenceCanvas: View {
    @Environment(\.palette) private var palette
    var seq: MermaidSequence

    var body: some View {
        let colStep: CGFloat = 170
        let pad: CGFloat = 28
        let headerH: CGFloat = 36
        let rowStep: CGFloat = 42
        let width = max(320, pad * 2 + CGFloat(max(1, seq.participants.count - 1)) * colStep + 140)
        let height = pad * 2 + headerH + CGFloat(max(1, seq.steps.count)) * rowStep + 24
        let xByID: [String: CGFloat] = Dictionary(uniqueKeysWithValues: seq.participants.enumerated().map { idx, p in
            (p.id, pad + 70 + CGFloat(idx) * colStep)
        })

        ScrollView([.horizontal, .vertical], showsIndicators: true) {
            Canvas { ctx, _ in
                let lifelineTop = pad + headerH
                let lifelineBottom = height - pad
                for p in seq.participants {
                    let cx = xByID[p.id] ?? pad
                    var line = Path()
                    line.move(to: CGPoint(x: cx, y: lifelineTop))
                    line.addLine(to: CGPoint(x: cx, y: lifelineBottom))
                    ctx.stroke(line, with: .color(palette.line2), style: StrokeStyle(lineWidth: 1, dash: [4, 4]))

                    let box = CGRect(x: cx - 64, y: pad, width: 128, height: headerH)
                    let rectPath = Path(roundedRect: box, cornerRadius: p.isActor ? headerH / 2 : 7)
                    ctx.fill(rectPath, with: .color(palette.panel))
                    ctx.stroke(rectPath, with: .color(palette.accent.opacity(0.7)), lineWidth: 1.25)
                    ctx.draw(Text(p.label).font(.system(size: 11.5, weight: .semibold)).foregroundStyle(palette.ink), in: box.insetBy(dx: 6, dy: 8))
                }

                for (idx, step) in seq.steps.enumerated() {
                    let y = lifelineTop + 26 + CGFloat(idx) * rowStep
                    switch step.kind {
                    case .message(let from, let to, let text, let dashed):
                        guard let x1 = xByID[from], let x2 = xByID[to] else { continue }
                        let style = dashed ? StrokeStyle(lineWidth: 1.4, dash: [5, 4]) : StrokeStyle(lineWidth: 1.4)
                        if from == to {
                            var loop = Path()
                            loop.move(to: CGPoint(x: x1, y: y - 6))
                            loop.addLine(to: CGPoint(x: x1 + 36, y: y - 6))
                            loop.addLine(to: CGPoint(x: x1 + 36, y: y + 10))
                            loop.addLine(to: CGPoint(x: x1, y: y + 10))
                            ctx.stroke(loop, with: .color(palette.ink2), style: style)
                            drawArrowhead(&ctx, tip: CGPoint(x: x1, y: y + 10), from: CGPoint(x: x1 + 36, y: y + 10), color: palette.ink2)
                            if !text.isEmpty {
                                ctx.draw(Text(text).font(.system(size: 11)).foregroundStyle(palette.ink), at: CGPoint(x: x1 + 42, y: y + 2), anchor: .leading)
                            }
                        } else {
                            var arrow = Path()
                            arrow.move(to: CGPoint(x: x1, y: y))
                            arrow.addLine(to: CGPoint(x: x2, y: y))
                            ctx.stroke(arrow, with: .color(palette.ink2), style: style)
                            drawArrowhead(&ctx, tip: CGPoint(x: x2, y: y), from: CGPoint(x: x1, y: y), color: palette.ink2)
                            if !text.isEmpty {
                                ctx.draw(Text(text).font(.system(size: 11)).foregroundStyle(palette.ink), at: CGPoint(x: (x1 + x2) / 2, y: y - 10), anchor: .center)
                            }
                        }
                    case .note(let over, let text):
                        let xs = over.compactMap { xByID[$0] }
                        guard let minX = xs.min(), let maxX = xs.max() else { continue }
                        let box = CGRect(x: minX - 60, y: y - 13, width: max(120, maxX - minX + 120), height: 26)
                        ctx.fill(Path(roundedRect: box, cornerRadius: 6), with: .color(palette.panel))
                        ctx.stroke(Path(roundedRect: box, cornerRadius: 6), with: .color(palette.warn.opacity(0.6)), lineWidth: 1)
                        ctx.draw(Text(text).font(.system(size: 11)).foregroundStyle(palette.ink2), in: box.insetBy(dx: 8, dy: 5))
                    case .divider(let title):
                        let rect = CGRect(x: pad, y: y - 11, width: width - pad * 2, height: 22)
                        ctx.fill(Path(roundedRect: rect, cornerRadius: 5), with: .color(palette.panel2.opacity(0.6)))
                        ctx.draw(Text(title).font(.system(size: 10.5, weight: .semibold, design: .monospaced)).foregroundStyle(palette.muted), at: CGPoint(x: rect.minX + 8, y: rect.midY), anchor: .leading)
                    }
                }
            }
            .frame(width: width, height: height)
        }
        .frame(maxHeight: min(520, height + 12))
    }
}

private func bezierMidpoint(_ s: CGPoint, _ c1: CGPoint, _ c2: CGPoint, _ e: CGPoint) -> CGPoint {
    let sx = (s.x + e.x) * 0.125
    let cx = (c1.x + c2.x) * 0.375
    let sy = (s.y + e.y) * 0.125
    let cy = (c1.y + c2.y) * 0.375
    return CGPoint(x: sx + cx, y: sy + cy)
}

private func drawArrowhead(_ ctx: inout GraphicsContext, tip: CGPoint, from prev: CGPoint, color: Color) {
    let angle = atan2(tip.y - prev.y, tip.x - prev.x)
    let len: CGFloat = 7.5
    let spread: CGFloat = .pi / 6.5
    var head = Path()
    head.move(to: tip)
    head.addLine(to: CGPoint(x: tip.x - len * cos(angle - spread), y: tip.y - len * sin(angle - spread)))
    head.addLine(to: CGPoint(x: tip.x - len * cos(angle + spread), y: tip.y - len * sin(angle + spread)))
    head.closeSubpath()
    ctx.fill(head, with: .color(color))
}
