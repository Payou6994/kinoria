import UIKit

/// Opening and end credits of an episode (tickets #142 and #150, mockup « Lecteur Kinoria », Série · générique and
/// Série · fin), only when the server knows them (introStart / introEnd / creditsStart in seconds, -1 otherwise):
/// during the opening credits, « Passer le générique » alone over the picture; from the end credits on, the next
/// episode card with its countdown and vermilion rule. Without an action the next episode starts; « Voir le
/// générique » closes the card.
@MainActor
final class CreditsOverlay: PassthroughView {
    private static let nextIn = 8 // seconds of countdown (mockup)

    private let introStart: Double
    private let introEnd: Double
    private let creditsStart: Double
    private let hasNext: Bool
    private let lang: String?
    private let onSkip: (Double) -> Void
    /// byViewer: « Lire » pressed (false: the countdown ran out).
    private let onNext: (Bool) -> Void

    private let skip = UIButton(configuration: .plain())
    private let card = UIView()
    private let countdown = UILabel()
    private let rail = UIView()
    private let rule = UIView()
    private var ruleWidth: NSLayoutConstraint?
    private var timer: Timer?
    private var left = CreditsOverlay.nextIn
    private var cardClosed = false
    private var cardShown = false
    /// The film plays: told by update.
    private var running = true

    private func t(_ fr: String, _ en: String) -> String { tr(fr, en, lang: lang) }

    init(request: PlayRequest, onSkip: @escaping (Double) -> Void, onNext: @escaping (Bool) -> Void) {
        introStart = request.introStart
        introEnd = request.introEnd
        creditsStart = request.creditsStart
        hasNext = !request.nextTitle.isEmpty
        lang = request.lang
        self.onSkip = onSkip
        self.onNext = onNext
        super.init(frame: .zero)
        build(nextTitle: request.nextTitle)
    }

    @available(*, unavailable)
    required init?(coder: NSCoder) { fatalError("not used") }

    private func button(_ title: String, primary: Bool, action: @escaping () -> Void) -> UIButton {
        var c = UIButton.Configuration.plain()
        var text = AttributedString(title.uppercased())
        text.font = K.condensed(15)
        c.attributedTitle = text
        c.baseForegroundColor = primary ? K.bg : .white
        c.background.backgroundColor = primary ? K.vermilion : UIColor(white: 0, alpha: 0.55)
        c.background.cornerRadius = 0
        c.background.strokeColor = primary ? .clear : K.ivory
        c.background.strokeWidth = primary ? 0 : 2
        c.contentInsets = NSDirectionalEdgeInsets(top: 14, leading: 20, bottom: 14, trailing: 20)
        let b = UIButton(configuration: c, primaryAction: UIAction { _ in action() })
        b.translatesAutoresizingMaskIntoConstraints = false
        b.heightAnchor.constraint(greaterThanOrEqualToConstant: 44).isActive = true
        return b
    }

    private func build(nextTitle: String) {
        let s = button(t("Passer le générique", "Skip intro"), primary: false) { [weak self] in
            guard let self else { return }
            self.onSkip(self.introEnd)
        }
        s.isHidden = true
        addSubview(s)
        skipButton = s

        card.backgroundColor = UIColor(red: 18 / 255, green: 18 / 255, blue: 20 / 255, alpha: 0.95)
        card.isHidden = true
        card.translatesAutoresizingMaskIntoConstraints = false
        addSubview(card)
        rail.backgroundColor = K.surface2
        rule.backgroundColor = K.vermilion
        for v in [rail, rule] {
            v.translatesAutoresizingMaskIntoConstraints = false
            card.addSubview(v)
        }
        countdown.font = K.condensed(12)
        countdown.textColor = K.muted
        let title = UILabel()
        title.text = nextTitle
        title.font = K.condensed(19)
        title.textColor = K.ivory
        title.numberOfLines = 2
        let play = button(t("Lire", "Play"), primary: true) { [weak self] in self?.onNext(true) }
        let watch = button(t("Voir le générique", "Watch the credits"), primary: false) { [weak self] in self?.closeCard() }
        let row = UIStackView(arrangedSubviews: [play, watch])
        row.spacing = 10
        let body = UIStackView(arrangedSubviews: [countdown, title, row])
        body.axis = .vertical
        body.spacing = 8
        body.alignment = .leading
        body.translatesAutoresizingMaskIntoConstraints = false
        card.addSubview(body)
        let width = rule.widthAnchor.constraint(equalToConstant: 0)
        ruleWidth = width
        NSLayoutConstraint.activate([
            s.trailingAnchor.constraint(equalTo: safeAreaLayoutGuide.trailingAnchor, constant: -24),
            s.bottomAnchor.constraint(equalTo: safeAreaLayoutGuide.bottomAnchor, constant: -90),
            card.trailingAnchor.constraint(equalTo: safeAreaLayoutGuide.trailingAnchor, constant: -16),
            card.bottomAnchor.constraint(equalTo: safeAreaLayoutGuide.bottomAnchor, constant: -16),
            card.widthAnchor.constraint(lessThanOrEqualToConstant: 420),
            card.leadingAnchor.constraint(greaterThanOrEqualTo: safeAreaLayoutGuide.leadingAnchor, constant: 16),
            rail.topAnchor.constraint(equalTo: card.topAnchor),
            rail.leadingAnchor.constraint(equalTo: card.leadingAnchor),
            rail.trailingAnchor.constraint(equalTo: card.trailingAnchor),
            rail.heightAnchor.constraint(equalToConstant: 5),
            rule.topAnchor.constraint(equalTo: card.topAnchor),
            rule.leadingAnchor.constraint(equalTo: card.leadingAnchor),
            rule.heightAnchor.constraint(equalToConstant: 5),
            width,
            body.topAnchor.constraint(equalTo: rail.bottomAnchor, constant: 14),
            body.leadingAnchor.constraint(equalTo: card.leadingAnchor, constant: 18),
            body.trailingAnchor.constraint(equalTo: card.trailingAnchor, constant: -18),
            body.bottomAnchor.constraint(equalTo: card.bottomAnchor, constant: -16),
        ])
    }

    private var skipButton: UIButton?

    /// Position of the playback, in seconds; playing: not paused.
    func update(position: Double, playing: Bool) {
        running = playing
        let inIntro = introStart >= 0 && introEnd > introStart && position >= introStart && position < introEnd - 1
        let inCredits = hasNext && creditsStart > 0 && position >= creditsStart
        if !inCredits {
            cardClosed = false
            left = Self.nextIn
        }
        let showCard = inCredits && !cardClosed
        if showCard != cardShown {
            cardShown = showCard
            card.isHidden = !showCard
            timer?.invalidate()
            if showCard {
                left = Self.nextIn
                refreshCountdown()
                timer = Timer.scheduledTimer(withTimeInterval: 1, repeats: true) { [weak self] _ in
                    MainActor.assumeIsolated { self?.tick() }
                }
            }
        }
        skipButton?.isHidden = !(inIntro && !cardShown)
    }

    private func tick() {
        guard cardShown, running else { return } // paused (to read a name): the countdown waits
        left -= 1
        refreshCountdown()
        if left <= 0 {
            timer?.invalidate()
            onNext(false)
        }
    }

    func closeCard() {
        cardClosed = true
        cardShown = false
        card.isHidden = true
        timer?.invalidate()
    }

    func stop() { timer?.invalidate() }

    private func refreshCountdown() {
        countdown.text = t("ÉPISODE SUIVANT · DANS \(max(left, 0)) S", "NEXT EPISODE · IN \(max(left, 0)) S")
        layoutIfNeeded()
        ruleWidth?.constant = card.bounds.width * CGFloat(Self.nextIn - max(left, 0)) / CGFloat(Self.nextIn)
        UIView.animate(withDuration: 0.9) { self.card.layoutIfNeeded() }
    }
}
