package api

// messagesEN : messages du serveur (texte français exact, sans espace final) → anglais. Voir i18n.go.
var messagesEN = map[string]string{
	"erreur interne":                                      "internal error",
	"ce nom de profil est déjà pris":                      "this profile name is already taken",
	"nom invalide (1 à 30 caractères) ou langue inconnue": "invalid name (1 to 30 characters) or unknown language",
}

// patternsEN : messages à valeurs variables (expression régulière sur le texte entier, groupes $1, $2…).
var patternsEN = []patternEN{}
