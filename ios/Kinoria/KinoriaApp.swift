import SwiftUI

/// Kinoria pour iPhone et iPad : l'interface du serveur Kinoria en plein écran.
///
/// - Au premier lancement, on saisit l'adresse du serveur (gardée ensuite). Elle se change depuis l'écran d'erreur
///   (serveur injoignable) ou par « Changer de serveur » dans le menu du compte de la page.
/// - La page détecte l'application (« KinoriaiOS » dans l'identifiant du navigateur) et lit les conversions et la TV
///   en direct en HLS, que la vidéo d'iOS lit nativement (plein écran, image dans l'image, AirPlay).
@main
struct KinoriaApp: App {
    var body: some Scene {
        WindowGroup {
            RootView()
                .preferredColorScheme(.dark)
        }
    }
}

/// Couleurs de l'interface, reprises du thème web.
enum Theme {
    // Style « Avant-première » : noir neutre, vermillon en aplats seulement (voir web/src/theme.css).
    static let background = Color(red: 0x07 / 255, green: 0x07 / 255, blue: 0x08 / 255)
    static let accent = Color(red: 0xFF / 255, green: 0x5A / 255, blue: 0x36 / 255)
}

final class ServerSettings: ObservableObject {
    private static let key = "server"

    @Published var server: URL? = UserDefaults.standard.url(forKey: ServerSettings.key)
    @Published var error: String?
    func save(_ url: URL) {
        UserDefaults.standard.set(url, forKey: ServerSettings.key)
        error = nil
        server = url
    }

    /// Retour à l'écran de réglage, avec l'explication éventuelle.
    func reset(_ message: String? = nil) {
        error = message
        server = nil
    }

    /// Adresse saisie → URL du serveur (http:// ajouté si absent). nil si elle n'a pas d'hôte.
    static func normalize(_ raw: String) -> URL? {
        var s = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        while s.hasSuffix("/") { s.removeLast() }
        if s.isEmpty { return nil }
        if !s.lowercased().hasPrefix("http://") && !s.lowercased().hasPrefix("https://") { s = "http://" + s }
        guard let url = URL(string: s), let host = url.host, !host.isEmpty else { return nil }
        return url
    }
}

struct RootView: View {
    @StateObject private var settings = ServerSettings()
    /// Première page du serveur chargée : jusque-là, l'écran « Connexion… » reste par-dessus.
    @State private var loaded = false

    var body: some View {
        ZStack {
            Theme.background.ignoresSafeArea()
            if let server = settings.server {
                WebView(server: server, onFailure: { settings.reset($0) }, onChangeServer: { settings.reset() }, onLoaded: { loaded = true })
                    .ignoresSafeArea(.container, edges: .bottom)
                if !loaded {
                    ZStack {
                        Theme.background.ignoresSafeArea()
                        ConnectingView(server: server)
                    }
                }
            } else {
                SetupView(settings: settings)
            }
        }
        .onChange(of: settings.server) { loaded = false }
    }
}
