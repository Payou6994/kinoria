import SwiftUI

/// Kinoria for iPhone and iPad: the Kinoria server interface full screen.
///
/// - On first launch, the server address is entered (then kept). It can be changed from the error screen
///   (server unreachable) or with « Changer de serveur » in the page's account menu.
/// - The page detects the app (« KinoriaiOS » in the browser user agent) and plays conversions and live TV
///   as HLS, which iOS video plays natively (full screen, picture in picture, AirPlay).
@main
struct KinoriaApp: App {
    var body: some Scene {
        WindowGroup {
            RootView()
                .preferredColorScheme(.dark)
        }
    }
}

/// Interface colours, taken from the web theme.
enum Theme {
    // « Avant-première » style: neutral black, vermilion in flat areas only (see web/src/theme.css).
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

    /// Back to the setup screen, with the explanation if any.
    func reset(_ message: String? = nil) {
        error = message
        server = nil
    }

    /// Entered address → server URL (http:// added if missing). nil if it has no host.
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
    /// First server page loaded: until then, the « Connexion… » screen stays on top.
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
