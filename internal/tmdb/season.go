package tmdb

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
)

// SeasonEpisode est un épisode tel que TMDb le décrit (titre, résumé, image) : il complète ceux du fournisseur, qui
// n'ont souvent qu'un numéro.
type SeasonEpisode struct {
	Number   int     `json:"episode_number"`
	Name     string  `json:"name"`
	Overview string  `json:"overview"`
	Still    string  `json:"still_path"`
	AirDate  string  `json:"air_date"`
	Rating   float64 `json:"vote_average"`
	Runtime  int     `json:"runtime"`
}

// StillURL renvoie l'adresse de l'image de l'épisode (largeur 300), ou "".
func (e SeasonEpisode) StillURL() string {
	if e.Still == "" {
		return ""
	}
	return imgBase + "w300" + e.Still
}

// Season lit les épisodes d'une saison d'une série TMDb (ErrNotFound si la saison n'existe pas).
func (c *Client) Season(ctx context.Context, tvID string, season int) ([]SeasonEpisode, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiBase+"/tv/"+url.PathEscape(tvID)+"/season/"+strconv.Itoa(season), nil)
	if err != nil {
		return nil, err
	}
	c.authorize(req, url.Values{"language": {c.lang}})
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return nil, ErrNotFound
	case resp.StatusCode >= 300:
		return nil, fmt.Errorf("tmdb saison %s/%d : HTTP %d", tvID, season, resp.StatusCode)
	}
	var d struct {
		Episodes []SeasonEpisode `json:"episodes"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&d); err != nil {
		return nil, err
	}
	return d.Episodes, nil
}
