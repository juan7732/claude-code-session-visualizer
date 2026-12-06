import SkitKit
import SwiftUI

/// Settings › Sync (ADR 0013): connects this Mac's `~/.sessionkit` archive to a
/// self-hosted `skitd` vault (e.g. `https://skit.jojos.local` on `jojo-3`),
/// stores the Bearer token in macOS Keychain, and pulls older vaulted sessions
/// on demand.
struct SyncSettings: View {
    @Environment(AppStore.self) private var store
    @State private var report: SyncStatusReport?
    @State private var enabled = false
    @State private var url = "https://skit.jojos.local"
    @State private var device = ""
    @State private var pullDays = 90
    @State private var tokenInput = ""
    @State private var busy = false
    @State private var statusMessage: String?

    var body: some View {
        Form {
            Section("Vault Connection (skitd)") {
                Toggle("Sync this Mac with skitd", isOn: $enabled)
                TextField("Vault URL", text: $url, prompt: Text("https://skit.jojos.local"))
                TextField("This Mac's name", text: $device, prompt: Text("mbp-1"))
                Picker("Auto-pull onto this Mac", selection: $pullDays) {
                    Text("Last 30 days").tag(30)
                    Text("Last 90 days (recommended)").tag(90)
                    Text("Last 180 days").tag(180)
                    Text("All sessions").tag(-1)
                    Text("Push-only backup (pull manually)").tag(0)
                }
                SecureField(
                    report?.hasToken == true ? "Vault token (stored in Keychain — type to replace)" : "Vault Bearer token",
                    text: $tokenInput
                )
                HStack {
                    Button(busy ? "Saving…" : "Save Settings") {
                        Task { await save(runNow: false) }
                    }
                    .disabled(busy || url.trimmingCharacters(in: .whitespaces).isEmpty)

                    Button(busy ? "Syncing…" : "Save & Sync Now") {
                        Task { await save(runNow: true) }
                    }
                    .buttonStyle(.borderedProminent)
                    .disabled(busy || url.trimmingCharacters(in: .whitespaces).isEmpty)
                }
                Text("100% of archived sessions on this Mac push incrementally to skitd (with vectors and notes). Work laptops stay unconnected.")
                    .font(.footnote).foregroundStyle(.secondary)
            }

            Section("Last Sync") {
                if let msg = statusMessage {
                    Text(msg).font(.footnote).foregroundStyle(.secondary)
                }
                if let lr = report?.lastResult {
                    LabeledContent("Status", value: lr.error == nil ? "Connected (\(lr.durationMs) ms)" : "Offline / Error")
                    LabeledContent("Activity", value: "Pushed \(lr.pushed) · Pulled \(lr.pulled) · \(lr.remoteVaulted) vaulted")
                    LabeledContent("Checked", value: Format.dateTime(lr.at))
                    if let err = lr.error, !err.isEmpty {
                        Text(err).font(.footnote).foregroundStyle(.red)
                    }
                } else {
                    Text("No sync run recorded yet.").foregroundStyle(.secondary)
                }
            }

            if let remoteOnly = report?.remoteItems.filter({ $0.local != true && ($0.supersededBy ?? "").isEmpty }), !remoteOnly.isEmpty {
                Section("Older Sessions Vaulted on skitd (\(remoteOnly.count))") {
                    ForEach(remoteOnly.prefix(20)) { item in
                        HStack {
                            VStack(alignment: .leading, spacing: 2) {
                                Text(item.title.isEmpty ? Format.shortID(item.id) : item.title)
                                    .font(.system(size: 12.5, weight: .medium)).lineLimit(1)
                                Text("\(item.originHost ?? "remote") · \(Format.dateTime(item.lastAt)) · \(item.records) records")
                                    .font(.system(size: 11)).foregroundStyle(.secondary)
                            }
                            Spacer()
                            Button("Pull to Mac") {
                                Task { await pullOne(item.id) }
                            }
                            .controlSize(.small)
                            .disabled(busy)
                        }
                    }
                }
            }
        }
        .formStyle(.grouped)
        .task { await load() }
    }

    private func load() async {
        do {
            let rep = try await store.client.syncStatus()
            apply(rep)
        } catch {
            statusMessage = "\(error)"
        }
    }

    private func apply(_ rep: SyncStatusReport) {
        report = rep
        enabled = rep.enabled
        if let u = rep.url, !u.isEmpty { url = u }
        device = rep.device
        pullDays = rep.pullDays
    }

    private func save(runNow: Bool) async {
        busy = true
        defer { busy = false }
        statusMessage = nil
        do {
            let req = SyncControlRequest(
                enabled: enabled,
                url: url.trimmingCharacters(in: .whitespaces),
                device: device.trimmingCharacters(in: .whitespaces),
                pullDays: pullDays,
                token: tokenInput.trimmingCharacters(in: .whitespaces).isEmpty ? nil : tokenInput.trimmingCharacters(in: .whitespaces),
                run: runNow ? true : nil
            )
            let rep = try await store.client.syncControl(req)
            tokenInput = ""
            apply(rep)
            if runNow {
                await store.refresh()
                statusMessage = "Sync completed."
            } else {
                statusMessage = "Settings saved."
            }
        } catch {
            statusMessage = "\(error)"
            if let rep = try? await store.client.syncStatus() { apply(rep) }
        }
    }

    private func pullOne(_ id: String) async {
        busy = true
        defer { busy = false }
        statusMessage = nil
        do {
            let rep = try await store.client.syncControl(SyncControlRequest(sessionId: id))
            apply(rep)
            await store.refresh()
            statusMessage = "Pulled \(Format.shortID(id)) to this Mac."
        } catch {
            statusMessage = "\(error)"
        }
    }
}
