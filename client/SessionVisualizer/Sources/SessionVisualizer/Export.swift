import AppKit
import SkitKit
import UniformTypeIdentifiers

/// Getting a session out of the app: a Markdown file, a turn on the pasteboard.
/// The Markdown is written by the engine (`skit export`), so the CLI and the app produce the same text.
enum Exporter {
    /// Asks where, then writes the whole session as Markdown.
    static func saveSession(_ session: SessionSummary, store: AppStore) {
        let panel = NSSavePanel()
        panel.allowedContentTypes = [UTType(filenameExtension: "md") ?? .plainText]
        panel.nameFieldStringValue = fileName(for: session.title, id: session.id)
        panel.title = "Export Session as Markdown"
        guard panel.runModal() == .OK, let url = panel.url else { return }
        Task {
            guard let text = await store.markdown(session.id) else { return }
            do {
                try Data(text.utf8).write(to: url, options: .atomic)
                let warn = secretWarningSuffix(for: text)
                store.notice = "Exported to \(url.lastPathComponent)\(warn)."
            } catch {
                store.notice = "Could not write \(url.lastPathComponent): \(error.localizedDescription)"
            }
        }
    }

    /// Puts one turn on the pasteboard as Markdown.
    static func copyTurn(_ turn: Int, of sessionID: String, store: AppStore) {
        Task {
            guard let text = await store.markdown(sessionID, turn: turn) else { return }
            copy(text)
            let warn = secretWarningSuffix(for: text)
            store.notice = "Turn \(turn) copied as Markdown\(warn)."
        }
    }

    nonisolated private static let compiledSecretRules: [(label: String, regex: NSRegularExpression)] = {
        let specs: [(String, String)] = [
            ("Anthropic key", #"sk-ant-[a-z0-9]+-[A-Za-z0-9_-]{20,}"#),
            ("Google API key", #"AIza[0-9A-Za-z_-]{35}"#),
            ("GitHub token", #"gh[pousr]_[A-Za-z0-9]{36}|github_pat_[A-Za-z0-9_]{40,}"#),
            ("AWS access key", #"(?:AKIA|ASIA)[0-9A-Z]{16}"#),
            ("Slack token", #"xox[abprs]-[A-Za-z0-9-]{20,}"#),
            ("Private key", #"-----BEGIN [A-Z ]*PRIVATE KEY"#),
        ]
        return specs.compactMap { label, pattern in
            (try? NSRegularExpression(pattern: pattern)).map { (label, $0) }
        }
    }()

    /// Scans exported Markdown for high-confidence credential prefixes without echoing secret values.
    nonisolated static func detectSecrets(in text: String) -> [String] {
        guard !text.isEmpty else { return [] }
        let range = NSRange(text.startIndex..<text.endIndex, in: text)
        var found: [String] = []
        for (label, regex) in compiledSecretRules {
            if regex.firstMatch(in: text, options: [], range: range) != nil {
                found.append(label)
            }
        }
        return found
    }

    nonisolated private static func secretWarningSuffix(for text: String) -> String {
        let kinds = detectSecrets(in: text)
        guard !kinds.isEmpty else { return "" }
        return " — warning: contains possible \(kinds.joined(separator: ", ")); review before sharing"
    }

    /// Puts text on the pasteboard: the one place the app does (an id, a path, a link, a turn).
    static func copy(_ text: String, to pasteboard: NSPasteboard = .general) {
        pasteboard.clearContents()
        pasteboard.setString(text, forType: .string)
    }

    /// "Ergo-workspace-CLAUDE.md-setup.md": the title, safe for a file name.
    nonisolated static func fileName(for title: String, id: String) -> String {
        let allowed = CharacterSet.alphanumerics.union(CharacterSet(charactersIn: "._-"))
        var name = ""
        for scalar in title.unicodeScalars {
            if allowed.contains(scalar) { name.unicodeScalars.append(scalar) } else if !name.hasSuffix("-") { name += "-" }
        }
        name = String(name.trimmingCharacters(in: CharacterSet(charactersIn: "-.")).prefix(80))
        return (name.isEmpty ? Format.shortID(id) : name) + ".md"
    }
}
