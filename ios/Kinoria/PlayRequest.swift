import AetherEngine
import UIKit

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
    /// Channel replayed from the archive: where from (Unix seconds); 0 on the live broadcast.
    var replayFrom: Double = 0
    var number = 0
    var logoUrl = ""
    var guideUrl = ""
    /// Next episode (« S1 · É4 · Les Cendres »): « Épisode suivant » button in the bar.
    var nextTitle = ""
    /// Opening and end credits of the episode in seconds, -1 when unknown.
    var introStart: Double = -1
    var introEnd: Double = -1
    var creditsStart: Double = -1
    /// Where to report what the viewer does around the credits (ticket #278): empty when the page asks nothing.
    var eventsUrl = ""
    var seriesId = 0
    var episodeUuid = ""
    var season = 0

    private enum CodingKeys: String, CodingKey {
        case url, title, subtitle, quality, startMs, durationMs, progressUrl, episode, audioLang, subtitleLang, lang, live, replayFrom,
             number, logoUrl, guideUrl, nextTitle, introStart, introEnd, creditsStart, eventsUrl, seriesId, episodeUuid, season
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
        replayFrom = try c.decodeIfPresent(Double.self, forKey: .replayFrom) ?? 0
        number = try c.decodeIfPresent(Int.self, forKey: .number) ?? 0
        logoUrl = try c.decodeIfPresent(String.self, forKey: .logoUrl) ?? ""
        guideUrl = try c.decodeIfPresent(String.self, forKey: .guideUrl) ?? ""
        nextTitle = try c.decodeIfPresent(String.self, forKey: .nextTitle) ?? ""
        introStart = try c.decodeIfPresent(Double.self, forKey: .introStart) ?? -1
        introEnd = try c.decodeIfPresent(Double.self, forKey: .introEnd) ?? -1
        creditsStart = try c.decodeIfPresent(Double.self, forKey: .creditsStart) ?? -1
        eventsUrl = try c.decodeIfPresent(String.self, forKey: .eventsUrl) ?? ""
        seriesId = try c.decodeIfPresent(Int.self, forKey: .seriesId) ?? 0
        episodeUuid = try c.decodeIfPresent(String.self, forKey: .episodeUuid) ?? ""
        season = try c.decodeIfPresent(Int.self, forKey: .season) ?? 0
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
class PassthroughView: UIView {
    override func hitTest(_ point: CGPoint, with event: UIEvent?) -> UIView? {
        let hit = super.hitTest(point, with: event)
        return hit === self ? nil : hit
    }
}
