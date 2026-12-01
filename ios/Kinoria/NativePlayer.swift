import AVKit
import AetherEngine
import Combine
import UIKit

/// Lecteur natif de l'application iOS (AetherEngine) : lit le fichier d'origine fourni par Kinoria, sans conversion
/// par le serveur. FFmpeg ouvre le conteneur (MKV…) ; l'image passe par le décodeur et l'affichage d'Apple (HDR,
/// Dolby Vision, image dans l'image, AirPlay), avec repli automatique sur un décodage logiciel quand le décodeur
/// matériel refuse le flux. La page le demande par `window.KinoriaApp.play(json)` (même contrat que Kinoria TV) et
/// reçoit le résultat par `window.kinoriaPlayerDone(json)`.

/// Ce que la page transmet (voir web/src/components/Player.tsx).
struct PlayRequest: Decodable {
    let url: String
    var title: String = ""
    var subtitle: String = ""
    var quality: String = "" // « 4K · Dolby Vision » : version réellement lue
    var startMs: Double = 0
    var durationMs: Double = 0
    var progressUrl: String = ""
    var episode: Int = 0
    var audioLang: String = ""
    var subtitleLang: String = ""
}

/// Un seul moteur pour toute la vie de l'application (recommandation d'AetherEngine).
@MainActor
enum Playback {
    static let engine: AetherEngine? = try? AetherEngine()
}

@MainActor
final class NativePlayerController: AVPlayerViewController {
    private let request: PlayRequest
    private let cookie: String?
    private let onDone: (String) -> Void
    private var bag = Set<AnyCancellable>()
    private let softwareView = AetherPlayerView(frame: .zero)
    private var softwareMounted = false
    private let fallbackControls = FallbackControls()
    private var saveTimer: Timer?
    private var finished = false
    private var started = false

    init(request: PlayRequest, cookie: String?, onDone: @escaping (String) -> Void) {
        self.request = request
        self.cookie = cookie
        self.onDone = onDone
        super.init(nibName: nil, bundle: nil)
        modalPresentationStyle = .fullScreen
    }

    required init?(coder: NSCoder) { fatalError("non utilisé") }

    override func viewDidLoad() {
        super.viewDidLoad()
        view.backgroundColor = .black
        showsPlaybackControls = true
        allowsPictureInPicturePlayback = true
        videoGravity = .resizeAspect
        guard let engine = Playback.engine, let url = URL(string: request.url) else {
            finish(error: "Le lecteur n'a pas pu démarrer.")
            return
        }
        engine.backgroundPlaybackEnabled = true
        bind(engine)
        fallbackControls.onClose = { [weak self] in self?.close() }
        fallbackControls.onToggle = { engine.togglePlayPause() }
        fallbackControls.onSkip = { delta in
            Task { await engine.seek(to: max(0, engine.clock.currentTime + delta)) }
        }

        var options = LoadOptions()
        options.preferredAudioLanguages = Self.languages(request.audioLang)
        if !request.subtitleLang.isEmpty, request.subtitleLang != "off" {
            options.preferredSubtitleLanguages = Self.languages(request.subtitleLang)
        }
        options.prepareNativeSubtitles = true // sous-titres dessinés par AVKit (image dans l'image, AirPlay)
        options.nativeAudioTrackMenu = true // toutes les pistes son dans le menu d'AVKit
        let start = request.startMs > 0 ? request.startMs / 1000 : nil
        Task { [weak self] in
            do {
                try await engine.load(url: url, startPosition: start, options: options)
                self?.started = true
            } catch is CancellationError {
                // chargement remplacé par un autre : rien à signaler
            } catch {
                self?.finish(error: "Lecture impossible : \(error.localizedDescription)")
            }
        }
        saveTimer = Timer.scheduledTimer(withTimeInterval: 15, repeats: true) { [weak self] _ in
            Task { @MainActor in self?.saveProgress() }
        }
    }

    /// Langues préférées : celle de la page (code ISO 639-1 ou 639-2), puis le français.
    private static func languages(_ lang: String) -> [String] {
        var out: [String] = []
        if !lang.isEmpty { out.append(lang) }
        for l in ["fr", "fre", "fra"] where !out.contains(l) { out.append(l) }
        return out
    }

    private func bind(_ engine: AetherEngine) {
        // Décodage matériel : AVKit affiche le lecteur du moteur, avec ses commandes, menus, PiP et AirPlay.
        engine.$currentAVPlayer
            .receive(on: DispatchQueue.main)
            .sink { [weak self] player in
                guard let self else { return }
                self.player = player
                if let player {
                    player.allowsExternalPlayback = true
                    player.usesExternalPlaybackWhileExternalScreenIsActive = true
                    self.stageNowPlaying(engine)
                }
            }
            .store(in: &bag)
        // Décodage logiciel (fichier refusé par le décodeur matériel) : surface du moteur et commandes Kinoria.
        engine.$playbackBackend
            .receive(on: DispatchQueue.main)
            .sink { [weak self] backend in
                switch backend {
                case .software, .aether: self?.mountSoftware(engine)
                default: self?.unmountSoftware(engine)
                }
            }
            .store(in: &bag)
        engine.$state
            .receive(on: DispatchQueue.main)
            .sink { [weak self] state in
                guard let self else { return }
                self.fallbackControls.setPlaying(state == .playing)
                switch state {
                case .ended:
                    self.finish(ended: true)
                case .error(let message):
                    self.finish(error: message.isEmpty ? "La lecture s'est interrompue." : message)
                default:
                    break
                }
            }
            .store(in: &bag)
    }

    private func mountSoftware(_ engine: AetherEngine) {
        guard !softwareMounted, let overlay = contentOverlayView else { return }
        for v in [softwareView as UIView, fallbackControls] {
            v.translatesAutoresizingMaskIntoConstraints = false
            overlay.addSubview(v)
            NSLayoutConstraint.activate([
                v.leadingAnchor.constraint(equalTo: overlay.leadingAnchor),
                v.trailingAnchor.constraint(equalTo: overlay.trailingAnchor),
                v.topAnchor.constraint(equalTo: overlay.topAnchor),
                v.bottomAnchor.constraint(equalTo: overlay.bottomAnchor),
            ])
        }
        engine.bind(view: softwareView)
        softwareMounted = true
    }

    private func unmountSoftware(_ engine: AetherEngine) {
        guard softwareMounted else { return }
        engine.unbind(view: softwareView)
        softwareView.removeFromSuperview()
        fallbackControls.removeFromSuperview()
        softwareMounted = false
    }

    /// Titre affiché par « À l'écoute » et l'écran verrouillé.
    private func stageNowPlaying(_ engine: AetherEngine) {
        // Titre en haut du lecteur ; épisode et qualité de la version lue en dessous.
        let detail = [request.subtitle, request.quality].filter { !$0.isEmpty }.joined(separator: " · ")
        let items = [(AVMetadataIdentifier.commonIdentifierTitle, request.title),
                     (AVMetadataIdentifier.iTunesMetadataTrackSubTitle, detail)]
            .filter { !$0.1.isEmpty }
            .map { identifier, value -> AVMetadataItem in
                let item = AVMutableMetadataItem()
                item.identifier = identifier
                item.value = value as NSString
                item.extendedLanguageTag = "und"
                return item
            }
        guard !items.isEmpty else { return }
        engine.setExternalMetadata(items)
    }

    override func viewDidDisappear(_ animated: Bool) {
        super.viewDidDisappear(animated)
        // Fermeture par le bouton d'AVKit (balayage ou ✕) : la page reprend la main.
        if isBeingDismissed || presentingViewController == nil { finish() }
    }

    private func close() {
        finish()
    }

    /// Enregistre la position (cookie de session de la page) ; en fin de lecture, la position est la durée.
    private func saveProgress(ended: Bool = false) {
        guard let engine = Playback.engine, started, let url = URL(string: request.progressUrl) else { return }
        let duration = engine.duration > 0 ? engine.duration : request.durationMs / 1000
        let position = ended && duration > 0 ? duration : engine.clock.currentTime
        var body: [String: Any] = ["position": position, "duration": duration]
        if request.episode > 0 { body["episode"] = request.episode }
        var req = URLRequest(url: url)
        req.httpMethod = "PUT"
        req.setValue("application/json", forHTTPHeaderField: "Content-Type")
        if let cookie { req.setValue(cookie, forHTTPHeaderField: "Cookie") }
        req.httpBody = try? JSONSerialization.data(withJSONObject: body)
        URLSession.shared.dataTask(with: req).resume()
    }

    private func finish(ended: Bool = false, error: String? = nil) {
        guard !finished else { return }
        finished = true
        saveTimer?.invalidate()
        saveProgress(ended: ended)
        var result: [String: Any] = [:]
        if ended { result["ended"] = true }
        if let error { result["error"] = error }
        if let engine = Playback.engine {
            result["position"] = engine.clock.currentTime
            unmountSoftware(engine)
            engine.stop()
        }
        bag.removeAll()
        let json = (try? JSONSerialization.data(withJSONObject: result)).flatMap { String(data: $0, encoding: .utf8) } ?? "{}"
        if presentingViewController != nil && !isBeingDismissed {
            dismiss(animated: true) { [onDone] in onDone(json) }
        } else {
            onDone(json)
        }
    }
}

/// Commandes de secours, aux couleurs de Kinoria, pour le décodage logiciel (AVKit n'a alors pas de lecteur à piloter).
@MainActor
final class FallbackControls: UIView {
    var onClose: () -> Void = {}
    var onToggle: () -> Void = {}
    var onSkip: (Double) -> Void = { _ in }
    private let playButton = UIButton(type: .system)

    override init(frame: CGRect) {
        super.init(frame: frame)
        backgroundColor = .clear
        let accent = UIColor(red: 1, green: 0xB5 / 255, blue: 0x47 / 255, alpha: 1)
        func button(_ symbol: String, _ action: @escaping () -> Void) -> UIButton {
            let b = UIButton(type: .system, primaryAction: UIAction { _ in action() })
            b.setImage(UIImage(systemName: symbol, withConfiguration: UIImage.SymbolConfiguration(pointSize: 30, weight: .semibold)), for: .normal)
            b.tintColor = .white
            b.backgroundColor = UIColor(white: 0, alpha: 0.45)
            b.layer.cornerRadius = 32
            b.translatesAutoresizingMaskIntoConstraints = false
            b.widthAnchor.constraint(equalToConstant: 64).isActive = true
            b.heightAnchor.constraint(equalToConstant: 64).isActive = true
            return b
        }
        let close = button("xmark") { [weak self] in self?.onClose() }
        let back = button("gobackward.10") { [weak self] in self?.onSkip(-10) }
        let fwd = button("goforward.10") { [weak self] in self?.onSkip(10) }
        playButton.setImage(UIImage(systemName: "pause.fill", withConfiguration: UIImage.SymbolConfiguration(pointSize: 34, weight: .bold)), for: .normal)
        playButton.tintColor = UIColor(red: 0x14 / 255, green: 0x0D / 255, blue: 0x12 / 255, alpha: 1)
        playButton.backgroundColor = accent
        playButton.layer.cornerRadius = 40
        playButton.translatesAutoresizingMaskIntoConstraints = false
        playButton.widthAnchor.constraint(equalToConstant: 80).isActive = true
        playButton.heightAnchor.constraint(equalToConstant: 80).isActive = true
        playButton.addAction(UIAction { [weak self] _ in self?.onToggle() }, for: .touchUpInside)
        let row = UIStackView(arrangedSubviews: [back, playButton, fwd])
        row.axis = .horizontal
        row.spacing = 36
        row.alignment = .center
        row.translatesAutoresizingMaskIntoConstraints = false
        addSubview(row)
        addSubview(close)
        NSLayoutConstraint.activate([
            row.centerXAnchor.constraint(equalTo: centerXAnchor),
            row.bottomAnchor.constraint(equalTo: safeAreaLayoutGuide.bottomAnchor, constant: -32),
            close.topAnchor.constraint(equalTo: safeAreaLayoutGuide.topAnchor, constant: 16),
            close.leadingAnchor.constraint(equalTo: safeAreaLayoutGuide.leadingAnchor, constant: 16),
        ])
    }

    required init?(coder: NSCoder) { fatalError("non utilisé") }

    func setPlaying(_ playing: Bool) {
        playButton.setImage(UIImage(systemName: playing ? "pause.fill" : "play.fill",
                                    withConfiguration: UIImage.SymbolConfiguration(pointSize: 34, weight: .bold)), for: .normal)
    }
}
