import AppKit
import Foundation
import SkitKit
import SwiftUI

/// Manual, ToS-compliant prompt-cache refresh (#16): pre-fills an editable note
/// and acts only when the person explicitly confirms.
///
/// - When a session is `closed` and `claude` is installed on disk, it runs
///   `claude --resume <id> -p <message>` in the session's folder so the prompt
///   cache is refreshed without opening a new terminal.
/// - When a session is open in a live editor or terminal (where external
///   `--resume` would fork or collide) or `claude` is not found, it copies the
///   message to the clipboard and raises the host window so the person can
///   paste and press Return.
nonisolated enum KeepWarm {
    static let defaultMessage = "I need a little bit more time to review this"

    enum Mode: Equatable, Sendable {
        case sendViaCLI(binary: String, workingDirectory: String?)
        case copyAndOpen(host: NowReport.Host?)
    }

    enum Outcome: Equatable, Sendable {
        case sent
        case copied(openedHost: Bool, hostName: String?)
        case failed(String)
    }

    /// True when the session currently has a warm prompt cache on this Mac worth keeping alive.
    static func canKeepWarm(_ session: NowReport.Session, now: Date) -> Bool {
        if session.remote == true { return false }
        guard let cache = session.cache, cache.ttlSeconds > 0, let expires = cache.expiresAt else { return false }
        return expires > now
    }

    /// Candidate paths for the `claude` CLI: standard user/Homebrew locations first, then `PATH`.
    static func binaryCandidates(
        homeDirectory: String = NSHomeDirectory(),
        environment: [String: String] = ProcessInfo.processInfo.environment
    ) -> [String] {
        var out = [
            homeDirectory + "/.local/bin/claude",
            "/opt/homebrew/bin/claude",
            "/usr/local/bin/claude",
        ]
        for dir in (environment["PATH"] ?? "").split(separator: ":") where !dir.isEmpty {
            out.append(dir + "/claude")
        }
        var seen = Set<String>()
        return out.filter { seen.insert($0).inserted }
    }

    static func findClaude(
        homeDirectory: String = NSHomeDirectory(),
        environment: [String: String] = ProcessInfo.processInfo.environment,
        isExecutable: (String) -> Bool = { FileManager.default.isExecutableFile(atPath: $0) }
    ) -> String? {
        binaryCandidates(homeDirectory: homeDirectory, environment: environment).first(where: isExecutable)
    }

    static func isDirectory(_ path: String) -> Bool {
        var dir: ObjCBool = false
        return FileManager.default.fileExists(atPath: path, isDirectory: &dir) && dir.boolValue
    }

    /// Chooses how Keep Warm acts for `session`.
    static func mode(
        for session: NowReport.Session,
        claudeBinary: String? = findClaude(),
        directoryExists: (String) -> Bool = isDirectory
    ) -> Mode {
        if session.harness == "antigravity" {
            return .copyAndOpen(host: session.host)
        }
        if session.state == .closed, let binary = claudeBinary {
            let cwd = session.cwd.flatMap { !$0.isEmpty && directoryExists($0) ? $0 : nil }
            return .sendViaCLI(binary: binary, workingDirectory: cwd)
        }
        return .copyAndOpen(host: session.host)
    }

    /// Arguments passed to `claude` when resuming a closed session with a single prompt.
    static func arguments(sessionID: String, message: String) -> [String] {
        ["--resume", sessionID, "-p", message]
    }

    /// Label on the explicit confirmation button.
    static func confirmTitle(for mode: Mode) -> String {
        switch mode {
        case .sendViaCLI:
            "Send via Claude CLI"
        case .copyAndOpen(let host):
            if let host { "Copy & Open in " + HostContent.short(host.app) } else { "Copy Message" }
        }
    }

    /// Short explanation shown beneath the editable field before confirmation.
    static func explanation(for mode: Mode) -> String {
        switch mode {
        case .sendViaCLI:
            "Runs claude --resume with your message once you click Send via Claude CLI."
        case .copyAndOpen(let host):
            if let host {
                "Session is open in \(HostContent.short(host.app)) (or CLI unavailable): copies your message and brings it forward so you paste and press Return."
            } else {
                "Copies your message to the clipboard so you can paste it into the session."
            }
        }
    }

    /// Runs `claude --resume <id> -p <message>` off the main thread without blocking the cooperative pool.
    static func runCLI(
        binary: String,
        sessionID: String,
        message: String,
        workingDirectory: String?,
        homeDirectory: String = NSHomeDirectory(),
        baseEnvironment: [String: String] = ProcessInfo.processInfo.environment,
        timeout: TimeInterval = 120
    ) async -> Outcome {
        await withCheckedContinuation { continuation in
            DispatchQueue.global(qos: .userInitiated).async {
                let process = Process()
                process.executableURL = URL(fileURLWithPath: binary)
                process.arguments = arguments(sessionID: sessionID, message: message)
                if let workingDirectory {
                    process.currentDirectoryURL = URL(fileURLWithPath: workingDirectory, isDirectory: true)
                }
                // DECISION: GUI apps launch with a minimal PATH and may inherit CLAUDECODE when launched from
                // a shell inside Claude Code. Ensure common bin directories are on PATH for wrapper scripts
                // and clear CLAUDECODE so `claude --resume` does not reject nested execution.
                var env = baseEnvironment
                env.removeValue(forKey: "CLAUDECODE")
                let extra = [homeDirectory + "/.local/bin", "/opt/homebrew/bin", "/usr/local/bin"]
                let existing = (env["PATH"] ?? "").split(separator: ":").map(String.init)
                var merged: [String] = []
                for entry in extra + existing where !entry.isEmpty && !merged.contains(entry) {
                    merged.append(entry)
                }
                env["PATH"] = merged.joined(separator: ":")
                process.environment = env
                process.standardInput = FileHandle.nullDevice

                let out = Pipe(), err = Pipe()
                process.standardOutput = out
                process.standardError = err
                do {
                    try process.run()
                } catch {
                    continuation.resume(returning: .failed("Could not start claude: \(error.localizedDescription)"))
                    return
                }

                let stdout = PipeBuffer(), stderr = PipeBuffer()
                let readers = DispatchGroup()
                for (pipe, buffer) in [(out, stdout), (err, stderr)] {
                    readers.enter()
                    DispatchQueue.global(qos: .userInitiated).async {
                        buffer.set(pipe.fileHandleForReading.readDataToEndOfFile())
                        readers.leave()
                    }
                }
                let timedOut = AtomicFlag()
                let pid = process.processIdentifier
                let deadline = DispatchWorkItem {
                    guard process.isRunning else { return }
                    timedOut.raise()
                    process.terminate()
                    DispatchQueue.global().asyncAfter(deadline: .now() + 2) {
                        if process.isRunning { kill(pid, SIGKILL) }
                    }
                }
                DispatchQueue.global().asyncAfter(deadline: .now() + timeout, execute: deadline)
                process.waitUntilExit()
                deadline.cancel()
                if timedOut.isRaised {
                    continuation.resume(returning: .failed("claude --resume timed out after \(Int(timeout))s."))
                    return
                }
                _ = readers.wait(timeout: .now() + 5)
                guard process.terminationStatus == 0 else {
                    let errText = stderr.text.trimmingCharacters(in: .whitespacesAndNewlines)
                    let outText = stdout.text.trimmingCharacters(in: .whitespacesAndNewlines)
                    let detail = !errText.isEmpty ? errText : (!outText.isEmpty ? outText : "exit status \(process.terminationStatus)")
                    continuation.resume(returning: .failed(detail))
                    return
                }
                continuation.resume(returning: .sent)
            }
        }
    }

    @MainActor
    static func perform(
        mode: Mode,
        sessionID: String,
        message: String,
        copyText: @MainActor (String) -> Void = { Exporter.copy($0, to: .general) },
        openHost: @MainActor (NowReport.Host) -> Bool = HostOpener.open,
        cliRunner: @Sendable (String, String, String, String?) async -> Outcome = { binary, id, text, cwd in
            await runCLI(binary: binary, sessionID: id, message: text, workingDirectory: cwd)
        }
    ) async -> Outcome {
        let trimmed = message.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return .failed("Enter a message before confirming.") }
        switch mode {
        case .sendViaCLI(let binary, let cwd):
            return await cliRunner(binary, sessionID, trimmed, cwd)
        case .copyAndOpen(let host):
            copyText(trimmed)
            let opened = host.map(openHost) ?? false
            return .copied(openedHost: opened, hostName: host.map { HostContent.short($0.app) })
        }
    }

    private final class PipeBuffer: @unchecked Sendable {
        private let lock = NSLock()
        private var bytes = Data()
        func set(_ data: Data) { lock.withLock { bytes = data } }
        var text: String { lock.withLock { String(decoding: bytes, as: UTF8.self) } }
    }

    private final class AtomicFlag: @unchecked Sendable {
        private let lock = NSLock()
        private var raised = false
        var isRaised: Bool { lock.withLock { raised } }
        func raise() { lock.withLock { raised = true } }
    }
}

/// Inline composer shown when `Keep Warm…` is clicked on a Now card or in the menu bar popover.
/// Never auto-sends: only clicking the confirm button dispatches or copies the message.
struct KeepWarmComposer: View {
    @Environment(AppStore.self) private var store
    @Environment(\.palette) private var palette
    var session: NowReport.Session
    var compact = false
    var onClose: () -> Void

    @State private var message = KeepWarm.defaultMessage
    @State private var busy = false
    @State private var outcome: KeepWarm.Outcome?

    var body: some View {
        let mode = KeepWarm.mode(for: session)
        let trimmed = message.trimmingCharacters(in: .whitespacesAndNewlines)
        VStack(alignment: .leading, spacing: 8) {
            TextField("Message to keep the session warm", text: $message)
                .textFieldStyle(.roundedBorder)
                .font(.system(size: compact ? 12 : 12.5))
                .disabled(busy)
            if let status = statusLine {
                Text(status.text)
                    .font(.system(size: 11.5))
                    .foregroundStyle(status.color)
                    .lineLimit(2)
                    .fixedSize(horizontal: false, vertical: true)
            } else {
                Text(KeepWarm.explanation(for: mode))
                    .font(.system(size: 11.5))
                    .foregroundStyle(palette.muted)
                    .fixedSize(horizontal: false, vertical: true)
            }
            HStack(spacing: 8) {
                if busy {
                    ProgressView().controlSize(.small)
                    Text("Sending…").font(.system(size: 11.5)).foregroundStyle(palette.muted)
                }
                Spacer()
                Button("Cancel") { onClose() }
                    .buttonStyle(.plain)
                    .font(.system(size: 12))
                    .foregroundStyle(palette.muted)
                    .disabled(busy)
                Button(KeepWarm.confirmTitle(for: mode)) {
                    Task { await confirm(mode) }
                }
                .buttonStyle(.borderedProminent)
                .controlSize(.small)
                .disabled(busy || trimmed.isEmpty)
            }
        }
        .padding(10)
        .background(palette.panel2.opacity(0.65), in: RoundedRectangle(cornerRadius: 10, style: .continuous))
    }

    private var statusLine: (text: String, color: Color)? {
        guard let outcome else { return nil }
        switch outcome {
        case .sent:
            return ("Sent via Claude CLI — refreshing cache status.", palette.ok)
        case .copied(let opened, let hostName):
            if opened, let hostName {
                return ("Copied to clipboard and opened \(hostName) — paste and press Return.", palette.ok)
            }
            return ("Copied to clipboard — paste into your session and press Return.", palette.ok)
        case .failed(let why):
            return (why, palette.err)
        }
    }

    private func confirm(_ mode: KeepWarm.Mode) async {
        busy = true
        outcome = nil
        let result = await KeepWarm.perform(mode: mode, sessionID: session.id, message: message)
        busy = false
        outcome = result
        if result == .sent {
            await store.loadNow()
        }
    }
}
