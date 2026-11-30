import SwiftUI

/// Écran de réglage : adresse du serveur Kinoria (ex. http://192.168.1.1:8085 ou https://kinoria.exemple.fr).
struct SetupView: View {
    @ObservedObject var settings: ServerSettings
    @State private var address = ""
    @State private var invalid = false
    @FocusState private var focused: Bool

    var body: some View {
        VStack(alignment: .leading, spacing: 18) {
            Text("kinoria")
                .font(.system(size: 44, weight: .heavy, design: .rounded))
                .foregroundStyle(LinearGradient(colors: [Theme.accent, Color(red: 1, green: 0x7A / 255, blue: 0x45 / 255)], startPoint: .leading, endPoint: .trailing))
            Text("Adresse du serveur Kinoria")
                .font(.headline)
                .foregroundColor(.white)
            TextField("http://192.168.1.1:8085", text: $address)
                .keyboardType(.URL)
                .textContentType(.URL)
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()
                .submitLabel(.go)
                .focused($focused)
                .onSubmit(connect)
                .padding(14)
                .background(Color.white.opacity(0.08))
                .overlay(RoundedRectangle(cornerRadius: 10).stroke(invalid ? Color.red : Theme.accent.opacity(0.6)))
                .clipShape(RoundedRectangle(cornerRadius: 10))
                .foregroundColor(.white)
            if let message = settings.error ?? (invalid ? "Adresse invalide (http://hôte:port)." : nil) {
                Text(message)
                    .font(.footnote)
                    .foregroundColor(Color(red: 1, green: 0.54, blue: 0.5))
            }
            Button(action: connect) {
                Text("Se connecter")
                    .font(.headline)
                    .frame(maxWidth: .infinity)
                    .padding(.vertical, 14)
                    .background(Theme.accent)
                    .foregroundColor(.black)
                    .clipShape(RoundedRectangle(cornerRadius: 10))
            }
            Text("Pour changer de serveur plus tard : appui long à trois doigts sur l'écran.")
                .font(.footnote)
                .foregroundColor(.white.opacity(0.55))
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
