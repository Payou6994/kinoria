import UIKit

/// Live TV channel banner: logo (or initials), number and name, current programme and its progress, next one;
/// the guide is re-read every minute. A replay shows the programme replayed and where it is watched.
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
    /// Replayed programme: how far behind the clock it is watched, in seconds (0: live broadcast).
    private let behind: TimeInterval

    init(request: PlayRequest, headers: [String: String], french: Bool, locale: Locale) {
        self.request = request
        self.headers = headers
        self.french = french
        self.locale = locale
        nowTitle = request.subtitle
        behind = request.replayFrom > 0 ? Date().timeIntervalSince1970 - request.replayFrom : 0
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
            let f = min(max(Date().addingTimeInterval(-behind).timeIntervalSince(start) / stop.timeIntervalSince(start), 0), 1)
            bar.isHidden = false
            layoutIfNeeded()
            fillWidth?.constant = bar.bounds.width * f
        } else {
            bar.isHidden = true
        }
        var parts: [String] = []
        if let start = nowStart, let stop = nowStop { parts.append("\(hm.string(from: start)) – \(hm.string(from: stop))") }
        if !nextTitle.isEmpty, behind == 0 {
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
