import SkitKit
import SwiftUI

/// Harness filter shared across Sessions, Now, Search, and Stats.
nonisolated enum HarnessFilter: String, CaseIterable, Identifiable, Sendable {
    case all = ""
    case claude = "claude"
    case antigravity = "antigravity"

    var id: String { rawValue }

    var label: String {
        switch self {
        case .all: "All"
        case .claude: "Claude"
        case .antigravity: "Antigravity"
        }
    }

    /// Query parameter sent to `/v0/*?harness=`; nil when `.all`.
    var queryValue: String? {
        self == .all ? nil : rawValue
    }

    func matches(_ harness: String?) -> Bool {
        guard self != .all else { return true }
        let normalized = (harness?.isEmpty == false ? harness! : "claude").lowercased()
        return normalized == rawValue
    }
}

/// Distinct pill badge identifying whether a session came from Claude Code or Antigravity.
struct HarnessBadge: View {
    @Environment(\.colorScheme) private var scheme
    var harness: String?
    var compact = false
    var iconOnly = false

    private var isAntigravity: Bool {
        harness?.lowercased() == "antigravity"
    }

    private var label: String {
        isAntigravity ? "Antigravity" : "Claude"
    }

    private var symbol: String {
        isAntigravity ? "sparkles" : "terminal"
    }

    private var tint: Color {
        if isAntigravity {
            return scheme == .dark ? Color(hex: 0x38BDF8) : Color(hex: 0x0284C7)
        }
        return scheme == .dark ? Color(hex: 0xE58E65) : Color(hex: 0xC25E36)
    }

    var body: some View {
        HStack(spacing: 3.5) {
            Image(systemName: symbol)
                .font(.system(size: compact ? 8.5 : 9, weight: .semibold))
            if !iconOnly {
                Text(label)
                    .font(.system(size: compact ? 10 : 10.5, weight: .semibold))
                    .lineLimit(1)
            }
        }
        .foregroundStyle(tint)
        .padding(.horizontal, iconOnly ? 5 : (compact ? 5.5 : 6.5))
        .padding(.vertical, iconOnly ? 2.5 : (compact ? 1.5 : 2))
        .background(tint.opacity(scheme == .dark ? 0.16 : 0.11), in: Capsule())
        .overlay(Capsule().stroke(tint.opacity(scheme == .dark ? 0.34 : 0.25), lineWidth: 0.8))
        .fixedSize()
        .help(label)
        .accessibilityLabel("Harness: \(label)")
    }
}

/// Unified `All | Claude | Antigravity` filter bar in Bento pill style.
struct HarnessFilterBar: View {
    @Environment(\.palette) private var palette
    @Binding var selection: HarnessFilter

    var body: some View {
        HStack(spacing: 2) {
            ForEach(HarnessFilter.allCases) { option in
                let on = selection == option
                Button {
                    selection = option
                } label: {
                    Text(option.label)
                        .font(.system(size: 11.5, weight: on ? .semibold : .regular))
                        .foregroundStyle(on ? palette.bg : palette.ink2)
                        .padding(.horizontal, 9)
                        .padding(.vertical, 3.5)
                        .background(on ? palette.ink : .clear, in: Capsule())
                }
                .buttonStyle(.plain)
                .accessibilityAddTraits(on ? .isSelected : [])
            }
        }
        .padding(2)
        .background(palette.panel, in: Capsule())
        .overlay(Capsule().stroke(palette.line2, lineWidth: 1))
        .fixedSize()
    }
}
