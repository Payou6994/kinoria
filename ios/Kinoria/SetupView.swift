import SwiftUI

/// Colours and typography of the « Avant-première » style (mockup docs/maquette-avant-premiere.html, section
/// « Réglage du serveur »): sharp corners, ivory, vermilion in flat areas only, errors in pink with an icon.
enum Style {
    static let panel = Color(red: 0x12 / 255, green: 0x12 / 255, blue: 0x14 / 255)
    static let ivory = Color(red: 0xF5 / 255, green: 0xF2 / 255, blue: 0xE9 / 255)
    static let muted = Color(red: 0xA9 / 255, green: 0xA5 / 255, blue: 0x98 / 255)
    static let onAccent = Color(red: 0x14 / 255, green: 0x06 / 255, blue: 0x03 / 255)
    static let error = Color(red: 1, green: 0x8F / 255, blue: 0xA3 / 255)
    static let line = Color(red: 0xF5 / 255, green: 0xF2 / 255, blue: 0xE9 / 255).opacity(0.24)

    /// « kinoria. » mark: vermilion dot.
    static var brand: Text {
        Text("kinoria").foregroundColor(ivory) + Text(".").foregroundColor(Theme.accent)
    }

    /// Section label in condensed capitals.
    static func label(_ s: String) -> some View {
        Text(s.uppercased())
            .font(.system(size: 12, weight: .heavy).width(.condensed))
            .tracking(1.6)
            .foregroundColor(muted)
    }
}

/// Style button: vermilion fill (main action) or ivory outline, spaced capitals, sharp corners.
struct StyleButton: View {
    let title: String
    var primary = true
    let action: () -> Void

    var body: some View {
        Button(action: action) {
            Text(title.uppercased())
                .font(.system(size: 15, weight: .heavy).width(.condensed))
                .tracking(1.2)
                .frame(maxWidth: .infinity)
                .padding(.vertical, 14)
                .foregroundColor(primary ? Style.onAccent : Style.ivory)
                .background(primary ? Theme.accent : Color.clear)
                .overlay(Rectangle().stroke(primary ? Color.clear : Style.ivory, lineWidth: 2))
        }
    }
}

/// Setup screen: Kinoria server address (e.g. http://192.168.1.1:8085 or https://kinoria.exemple.fr).
/// On failure, the error in pink with its icon, « Réessayer » and « Modifier l'adresse ».
struct SetupView: View {
    @ObservedObject var settings: ServerSettings
    @State private var address = ""
    @State private var invalid = false
    @FocusState private var focused: Bool

    var body: some View {
        let message = settings.error ?? (invalid ? tr("Adresse invalide (http://hôte:port).", "Invalid address (http://host:port).") : nil)
        VStack(alignment: .leading, spacing: 10) {
            Style.brand
                .font(.system(size: 40, weight: .black).width(.expanded))
                .padding(.bottom, 8)
            Style.label(tr("Adresse du serveur", "Server address"))
            TextField("http://192.168.1.1:8085", text: $address)
                .keyboardType(.URL)
                .textContentType(.URL)
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()
                .submitLabel(.go)
                .focused($focused)
                .onSubmit(connect)
                .font(.system(size: 17, weight: .semibold).monospacedDigit())
                .padding(14)
                .background(Style.panel)
                .overlay(Rectangle().stroke(message != nil ? Style.error : (focused ? Color.white : Style.line), lineWidth: message != nil || focused ? 2 : 1))
                .foregroundColor(Style.ivory)
            if let message {
                Label(message, systemImage: "exclamationmark.triangle.fill")
                    .font(.footnote.weight(.semibold))
                    .foregroundColor(Style.error)
                    .accessibilityAddTraits(.isStaticText)
                HStack(spacing: 10) {
                    StyleButton(title: tr("Réessayer", "Retry"), action: connect)
                    StyleButton(title: tr("Modifier l'adresse", "Change the address"), primary: false) { focused = true }
                }
                .padding(.top, 8)
            } else {
                Text(tr("Sur le réseau de la maison, ou l'adresse publique de votre serveur.", "On your home network, or your server's public address."))
                    .font(.footnote)
                    .foregroundColor(Style.muted)
                StyleButton(title: tr("Se connecter", "Connect"), action: connect)
                    .padding(.top, 8)
            }
        }
        .padding(28)
        .frame(maxWidth: 520)
        .onAppear {
            address = UserDefaults.standard.url(forKey: "server")?.absoluteString ?? ""
            focused = address.isEmpty
        }
    }

    private func connect() {
        guard let url = ServerSettings.normalize(address) else {
            invalid = true
            return
        }
        invalid = false
        settings.save(url)
    }
}

/// Connecting (while the server page loads): ivory spinner and target address.
struct ConnectingView: View {
    let server: URL

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            Style.brand
                .font(.system(size: 40, weight: .black).width(.expanded))
                .padding(.bottom, 8)
            Style.label(tr("Adresse du serveur", "Server address"))
            Text(server.absoluteString)
                .font(.system(size: 17, weight: .semibold).monospacedDigit())
                .foregroundColor(Style.ivory)
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(14)
                .background(Style.panel)
                .overlay(Rectangle().stroke(Style.line, lineWidth: 1))
            HStack(spacing: 10) {
                ProgressView().tint(Style.ivory)
                Text(tr("Connexion à \(server.host ?? server.absoluteString)…", "Connecting to \(server.host ?? server.absoluteString)…"))
                    .font(.footnote.weight(.semibold))
                    .foregroundColor(Style.ivory)
            }
            .padding(.top, 6)
            .accessibilityElement(children: .combine)
        }
        .padding(28)
        .frame(maxWidth: 520)
    }
}
