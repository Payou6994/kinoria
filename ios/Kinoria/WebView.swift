import SwiftUI
import WebKit

/// La page du serveur Kinoria dans une vue web : vidéos lues dans la page (et en plein écran natif), cookies de
/// session gardés, balayage pour revenir en arrière. Les liens vers d'autres sites (fiches TMDb, YouTube) s'ouvrent
/// dans Safari ; une page d'authentification devant le serveur (proxy d'accès) reste dans l'application.
struct WebView: UIViewRepresentable {
    let server: URL
    /// Page à ouvrir (retour d'Infuse), chargée une fois.
    let pending: URL?
    let onFailure: (String) -> Void
    let onChangeServer: () -> Void

    func makeCoordinator() -> Coordinator { Coordinator(self) }

    func makeUIView(context: Context) -> WKWebView {
        let config = WKWebViewConfiguration()
        config.allowsInlineMediaPlayback = true
        config.allowsPictureInPictureMediaPlayback = true
        config.allowsAirPlayForMediaPlayback = true
        config.mediaTypesRequiringUserActionForPlayback = []
        config.websiteDataStore = .default() // cookies de session gardés entre deux lancements
        // Identifiant ajouté au navigateur : la page sait qu'elle est dans l'application (lecture HLS).
        config.applicationNameForUserAgent = "KinoriaiOS/1.0 Mobile/15E148 Safari/604.1"
        // Lecteur natif : la page appelle window.KinoriaApp.play(json), comme le pont KinoriaTV de la TV.
        let bridge = "window.KinoriaApp = { play: function (json) { window.webkit.messageHandlers.kinoriaPlay.postMessage(String(json)); } };"
        config.userContentController.addUserScript(WKUserScript(source: bridge, injectionTime: .atDocumentStart, forMainFrameOnly: true))
        config.userContentController.add(context.coordinator, name: "kinoriaPlay")

        let web = WKWebView(frame: .zero, configuration: config)
        web.isOpaque = false
        web.backgroundColor = UIColor(Theme.background)
        web.scrollView.backgroundColor = UIColor(Theme.background)
        web.scrollView.contentInsetAdjustmentBehavior = .never
        web.allowsBackForwardNavigationGestures = true
        web.navigationDelegate = context.coordinator
        web.uiDelegate = context.coordinator

        // Appui long à trois doigts : changer de serveur.
        let press = UILongPressGestureRecognizer(target: context.coordinator, action: #selector(Coordinator.changeServer(_:)))
        press.numberOfTouchesRequired = 3
        press.minimumPressDuration = 1.0
        press.cancelsTouchesInView = false
        web.addGestureRecognizer(press)

        // Tirer vers le bas : recharger la page.
        let refresh = UIRefreshControl()
        refresh.tintColor = UIColor(Theme.accent)
        refresh.addTarget(context.coordinator, action: #selector(Coordinator.reload(_:)), for: .valueChanged)
        web.scrollView.refreshControl = refresh

        web.load(URLRequest(url: server))
        context.coordinator.web = web
        return web
    }

    func updateUIView(_ web: WKWebView, context: Context) {
        context.coordinator.parent = self
        if let pending, pending != context.coordinator.loadedPending {
            context.coordinator.loadedPending = pending
            web.load(URLRequest(url: pending))
        }
    }

    @MainActor
    final class Coordinator: NSObject, WKNavigationDelegate, WKUIDelegate, WKScriptMessageHandler {
        var parent: WebView
        weak var web: WKWebView?
        var loadedPending: URL?

        init(_ parent: WebView) { self.parent = parent }

        /// La page confie une lecture au lecteur natif (fichier d'origine, voir NativePlayer.swift).
        func userContentController(_ controller: WKUserContentController, didReceive message: WKScriptMessage) {
            guard message.name == "kinoriaPlay", let json = message.body as? String, let web,
                  let request = try? JSONDecoder().decode(PlayRequest.self, from: Data(json.utf8)) else { return }
            // Cookie de session de la page, pour enregistrer la position depuis le lecteur.
            web.configuration.websiteDataStore.httpCookieStore.getAllCookies { cookies in
                let host = URL(string: request.url)?.host ?? ""
                let header = cookies.filter { host.hasSuffix($0.domain.trimmingCharacters(in: CharacterSet(charactersIn: "."))) }
                    .map { "\($0.name)=\($0.value)" }.joined(separator: "; ")
                Task { @MainActor in
                    let player = NativePlayerController(request: request, cookie: header.isEmpty ? nil : header) { [weak web] result in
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

        @objc func changeServer(_ g: UILongPressGestureRecognizer) {
            if g.state == .began { parent.onChangeServer() }
        }

        @objc func reload(_ sender: UIRefreshControl) {
            web?.reload()
            sender.endRefreshing()
        }

        /// Même site que le serveur (ou sous-domaine du même domaine, pour un proxy d'authentification) : dans
        /// l'application ; autres sites : Safari.
        private func belongs(_ url: URL) -> Bool {
            guard let host = url.host?.lowercased(), let own = parent.server.host?.lowercased() else { return false }
            if host == own { return true }
            // Adresse IP ou nom sans domaine : seulement le serveur lui-même.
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
            // Lien externe (TMDb, YouTube…) ou autre application : ouvert hors de Kinoria.
            UIApplication.shared.open(url)
            decisionHandler(.cancel)
        }

        /// Liens target="_blank" : ouverts dans Safari.
        func webView(_ webView: WKWebView, createWebViewWith configuration: WKWebViewConfiguration, for action: WKNavigationAction, windowFeatures: WKWindowFeatures) -> WKWebView? {
            if let url = action.request.url { UIApplication.shared.open(url) }
            return nil
        }

        func webView(_ webView: WKWebView, didFailProvisionalNavigation navigation: WKNavigation!, withError error: Error) {
            let e = error as NSError
            if e.code == NSURLErrorCancelled { return }
            parent.onFailure("Serveur injoignable (\(e.localizedDescription)). Vérifiez l'adresse.")
        }

        /// Processus de la page arrêté par iOS (mémoire) : on la recharge.
        func webViewWebContentProcessDidTerminate(_ webView: WKWebView) {
            webView.reload()
        }
    }
}
