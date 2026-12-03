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

/// What the page sends (see web/src/components/Player.tsx and LivePlayer.tsx); every field is optional but url.
struct PlayRequest: Decodable {
    let url: String
    var title = ""
    var subtitle = ""
    var quality = "" // « 4K · Dolby Vision »: version actually played
    var startMs: Double = 0
    var durationMs: Double = 0
    var progressUrl = ""
    var episode = 0
    var audioLang = ""
    var subtitleLang = ""
    /// Profile language ("fr", "en") for the player's texts; the device language without it.
    var lang: String?
    var live = false
    var number = 0
    var logoUrl = ""
    var guideUrl = ""
    /// Next episode (« S1 · É4 · Les Cendres ») and its picture: button in the bar, card during the end credits.
    var nextTitle = ""
    var nextImage = ""

    private enum CodingKeys: String, CodingKey {
        case url, title, subtitle, quality, startMs, durationMs, progressUrl, episode, audioLang, subtitleLang, lang, live,
             number, logoUrl, guideUrl, nextTitle, nextImage
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        url = try c.decode(String.self, forKey: .url)
        title = try c.decodeIfPresent(String.self, forKey: .title) ?? ""
        subtitle = try c.decodeIfPresent(String.self, forKey: .subtitle) ?? ""
        quality = try c.decodeIfPresent(String.self, forKey: .quality) ?? ""
        startMs = try c.decodeIfPresent(Double.self, forKey: .startMs) ?? 0
        durationMs = try c.decodeIfPresent(Double.self, forKey: .durationMs) ?? 0
        progressUrl = try c.decodeIfPresent(String.self, forKey: .progressUrl) ?? ""
        episode = try c.decodeIfPresent(Int.self, forKey: .episode) ?? 0
        audioLang = try c.decodeIfPresent(String.self, forKey: .audioLang) ?? ""
        subtitleLang = try c.decodeIfPresent(String.self, forKey: .subtitleLang) ?? ""
        lang = try c.decodeIfPresent(String.self, forKey: .lang)
        live = try c.decodeIfPresent(Bool.self, forKey: .live) ?? false
        number = try c.decodeIfPresent(Int.self, forKey: .number) ?? 0
        logoUrl = try c.decodeIfPresent(String.self, forKey: .logoUrl) ?? ""
        guideUrl = try c.decodeIfPresent(String.self, forKey: .guideUrl) ?? ""
        nextTitle = try c.decodeIfPresent(String.self, forKey: .nextTitle) ?? ""
        nextImage = try c.decodeIfPresent(String.self, forKey: .nextImage) ?? ""
    }
}

/// A single engine for the whole app lifetime (AetherEngine recommendation).
@MainActor
enum Playback {
    static let engine: AetherEngine? = {
        guard let engine = try? AetherEngine() else { return nil }
        // Our own controls, no AVPlayerViewController: the engine activates the audio session itself and owns
        // « Now Playing » (lock screen, Control Center) and its remote commands.
        engine.nativeAudioSessionActivationEnabled = true
        engine.ownsVideoNowPlayingSession = true
        engine.ownsVideoNowPlayingCommands = true
        engine.ownsSoftwareNowPlaying = true
        engine.backgroundPlaybackEnabled = true
        return engine
    }()
}

/// A view that lets touches through where it has no control of its own (to the gestures on the picture).
final class PassthroughView: UIView {
    override func hitTest(_ point: CGPoint, with event: UIEvent?) -> UIView? {
        let hit = super.hitTest(point, with: event)
        return hit === self ? nil : hit
    }
}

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
    private let spinner = UIActivityIndicatorView(style: .large)
    private let flash = UILabel()
    private var banner: LiveBannerView?
    private var nextCard: NextCardView?
    /// « Voir le générique »: the card stays closed for this episode.
    private var creditsDismissed = false
    /// End credits: the last 30 s; the card counts down 10 s of playback, then the next episode starts.
    private static let credits: Double = 30
    private static let countdown: Double = 10
    private var pip: AVPictureInPictureController?
    private var saveTimer: Timer?
    private var hideTimer: Timer?
    private var finished = false
    private var started = false
    private var shown = true
    private var panelOpen = false

    private func t(_ fr: String, _ en: String) -> String { tr(fr, en, lang: request.lang) }
    private var uiLocale: Locale { Locale(identifier: isFrench(request.lang) ? "fr" : "en") }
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
        var h = ["Accept-Language": isFrench(request.lang) ? "fr" : "en"]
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
        if !request.live, !request.nextTitle.isEmpty { buildNextCard() }
        buildPanel()
        buildSpinnerAndFlash()
        buildGestures()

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
                self.finish(error: self.t("Lecture impossible : \(error.localizedDescription)", "Cannot play: \(error.localizedDescription)"))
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

    private func bind(_ engine: AetherEngine) {
        engine.$state
            .receive(on: DispatchQueue.main)
            .sink { [weak self] state in
                guard let self else { return }
                self.refreshPlayIcon()
                switch state {
                case .ended:
                    self.finish(ended: true)
                case .error(let message):
                    self.finish(error: message.isEmpty ? self.t("La lecture s'est interrompue.", "Playback stopped.") : message)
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
                case .loading, .rebuffering, .seeking, .stalled: self?.spinner.startAnimating()
                default: self?.spinner.stopAnimating()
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
        title.font = K.condensed(phone ? 20 : 26)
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
            // « En direct » badge of the mockup: ivory dot, capitals (never red).
            let onAir = UILabel()
            onAir.text = t("●  EN DIRECT", "●  LIVE")
            onAir.font = K.condensed(12, .heavy)
            onAir.textColor = K.ivory
            pills.addArrangedSubview(onAir)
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
            Task { await Playback.engine?.seek(to: s) }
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
            let next = K.chip("forward.end.fill", t("Épisode suivant", "Next episode")) { [weak self] in self?.playNext() }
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
        for v in [panel, scroll, panelColumns] as [UIView] { v.translatesAutoresizingMaskIntoConstraints = false }
        view.addSubview(panel)
        panel.addSubview(scroll)
        scroll.addSubview(panelColumns)
        NSLayoutConstraint.activate([
            panel.trailingAnchor.constraint(equalTo: view.trailingAnchor),
            panel.topAnchor.constraint(equalTo: view.topAnchor),
            panel.bottomAnchor.constraint(equalTo: view.bottomAnchor),
            panel.widthAnchor.constraint(equalTo: view.widthAnchor, multiplier: phone ? 0.62 : 0.5),
            scroll.leadingAnchor.constraint(equalTo: panel.leadingAnchor),
            scroll.trailingAnchor.constraint(equalTo: panel.safeAreaLayoutGuide.trailingAnchor),
            scroll.topAnchor.constraint(equalTo: panel.safeAreaLayoutGuide.topAnchor),
            scroll.bottomAnchor.constraint(equalTo: panel.safeAreaLayoutGuide.bottomAnchor),
            panelColumns.leadingAnchor.constraint(equalTo: scroll.contentLayoutGuide.leadingAnchor, constant: 18),
            panelColumns.trailingAnchor.constraint(equalTo: scroll.contentLayoutGuide.trailingAnchor, constant: -18),
            panelColumns.topAnchor.constraint(equalTo: scroll.contentLayoutGuide.topAnchor, constant: 22),
            panelColumns.bottomAnchor.constraint(equalTo: scroll.contentLayoutGuide.bottomAnchor, constant: -22),
            panelColumns.widthAnchor.constraint(equalTo: scroll.frameLayoutGuide.widthAnchor, constant: -36),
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
        hideTimer = Timer.scheduledTimer(withTimeInterval: request.live ? 5 : 4, repeats: false) { [weak self] _ in
            Task { @MainActor in
                guard let self, self.started else { return }
                if self.request.live || Playback.engine?.state == .playing { self.hideControls() }
            }
        }
    }

    private func togglePlay() {
        Playback.engine?.togglePlayPause()
        scheduleHide()
    }

    private func seek(by delta: Double) {
        guard let engine = Playback.engine else { return }
        let target = max(0, min(engine.clock.currentTime + delta, engine.duration > 0 ? engine.duration : .greatestFiniteMagnitude))
        Task { await engine.seek(to: target) }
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
        watchCredits(position: engine.clock.currentTime, duration: duration)
    }

    private func buildNextCard() {
        let card = NextCardView(title: request.nextTitle, image: request.nextImage, french: isFrench(request.lang),
                                onPlay: { [weak self] in self?.playNext() },
                                onDismiss: { [weak self] in
                                    self?.creditsDismissed = true
                                    self?.nextCard?.hide()
                                })
        nextCard = card
        card.translatesAutoresizingMaskIntoConstraints = false
        view.addSubview(card)
        NSLayoutConstraint.activate([
            card.trailingAnchor.constraint(equalTo: view.safeAreaLayoutGuide.trailingAnchor, constant: -16),
            card.bottomAnchor.constraint(equalTo: view.safeAreaLayoutGuide.bottomAnchor, constant: -96),
            card.widthAnchor.constraint(equalToConstant: phone ? 300 : 380),
        ])
    }

    /// End credits: shows the next episode card and starts the next episode when its countdown runs out.
    private func watchCredits(position: Double, duration: Double) {
        guard let card = nextCard else { return }
        let inCredits = started && !creditsDismissed && pip?.isPictureInPictureActive != true &&
            duration > Self.credits + 60 && position >= duration - Self.credits
        if !inCredits {
            card.hide()
            return
        }
        let left = card.show(at: position, countdown: Self.countdown)
        if left <= 0 { playNext() }
    }

    /// Next episode (button, end-credits card): back to the page, which opens it; the current one counts as watched
    /// at the credits.
    private func playNext() {
        finish(ended: nextCard?.visible == true, extra: ["next": true])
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
        var attr = AttributedString((current.flatMap { languageName($0.language) } ?? t("Audio", "Audio")).uppercased(with: uiLocale))
        attr.font = K.condensed(13, .bold)
        attr.kern = 0.8
        chip.configuration?.attributedTitle = attr
    }

    // MARK: - Audio and subtitles panel

    private func openPanel() {
        guard !request.live else { return }
        panelOpen = true
        fillPanel()
        panel.isHidden = false
        bottomBar.isHidden = true
        center.isHidden = true
        topBar.alpha = 0.35
        hideTimer?.invalidate()
    }

    private func closePanel() {
        panelOpen = false
        panel.isHidden = true
        bottomBar.isHidden = false
        center.isHidden = false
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
            let name = languageName(track.language) ?? t("Piste \(n + 1)", "Track \(n + 1)")
            audio.addArrangedSubview(item(name, audioDetail(track), active: track.id == engine.activeAudioTrackIndex) {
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
            let name = languageName(track.language) ?? (track.name.isEmpty ? t("Sous-titres", "Subtitles") : track.name)
            subs.addArrangedSubview(item(name, subtitleDetail(track), active: track.id == engine.activeSubtitleTrackIndex) { [weak self] in
                engine.selectSubtitleTrack(index: track.id)
                self?.fillPanel()
            })
        }
        panelColumns.addArrangedSubview(audio)
        panelColumns.addArrangedSubview(subs)
    }

    /// Language in the profile language, capitalised (« Français », « English »); nil if unknown.
    private func languageName(_ code: String?) -> String? {
        guard let code, !code.isEmpty, code != "und", code != "zxx" else { return nil }
        guard let name = uiLocale.localizedString(forLanguageCode: code), !name.isEmpty else { return code.uppercased() }
        return name.prefix(1).uppercased(with: uiLocale) + name.dropFirst()
    }

    /// « TrueHD 7.1 », « E-AC3 Atmos », « AAC Stéréo », audio description, commentary.
    private func audioDetail(_ track: TrackInfo) -> String {
        let codecs = ["truehd": "TrueHD", "eac3": "E-AC3", "ac3": "AC3", "dts": "DTS", "aac": "AAC", "flac": "FLAC",
                      "opus": "Opus", "mp3": "MP3", "vorbis": "Vorbis", "pcm_s16le": "PCM", "pcm_s24le": "PCM"]
        var codec = codecs[track.codec] ?? track.codec.uppercased()
        if track.isDTSX { codec = "DTS:X" }
        if track.isAtmos { codec += " Atmos" }
        let channels: String
        switch track.channels {
        case 1: channels = "Mono"
        case 2: channels = t("Stéréo", "Stereo")
        case 6: channels = "5.1"
        case 8: channels = "7.1"
        case 0: channels = ""
        default: channels = "\(track.channels) ch"
        }
        var parts = [[codec, channels].filter { !$0.isEmpty }.joined(separator: " ")]
        if track.isVisualImpaired { parts.append(t("audiodescription", "audio description")) }
        if track.isCommentary { parts.append(t("commentaire", "commentary")) }
        return parts.filter { !$0.isEmpty }.joined(separator: " · ")
    }

    /// « forcés », « SDH », « image (PGS) ».
    private func subtitleDetail(_ track: TrackInfo) -> String {
        var parts: [String] = []
        if track.isForced { parts.append(t("forcés", "forced")) }
        if track.isHearingImpaired { parts.append("SDH") }
        if track.codec.contains("pgs") { parts.append("image (PGS)") }
        if track.codec.contains("dvb_sub") { parts.append("image (DVB)") }
        if track.codec.contains("dvd_sub") { parts.append("image (VobSub)") }
        return parts.joined(separator: " · ")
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

    private func finish(ended: Bool = false, error: String? = nil, extra: [String: Any] = [:]) {
        guard !finished else { return }
        finished = true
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
        if presentingViewController != nil && !isBeingDismissed {
            dismiss(animated: true) { [onDone] in onDone(json) }
        } else {
            onDone(json)
        }
    }
}

/// Live TV channel banner: logo (or initials), number and name, current programme and its progress, next one;
/// the guide is re-read every minute.
@MainActor
final class LiveBannerView: UIView {
    private let request: PlayRequest
    private let headers: [String: String]
    private let french: Bool
    private let locale: Locale
    private let logo = UIImageView()
    private let initials = UILabel()
    private let programme = UILabel()
    private let bar = UIView()
    private let fill = UIView()
    private let times = UILabel()
    private var fillWidth: NSLayoutConstraint?
    private var nowTitle: String
    private var nowStart: Date?
    private var nowStop: Date?
    private var nextTitle = ""
    private var nextStart: Date?
    private var timer: Timer?

    init(request: PlayRequest, headers: [String: String], french: Bool, locale: Locale) {
        self.request = request
        self.headers = headers
        self.french = french
        self.locale = locale
        nowTitle = request.subtitle
        super.init(frame: .zero)
        let shade = ShadeView(top: false)
        let logoBox = UIView()
        logoBox.backgroundColor = K.surface2
        initials.text = Self.initialsOf(request.title)
        initials.font = K.condensed(20)
        initials.textColor = K.ivory
        initials.textAlignment = .center
        logo.contentMode = .scaleAspectFit
        logo.isHidden = true
        let eyebrow = UILabel()
        eyebrow.text = (request.number > 0 ? "\(request.number) · " : "") + request.title.uppercased(with: locale)
        eyebrow.font = K.condensed(12, .heavy)
        eyebrow.textColor = K.muted
        programme.font = K.condensed(22)
        programme.textColor = K.ivory
        bar.backgroundColor = UIColor(white: 1, alpha: 0.22)
        fill.backgroundColor = K.vermilion
        times.font = UIFont.monospacedDigitSystemFont(ofSize: 13, weight: .medium)
        times.textColor = K.ivory.withAlphaComponent(0.75)
        let col = UIStackView(arrangedSubviews: [eyebrow, programme, bar, times])
        col.axis = .vertical
        col.spacing = 5
        col.setCustomSpacing(8, after: programme)
        col.setCustomSpacing(6, after: bar)
        for v in [shade, logoBox, logo, initials, col, fill] as [UIView] { v.translatesAutoresizingMaskIntoConstraints = false }
        addSubview(shade)
        addSubview(logoBox)
        logoBox.addSubview(initials)
        logoBox.addSubview(logo)
        addSubview(col)
        bar.addSubview(fill)
        let g = safeAreaLayoutGuide
        fillWidth = fill.widthAnchor.constraint(equalToConstant: 0)
        NSLayoutConstraint.activate([
            shade.leadingAnchor.constraint(equalTo: leadingAnchor),
            shade.trailingAnchor.constraint(equalTo: trailingAnchor),
            shade.topAnchor.constraint(equalTo: topAnchor),
            shade.bottomAnchor.constraint(equalTo: bottomAnchor),
            logoBox.leadingAnchor.constraint(equalTo: g.leadingAnchor, constant: 16),
            logoBox.bottomAnchor.constraint(equalTo: g.bottomAnchor, constant: -12),
            logoBox.widthAnchor.constraint(equalToConstant: 104),
            logoBox.heightAnchor.constraint(equalToConstant: 60),
            initials.leadingAnchor.constraint(equalTo: logoBox.leadingAnchor),
            initials.trailingAnchor.constraint(equalTo: logoBox.trailingAnchor),
            initials.topAnchor.constraint(equalTo: logoBox.topAnchor),
            initials.bottomAnchor.constraint(equalTo: logoBox.bottomAnchor),
            logo.leadingAnchor.constraint(equalTo: logoBox.leadingAnchor, constant: 8),
            logo.trailingAnchor.constraint(equalTo: logoBox.trailingAnchor, constant: -8),
            logo.topAnchor.constraint(equalTo: logoBox.topAnchor, constant: 6),
            logo.bottomAnchor.constraint(equalTo: logoBox.bottomAnchor, constant: -6),
            col.leadingAnchor.constraint(equalTo: logoBox.trailingAnchor, constant: 18),
            col.trailingAnchor.constraint(equalTo: g.trailingAnchor, constant: -16),
            col.bottomAnchor.constraint(equalTo: logoBox.bottomAnchor),
            col.topAnchor.constraint(equalTo: topAnchor, constant: 64),
            bar.heightAnchor.constraint(equalToConstant: 5),
            fill.leadingAnchor.constraint(equalTo: bar.leadingAnchor),
            fill.topAnchor.constraint(equalTo: bar.topAnchor),
            fill.bottomAnchor.constraint(equalTo: bar.bottomAnchor),
            fillWidth!,
        ])
        refresh()
    }

    required init?(coder: NSCoder) { fatalError("unused") }

    private func t(_ fr: String, _ en: String) -> String { french ? fr : en }

    /// Channel initials when it has no logo (« TF1 FHD » → « TF1 »).
    private static func initialsOf(_ name: String) -> String {
        let quality: Set<String> = ["HD", "FHD", "UHD", "SD", "4K", "HEVC", "H265"]
        let words = name.split(separator: " ").map(String.init)
            .filter { w in w.first.map { $0.isLetter || $0.isNumber } == true && !quality.contains(w.uppercased()) }
        let s = words.prefix(3).map { w in w.allSatisfy(\.isNumber) ? w : String(w.prefix(1)) }.joined()
        return s.isEmpty ? "TV" : String(s.prefix(4)).uppercased()
    }

    private func get(_ url: String) async -> Data? {
        guard let u = URL(string: url) else { return nil }
        var req = URLRequest(url: u, timeoutInterval: 8)
        for (k, v) in headers { req.setValue(v, forHTTPHeaderField: k) }
        guard let result = try? await URLSession.shared.data(for: req),
              (result.1 as? HTTPURLResponse)?.statusCode == 200 else { return nil }
        return result.0
    }

    func load() {
        if !request.logoUrl.isEmpty {
            Task { [weak self] in
                guard let self, let data = await self.get(self.request.logoUrl), let img = UIImage(data: data) else { return }
                self.logo.image = img
                self.logo.isHidden = false
                self.initials.isHidden = true
            }
        }
        guard !request.guideUrl.isEmpty else { return }
        fetchGuide()
        timer = Timer.scheduledTimer(withTimeInterval: 60, repeats: true) { [weak self] _ in
            Task { @MainActor in self?.fetchGuide() }
        }
    }

    func stop() {
        timer?.invalidate()
        timer = nil
    }

    private func fetchGuide() {
        Task { [weak self] in
            guard let self, let data = await self.get(self.request.guideUrl),
                  let g = try? JSONSerialization.jsonObject(with: data) as? [String: Any] else { return }
            let iso = ISO8601DateFormatter()
            func date(_ v: Any?) -> Date? {
                guard let s = v as? String else { return nil }
                iso.formatOptions = s.contains(".") ? [.withInternetDateTime, .withFractionalSeconds] : [.withInternetDateTime]
                return iso.date(from: s)
            }
            if let now = g["now"] as? [String: Any] {
                self.nowTitle = now["title"] as? String ?? self.nowTitle
                self.nowStart = date(now["start"])
                self.nowStop = date(now["stop"])
            }
            let next = g["next"] as? [String: Any]
            self.nextTitle = next?["title"] as? String ?? ""
            self.nextStart = date(next?["start"])
            self.refresh()
        }
    }

    func refresh() {
        programme.text = nowTitle.isEmpty ? request.title : nowTitle
        let hm = DateFormatter()
        hm.dateFormat = "HH:mm"
        if let start = nowStart, let stop = nowStop, stop > start {
            let f = min(max(Date().timeIntervalSince(start) / stop.timeIntervalSince(start), 0), 1)
            bar.isHidden = false
            layoutIfNeeded()
            fillWidth?.constant = bar.bounds.width * f
        } else {
            bar.isHidden = true
        }
        var parts: [String] = []
        if let start = nowStart, let stop = nowStop { parts.append("\(hm.string(from: start)) – \(hm.string(from: stop))") }
        if !nextTitle.isEmpty {
            if let s = nextStart {
                parts.append(t("À suivre : \(nextTitle), \(hm.string(from: s))", "Up next: \(nextTitle), \(hm.string(from: s))"))
            } else {
                parts.append(t("À suivre : \(nextTitle)", "Up next: \(nextTitle)"))
            }
        }
        times.text = parts.joined(separator: " · ")
        times.isHidden = parts.isEmpty
    }
}

/// Next episode card (mockup « Lecteur Kinoria »): thumbnail with the countdown line in vermilion, « Épisode suivant
/// · dans 8 s », the episode, « Lire » and « Voir le générique ».
@MainActor
final class NextCardView: UIView {
    private let kicker = UILabel()
    private let thumb = UIImageView()
    private let fill = UIView()
    private var fillWidth: NSLayoutConstraint?
    private let french: Bool
    private var start: Double?
    private(set) var visible = false

    init(title: String, image: String, french: Bool, onPlay: @escaping () -> Void, onDismiss: @escaping () -> Void) {
        self.french = french
        super.init(frame: .zero)
        backgroundColor = K.panel
        layer.borderColor = UIColor(white: 1, alpha: 0.14).cgColor
        layer.borderWidth = 1
        isHidden = true
        thumb.backgroundColor = K.surface2
        thumb.contentMode = .scaleAspectFill
        thumb.clipsToBounds = true
        fill.backgroundColor = K.vermilion
        kicker.font = K.condensed(11, .heavy)
        kicker.textColor = K.muted
        let name = UILabel()
        name.text = title
        name.font = K.condensed(17, .heavy)
        name.textColor = K.ivory
        name.numberOfLines = 2
        var playConfig = UIButton.Configuration.filled()
        playConfig.baseBackgroundColor = K.vermilion
        playConfig.baseForegroundColor = UIColor(red: 0x14 / 255, green: 0x06 / 255, blue: 0x03 / 255, alpha: 1)
        playConfig.background.cornerRadius = 0
        playConfig.image = UIImage(systemName: "play.fill")
        playConfig.imagePadding = 6
        var playTitle = AttributedString((french ? "Lire" : "Play").uppercased())
        playTitle.font = K.condensed(13, .heavy)
        playConfig.attributedTitle = playTitle
        let play = UIButton(configuration: playConfig, primaryAction: UIAction { _ in onPlay() })
        var creditsConfig = UIButton.Configuration.plain()
        creditsConfig.baseForegroundColor = K.ivory
        creditsConfig.background.strokeColor = K.ivory
        creditsConfig.background.strokeWidth = 2
        creditsConfig.background.cornerRadius = 0
        var creditsTitle = AttributedString((french ? "Voir le générique" : "Watch the credits").uppercased())
        creditsTitle.font = K.condensed(13, .heavy)
        creditsConfig.attributedTitle = creditsTitle
        let credits = UIButton(configuration: creditsConfig, primaryAction: UIAction { _ in onDismiss() })
        let buttons = UIStackView(arrangedSubviews: [play, credits])
        buttons.spacing = 8
        let body = UIStackView(arrangedSubviews: [kicker, name, buttons])
        body.axis = .vertical
        body.spacing = 6
        body.setCustomSpacing(12, after: name)
        for v in [thumb, fill, body] as [UIView] {
            v.translatesAutoresizingMaskIntoConstraints = false
            addSubview(v)
        }
        fillWidth = fill.widthAnchor.constraint(equalToConstant: 0)
        NSLayoutConstraint.activate([
            thumb.leadingAnchor.constraint(equalTo: leadingAnchor),
            thumb.trailingAnchor.constraint(equalTo: trailingAnchor),
            thumb.topAnchor.constraint(equalTo: topAnchor),
            thumb.heightAnchor.constraint(equalTo: thumb.widthAnchor, multiplier: 9.0 / 16.0),
            fill.leadingAnchor.constraint(equalTo: thumb.leadingAnchor),
            fill.bottomAnchor.constraint(equalTo: thumb.bottomAnchor),
            fill.heightAnchor.constraint(equalToConstant: 4),
            fillWidth!,
            body.leadingAnchor.constraint(equalTo: leadingAnchor, constant: 14),
            body.trailingAnchor.constraint(equalTo: trailingAnchor, constant: -14),
            body.topAnchor.constraint(equalTo: thumb.bottomAnchor, constant: 12),
            body.bottomAnchor.constraint(equalTo: bottomAnchor, constant: -14),
        ])
        if let url = URL(string: image), !image.isEmpty {
            Task { [weak self] in
                guard let result = try? await URLSession.shared.data(from: url), let img = UIImage(data: result.0) else { return }
                self?.thumb.image = img
            }
        }
    }

    required init?(coder: NSCoder) { fatalError("unused") }

    /// Shows the card (counting down from the first call) and returns the seconds left.
    func show(at position: Double, countdown: Double) -> Double {
        if !visible {
            visible = true
            start = position
            isHidden = false
        }
        let left = max(0, countdown - (position - (start ?? position)))
        let sec = Int(left.rounded(.up))
        kicker.text = french ? "ÉPISODE SUIVANT · DANS \(sec) S" : "NEXT EPISODE · IN \(sec) S"
        layoutIfNeeded()
        fillWidth?.constant = thumb.bounds.width * CGFloat(1 - left / countdown)
        return left
    }

    func hide() {
        guard visible else { return }
        visible = false
        start = nil
        isHidden = true
    }
}
