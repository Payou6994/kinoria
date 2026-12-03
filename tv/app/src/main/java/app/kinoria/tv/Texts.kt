package app.kinoria.tv

import java.util.Locale

/**
 * The app's own texts (setup screen, native player messages) in French or English, like the web interface.
 *
 * lang: language sent by the page (the profile's language, "fr" or "en"); without it, the device language.
 * French for a French device, English otherwise.
 */
fun french(lang: String? = null): Boolean =
    (lang?.takeIf { it.isNotBlank() } ?: Locale.getDefault().language) == "fr"

/** The French or English text depending on the language (see [french]). */
fun tr(fr: String, en: String, lang: String? = null): String = if (french(lang)) fr else en
