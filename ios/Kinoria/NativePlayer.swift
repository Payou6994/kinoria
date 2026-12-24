import AVKit
import AetherEngine
import Combine
import MediaPlayer
import UIKit

/// Native player of the iOS app (AetherEngine): plays the original file served by Kinoria, with no conversion by
/// the server. FFmpeg opens the container (MKV…); video goes through Apple's decoder and display pipeline (HDR,
/// Dolby Vision), with an automatic fallback to software decoding when the hardware decoder rejects the stream.
/// The page requests it with `window.KinoriaApp.play(json)` (same contract as Kinoria TV) and receives the result
/// through `window.kinoriaPlayerDone(json)`.
///
/// Interface (#138): the Kinoria player of the mockup (docs/maquette-avant-premiere.html, section « Lecteur
/// Kinoria ») instead of the AVKit controls: top bar (back, title, quality pills, picture in picture, AirPlay),
/// large controls in the centre, vermilion track, one panel for audio and subtitles, subtitles drawn by Kinoria.
/// A tap shows or hides the controls, a double tap on the left or right third goes back or forward 10 s.
/// Live TV (live: true): channel banner (logo, number, current programme and its progress, next one); a swipe up or
/// down sends { zap: ±1 } back to the page, which opens the neighbouring channel.
///
/// Files: PlayRequest.swift (what the page sends, the shared engine), TrackLabels.swift (track names),
/// LiveBannerView.swift (channel banner), PlayerViews.swift (colours, fonts, track bar).

@MainActor
final class NativePlayerController: UIViewController, AVPictureInPictureControllerDelegate {
    private let request: PlayRequest
    private let cookie: String?
    private let onDone: (String) -> Void
    private var bag = Set<AnyCancellable>()
    private let surface = AetherPlayerView(frame: .zero)
    private let subtitles = SubtitleOverlay()
    private let gestureView = UIView()
    private let controls = PassthroughView()
    private let topBar = UIView()
    private let bottomBar = UIView()
    private let center = UIStackView()
    private let track = TrackBarView()
    private let timeLabel = UILabel()
    private var audioChip: UIButton?
    private var playButton: UIButton?
    private var pipButton: UIButton?
    private let panel = UIView()
    private let panelColumns = UIStackView()
    private let panelStack = UIStackView()
    private let speedRow = UIStackView()
    /// Playback speed of this playback (#141).
    private var rate: Float = 1
    private static let speeds: [Float] = [0.75, 1, 1.25, 1.5, 2]
    private let spinner = UIActivityIndicatorView(style: .large)
    private let flash = UILabel()
    private var banner: LiveBannerView?
    private var pip: AVPictureInPictureController?
    private var saveTimer: Timer?
    private var hideTimer: Timer?
    private var finished = false
    private var restoring = false
    private var started = false
    private var shown = true
    private var panelOpen = false

    private func t(_ fr: String, _ en: String) -> String { tr(fr, en, lang: request.lang) }
    private var uiLocale: Locale { Locale(identifier: isFrench(request.lang) ? "fr" : "en") }
    private var labels: TrackLabels { TrackLabels(locale: uiLocale, lang: request.lang) }
    private var phone: Bool { traitCollection.userInterfaceIdiom == .phone }

    init(request: PlayRequest, cookie: String?, onDone: @escaping (String) -> Void) {
        self.request = request
        self.cookie = cookie
        self.onDone = onDone
        super.init(nibName: nil, bundle: nil)
        modalPresentationStyle = .fullScreen
        modalTransitionStyle = .crossDissolve
    }

    required init?(coder: NSCoder) { fatalError("unused") }

    override var prefersStatusBarHidden: Bool { true }
    override var prefersHomeIndicatorAutoHidden: Bool { true }
    // Phone: landscape full screen (mockup); tablet: any orientation.
    override var supportedInterfaceOrientations: UIInterfaceOrientationMask {
        UIDevice.current.userInterfaceIdiom == .phone ? .landscape : .all
    }
    override var preferredInterfaceOrientationForPresentation: UIInterfaceOrientation { .landscapeRight }

    /// Cookie (the page's session) and language: Kinoria's refusals (connection busy…) come back in the profile language.
    private var headers: [String: String] {
        // User-Agent: named in the server's activity and history (« Kinoria iOS (lecteur) » instead of « Appareil inconnu »).
        var h = ["Accept-Language": isFrench(request.lang) ? "fr" : "en", "User-Agent": "KinoriaiOS player"]
        if let cookie { h["Cookie"] = cookie }
        return h
    }

    // MARK: - Setup

    override func viewDidLoad() {
        super.viewDidLoad()
        view.backgroundColor = .black
        for v in [surface, subtitles, gestureView, controls] as [UIView] {
            v.translatesAutoresizingMaskIntoConstraints = false
            view.addSubview(v)
            NSLayoutConstraint.activate([
                v.leadingAnchor.constraint(equalTo: view.leadingAnchor),
                v.trailingAnchor.constraint(equalTo: view.trailingAnchor),
                v.topAnchor.constraint(equalTo: view.topAnchor),
                v.bottomAnchor.constraint(equalTo: view.bottomAnchor),
            ])
        }
        buildTopBar()
        if request.live { buildBanner() } else { buildBottomBar(); buildCenter() }
        buildPanel()
        buildSpinnerAndFlash()
        buildGestures()
        if !request.live { buildCredits() }

        guard let engine = Playback.engine, let url = URL(string: request.url) else {
            finish(error: t("Le lecteur n'a pas pu démarrer.", "The player could not start."))
            return
        }
        engine.bind(view: surface)
        engine.setNowPlayingInfo([
            MPMediaItemPropertyTitle: request.title,
            MPMediaItemPropertyArtist: [request.subtitle, request.quality].filter { !$0.isEmpty }.joined(separator: " · "),
        ])
        bind(engine)

        var options = LoadOptions()
        options.httpHeaders = headers
        // One connection at the provider: no speculative side requests.
        options.maxConcurrentSourceRequests = 1
        options.isLive = request.live
        options.preferredAudioLanguages = Self.languages(request.audioLang)
        if !request.subtitleLang.isEmpty, request.subtitleLang != "off" {
            options.preferredSubtitleLanguages = Self.languages(request.subtitleLang)
        }
        options.prepareNativeSubtitles = true // renditions drawn by AVPlayer in picture in picture and on AirPlay
        let start = !request.live && request.startMs > 0 ? request.startMs / 1000 : nil
        Task { [weak self] in
            do {
                try await engine.load(url: url, startPosition: start, options: options)
                self?.started = true
                self?.scheduleHide()
            } catch is CancellationError {
                // load superseded by another one: nothing to report
            } catch {
                guard let self else { return }
                self.finish(error: self.describe(error))
            }
        }
        if !request.live {
            saveTimer = Timer.scheduledTimer(withTimeInterval: 15, repeats: true) { [weak self] _ in
                Task { @MainActor in self?.saveProgress() }
            }
        }
        banner?.load()
        showControls()
    }

    /// Preferred languages: the page's one (ISO 639-1 or 639-2 code), then French.
    private static func languages(_ lang: String) -> [String] {
        var out: [String] = []
        if !lang.isEmpty { out.append(lang) }
        for l in ["fr", "fre", "fra"] where !out.contains(l) { out.append(l) }
        return out
    }

    /// Readable reason for a failed start (the engine's raw message was shown as is), detail kept after it.
    private func describe(_ error: Error) -> String {
        if let u = error as? URLError {
            switch u.code {
            case .notConnectedToInternet, .networkConnectionLost, .cannotConnectToHost, .cannotFindHost, .timedOut:
                return t("Le serveur Kinoria ne répond pas. Vérifiez le réseau, puis réessayez.",
                         "The Kinoria server is not responding. Check the network, then try again.")
            default:
                break
            }
        }
        let detail = error.localizedDescription
        if let refusal = refusal(detail) { return refusal }
        return t("Cet iPhone n'a pas pu lire ce fichier. Essayez une autre version. Détail : \(detail)",
                 "This iPhone could not play this file. Try another version. Detail: \(detail)")
    }

    /// The server's refusal: the engine only tells its HTTP status, not the sentence that came with it.
    private func refusal(_ detail: String) -> String? {
        if detail.contains("HTTP 409") || detail.contains("HTTP 503") {
            return t("La connexion de l'abonnement est déjà utilisée par une autre lecture. Réessayez quand elle se libère.",
                     "The subscription's connection is already used by another playback. Try again when it is free.")
        }
        if detail.contains("HTTP 401") || detail.contains("HTTP 403") {
            return t("Le serveur refuse cette lecture. Reconnectez-vous, puis réessayez.",
                     "The server refuses this playback. Sign in again, then try again.")
        }
        if detail.contains("HTTP 404") {
            return t("Ce fichier n'est plus disponible.", "This file is no longer available.")
        }
        if detail.contains("HTTP 502") || detail.contains("HTTP 504") {
            return t("Le fournisseur ne répond pas pour ce fichier. Réessayez dans un instant.",
                     "The provider is not answering for this file. Try again in a moment.")
        }
        return nil
    }

    private func bind(_ engine: AetherEngine) {
        engine.$state
            .receive(on: DispatchQueue.main)
            .sink { [weak self] state in
                guard let self else { return }
                self.refreshPlayIcon()
                switch state {
                case .ended:
                    // A file cut by the provider before 95 % of its known duration is an interruption, not the end
                    // (the episode was marked watched and the next one started).
                    // The file's own duration first: the catalogue's can differ from the file.
                    let duration = engine.duration > 0 ? engine.duration : self.request.durationMs / 1000
                    if !self.request.live, duration > 0, engine.clock.currentTime < duration * 0.95 {
                        self.finish(error: self.t("La lecture s'est arrêtée avant la fin : le fournisseur a coupé le fichier.",
                                                  "Playback stopped before the end: the provider cut the file."))
                    } else {
                        self.finish(ended: true)
                    }
                case .error(let message):
                    // The engine's own text is technical: a sentence first, its detail after.
                    self.finish(error: self.refusal(message) ?? (message.isEmpty
                        ? self.t("La lecture s'est interrompue.", "Playback stopped.")
                        : self.t("La lecture s'est interrompue. Détail : \(message)", "Playback stopped. Detail: \(message)")))
                case .paused:
                    if self.started, !self.request.live { self.showControls() }
                case .playing:
                    self.scheduleHide()
                default:
                    break
                }
            }
            .store(in: &bag)
        engine.$playbackPhase
            .receive(on: DispatchQueue.main)
            .sink { [weak self] phase in
                switch phase {
                // The spinner takes the play button's place: both ivory at the centre, it was hidden behind it.
                case .loading, .rebuffering, .seeking, .stalled:
                    self?.spinner.startAnimating()
                    self?.playButton?.alpha = 0
                default:
                    self?.spinner.stopAnimating()
                    self?.playButton?.alpha = 1
                }
            }
            .store(in: &bag)
        engine.clock.$currentTime
            .throttle(for: .milliseconds(250), scheduler: DispatchQueue.main, latest: true)
            .sink { [weak self] _ in self?.refreshProgress() }
            .store(in: &bag)
        engine.$subtitleCues
            .receive(on: DispatchQueue.main)
            .sink { [weak self] cues in self?.subtitles.setCues(cues) }
            .store(in: &bag)
        engine.clock.$sourceTime
            .receive(on: DispatchQueue.main)
            .sink { [weak self] time in self?.subtitles.show(at: time) }
            .store(in: &bag)
        Publishers.CombineLatest(engine.$audioTracks, engine.$activeAudioTrackIndex)
            .receive(on: DispatchQueue.main)
            .sink { [weak self] _, _ in
                self?.refreshChip()
                if self?.panelOpen == true { self?.fillPanel() }
            }
            .store(in: &bag)
        Publishers.CombineLatest(engine.$subtitleTracks, engine.$activeSubtitleTrackIndex)
            .receive(on: DispatchQueue.main)
            .sink { [weak self] _, _ in if self?.panelOpen == true { self?.fillPanel() } }
            .store(in: &bag)
        // Picture in picture: the controller follows the route (AVPlayerLayer natively, the engine's own layer in software).
        engine.$videoRoute.map { _ in () }
            .merge(with: engine.$softwarePiPSource.map { _ in () }, engine.$currentAVPlayer.map { _ in () })
            .receive(on: DispatchQueue.main)
            .sink { [weak self] in self?.rebuildPiP() }
            .store(in: &bag)
        engine.$currentAVPlayer
            .receive(on: DispatchQueue.main)
            .sink { player in
                // AirPlay: the picture goes to the receiver.
                player?.allowsExternalPlayback = true
                player?.usesExternalPlaybackWhileExternalScreenIsActive = true
            }
            .store(in: &bag)
    }

    // MARK: - Interface

    private func buildTopBar() {
        let shade = ShadeView(top: true)
        let row = UIStackView()
        row.axis = .horizontal
        row.alignment = .top
        row.spacing = 10
        row.addArrangedSubview(K.iconButton("chevron.left", size: 44, label: t("Retour", "Back")) { [weak self] in self?.finish() })
        let titles = UIStackView()
        titles.axis = .vertical
        titles.spacing = 2
        let title = UILabel()
        title.text = request.title.uppercased(with: uiLocale)
        title.font = K.condensed(phone ? 20 : 26, .black)
        title.textColor = K.ivory
        title.lineBreakMode = .byTruncatingTail
        titles.addArrangedSubview(title)
        if !request.subtitle.isEmpty, !request.live {
            let sub = UILabel()
            sub.text = request.subtitle
            sub.font = UIFont.systemFont(ofSize: 14, weight: .medium)
            sub.textColor = K.ivory.withAlphaComponent(0.75)
            titles.addArrangedSubview(sub)
        }
        titles.isLayoutMarginsRelativeArrangement = true
        titles.layoutMargins = UIEdgeInsets(top: 8, left: 0, bottom: 0, right: 0)
        titles.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)
        row.addArrangedSubview(titles)
        let pills = UIStackView()
        pills.axis = .horizontal
        pills.spacing = 6
        pills.alignment = .center
        for q in request.quality.components(separatedBy: " · ") where !q.isEmpty { pills.addArrangedSubview(K.pill(q)) }
        if request.live {
            let replay = request.replayFrom > 0
            if !replay {
                // « En direct » badge of the mockup: ivory dot that pulses (it was still), capitals, never red.
                // Still when the system asks for reduced motion.
                let dot = UILabel()
                dot.text = "●"
                dot.font = K.condensed(12, .heavy)
                dot.textColor = K.ivory
                pills.addArrangedSubview(dot)
                if !UIAccessibility.isReduceMotionEnabled {
                    UIView.animate(withDuration: 0.8, delay: 0, options: [.repeat, .autoreverse, .allowUserInteraction]) { dot.alpha = 0.3 }
                }
            }
            let onAir = UILabel()
            // Replay from the archive: a framed « Revoir » instead of the dot.
            onAir.text = replay ? "  \(t("REVOIR", "REPLAY"))  " : t("EN DIRECT", "LIVE")
            if replay {
                onAir.layer.borderColor = K.ivory.cgColor
                onAir.layer.borderWidth = 1
            }
            onAir.font = K.condensed(12, .heavy)
            onAir.textColor = K.ivory
            pills.addArrangedSubview(onAir)
            // Audio and subtitles of the channel (the movie bar's chip is not there for live TV).
            pills.addArrangedSubview(K.iconButton("captions.bubble", size: 44, label: t("Audio et sous-titres", "Audio and subtitles")) { [weak self] in
                self?.showControls()
                self?.openPanel()
            })
        }
        pills.isLayoutMarginsRelativeArrangement = true
        pills.layoutMargins = UIEdgeInsets(top: 10, left: 0, bottom: 0, right: 4)
        pills.setContentHuggingPriority(.required, for: .horizontal)
        row.addArrangedSubview(pills)
        let pipB = K.iconButton("pip.enter", size: 44, label: t("Image dans l'image", "Picture in picture")) { [weak self] in
            self?.pip?.startPictureInPicture()
        }
        pipB.isHidden = true
        pipButton = pipB
        row.addArrangedSubview(pipB)
        let route = AVRoutePickerView()
        route.tintColor = .white
        route.activeTintColor = K.vermilion
        route.prioritizesVideoDevices = true
        route.translatesAutoresizingMaskIntoConstraints = false
        route.widthAnchor.constraint(equalToConstant: 44).isActive = true
        route.heightAnchor.constraint(equalToConstant: 44).isActive = true
        row.addArrangedSubview(route)

        for v in [topBar, shade, row] as [UIView] { v.translatesAutoresizingMaskIntoConstraints = false }
        controls.addSubview(topBar)
        topBar.addSubview(shade)
        topBar.addSubview(row)
        NSLayoutConstraint.activate([
            topBar.leadingAnchor.constraint(equalTo: controls.leadingAnchor),
            topBar.trailingAnchor.constraint(equalTo: controls.trailingAnchor),
            topBar.topAnchor.constraint(equalTo: controls.topAnchor),
            shade.leadingAnchor.constraint(equalTo: topBar.leadingAnchor),
            shade.trailingAnchor.constraint(equalTo: topBar.trailingAnchor),
            shade.topAnchor.constraint(equalTo: topBar.topAnchor),
            shade.bottomAnchor.constraint(equalTo: topBar.bottomAnchor),
            row.leadingAnchor.constraint(equalTo: controls.safeAreaLayoutGuide.leadingAnchor, constant: 12),
            row.trailingAnchor.constraint(equalTo: controls.safeAreaLayoutGuide.trailingAnchor, constant: -12),
            row.topAnchor.constraint(equalTo: controls.safeAreaLayoutGuide.topAnchor, constant: 8),
            topBar.bottomAnchor.constraint(equalTo: row.bottomAnchor, constant: 40),
        ])
    }

    private func buildCenter() {
        center.axis = .horizontal
        center.alignment = .center
        center.spacing = phone ? 44 : 64
        center.translatesAutoresizingMaskIntoConstraints = false
        center.addArrangedSubview(K.iconButton("gobackward.10", size: 64, label: t("Reculer de 10 secondes", "Back 10 seconds")) { [weak self] in
            self?.seek(by: -10)
        })
        let play = K.iconButton("pause.fill", size: 80, main: true, label: t("Pause", "Pause")) { [weak self] in self?.togglePlay() }
        playButton = play
        center.addArrangedSubview(play)
        center.addArrangedSubview(K.iconButton("goforward.10", size: 64, label: t("Avancer de 10 secondes", "Forward 10 seconds")) { [weak self] in
            self?.seek(by: 10)
        })
        controls.addSubview(center)
        NSLayoutConstraint.activate([
            center.centerXAnchor.constraint(equalTo: controls.centerXAnchor),
            center.centerYAnchor.constraint(equalTo: controls.centerYAnchor),
        ])
    }

    private func buildBottomBar() {
        let shade = ShadeView(top: false)
        track.onScrub = { [weak self] s in self?.showTime(s) }
        track.onSeek = { [weak self] s in
            self?.report("seek", target: s)
            self?.go(to: s)
            self?.scheduleHide()
        }
        timeLabel.font = UIFont.monospacedDigitSystemFont(ofSize: 15, weight: .bold)
        timeLabel.textColor = .white
        let chip = K.chip("captions.bubble", t("Audio", "Audio")) { [weak self] in self?.openPanel() }
        chip.accessibilityLabel = t("Audio et sous-titres", "Audio and subtitles")
        audioChip = chip
        let row = UIStackView(arrangedSubviews: [timeLabel, UIView(), chip])
        row.axis = .horizontal
        row.alignment = .center
        row.spacing = 8
        if !request.nextTitle.isEmpty {
            // Next episode during the whole episode, on every device (mockup).
            let next = K.chip("forward.end.fill", t("Épisode suivant", "Next episode")) { [weak self] in
                self?.report("skip-credits")
                self?.playNext()
            }
            row.addArrangedSubview(next)
        }
        for v in [bottomBar, shade, track, row] as [UIView] { v.translatesAutoresizingMaskIntoConstraints = false }
        controls.addSubview(bottomBar)
        bottomBar.addSubview(shade)
        bottomBar.addSubview(track)
        bottomBar.addSubview(row)
        let g = controls.safeAreaLayoutGuide
        NSLayoutConstraint.activate([
            bottomBar.leadingAnchor.constraint(equalTo: controls.leadingAnchor),
            bottomBar.trailingAnchor.constraint(equalTo: controls.trailingAnchor),
            bottomBar.bottomAnchor.constraint(equalTo: controls.bottomAnchor),
            shade.leadingAnchor.constraint(equalTo: bottomBar.leadingAnchor),
            shade.trailingAnchor.constraint(equalTo: bottomBar.trailingAnchor),
            shade.topAnchor.constraint(equalTo: bottomBar.topAnchor),
            shade.bottomAnchor.constraint(equalTo: bottomBar.bottomAnchor),
            track.leadingAnchor.constraint(equalTo: g.leadingAnchor, constant: 8),
            track.trailingAnchor.constraint(equalTo: g.trailingAnchor, constant: -8),
            track.heightAnchor.constraint(equalToConstant: 36),
            track.topAnchor.constraint(equalTo: bottomBar.topAnchor, constant: 56),
            row.leadingAnchor.constraint(equalTo: g.leadingAnchor, constant: 18),
            row.trailingAnchor.constraint(equalTo: g.trailingAnchor, constant: -18),
            row.topAnchor.constraint(equalTo: track.bottomAnchor, constant: 4),
            row.bottomAnchor.constraint(equalTo: g.bottomAnchor, constant: -8),
        ])
    }

    private func buildBanner() {
        let b = LiveBannerView(request: request, headers: headers, french: isFrench(request.lang), locale: uiLocale)
        banner = b
        b.translatesAutoresizingMaskIntoConstraints = false
        controls.addSubview(b)
        NSLayoutConstraint.activate([
            b.leadingAnchor.constraint(equalTo: controls.leadingAnchor),
            b.trailingAnchor.constraint(equalTo: controls.trailingAnchor),
            b.bottomAnchor.constraint(equalTo: controls.bottomAnchor),
        ])
    }

    private func buildPanel() {
        panel.backgroundColor = K.panel
        panel.isHidden = true
        let scroll = UIScrollView()
        panelColumns.axis = .horizontal
        panelColumns.alignment = .top
        panelColumns.distribution = .fillEqually
        panelColumns.spacing = 18
        speedRow.axis = .horizontal
        speedRow.distribution = .fillEqually
        speedRow.layer.borderColor = UIColor(white: 1, alpha: 0.14).cgColor
        speedRow.layer.borderWidth = 1
        let speedBox = column(t("Vitesse", "Speed"))
        speedBox.addArrangedSubview(speedRow)
        speedBox.isHidden = request.live // no playback speed for live TV
        panelStack.axis = .vertical
        panelStack.spacing = 24
        panelStack.addArrangedSubview(panelColumns)
        panelStack.addArrangedSubview(speedBox)
        for v in [panel, scroll, panelStack] as [UIView] { v.translatesAutoresizingMaskIntoConstraints = false }
        view.addSubview(panel)
        panel.addSubview(scroll)
        scroll.addSubview(panelStack)
        NSLayoutConstraint.activate([
            panel.trailingAnchor.constraint(equalTo: view.trailingAnchor),
            panel.topAnchor.constraint(equalTo: view.topAnchor),
            panel.bottomAnchor.constraint(equalTo: view.bottomAnchor),
            panel.widthAnchor.constraint(equalTo: view.widthAnchor, multiplier: phone ? 0.62 : 0.5),
            scroll.leadingAnchor.constraint(equalTo: panel.leadingAnchor),
            scroll.trailingAnchor.constraint(equalTo: panel.safeAreaLayoutGuide.trailingAnchor),
            scroll.topAnchor.constraint(equalTo: panel.safeAreaLayoutGuide.topAnchor),
            scroll.bottomAnchor.constraint(equalTo: panel.safeAreaLayoutGuide.bottomAnchor),
            panelStack.leadingAnchor.constraint(equalTo: scroll.contentLayoutGuide.leadingAnchor, constant: 18),
            panelStack.trailingAnchor.constraint(equalTo: scroll.contentLayoutGuide.trailingAnchor, constant: -18),
            panelStack.topAnchor.constraint(equalTo: scroll.contentLayoutGuide.topAnchor, constant: 22),
            panelStack.bottomAnchor.constraint(equalTo: scroll.contentLayoutGuide.bottomAnchor, constant: -22),
            panelStack.widthAnchor.constraint(equalTo: scroll.frameLayoutGuide.widthAnchor, constant: -36),
        ])
    }

    private func buildSpinnerAndFlash() {
        spinner.color = K.ivory
        spinner.hidesWhenStopped = true
        flash.font = K.condensed(22)
        flash.textColor = K.ivory
        flash.layer.shadowColor = UIColor.black.cgColor
        flash.layer.shadowOpacity = 1
        flash.layer.shadowRadius = 4
        flash.alpha = 0
        for v in [spinner, flash] as [UIView] {
            v.translatesAutoresizingMaskIntoConstraints = false
            view.addSubview(v)
        }
        NSLayoutConstraint.activate([
            spinner.centerXAnchor.constraint(equalTo: view.centerXAnchor),
            spinner.centerYAnchor.constraint(equalTo: view.centerYAnchor),
            flash.centerYAnchor.constraint(equalTo: view.centerYAnchor),
        ])
    }

    private var flashX: NSLayoutConstraint?

    /// « ‹‹ 10 s » on the side that was tapped twice.
    private func showFlash(_ text: String, left: Bool) {
        flash.text = text
        flashX?.isActive = false
        flashX = left ? flash.leadingAnchor.constraint(equalTo: view.safeAreaLayoutGuide.leadingAnchor, constant: 64)
            : flash.trailingAnchor.constraint(equalTo: view.safeAreaLayoutGuide.trailingAnchor, constant: -64)
        flashX?.isActive = true
        flash.alpha = 1
        UIView.animate(withDuration: 0.3, delay: 0.5, options: []) { self.flash.alpha = 0 }
    }

    private func buildGestures() {
        let double = UITapGestureRecognizer(target: self, action: #selector(doubleTap(_:)))
        double.numberOfTapsRequired = 2
        let single = UITapGestureRecognizer(target: self, action: #selector(singleTap))
        single.require(toFail: double)
        gestureView.addGestureRecognizer(double)
        gestureView.addGestureRecognizer(single)
        if request.live {
            for dir in [UISwipeGestureRecognizer.Direction.up, .down] {
                let swipe = UISwipeGestureRecognizer(target: self, action: #selector(swiped(_:)))
                swipe.direction = dir
                gestureView.addGestureRecognizer(swipe)
            }
        }
    }

    @objc private func singleTap() {
        if panelOpen { closePanel() } else if shown { hideControls() } else { showControls() }
    }

    @objc private func doubleTap(_ g: UITapGestureRecognizer) {
        guard !request.live else { return }
        let x = g.location(in: view).x
        let w = view.bounds.width
        if x < w / 3 {
            seek(by: -10)
            showFlash("‹‹  10 s", left: true)
        } else if x > 2 * w / 3 {
            seek(by: 10)
            showFlash("10 s  ››", left: false)
        } else {
            togglePlay()
        }
    }

    /// Live: a swipe up opens the next channel, down the previous one (the page opens it).
    @objc private func swiped(_ g: UISwipeGestureRecognizer) {
        guard !panelOpen else { return } // the audio panel is open: no channel change under it
        finish(extra: ["zap": g.direction == .up ? 1 : -1])
    }

    // MARK: - Controls on screen

    private func showControls() {
        shown = true
        banner?.refresh()
        UIView.animate(withDuration: 0.18) { self.controls.alpha = 1 }
        refreshProgress()
        scheduleHide()
    }

    private func hideControls() {
        guard !panelOpen, !track.dragging else { return }
        shown = false
        UIView.animate(withDuration: 0.25) { self.controls.alpha = 0 }
    }

    /// Controls hidden after 4 s of playback (live banner: 5 s); they stay while paused.
    private func scheduleHide() {
        hideTimer?.invalidate()
        // VoiceOver: the controls stay on screen, a hidden control could not be reached again.
        if UIAccessibility.isVoiceOverRunning { return }
        hideTimer = Timer.scheduledTimer(withTimeInterval: request.live ? 5 : 4, repeats: false) { [weak self] _ in
            Task { @MainActor in
                guard let self, self.started else { return }
                if self.request.live || Playback.engine?.state == .playing { self.hideControls() }
            }
        }
    }

    private func togglePlay() {
        guard let engine = Playback.engine else { return }
        if engine.needsForegroundVideoRestore {
            restore { $0.play() }
        } else {
            engine.togglePlayPause()
        }
        scheduleHide()
    }

    /// A film paused in the background is closed by the engine after a while, which also frees the subscription's
    /// connection. It is opened again where it was before going on: « play » alone showed it as playing, on a still picture.
    private func restore(then action: @escaping @MainActor (AetherEngine) async -> Void) {
        guard let engine = Playback.engine, !restoring else { return }
        restoring = true
        Task { @MainActor [weak self] in
            do {
                try await engine.reloadAtCurrentPosition()
                self?.restoring = false
                await action(engine)
            } catch is CancellationError {
                self?.restoring = false
            } catch {
                guard let self else { return }
                self.restoring = false
                self.finish(error: self.describe(error))
            }
        }
    }

    /// Goes to a position, whatever became of the film in the background.
    private func go(to target: Double) {
        guard let engine = Playback.engine else { return }
        if engine.needsForegroundVideoRestore {
            restore { await $0.seek(to: target) }
        } else {
            Task { await engine.seek(to: target) }
        }
    }

    private func seek(by delta: Double) {
        guard let engine = Playback.engine else { return }
        let target = max(0, min(engine.clock.currentTime + delta, engine.duration > 0 ? engine.duration : .greatestFiniteMagnitude))
        report("seek", target: target)
        go(to: target)
        scheduleHide()
    }

    private func refreshPlayIcon() {
        guard let b = playButton else { return }
        let playing = Playback.engine?.state != .paused
        b.configuration?.image = UIImage(systemName: playing ? "pause.fill" : "play.fill",
                                         withConfiguration: UIImage.SymbolConfiguration(pointSize: 32, weight: .bold))
        b.accessibilityLabel = playing ? t("Pause", "Pause") : t("Lecture", "Play")
    }

    private func refreshProgress() {
        guard !request.live, let engine = Playback.engine else { return }
        let duration = engine.duration > 0 ? engine.duration : request.durationMs / 1000
        track.update(position: engine.clock.currentTime, buffered: engine.clock.bufferedPosition, duration: duration)
        if !track.dragging { showTime(engine.clock.currentTime) }
        credits?.update(position: engine.clock.currentTime, playing: engine.state != .paused)
    }

    /// Opening and end credits of an episode, when the server knows them (CreditsOverlay.swift).
    private var credits: CreditsOverlay?

    private func buildCredits() {
        let c = CreditsOverlay(request: request, onSkip: { [weak self] to in
            self?.report("skip-intro", target: to)
            self?.go(to: to)
        }, onNext: { [weak self] byViewer in
            if byViewer { self?.report("skip-credits") }
            self?.playNext()
        })
        c.translatesAutoresizingMaskIntoConstraints = false
        view.addSubview(c)
        NSLayoutConstraint.activate([
            c.leadingAnchor.constraint(equalTo: view.leadingAnchor),
            c.trailingAnchor.constraint(equalTo: view.trailingAnchor),
            c.topAnchor.constraint(equalTo: view.topAnchor),
            c.bottomAnchor.constraint(equalTo: view.bottomAnchor),
        ])
        credits = c
    }

    /// « Épisode suivant »: back to the page, which opens the next episode.
    private func playNext() {
        finish(extra: ["next": true])
    }

    /// « 54:12 / 2:22:04 », the duration dimmed.
    private func showTime(_ position: Double) {
        let s = NSMutableAttributedString(string: K.clock(position))
        if track.duration > 0 {
            s.append(NSAttributedString(string: " / " + K.clock(track.duration), attributes: [.foregroundColor: UIColor(white: 1, alpha: 0.6)]))
        }
        timeLabel.attributedText = s
    }

    /// Menu button: language of the audio being played.
    private func refreshChip() {
        guard let chip = audioChip, let engine = Playback.engine else { return }
        let current = engine.audioTracks.first { $0.id == engine.activeAudioTrackIndex }
        var attr = AttributedString((current.flatMap { labels.languageName($0.language) } ?? t("Audio", "Audio")).uppercased(with: uiLocale))
        attr.font = K.condensed(13, .bold)
        attr.kern = 0.8
        chip.configuration?.attributedTitle = attr
    }

    // MARK: - Audio and subtitles panel

    // Live TV too: some channels carry several languages or subtitles.
    private func openPanel() {
        panelOpen = true
        fillPanel()
        panel.isHidden = false
        bottomBar.isHidden = true
        center.isHidden = true
        banner?.isHidden = true
        topBar.alpha = 0.35
        hideTimer?.invalidate()
    }

    private func closePanel() {
        panelOpen = false
        panel.isHidden = true
        bottomBar.isHidden = false
        center.isHidden = false
        banner?.isHidden = false
        topBar.alpha = 1
        showControls()
    }

    private func column(_ title: String) -> UIStackView {
        let col = UIStackView()
        col.axis = .vertical
        col.spacing = 4
        let h = UILabel()
        h.text = title.uppercased(with: uiLocale)
        h.font = K.condensed(12, .heavy)
        h.textColor = K.muted
        col.addArrangedSubview(h)
        col.setCustomSpacing(8, after: h)
        return col
    }

    private func item(_ title: String, _ detail: String, active: Bool, action: @escaping () -> Void) -> UIButton {
        var config = UIButton.Configuration.plain()
        var heading = AttributedString(title)
        heading.font = K.condensed(17, .bold)
        config.attributedTitle = heading
        if !detail.isEmpty {
            var d = AttributedString(detail)
            d.font = UIFont.systemFont(ofSize: 13)
            config.attributedSubtitle = d
        }
        config.titleAlignment = .leading
        config.baseForegroundColor = active ? K.bg : K.ivory
        config.background.backgroundColor = active ? K.ivory : .clear
        config.background.cornerRadius = 0
        config.contentInsets = NSDirectionalEdgeInsets(top: 10, leading: 14, bottom: 10, trailing: 14)
        let b = UIButton(configuration: config, primaryAction: UIAction { _ in action() })
        b.contentHorizontalAlignment = .leading
        b.accessibilityTraits = active ? [.button, .selected] : .button
        return b
    }

    /// Fills the panel from the file's tracks: the choice in progress in a reversed block.
    private func fillPanel() {
        guard let engine = Playback.engine else { return }
        panelColumns.arrangedSubviews.forEach { $0.removeFromSuperview() }
        let audio = column(t("Audio", "Audio"))
        for (n, track) in engine.audioTracks.enumerated() {
            let name = labels.languageName(track.language) ?? t("Piste \(n + 1)", "Track \(n + 1)")
            audio.addArrangedSubview(item(name, labels.audioDetail(track), active: track.id == engine.activeAudioTrackIndex) {
                engine.selectAudioTrack(index: track.id)
            })
        }
        let subs = column(t("Sous-titres", "Subtitles"))
        let anyOn = engine.activeSubtitleTrackIndex != nil
        subs.addArrangedSubview(item(t("Désactivés", "Off"), "", active: !anyOn) { [weak self] in
            engine.clearSubtitle()
            self?.subtitles.setCues([])
            self?.fillPanel()
        })
        for track in engine.subtitleTracks {
            let name = labels.languageName(track.language) ?? (track.name.isEmpty ? t("Sous-titres", "Subtitles") : track.name)
            subs.addArrangedSubview(item(name, labels.subtitleDetail(track), active: track.id == engine.activeSubtitleTrackIndex) { [weak self] in
                engine.selectSubtitleTrack(index: track.id)
                self?.fillPanel()
            })
        }
        panelColumns.addArrangedSubview(audio)
        panelColumns.addArrangedSubview(subs)
        // Speed: segmented row under the columns, the speed in use in a reversed block.
        speedRow.arrangedSubviews.forEach { $0.removeFromSuperview() }
        let fmt = NumberFormatter()
        fmt.locale = uiLocale
        fmt.minimumFractionDigits = 0
        fmt.maximumFractionDigits = 2
        for r in Self.speeds {
            let on = abs(rate - r) < 0.01
            var config = UIButton.Configuration.plain()
            var title = AttributedString((fmt.string(from: NSNumber(value: r)) ?? "\(r)") + "×")
            title.font = K.condensed(15, .heavy)
            config.attributedTitle = title
            config.baseForegroundColor = on ? K.bg : K.ivory
            config.background.backgroundColor = on ? K.ivory : .clear
            config.background.cornerRadius = 0
            config.contentInsets = NSDirectionalEdgeInsets(top: 12, leading: 4, bottom: 12, trailing: 4)
            let b = UIButton(configuration: config, primaryAction: UIAction { [weak self] _ in
                self?.rate = r
                engine.setRate(r)
                self?.fillPanel()
            })
            b.accessibilityTraits = on ? [.button, .selected] : .button
            speedRow.addArrangedSubview(b)
        }
    }

    // MARK: - Picture in picture

    private func rebuildPiP() {
        guard let engine = Playback.engine, AVPictureInPictureController.isPictureInPictureSupported() else {
            pipButton?.isHidden = true
            return
        }
        if pip?.isPictureInPictureActive == true { return }
        pip?.delegate = nil
        if let layer = engine.nativePlayerLayer {
            pip = AVPictureInPictureController(playerLayer: layer)
        } else if let source = engine.softwarePiPSource {
            pip = source.makePictureInPictureController()
        } else {
            pip = nil
        }
        pip?.delegate = self
        pip?.canStartPictureInPictureAutomaticallyFromInline = true
        pipButton?.isHidden = pip == nil
    }

    nonisolated func pictureInPictureControllerWillStartPictureInPicture(_ controller: AVPictureInPictureController) {
        Task { @MainActor in
            guard let engine = Playback.engine else { return }
            engine.pictureInPictureActive = true
            // Our overlay cannot reach the window: the engine's rendition of the same language takes over.
            let lang = engine.subtitleTracks.first { $0.id == engine.activeSubtitleTrackIndex }?.language
            if let lang, let rendition = engine.nativeSubtitleTracks.first(where: { $0.language == lang }) {
                engine.setNativeSubtitleSelected(track: rendition.ordinal)
            }
            self.hideControls()
        }
    }

    nonisolated func pictureInPictureControllerDidStopPictureInPicture(_ controller: AVPictureInPictureController) {
        Task { @MainActor in
            guard let engine = Playback.engine else { return }
            engine.pictureInPictureActive = false
            engine.setNativeSubtitleSelected(track: nil)
            self.showControls()
        }
    }

    nonisolated func pictureInPictureController(_ controller: AVPictureInPictureController,
                                                restoreUserInterfaceForPictureInPictureStopWithCompletionHandler completionHandler: @escaping (Bool) -> Void) {
        completionHandler(true)
    }

    // MARK: - Progress and exit

    override func viewDidDisappear(_ animated: Bool) {
        super.viewDidDisappear(animated)
        if isBeingDismissed || presentingViewController == nil { finish() }
    }

    /// Saves the position (the page's session cookie); at the end of playback, the position is the duration.
    private func saveProgress(ended: Bool = false) {
        // Closed in the background (see restore): its position was saved while it was open.
        guard let engine = Playback.engine, started, !engine.needsForegroundVideoRestore, let url = URL(string: request.progressUrl) else { return }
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

    /// What the viewer does around the credits (seek, skip-intro, skip-credits), sent with the page's session cookie:
    /// several viewings agreeing correct the episode's markers. Nothing when the page gave no address.
    private func report(_ kind: String, target: Double = -1) {
        guard let engine = Playback.engine, started, !request.episodeUuid.isEmpty, let url = URL(string: request.eventsUrl) else { return }
        let duration = engine.duration > 0 ? engine.duration : request.durationMs / 1000
        let body: [String: Any] = ["title": request.seriesId, "uuid": request.episodeUuid, "season": request.season, "kind": kind,
                                   "at": engine.clock.currentTime, "target": target, "duration": duration]
        var req = URLRequest(url: url)
        req.httpMethod = "POST"
        req.setValue("application/json", forHTTPHeaderField: "Content-Type")
        if let cookie { req.setValue(cookie, forHTTPHeaderField: "Cookie") }
        req.httpBody = try? JSONSerialization.data(withJSONObject: body)
        URLSession.shared.dataTask(with: req).resume()
    }

    private func finish(ended: Bool = false, error: String? = nil, extra: [String: Any] = [:]) {
        guard !finished else { return }
        finished = true
        credits?.stop()
        saveTimer?.invalidate()
        hideTimer?.invalidate()
        saveProgress(ended: ended)
        var result = extra
        if ended { result["ended"] = true }
        if let error { result["error"] = error }
        if let engine = Playback.engine {
            result["position"] = engine.clock.currentTime
            if pip?.isPictureInPictureActive == true { pip?.stopPictureInPicture() }
            engine.pictureInPictureActive = false
            engine.unbind(view: surface)
            engine.stop()
        }
        pip?.delegate = nil
        pip = nil
        banner?.stop()
        bag.removeAll()
        let json = (try? JSONSerialization.data(withJSONObject: result)).flatMap { String(data: $0, encoding: .utf8) } ?? "{}"
        if isBeingPresented, let coordinator = transitionCoordinator {
            // Refused while the player was still appearing (connection busy…): UIKit ignores a dismissal then, and the
            // black screen stayed, its Back button without effect.
            coordinator.animate(alongsideTransition: nil) { [weak self, onDone] _ in
                guard let self else { return onDone(json) }
                self.dismiss(animated: true) { onDone(json) }
            }
        } else if presentingViewController != nil && !isBeingDismissed {
            dismiss(animated: true) { [onDone] in onDone(json) }
        } else {
            onDone(json)
        }
    }
}
