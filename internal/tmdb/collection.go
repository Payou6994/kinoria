package tmdb

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// sagaSuffix: what TMDb adds to a collection's name (« Scary Movie - Saga », « Alien Collection »).
var sagaSuffix = regexp.MustCompile(`(?i)\s*[-–:]?\s*\b(saga|collection)\s*$`)

// SagaName returns a collection's name without TMDb's « - Saga » / « Collection » suffix.
func SagaName(name string) string {
	if n := strings.TrimSpace(sagaSuffix.ReplaceAllString(name, "")); n != "" {
		return n
	}
	return strings.TrimSpace(name)
}

// Collection is a TMDb collection (saga): name, overview and images, for its page (ticket #235). The films come from
// the catalogue, not from TMDb: only those Kinoria can play are shown.
type Collection struct {
	Name     string `json:"name"`
	Overview string `json:"overview"`
	Poster   string `json:"poster,omitempty"`
	Backdrop string `json:"backdrop,omitempty"`
}

// Collection reads a collection in the interface language, with the English overview when it has none.
func (c *Client) Collection(ctx context.Context, id int64) (Collection, error) {
	read := func(lang string) (Collection, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiBase+"/collection/"+strconv.FormatInt(id, 10), nil)
		if err != nil {
			return Collection{}, err
		}
		c.authorize(req, url.Values{"language": {lang}})
		resp, err := c.do(req)
		if err != nil {
			return Collection{}, err
		}
		defer resp.Body.Close()
		if resp.StatusCode == http.StatusNotFound {
			return Collection{}, ErrNotFound
		}
		if resp.StatusCode >= 300 {
			return Collection{}, fmt.Errorf("tmdb collection %d: HTTP %d", id, resp.StatusCode)
		}
		var d struct {
			Name         string `json:"name"`
			Overview     string `json:"overview"`
			PosterPath   string `json:"poster_path"`
			BackdropPath string `json:"backdrop_path"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&d); err != nil {
			return Collection{}, err
		}
		out := Collection{Name: SagaName(d.Name), Overview: d.Overview}
		if d.PosterPath != "" {
			out.Poster = imgBase + "w500" + d.PosterPath
		}
		if d.BackdropPath != "" {
			out.Backdrop = imgBase + "w1280" + d.BackdropPath
		}
		return out, nil
	}
	col, err := read(c.lang)
	if err == nil && col.Overview == "" && !strings.HasPrefix(c.lang, "en") {
		if en, err := read("en-US"); err == nil {
			col.Overview = en.Overview
		}
	}
	return col, err
}
