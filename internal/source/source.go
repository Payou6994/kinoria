// Package source définit ce que Kinoria attend d'une source de films et de séries (catalogue, fiches, épisodes, flux), quel que soit
// le serveur derrière (Xtream Codes aujourd'hui, voir docs/conception-sources.md).
package source

import (
	"context"
	"errors"
	"net/http"
	"time"
)

// ErrBusy : la source refuse la lecture faute de connexion libre chez le fournisseur.
var ErrBusy = errors.New("toutes les connexions du fournisseur sont occupées")

// Unavailable : le fournisseur refuse ou ne trouve pas le flux (HTTP 403, 404…) ; le message est montré tel quel.
type Unavailable struct{ Msg string }

func (u Unavailable) Error() string { return u.Msg }

// Source est une source de films et de séries.
// Les méthodes marquées « fournisseur » peuvent interroger le fournisseur : elles ne sont appelées qu'à la demande
// d'un utilisateur et leur résultat est mis en cache par Kinoria.
type Source interface {
	// Kind nomme le type de source (« xtream »).
	Kind() string
	// Each parcourt le catalogue d'un type (« movie » ou « series ») par lots ; total est le nombre annoncé.
	Each(ctx context.Context, kind string, fn func(items []Item, total int) error) error
	// Versions liste les versions d'un film (mêmes film, publié plusieurs fois par le fournisseur).
	Versions(ctx context.Context, movieKey int64) ([]Version, error)
	// Tech renvoie la fiche technique d'un film, ou d'une version précise (versionID ≠ 0). Fournisseur.
	Tech(ctx context.Context, movieKey, versionID int64) (Tech, error)
	// Episodes liste les épisodes d'une série, triés par saison puis numéro. Fournisseur.
	Episodes(ctx context.Context, seriesKey int64) ([]Episode, error)
	// Stream prépare la lecture d'un film ou d'un épisode. Le flux renvoyé peut garder un état (session) entre deux
	// requêtes partielles : un saut rejoint alors la même connexion chez le fournisseur.
	Stream(ref Ref) Stream
	// Image relaie une image fournie par la source (vignettes d'épisodes), pour ne pas exposer son adresse au navigateur.
	Image(ctx context.Context, url string) (*http.Response, error)
}

// Live est implémentée par les sources qui proposent la TV en direct.
type Live interface {
	// Channels liste les chaînes du compte (catalogue, sans appel par chaîne).
	Channels(ctx context.Context) ([]Channel, error)
}

// Guide est implémentée par les sources qui fournissent le guide des programmes (XMLTV).
type Guide interface {
	// Guide parcourt les chaînes et les programmes du guide (fichier complet, lu au fil de l'eau). Fournisseur.
	Guide(ctx context.Context, h GuideHandler) error
}

// GuideHandler reçoit le contenu d'un guide : ses chaînes (identifiant et noms affichés), puis ses programmes.
type GuideHandler struct {
	Channel   func(id string, names []string)
	Programme func(Programme) error
}

// Programme est une émission du guide, rattachée à une chaîne par son identifiant de guide (Channel.EPGID).
type Programme struct {
	Channel     string
	Start, Stop time.Time
	Title       string
	Description string
	Category    string
}

// Channel est une chaîne de TV en direct telle que la source la décrit.
type Channel struct {
	Key      int64  // identifiant chez la source (stream_id)
	Num      int    // numéro chez le fournisseur (ordre d'affichage)
	Name     string // nom brut chez le fournisseur
	Logo     string // adresse du logo (relayée par Kinoria, jamais envoyée au navigateur)
	EPGID    string // identifiant du guide des programmes
	Category string // nom de la catégorie du fournisseur
	Archive  bool   // rattrapage disponible
}

// Stream ouvre un flux, en relayant l'en-tête Range. L'appelant ferme le corps de la réponse.
type Stream interface {
	Open(ctx context.Context, rangeHeader string) (*http.Response, error)
}

// Item est une entrée du catalogue telle que la source la décrit (le nettoyage des noms est fait par Kinoria).
type Item struct {
	Key         int64 // identifiant chez la source
	UUID        string
	Name        string
	Year        int
	Description string
	Genres      string // séparés par des virgules, barres obliques ou barres verticales
	Rating      float64
	Poster      string
	TMDBID      string
	IMDBID      string
	Duration    int    // secondes
	Category    string // nom de la catégorie du fournisseur
	Container   string
	Added       time.Time // date d'ajout chez le fournisseur (zéro si inconnue)
	Modified    time.Time // séries : dernière modification (zéro si inconnue)
}

// Ref désigne ce qu'on lit : un film ou un épisode, et éventuellement une version précise.
type Ref struct {
	Kind      string // « movie », « episode » ou « live »
	ID        string // identifiant du flux chez la source
	Version   string // version imposée (stream_id) ; vide : la source choisit
	Container string // extension du fichier (sources Xtream : fait partie de l'adresse)
}

// Version est une publication d'un film chez le fournisseur (catégorie « 4K DOLBY VISION », « DRAME »…).
// Les étiquettes JSON sont celles du cache existant.
type Version struct {
	ID        int64  `json:"relationId"` // identifiant de la version chez la source
	StreamID  string `json:"streamId"`   // valeur de Ref.Version pour la lire
	Container string `json:"container"`
	Category  string `json:"category,omitempty"`
	Name      string `json:"name,omitempty"`
}

// Episode décrit un épisode de série.
type Episode struct {
	ID        int64   `json:"id"`
	UUID      string  `json:"uuid"`
	Season    int     `json:"season"`
	Number    int     `json:"number"`
	Name      string  `json:"name"`
	Plot      string  `json:"plot,omitempty"`
	Duration  int     `json:"duration,omitempty"`
	Image     string  `json:"image,omitempty"`
	AirDate   string  `json:"airDate,omitempty"`
	Rating    float64 `json:"rating,omitempty"`
	Container string  `json:"container"`
	Tech      *Tech   `json:"tech,omitempty"` // fiche technique déclarée par la source avec la liste des épisodes
}

// Tech regroupe les caractéristiques techniques d'un film telles que le fournisseur les déclare.
type Tech struct {
	Container  string `json:"container"`
	VideoCodec string `json:"videoCodec,omitempty"`
	Width      int    `json:"width,omitempty"`
	Height     int    `json:"height,omitempty"`
	HDR        string `json:"hdr,omitempty"`
	FrameRate  string `json:"frameRate,omitempty"`
	AudioCodec string `json:"audioCodec,omitempty"`
	// AudioProfile : profil du son relevé par la source (« DTS-HD MA », « Dolby TrueHD + Dolby Atmos »…).
	AudioProfile string `json:"audioProfile,omitempty"`
	// Audio : toutes les pistes son déclarées par la source (AudioCodec, AudioProfile et Channels décrivent la première).
	Audio    []AudioTrack `json:"audio,omitempty"`
	Channels int          `json:"channels,omitempty"`
	Bitrate  int          `json:"bitrate,omitempty"`
	Duration int          `json:"duration,omitempty"`
}

// AudioTrack est une piste son de la fiche technique.
type AudioTrack struct {
	Codec    string `json:"codec,omitempty"`
	Profile  string `json:"profile,omitempty"` // « DTS-HD MA », « Dolby TrueHD + Dolby Atmos »…
	Channels int    `json:"channels,omitempty"`
	Lang     string `json:"lang,omitempty"` // code ISO 639-2 déclaré dans le fichier
	Title    string `json:"title,omitempty"`
}

// CoverCodecs : codecs d'image fixe. Certains fournisseurs relèvent la jaquette du fichier au lieu de la vidéo.
var CoverCodecs = map[string]bool{"png": true, "mjpeg": true, "jpeg": true, "bmp": true, "gif": true, "webp": true}

// Clean retire d'une fiche la « vidéo » qui n'était que la jaquette (fiches enregistrées avant cette correction).
func (t Tech) Clean() Tech {
	if CoverCodecs[t.VideoCodec] {
		t.VideoCodec, t.Width, t.Height, t.HDR, t.FrameRate = "", 0, 0, "", ""
	}
	return t
}
