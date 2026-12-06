import AppKit
import SwiftUI
import WebKit

/// Renders `.html` deliverables inside a non-persistent `WKWebView` with a strict
/// offline CSP (`default-src 'none'`, external requests blocked via `WKContentRuleList`,
/// external link clicks handed to `NSWorkspace.shared.open` only for `http`/`https`) (#22).
struct HTMLArtifactView: NSViewRepresentable {
    var html: String
    var isDark: Bool

    nonisolated static func wrappedDocument(_ raw: String, isDark: Bool) -> String {
        let csp = #"<meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; img-src data: blob:; font-src data:; media-src data: blob:;">"#
        let baseStyle = """
        <style data-skit-theme>
        :root { color-scheme: \(isDark ? "dark" : "light"); }
        body {
          font-family: -apple-system, BlinkMacSystemFont, sans-serif;
          color: \(isDark ? "#e6e6e8" : "#1c1c1e");
          background: \(isDark ? "#18181b" : "#ffffff");
          margin: 16px;
        }
        </style>
        """
        let lower = raw.lowercased()
        if lower.contains("<html") {
            if let headRange = raw.range(of: "<head>", options: .caseInsensitive) {
                var out = raw
                out.insert(contentsOf: csp + baseStyle, at: headRange.upperBound)
                return out
            }
            return csp + baseStyle + raw
        }
        return "<!doctype html><html><head><meta charset=\"utf-8\">" + csp + baseStyle + "</head><body>" + raw + "</body></html>"
    }

    func makeCoordinator() -> Coordinator { Coordinator() }

    func makeNSView(context: Context) -> WKWebView {
        let config = WKWebViewConfiguration()
        config.websiteDataStore = .nonPersistent()
        config.defaultWebpagePreferences.allowsContentJavaScript = true
        let webView = WKWebView(frame: .zero, configuration: config)
        webView.navigationDelegate = context.coordinator
        webView.setValue(false, forKey: "drawsBackground")

        let rules = #"[{"trigger":{"url-filter":"^(?:https?|wss?|file|ftp):"},"action":{"type":"block"}}]"#
        WKContentRuleListStore.default()?.compileContentRuleList(forIdentifier: "skit-offline-html", encodedContentRuleList: rules) { list, _ in
            if let list {
                webView.configuration.userContentController.add(list)
            }
            context.coordinator.ready = true
            if let pending = context.coordinator.pendingHTML {
                context.coordinator.lastLoaded = pending
                webView.loadHTMLString(pending, baseURL: nil)
            }
        }
        return webView
    }

    func updateNSView(_ webView: WKWebView, context: Context) {
        let doc = Self.wrappedDocument(html, isDark: isDark)
        guard context.coordinator.lastLoaded != doc else { return }
        if context.coordinator.ready {
            context.coordinator.lastLoaded = doc
            webView.loadHTMLString(doc, baseURL: nil)
        } else {
            context.coordinator.pendingHTML = doc
        }
    }

    final class Coordinator: NSObject, WKNavigationDelegate {
        var ready = false
        var pendingHTML: String?
        var lastLoaded: String?

        func webView(_ webView: WKWebView, decidePolicyFor navigationAction: WKNavigationAction, decisionHandler: @escaping @MainActor @Sendable (WKNavigationActionPolicy) -> Void) {
            if let url = navigationAction.request.url {
                if url.absoluteString == "about:blank" {
                    decisionHandler(.allow)
                    return
                }
                if navigationAction.navigationType == .linkActivated, LinkPolicy.opens(url) {
                    NSWorkspace.shared.open(url)
                }
            }
            decisionHandler(.cancel)
        }
    }
}
