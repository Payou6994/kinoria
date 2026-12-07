package app.kinoria.tv

import androidx.media3.common.C
import androidx.media3.common.Format
import androidx.media3.common.MimeTypes
import java.util.Locale

/** Names of the audio and subtitle tracks in the profile language, for the panel and the audio chip (ticket #161). */
class TrackLabels(private val uiLocale: Locale, private val lang: String) {
    private fun t(fr: String, en: String) = tr(fr, en, lang)

    /** Language in the profile language, capitalised (« Français », « English »); null if unknown. */
    fun langName(code: String?): String? {
        if (code.isNullOrBlank() || code == "und" || code == "zxx") return null
        val name = Locale.forLanguageTag(code).getDisplayLanguage(uiLocale)
        return if (name.isBlank() || name.equals(code, ignoreCase = true)) code.uppercase(uiLocale)
        else name.replaceFirstChar { it.titlecase(uiLocale) }
    }

    /** « TrueHD 7.1 », « E-AC3 Atmos 5.1 », « AAC Stéréo ». */
    fun codecAndChannels(f: Format): String {
        val codec = when (f.sampleMimeType) {
            MimeTypes.AUDIO_TRUEHD -> "TrueHD"
            MimeTypes.AUDIO_E_AC3_JOC -> "E-AC3 Atmos"
            MimeTypes.AUDIO_E_AC3 -> "E-AC3"
            MimeTypes.AUDIO_AC3 -> "AC3"
            MimeTypes.AUDIO_DTS -> "DTS"
            MimeTypes.AUDIO_DTS_HD -> "DTS-HD"
            MimeTypes.AUDIO_DTS_EXPRESS -> "DTS Express"
            MimeTypes.AUDIO_AAC -> "AAC"
            MimeTypes.AUDIO_OPUS -> "Opus"
            MimeTypes.AUDIO_FLAC -> "FLAC"
            MimeTypes.AUDIO_MPEG -> "MP3"
            MimeTypes.AUDIO_VORBIS -> "Vorbis"
            MimeTypes.AUDIO_RAW -> "PCM"
            else -> f.sampleMimeType?.substringAfter('/')?.uppercase(Locale.ROOT) ?: ""
        }
        val channels = when (f.channelCount) {
            Format.NO_VALUE -> ""
            1 -> "Mono"
            2 -> t("Stéréo", "Stereo")
            6 -> "5.1"
            8 -> "7.1"
            else -> "${f.channelCount} ch"
        }
        return listOf(codec, channels).filter { it.isNotBlank() }.joinToString(" ")
    }

    /** Codec and channels, and the track's own label (audio description…). */
    fun audioDetail(f: Format): String =
        listOfNotNull(codecAndChannels(f).takeIf { it.isNotBlank() }, extraLabel(f)).joinToString(" · ")

    /**
     * What the track's label adds to its language (« SDH », « Commentaire »…): files often label their tracks with the
     * language itself (« French [Forced] »), which the panel already shows.
     */
    private fun extraLabel(f: Format): String? {
        var s = f.label ?: return null
        val code = f.language
        val names = mutableListOf("forced", "forcés", "forcé", "forces", "default")
        if (!code.isNullOrBlank()) {
            val loc = Locale.forLanguageTag(code)
            names += listOf(loc.getDisplayLanguage(Locale.ENGLISH), loc.getDisplayLanguage(Locale.FRENCH), loc.getDisplayLanguage(loc), code)
        }
        for (n in names.filter { it.isNotBlank() }) s = s.replace(Regex("\\b" + Regex.escape(n) + "\\b", RegexOption.IGNORE_CASE), " ")
        s = s.replace(Regex("[\\[\\]()|,;:·-]"), " ").replace(Regex("\\s+"), " ").trim()
        // Codec, channels and subtitle format words, already shown next to it (« VFF DTS HD MA 5.1 » → « VFF »,
        // ticket #224).
        s = s.split(' ').filterNot { w ->
            w.lowercase(Locale.ROOT) in FORMAT_WORDS || w.matches(Regex("\\d\\.\\d|\\d+ch", RegexOption.IGNORE_CASE))
        }.joinToString(" ")
        return s.takeIf { it.isNotBlank() }
    }

    private companion object {
        val FORMAT_WORDS = setOf(
            "dts", "hd", "ma", "hra", "x", "truehd", "true", "atmos", "dolby", "digital", "plus", "dd", "dd+", "ddp", "ac3",
            "eac3", "e", "aac", "flac", "opus", "mp3", "pcm", "lpcm", "mono", "stereo", "stéréo", "srt", "subrip", "ass",
            "ssa", "pgs", "sup", "vobsub",
        )
    }

    /** « forcés », « image (PGS) », and the track's own label. */
    fun subtitleDetail(f: Format): String {
        val kind = listOfNotNull(f.sampleMimeType, f.codecs).joinToString(" ").lowercase(Locale.ROOT)
        val image = when {
            kind.contains("pgs") -> "image (PGS)"
            kind.contains("vobsub") -> "image (VobSub)"
            kind.contains("dvbsub") -> "image (DVB)"
            else -> null
        }
        val forced = if ((f.selectionFlags and C.SELECTION_FLAG_FORCED) != 0) t("forcés", "forced") else null
        return listOfNotNull(extraLabel(f), forced, image).joinToString(" · ")
    }
}
