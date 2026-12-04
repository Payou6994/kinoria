package app.kinoria.tv

import android.content.Context
import androidx.annotation.OptIn
import androidx.media3.common.AudioAttributes
import androidx.media3.common.C
import androidx.media3.common.MimeTypes
import androidx.media3.common.PlaybackException
import androidx.media3.common.util.UnstableApi
import androidx.media3.datasource.HttpDataSource
import androidx.media3.exoplayer.audio.AudioCapabilities

// Player settings that depend only on the device and the error, taken out of PlayerActivity (ticket #161).

/**
 * Preferred audio formats, most faithful first, built from what the output takes as is (ticket #157): a format the
 * amplifier receives untouched (TrueHD, DTS-HD, E-AC3 Atmos…) comes first; formats that would be decoded and
 * downmixed come after the lossy Dolby ones (E-AC3 Atmos to the soundbar beats TrueHD decoded to stereo).
 */
@OptIn(UnstableApi::class)
internal fun audioPreference(context: Context, attributes: AudioAttributes): Array<String> {
    val order = listOf(
        MimeTypes.AUDIO_TRUEHD to C.ENCODING_DOLBY_TRUEHD, MimeTypes.AUDIO_DTS_HD to C.ENCODING_DTS_HD,
        MimeTypes.AUDIO_E_AC3_JOC to C.ENCODING_E_AC3_JOC, MimeTypes.AUDIO_E_AC3 to C.ENCODING_E_AC3,
        MimeTypes.AUDIO_DTS to C.ENCODING_DTS, MimeTypes.AUDIO_AC3 to C.ENCODING_AC3,
    )
    val caps = runCatching { AudioCapabilities.getCapabilities(context, attributes, null) }.getOrNull()
    val passthrough = order.filter { caps?.supportsEncoding(it.second) == true }.map { it.first }
    val decoded = listOf(
        MimeTypes.AUDIO_E_AC3_JOC, MimeTypes.AUDIO_E_AC3, MimeTypes.AUDIO_AC3, MimeTypes.AUDIO_DTS,
        MimeTypes.AUDIO_TRUEHD, MimeTypes.AUDIO_DTS_HD,
    ).filter { it !in passthrough }
    return (passthrough + decoded).toTypedArray()
}

/** Buffer cap: 160 MB, or what the heap limit leaves after ~96 MB for the page and the player (at least 32 MB). */
internal fun bufferBytes(): Int {
    val room = Runtime.getRuntime().maxMemory() - 96L * 1024 * 1024
    return room.coerceIn(32L * 1024 * 1024, 160L * 1024 * 1024).toInt()
}

/** Readable message in the profile language: text returned by Kinoria (connection busy…), otherwise the player's cause. */
internal fun describePlaybackError(e: PlaybackException, tv: Boolean, lang: String): String {
    fun t(fr: String, en: String) = tr(fr, en, lang)
    val cause = e.cause
    if (cause is HttpDataSource.InvalidResponseCodeException) {
        val body = String(cause.responseBody).trim()
        return body.ifBlank { t("Erreur du serveur (HTTP ${cause.responseCode}).", "Server error (HTTP ${cause.responseCode}).") }
    }
    if (cause is HttpDataSource.HttpDataSourceException) return t("Le serveur Kinoria ne répond pas.", "The Kinoria server is not responding.")
    return when (e.errorCode) {
        PlaybackException.ERROR_CODE_DECODING_FORMAT_UNSUPPORTED, PlaybackException.ERROR_CODE_DECODING_FORMAT_EXCEEDS_CAPABILITIES ->
            t(
                "${if (tv) "Cette TV" else "Cet appareil"} ne sait pas décoder l'image de ce fichier. Essayez une autre version du film.",
                "This ${if (tv) "TV" else "device"} cannot decode this file's picture. Try another version of the movie.",
            )
        PlaybackException.ERROR_CODE_DECODER_INIT_FAILED, PlaybackException.ERROR_CODE_DECODER_QUERY_FAILED ->
            t(
                "Le décodeur ${if (tv) "de la TV" else "de l'appareil"} n'a pas pu démarrer. Réessayez, ou choisissez une autre version.",
                "The ${if (tv) "TV" else "device"}'s decoder could not start. Try again, or choose another version.",
            )
        PlaybackException.ERROR_CODE_PARSING_CONTAINER_MALFORMED, PlaybackException.ERROR_CODE_PARSING_MANIFEST_MALFORMED ->
            t("Le fichier du fournisseur est illisible ou incomplet.", "The provider's file is unreadable or incomplete.")
        PlaybackException.ERROR_CODE_IO_NETWORK_CONNECTION_FAILED, PlaybackException.ERROR_CODE_IO_NETWORK_CONNECTION_TIMEOUT ->
            t("La connexion au serveur Kinoria a été perdue.", "The connection to the Kinoria server was lost.")
        PlaybackException.ERROR_CODE_AUDIO_TRACK_INIT_FAILED, PlaybackException.ERROR_CODE_AUDIO_TRACK_WRITE_FAILED ->
            t(
                "La sortie son ${if (tv) "de la TV" else "de l'appareil"} a refusé ce format. Essayez une autre piste son.",
                "The ${if (tv) "TV" else "device"}'s audio output refused this format. Try another audio track.",
            )
        else -> t("La lecture s'est arrêtée (${e.errorCodeName}).", "Playback stopped (${e.errorCodeName}).")
    }
}
