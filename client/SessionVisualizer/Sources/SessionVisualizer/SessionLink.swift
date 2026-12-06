import Foundation

/// A link to a session, or to one node of it: `skit-visualizer://session/<id>?view=transcript&action=60`.
/// The bundled app registers the scheme; opening a link opens the app there.
nonisolated enum SessionLink {
    static let scheme = "skit-visualizer"

    struct Target: Equatable {
        var session: String
        var view: SessionView?
        var key: NodeKey?
    }

    static func url(session: String, view: SessionView? = nil, key: NodeKey? = nil) -> URL? {
        var parts = URLComponents()
        parts.scheme = scheme
        parts.host = "session"
        parts.path = "/" + session
        var items: [URLQueryItem] = []
        if let view { items.append(URLQueryItem(name: "view", value: view.rawValue)) }
        switch key {
        case .turn(let n): items.append(URLQueryItem(name: "turn", value: "\(n)"))
        case .action(let n), .work(let n): items.append(URLQueryItem(name: "action", value: "\(n)"))
        case .tool(let id): items.append(URLQueryItem(name: "tool", value: id))
        case .subagent(let id): items.append(URLQueryItem(name: "subagent", value: id))
        case .step(let agent, let index):
            items.append(URLQueryItem(name: "subagent", value: agent))
            items.append(URLQueryItem(name: "step", value: "\(index)"))
        case .compaction(let n): items.append(URLQueryItem(name: "compaction", value: "\(n)"))
        case .file(let path): items.append(URLQueryItem(name: "file", value: path))
        case .outside(let id): items.append(URLQueryItem(name: "outside", value: id))
        case nil: break
        }
        if !items.isEmpty { parts.queryItems = items }
        return parts.url
    }

    static func parse(_ url: URL) -> Target? {
        guard url.scheme == scheme, url.host == "session",
              let parts = URLComponents(url: url, resolvingAgainstBaseURL: false)
        else { return nil }
        let session = parts.path.trimmingCharacters(in: CharacterSet(charactersIn: "/"))
        guard !session.isEmpty, !session.contains("/") else { return nil }
        var query: [String: String] = [:]
        for item in parts.queryItems ?? [] { query[item.name] = item.value }
        var key: NodeKey?
        if let agent = query["subagent"] {
            key = query["step"].flatMap(Int.init).map { .step(agent: agent, index: $0) } ?? .subagent(agent)
        } else if let tool = query["tool"] {
            key = .tool(tool)
        } else if let n = query["action"].flatMap(Int.init) {
            key = .action(n)
        } else if let n = query["turn"].flatMap(Int.init) {
            key = .turn(n)
        } else if let n = query["compaction"].flatMap(Int.init) {
            key = .compaction(n)
        } else if let path = query["file"] {
            key = .file(path)
        } else if let id = query["outside"] {
            key = .outside(id)
        }
        return Target(session: session, view: query["view"].flatMap(SessionView.init(rawValue:)), key: key)
    }
}
