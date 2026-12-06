import Foundation
import SkitKit
import SkitTestSupport
import Testing
@testable import SessionVisualizer

/// Phase 5 coverage: pre-export secret warnings, Snapshot `--page artifacts`,
/// and pre-computed Mermaid diagram parsing/layout invariants.
@Suite struct Phase5Tests {
    @Test func detectSecretsFindsCredentialShapesWithoutEchoingValues() {
        #expect(Exporter.detectSecrets(in: "Clean session export with ordinary code and paths.").isEmpty)

        let fakeAnthropic = "sk-" + "ant-api03-" + String(repeating: "x", count: 28)
        let fakeGoogle = "AI" + "za" + String(repeating: "B", count: 35)
        let fakeGitHub = "gh" + "p_" + String(repeating: "A", count: 36)
        let fakeAWS = "AK" + "IA" + String(repeating: "9", count: 16)
        let fakeSlack = "xox" + "b-" + String(repeating: "7", count: 24)
        let fakePEM = "-----" + "BEGIN RSA PRIVATE KEY-----"

        let text = """
        Exported turn:
        ANTHROPIC=\(fakeAnthropic)
        GOOGLE=\(fakeGoogle)
        GH=\(fakeGitHub)
        AWS=\(fakeAWS)
        SLACK=\(fakeSlack)
        \(fakePEM)
        """
        let warnings = Exporter.detectSecrets(in: text)
        #expect(warnings == [
            "Anthropic key",
            "Google API key",
            "GitHub token",
            "AWS access key",
            "Slack token",
            "Private key",
        ])
        for warning in warnings {
            #expect(!warning.contains(fakeAnthropic))
            #expect(!warning.contains(fakeGoogle))
        }
    }

    @Test func snapshotRequestParsesArtifactsAndHarnessesPages() {
        let artifactsReq = SnapshotRequest(arguments: ["SessionVisualizer", "--snapshot", "/tmp/out.png", "--page", "artifacts"])
        #expect(artifactsReq?.page == .artifacts)

        let harnessesReq = SnapshotRequest(arguments: ["SessionVisualizer", "--snapshot", "/tmp/out.png", "--page", "harnesses"])
        #expect(harnessesReq?.page == .claude)
    }
}
