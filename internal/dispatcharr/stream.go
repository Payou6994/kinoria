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
type Provider struct {
	StreamID  string `json:"stream_id"`
	Extension string `json:"container_extension"`
}

// MovieProviders renvoie les sources connues d'un film (id Dispatcharr).
func (c *Client) MovieProviders(ctx context.Context, movieID int64) ([]Provider, error) {
	var raw []map[string]any
	if err := c.getJSON(ctx, fmt.Sprintf("/api/vod/movies/%d/providers/", movieID), &raw); err != nil {
		return nil, err
	}
	out := make([]Provider, 0, len(raw))
	for _, m := range raw {
		p := Provider{StreamID: fmt.Sprint(m["stream_id"]), Extension: strings.ToLower(strings.TrimSpace(fmt.Sprint(m["container_extension"])))}
		if p.Extension == "<nil>" || p.Extension == "" {
			p.Extension = "mp4"
		}
		out = append(out, p)
	}
	return out, nil
}

// StreamURL renvoie l'adresse du proxy VOD de Dispatcharr pour un film ou un épisode.
func (c *Client) StreamURL(kind, uuid string) string {
	return c.base + "/proxy/vod/" + kind + "/" + url.PathEscape(uuid)
}

// Token renvoie un jeton d'accès valide (pour ffmpeg, qui ouvre lui-même le flux).
func (c *Client) Token(ctx context.Context) (string, error) {
	return c.token(ctx, false)
}

// Open ouvre le flux d'un film ou d'un épisode via le proxy de Dispatcharr, en relayant l'en-tête Range.
// La redirection vers la session Dispatcharr est suivie ; l'appelant ferme le corps de la réponse.
func (c *Client) Open(ctx context.Context, kind, uuid, rangeHeader string) (*http.Response, error) {
	return c.OpenURL(ctx, c.StreamURL(kind, uuid), rangeHeader)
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
