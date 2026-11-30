import SwiftUI

/// Kinoria pour iPhone et iPad : l'interface du serveur Kinoria en plein écran.
///
/// - Au premier lancement, on saisit l'adresse du serveur (gardée ensuite). Elle se change depuis l'écran d'erreur
///   (serveur injoignable) ou par un appui long à trois doigts.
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

/// Couleurs de l'interface (fond prune, ambre), reprises du thème web.
enum Theme {
    static let background = Color(red: 0x14 / 255, green: 0x0D / 255, blue: 0x12 / 255)
    static let accent = Color(red: 0xFF / 255, green: 0xB5 / 255, blue: 0x47 / 255)
}

final class ServerSettings: ObservableObject {
    private static let key = "server"

    @Published var server: URL? = UserDefaults.standard.url(forKey: ServerSettings.key)
    @Published var error: String?
    /// Page à ouvrir dans la vue web (retour d'Infuse).
    @Published var pending: URL?

    /// Retour d'Infuse : kinoria://infuse?title=42&ep=7&position=1234 → fiche du titre avec la position atteinte,
    /// que la page enregistre (voir web/src/infuse.ts).
    func handle(_ url: URL) {
        guard url.scheme == "kinoria", url.host == "infuse", let server,
              let items = URLComponents(url: url, resolvingAgainstBaseURL: false)?.queryItems,
              let title = items.first(where: { $0.name == "title" })?.value, Int(title) != nil
        else { return }
        var page = URLComponents(url: server.appendingPathComponent("titre/\(title)"), resolvingAgainstBaseURL: false)
        var query = [URLQueryItem(name: "infuse", value: "1")]
        for name in ["ep", "position"] {
            if let v = items.first(where: { $0.name == name })?.value { query.append(URLQueryItem(name: name, value: v)) }
        }
        page?.queryItems = query
        pending = page?.url
    }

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

    var body: some View {
        ZStack {
            Theme.background.ignoresSafeArea()
            if let server = settings.server {
                WebView(server: server, pending: settings.pending, onFailure: { settings.reset($0) }, onChangeServer: { settings.reset() })
                    .ignoresSafeArea(.container, edges: .bottom)
            } else {
                SetupView(settings: settings)
            }
        }
        .onOpenURL { settings.handle($0) }
    }
}
