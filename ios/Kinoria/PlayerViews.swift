import AetherEngine
import UIKit

/// Building blocks of the Kinoria player (mockup docs/maquette-avant-premiere.html, section « Lecteur Kinoria »):
/// « Avant-première » colours and type, sharp corners, vermilion only in flat areas.
enum K {
    static let bg = UIColor(red: 0x07 / 255, green: 0x07 / 255, blue: 0x08 / 255, alpha: 1)
    static let panel = UIColor(red: 0x12 / 255, green: 0x12 / 255, blue: 0x14 / 255, alpha: 0.97)
    static let surface2 = UIColor(red: 0x1C / 255, green: 0x1C / 255, blue: 0x20 / 255, alpha: 1)
    static let ivory = UIColor(red: 0xF5 / 255, green: 0xF2 / 255, blue: 0xE9 / 255, alpha: 1)
    static let muted = UIColor(red: 0xA9 / 255, green: 0xA5 / 255, blue: 0x98 / 255, alpha: 1)
    static let vermilion = UIColor(red: 1, green: 0x5A / 255, blue: 0x36 / 255, alpha: 1)
    static let hdr = UIColor(red: 1, green: 0xC8 / 255, blue: 0x57 / 255, alpha: 1)
    static let dv = UIColor(red: 0xA9 / 255, green: 0x8B / 255, blue: 1, alpha: 1)
    static let audio = UIColor(red: 0x5F / 255, green: 0xD4 / 255, blue: 1, alpha: 1)

    /// Condensed heavy capitals (rubrics, buttons, titles) in Archivo, the mockup's typeface, bundled (Kinoria/Fonts,
    /// ticket #159): black at 70 % width for titles, extra bold at 75 % otherwise. The system's condensed font if it is
    /// missing.
    static func condensed(_ size: CGFloat, _ weight: UIFont.Weight = .heavy) -> UIFont {
        let name = weight >= .black ? "Archivo-CondensedBlack" : "Archivo-CondensedExtraBold"
        return UIFont(name: name, size: size) ?? UIFont.systemFont(ofSize: size, weight: weight, width: .condensed)
    }

    /// Colour of a quality pill (4K ivory, HDR yellow, Dolby Vision purple, immersive audio cyan).
    static func pillColor(_ q: String) -> UIColor {
        let s = q.lowercased()
        if s.contains("dolby vision") || s == "dv" { return dv }
        if s.contains("hdr") || s.contains("hlg") { return hdr }
        if ["atmos", "truehd", "dts", "5.1", "7.1"].contains(where: { s.contains($0) }) { return audio }
        return ivory
    }

    /// « 54:12 », « 2:22:04 ».
    static func clock(_ seconds: Double) -> String {
        guard seconds.isFinite, seconds >= 0 else { return "0:00" }
        let s = Int(seconds)
        return s >= 3600 ? String(format: "%d:%02d:%02d", s / 3600, (s / 60) % 60, s % 60) : String(format: "%d:%02d", s / 60, s % 60)
    }

    /// Quality pill: coloured dot and capitals on a dark block.
    static func pill(_ text: String) -> UILabel {
        let l = PaddedLabel(insets: UIEdgeInsets(top: 4, left: 8, bottom: 4, right: 8))
        l.text = "●  " + text.uppercased()
        l.font = condensed(12, .bold)
        l.textColor = pillColor(text)
        l.backgroundColor = UIColor(red: 0x1C / 255, green: 0x1C / 255, blue: 0x20 / 255, alpha: 0.85)
        return l
    }

    /// Icon button (SF Symbol): white on transparent, or dark on ivory for the main one.
    static func iconButton(_ symbol: String, size: CGFloat, main: Bool = false, label: String, action: @escaping () -> Void) -> UIButton {
        var config = UIButton.Configuration.plain()
        config.image = UIImage(systemName: symbol, withConfiguration: UIImage.SymbolConfiguration(pointSize: size * 0.42, weight: .bold))
        config.baseForegroundColor = main ? bg : .white
        config.background.backgroundColor = main ? ivory : .clear
        config.background.cornerRadius = 0
        let b = UIButton(configuration: config, primaryAction: UIAction { _ in action() })
        b.accessibilityLabel = label
        b.translatesAutoresizingMaskIntoConstraints = false
        b.widthAnchor.constraint(equalToConstant: size).isActive = true
        b.heightAnchor.constraint(equalToConstant: size).isActive = true
        return b
    }

    /// Outlined chip with an icon (« Audio », « Épisode suivant »).
    static func chip(_ symbol: String, _ title: String, action: @escaping () -> Void) -> UIButton {
        var config = UIButton.Configuration.plain()
        config.image = UIImage(systemName: symbol, withConfiguration: UIImage.SymbolConfiguration(pointSize: 15, weight: .semibold))
        config.imagePadding = 8
        config.baseForegroundColor = .white
        config.contentInsets = NSDirectionalEdgeInsets(top: 10, leading: 14, bottom: 10, trailing: 16)
        config.background.cornerRadius = 0
        config.background.strokeColor = UIColor(white: 1, alpha: 0.55)
        config.background.strokeWidth = 1
        var attr = AttributedString(title.uppercased())
        attr.font = condensed(13, .bold)
        attr.kern = 0.8
        config.attributedTitle = attr
        let b = UIButton(configuration: config, primaryAction: UIAction { _ in action() })
        b.translatesAutoresizingMaskIntoConstraints = false
        return b
    }
}

/// Label with inner margins (pills).
final class PaddedLabel: UILabel {
    private let insets: UIEdgeInsets

    init(insets: UIEdgeInsets) {
        self.insets = insets
        super.init(frame: .zero)
    }

    required init?(coder: NSCoder) { fatalError("unused") }

    override func drawText(in rect: CGRect) { super.drawText(in: rect.inset(by: insets)) }

    override var intrinsicContentSize: CGSize {
        let s = super.intrinsicContentSize
        return CGSize(width: s.width + insets.left + insets.right, height: s.height + insets.top + insets.bottom)
    }
}

/// Vertical darkening gradient behind the bars and the live banner (nearly opaque behind the text).
final class ShadeView: UIView {
    override class var layerClass: AnyClass { CAGradientLayer.self }

    init(top: Bool) {
        super.init(frame: .zero)
        isUserInteractionEnabled = false
        let g = layer as! CAGradientLayer
        let colors = [UIColor(white: 0, alpha: 0.92), UIColor(white: 0, alpha: 0.75), UIColor(white: 0, alpha: 0.3), UIColor.clear]
        g.colors = colors.map(\.cgColor)
        g.locations = [0, 0.35, 0.7, 1]
        g.startPoint = CGPoint(x: 0.5, y: top ? 0 : 1)
        g.endPoint = CGPoint(x: 0.5, y: top ? 1 : 0)
    }

    required init?(coder: NSCoder) { fatalError("unused") }
}

/// Progress track of the mockup: dimmed rail, buffered part, played part in vermilion, square ivory scrubber.
/// Dragging moves the scrubber; the seek happens on release.
final class TrackBarView: UIControl {
    var duration: Double = 0
    private(set) var position: Double = 0
    private var buffered: Double = 0
    private(set) var dragging = false
    /// Seek requested on release.
    var onSeek: (Double) -> Void = { _ in }
    /// Scrubber moving under the finger.
    var onScrub: (Double) -> Void = { _ in }

    private let rail = CALayer()
    private let buf = CALayer()
    private let played = CALayer()
    private let knob = CALayer()

    override init(frame: CGRect) {
        super.init(frame: frame)
        rail.backgroundColor = UIColor(white: 1, alpha: 0.22).cgColor
        buf.backgroundColor = UIColor(white: 1, alpha: 0.3).cgColor
        played.backgroundColor = K.vermilion.cgColor
        knob.backgroundColor = K.ivory.cgColor
        for l in [rail, buf, played, knob] { layer.addSublayer(l) }
        isAccessibilityElement = true
        accessibilityTraits = .adjustable
    }

    required init?(coder: NSCoder) { fatalError("unused") }

    func update(position: Double, buffered: Double, duration: Double) {
        guard !dragging else { return }
        self.position = position
        self.buffered = buffered
        self.duration = duration
        setNeedsLayout()
    }

    private func fraction(_ s: Double) -> CGFloat {
        duration > 0 ? CGFloat(min(max(s / duration, 0), 1)) : 0
    }

    override func layoutSubviews() {
        super.layoutSubviews()
        CATransaction.begin()
        CATransaction.setDisableActions(true)
        let pad: CGFloat = 10
        let w = bounds.width - 2 * pad
        let h: CGFloat = dragging ? 8 : 6
        let y = bounds.midY - h / 2
        rail.frame = CGRect(x: pad, y: y, width: w, height: h)
        buf.frame = CGRect(x: pad, y: y, width: w * fraction(buffered), height: h)
        played.frame = CGRect(x: pad, y: y, width: w * fraction(position), height: h)
        let k: CGFloat = dragging ? 22 : 16
        knob.frame = CGRect(x: pad + w * fraction(position) - k / 2, y: bounds.midY - k / 2, width: k, height: k)
        CATransaction.commit()
        accessibilityValue = "\(K.clock(position)) / \(K.clock(duration))"
    }

    private func seconds(at x: CGFloat) -> Double {
        let pad: CGFloat = 10
        let f = min(max((x - pad) / max(bounds.width - 2 * pad, 1), 0), 1)
        return Double(f) * duration
    }

    override func beginTracking(_ touch: UITouch, with event: UIEvent?) -> Bool {
        guard duration > 0 else { return false }
        dragging = true
        position = seconds(at: touch.location(in: self).x)
        onScrub(position)
        setNeedsLayout()
        return true
    }

    override func continueTracking(_ touch: UITouch, with event: UIEvent?) -> Bool {
        position = seconds(at: touch.location(in: self).x)
        onScrub(position)
        setNeedsLayout()
        return true
    }

    override func endTracking(_ touch: UITouch?, with event: UIEvent?) {
        if let touch { position = seconds(at: touch.location(in: self).x) }
        dragging = false
        onSeek(position)
        setNeedsLayout()
    }

    override func cancelTracking(with event: UIEvent?) {
        dragging = false
        setNeedsLayout()
    }

    override func accessibilityIncrement() { onSeek(min(position + 10, duration)) }
    override func accessibilityDecrement() { onSeek(max(position - 10, 0)) }
}

/// Subtitles drawn by Kinoria over the picture (text, or the disc's picture for PGS / DVB / VobSub), in sync with
/// the picture's source time. Picture in picture gets the engine's own renditions instead.
@MainActor
final class SubtitleOverlay: UIView {
    private let label = UILabel()
    private let image = UIImageView()
    private var cues: [SubtitleCue] = []
    private var shownID: Int?

    override init(frame: CGRect) {
        super.init(frame: frame)
        isUserInteractionEnabled = false
        label.numberOfLines = 0
        label.textAlignment = .center
        label.textColor = .white
        label.font = UIFont.systemFont(ofSize: 22, weight: .semibold)
        label.layer.shadowColor = UIColor.black.cgColor
        label.layer.shadowOpacity = 1
        label.layer.shadowRadius = 3
        label.layer.shadowOffset = CGSize(width: 0, height: 1)
        label.translatesAutoresizingMaskIntoConstraints = false
        addSubview(label)
        addSubview(image)
        image.contentMode = .scaleToFill
        NSLayoutConstraint.activate([
            label.leadingAnchor.constraint(greaterThanOrEqualTo: safeAreaLayoutGuide.leadingAnchor, constant: 24),
            label.trailingAnchor.constraint(lessThanOrEqualTo: safeAreaLayoutGuide.trailingAnchor, constant: -24),
            label.centerXAnchor.constraint(equalTo: centerXAnchor),
            label.bottomAnchor.constraint(equalTo: bottomAnchor, constant: -28),
        ])
    }

    required init?(coder: NSCoder) { fatalError("unused") }

    func setCues(_ cues: [SubtitleCue]) {
        self.cues = cues
        shownID = nil
    }

    /// Shows the cue on screen at this source time (source axis of the file).
    func show(at time: Double) {
        let cue = cues.last { $0.startTime <= time && time < $0.endTime }
        guard cue?.id != shownID else { return }
        shownID = cue?.id
        label.text = nil
        image.image = nil
        guard let cue else { return }
        switch cue.body {
        case .text, .richText:
            label.text = cue.text
        case .image(let img):
            image.image = UIImage(cgImage: img.cgImage)
            setNeedsLayout()
            place(img)
        }
    }

    /// Picture subtitle: placed in the video frame as on the disc's canvas (aspect fit over the whole view).
    private func place(_ img: SubtitleImage) {
        let canvas = img.canvasSize.width > 0 ? img.canvasSize : CGSize(width: 1920, height: 1080)
        let scale = min(bounds.width / canvas.width, bounds.height / canvas.height)
        let ox = (bounds.width - canvas.width * scale) / 2
        let oy = (bounds.height - canvas.height * scale) / 2
        let p = img.position
        image.frame = CGRect(x: ox + p.minX * scale, y: oy + p.minY * scale, width: p.width * scale, height: p.height * scale)
    }
}
