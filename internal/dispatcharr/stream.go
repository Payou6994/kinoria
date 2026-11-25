package dispatcharr

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// ErrBusy : Dispatcharr refuse la lecture faute de connexion libre chez le fournisseur.
var ErrBusy = errors.New("toutes les connexions du fournisseur sont occupées")

// streamClient n'a pas de délai global : un film dure des heures. L'annulation passe par le contexte.
var streamClient = &http.Client{}

// Provider décrit une source d'un film chez le fournisseur (lu en base Dispatcharr, sans appel au fournisseur).
// Un même film peut être publié dans plusieurs catégories du fournisseur (« 4K DOLBY VISION », « DRAME »…).
type Provider struct {
	RelationID int64  `json:"relationId"` // id de la relation Dispatcharr (paramètre relation_id de provider-info)
	StreamID   string `json:"streamId"`   // id du flux chez le fournisseur (paramètre stream_id du proxy)
	Extension  string `json:"container"`
	Category   string `json:"category,omitempty"` // nom de la catégorie du fournisseur
	Name       string `json:"name,omitempty"`     // nom du film dans cette catégorie
}

// MovieProviders renvoie les sources connues d'un film (id Dispatcharr).
func (c *Client) MovieProviders(ctx context.Context, movieID int64) ([]Provider, error) {
	var raw []map[string]any
	if err := c.getJSON(ctx, fmt.Sprintf("/api/vod/movies/%d/providers/", movieID), &raw); err != nil {
		return nil, err
	}
	out := make([]Provider, 0, len(raw))
	for _, m := range raw {
		p := Provider{
			RelationID: int64(numValue(m["id"])),
			StreamID:   strText(m["stream_id"]),
			Extension:  strings.ToLower(strings.TrimSpace(strText(m["container_extension"]))),
		}
		if p.Extension == "" {
			p.Extension = "mp4"
		}
		if cat, ok := m["category"].(map[string]any); ok {
			p.Category = strings.TrimSpace(strText(cat["name"]))
		}
		if cp, ok := m["custom_properties"].(map[string]any); ok {
			if bd, ok := cp["basic_data"].(map[string]any); ok {
				p.Name = strings.TrimSpace(strText(bd["name"]))
				if p.StreamID == "" {
					p.StreamID = strText(bd["stream_id"])
				}
			}
		}
		out = append(out, p)
	}
	return out, nil
}

// StreamURL renvoie l'adresse du proxy VOD de Dispatcharr pour un film ou un épisode.
func (c *Client) StreamURL(kind, uuid string) string {
	return c.base + "/proxy/vod/" + kind + "/" + url.PathEscape(uuid)
}

// Target désigne ce qu'on lit : un film ou un épisode, et éventuellement une source précise du fournisseur.
type Target struct {
	Kind     string // « movie » ou « episode »
	UUID     string
	StreamID string // vide : Dispatcharr choisit (compte prioritaire, puis plus ancienne source)
}

// TargetURL ajoute ?stream_id= pour imposer la source ; Dispatcharr garde ce paramètre lors de la redirection vers la session.
func (c *Client) TargetURL(t Target) string {
	u := c.StreamURL(t.Kind, t.UUID)
	if t.StreamID != "" {
		u += "?stream_id=" + url.QueryEscape(t.StreamID)
	}
	return u
}

// Token renvoie un jeton d'accès valide (pour ffmpeg, qui ouvre lui-même le flux).
func (c *Client) Token(ctx context.Context) (string, error) {
	return c.token(ctx, false)
}

// Open ouvre le flux d'un film ou d'un épisode via le proxy de Dispatcharr, en relayant l'en-tête Range.
// La redirection vers la session Dispatcharr est suivie ; l'appelant ferme le corps de la réponse.
func (c *Client) Open(ctx context.Context, t Target, rangeHeader string) (*http.Response, error) {
	return c.OpenURL(ctx, c.TargetURL(t), rangeHeader)
}

// Owns indique si une adresse pointe vers ce serveur Dispatcharr (et peut donc recevoir le jeton).
func (c *Client) Owns(target string) bool {
	return strings.HasPrefix(target, strings.TrimRight(c.base, "/")+"/")
}

// OpenURL ouvre une adresse de Dispatcharr déjà connue, par exemple l'adresse de session obtenue après redirection :
// les requêtes suivantes rejoignent la même session au lieu d'en ouvrir une nouvelle chez le fournisseur.
func (c *Client) OpenURL(ctx context.Context, target, rangeHeader string) (*http.Response, error) {
	if !c.Owns(target) {
		return nil, fmt.Errorf("adresse hors de Dispatcharr refusée")
	}
	for attempt := 0; attempt < 2; attempt++ {
		tok, err := c.token(ctx, attempt > 0)
		if err != nil {
			return nil, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("User-Agent", streamAgent(target))
		if rangeHeader != "" {
			req.Header.Set("Range", rangeHeader)
		}
		resp, err := streamClient.Do(req)
		if err != nil {
			return nil, err
		}
		switch {
		case resp.StatusCode == http.StatusUnauthorized && attempt == 0:
			resp.Body.Close()
			continue
		case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable:
			resp.Body.Close()
			return nil, ErrBusy
		case resp.StatusCode >= 300:
			resp.Body.Close()
			return nil, fmt.Errorf("lecture Dispatcharr : HTTP %d", resp.StatusCode)
		}
		return resp, nil
	}
	return nil, errUnauthorized
}

// streamAgent identifie le client auprès de Dispatcharr. Dispatcharr reprend une session récemment fermée pour le même
// film, le même client et le même User-Agent, sans regarder la source demandée : un User-Agent propre à chaque source
// évite qu'un changement de version (4K → HD) resserve l'ancien fichier.
func streamAgent(target string) string {
	ua := "Bingarr"
	if u, err := url.Parse(target); err == nil {
		if id := u.Query().Get("stream_id"); id != "" {
			ua += " (source " + id + ")"
		}
	}
	return ua
}
