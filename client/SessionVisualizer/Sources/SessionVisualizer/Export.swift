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
                store.notice = "Exported to \(url.lastPathComponent)."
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
            store.notice = "Turn \(turn) copied as Markdown."
        }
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
