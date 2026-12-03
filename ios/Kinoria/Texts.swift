import Foundation

/// The app's own texts (setup screen, native player messages) in French or English, like the web interface.
///
/// lang: language sent by the page (the profile's language, "fr" or "en"); without it, the device's preferred
/// language. French for a French device, English otherwise.
func isFrench(_ lang: String? = nil) -> Bool {
    if let lang, !lang.isEmpty { return lang == "fr" }
    return Locale.preferredLanguages.first?.hasPrefix("fr") ?? false
}

/// The French or English text depending on the language (see isFrench).
func tr(_ fr: String, _ en: String, lang: String? = nil) -> String {
    isFrench(lang) ? fr : en
}
