import AetherEngine
import Foundation

/// Names of the audio and subtitle tracks in the profile language, for the panel and the audio chip (ticket #161:
/// taken out of NativePlayerController).
struct TrackLabels {
    let locale: Locale
    let lang: String?

    private func t(_ fr: String, _ en: String) -> String { tr(fr, en, lang: lang) }

    /// Language in the profile language, capitalised (« Français », « English »); nil if unknown.
    func languageName(_ code: String?) -> String? {
        guard let code, !code.isEmpty, code != "und", code != "zxx" else { return nil }
        guard let name = locale.localizedString(forLanguageCode: code), !name.isEmpty else { return code.uppercased() }
        return name.prefix(1).uppercased(with: locale) + name.dropFirst()
    }

    /// « TrueHD 7.1 », « E-AC3 Atmos », « AAC Stéréo », audio description, commentary.
    func audioDetail(_ track: TrackInfo) -> String {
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
    func subtitleDetail(_ track: TrackInfo) -> String {
        var parts: [String] = []
        if track.isForced { parts.append(t("forcés", "forced")) }
        if track.isHearingImpaired { parts.append("SDH") }
        if track.codec.contains("pgs") { parts.append("image (PGS)") }
        if track.codec.contains("dvb_sub") { parts.append("image (DVB)") }
        if track.codec.contains("dvd_sub") { parts.append("image (VobSub)") }
        return parts.joined(separator: " · ")
    }
}
