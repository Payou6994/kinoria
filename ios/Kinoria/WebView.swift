import AVFoundation
import SwiftUI
import VideoToolbox
import WebKit

/// The Kinoria server page in a web view: videos played in the page (and in native full screen), session cookies
/// kept, swipe to go back. Links to other sites (TMDb pages, YouTube) open in Safari; an authentication page in
/// front of the server (access proxy) stays in the app.
struct WebView: UIViewRepresentable {
    let server: URL
    let onFailure: (String) -> Void
    let onChangeServer: () -> Void
    let onLoaded: () -> Void

    func makeCoordinator() -> Coordinator { Coordinator(self) }

    func makeUIView(context: Context) -> WKWebView {
        let config = WKWebViewConfiguration()
        config.allowsInlineMediaPlayback = true
        config.allowsPictureInPictureMediaPlayback = true
        config.allowsAirPlayForMediaPlayback = true
        config.mediaTypesRequiringUserActionForPlayback = []
        config.websiteDataStore = .default() // session cookies kept between launches
        // Identifier added to the user agent: the page knows it runs in the app (HLS playback).
        // App version, shown by the « About » page (web/src/device.ts).
        let version = Bundle.main.infoDictionary?["CFBundleShortVersionString"] as? String ?? "1.0"
        config.applicationNameForUserAgent = "KinoriaiOS/\(version) Mobile/15E148 Safari/604.1"
        // Native player: the page calls window.KinoriaApp.play(json), like the TV's KinoriaTV bridge;
        // changeServer() (account menu) goes back to the setup screen.
        // dolbyVision: the device decodes Dolby Vision in hardware and its screen shows HDR; otherwise the
        // page asks for a version with an HDR10 base rather than Dolby Vision profile 5.
        // The screen's own HDR modes say it (iPhone 12 and later): the hardware decoder query alone answers no on iPhones
        // that do show Dolby Vision, which sent them the SDR version.
        let dolbyVision = AVPlayer.eligibleForHDRPlayback &&
            (AVPlayer.availableHDRModes.contains(.dolbyVision) || VTIsHardwareDecodeSupported(kCMVideoCodecType_DolbyVisionHEVC))
        // features: version and native features of the app, so that a newer server keeps working with an
        // older app; names shared with web/src/device.ts (NATIVE_FEATURES).
        let build = Bundle.main.infoDictionary?["CFBundleVersion"] as? String ?? "0"
        let appFeatures = ["player", "dolbyVision", "nextEpisode", "speed", "livePanel", "credits", "creditsEvents"]
        let featuresJSON = "{\"version\":\"\(version)-\(build)\",\"code\":\(Int(build) ?? 0),\"features\":[" +
            appFeatures.map { "\"\($0)\"" }.joined(separator: ",") + "]}"
        let bridge = "window.KinoriaApp = { play: function (json) { window.webkit.messageHandlers.kinoriaPlay.postMessage(String(json)); }, " +
            "changeServer: function () { window.webkit.messageHandlers.kinoriaServer.postMessage(''); }, " +
            "features: function () { return '\(featuresJSON)'; }, " +
            "dolbyVision: \(dolbyVision ? "true" : "false") };"
        config.userContentController.addUserScript(WKUserScript(source: bridge, injectionTime: .atDocumentStart, forMainFrameOnly: true))
        config.userContentController.add(context.coordinator, name: "kinoriaPlay")
        config.userContentController.add(context.coordinator, name: "kinoriaServer")

        let web = WKWebView(frame: .zero, configuration: config)
        web.isOpaque = false
        web.backgroundColor = UIColor(Theme.background)
        web.scrollView.backgroundColor = UIColor(Theme.background)
        web.scrollView.contentInsetAdjustmentBehavior = .never
        web.allowsBackForwardNavigationGestures = true
        web.navigationDelegate = context.coordinator
        web.uiDelegate = context.coordinator

        // Pull down: reload the page.
        let refresh = UIRefreshControl()
        refresh.tintColor = UIColor(Style.ivory)
        refresh.addTarget(context.coordinator, action: #selector(Coordinator.reload(_:)), for: .valueChanged)
        web.scrollView.refreshControl = refresh

        web.load(URLRequest(url: server))
        context.coordinator.web = web
        return web
    }

    func updateUIView(_ web: WKWebView, context: Context) {
        context.coordinator.parent = self
    }

    @MainActor
    final class Coordinator: NSObject, WKNavigationDelegate, WKUIDelegate, WKScriptMessageHandler {
        /// The native player is on screen.
        private var playing = false
        /// The page was killed under it.
        private var pageLost = false
        var parent: WebView
        weak var web: WKWebView?

        init(_ parent: WebView) { self.parent = parent }

        /// The page hands playback to the native player (original file, see NativePlayer.swift).
        func userContentController(_ controller: WKUserContentController, didReceive message: WKScriptMessage) {
            if message.name == "kinoriaServer" {
                parent.onChangeServer()
                return
            }
            guard message.name == "kinoriaPlay", message.frameInfo.isMainFrame, let json = message.body as? String, let web,
                  let page = web.url,
                  let request = try? JSONDecoder().decode(PlayRequest.self, from: Data(json.utf8)) else { return }
            // Every address of the request must be the Kinoria page's own (scheme, host, port): the player sends the
            // session cookie to them.
            let own = [request.url, request.progressUrl, request.logoUrl, request.guideUrl, request.eventsUrl].filter { !$0.isEmpty }.allSatisfy { u in
                guard let p = URL(string: u) else { return false }
                return p.scheme == page.scheme && p.host == page.host && p.port == page.port
            }
            guard own else { return }
            // The page's session cookie, to save the position from the player.
            web.configuration.websiteDataStore.httpCookieStore.getAllCookies { cookies in
                let host = (URL(string: request.url)?.host ?? "").lowercased()
                let header = cookies.filter { c in
                    let domain = c.domain.lowercased().trimmingCharacters(in: CharacterSet(charactersIn: "."))
                    return host == domain || host.hasSuffix("." + domain)
                }
                    .map { "\($0.name)=\($0.value)" }.joined(separator: "; ")
                Task { @MainActor in
                    // One player at a time: they share one engine, a second one would stop the film under the first.
                    guard !self.playing else { return }
                    self.playing = true
                    let player = NativePlayerController(request: request, cookie: header.isEmpty ? nil : header) { [weak self, weak web] result in
                        self?.playing = false
                        if self?.pageLost == true {
                            self?.pageLost = false
                            web?.reload()
                            return
                        }
                        let literal = (try? JSONSerialization.data(withJSONObject: [result], options: .fragmentsAllowed))
                            .flatMap { String(data: $0, encoding: .utf8) }
                            .map { String($0.dropFirst().dropLast()) } ?? "\"{}\""
                        web?.evaluateJavaScript("window.kinoriaPlayerDone && window.kinoriaPlayerDone(\(literal))")
                    }
                    var top = web.window?.rootViewController
                    while let next = top?.presentedViewController { top = next }
                    top?.present(player, animated: true)
                }
            }
        }

        @objc func reload(_ sender: UIRefreshControl) {
            web?.reload()
            sender.endRefreshing()
        }

        /// Same site as the server (or a subdomain of the same domain, for an authentication proxy): in the app;
        /// other sites: Safari.
        private func belongs(_ url: URL) -> Bool {
            guard let host = url.host?.lowercased(), let own = parent.server.host?.lowercased() else { return false }
            if host == own { return true }
            // IP address or name without a domain: only the server itself.
            let labels = own.split(separator: ".")
            guard labels.count >= 2, let last = labels.last, Int(last) == nil else { return false }
            let domain = labels.suffix(2).joined(separator: ".")
            return host == domain || host.hasSuffix("." + domain)
        }

        func webView(_ webView: WKWebView, decidePolicyFor action: WKNavigationAction, decisionHandler: @escaping (WKNavigationActionPolicy) -> Void) {
            guard let url = action.request.url else { return decisionHandler(.cancel) }
            let scheme = url.scheme?.lowercased() ?? ""
            if scheme == "about" || scheme == "blob" || scheme == "data" { return decisionHandler(.allow) }
            if (scheme == "http" || scheme == "https") && (belongs(url) || action.targetFrame?.isMainFrame == false) {
                return decisionHandler(.allow)
            }
            // External link (TMDb, YouTube…): opened in Safari. Other schemes (another app) are not opened: the page has
            // no reason to launch an app, and a link from elsewhere must not.
            if scheme == "http" || scheme == "https" { UIApplication.shared.open(url) }
            decisionHandler(.cancel)
        }

        /// target="_blank" links: opened in Safari.
        func webView(_ webView: WKWebView, createWebViewWith configuration: WKWebViewConfiguration, for action: WKNavigationAction, windowFeatures: WKWindowFeatures) -> WKWebView? {
            if let url = action.request.url, ["http", "https"].contains(url.scheme?.lowercased() ?? "") { UIApplication.shared.open(url) }
            return nil
        }

        func webView(_ webView: WKWebView, didFailProvisionalNavigation navigation: WKNavigation!, withError error: Error) {
            let e = error as NSError
            if e.code == NSURLErrorCancelled { return }
            parent.onFailure(tr("Serveur injoignable : vérifiez l'adresse et le port.", "Server unreachable: check the address and port."))
        }

        func webView(_ webView: WKWebView, didFinish navigation: WKNavigation!) {
            parent.onLoaded()
        }

        /// Page process killed by iOS (memory): reload it, once the player is closed (the page would start it again).
        func webViewWebContentProcessDidTerminate(_ webView: WKWebView) {
            if playing { pageLost = true } else { webView.reload() }
        }
    }
}
