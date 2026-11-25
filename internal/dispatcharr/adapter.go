package dispatcharr

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"bingarr/internal/source"
)

// Le client Dispatcharr est une source.Source : catalogue par l'API REST (/api/vod/…), lecture par le proxy VOD.
var _ source.Source = (*Client)(nil)

func (c *Client) Kind() string { return "dispatcharr" }

// Grouped : Dispatcharr livre un film par titre ; ses publications se lisent avec Versions.
func (c *Client) Grouped() bool { return true }

// Each parcourt /api/vod/movies/ ou /api/vod/series/ (lecture de la base de Dispatcharr, sans appel au fournisseur).
func (c *Client) Each(ctx context.Context, kind string, fn func([]source.Item, int) error) error {
	path := "/api/vod/movies/"
	if kind == "series" {
		path = "/api/vod/series/"
	}
	return c.EachPage(ctx, path, func(raw []map[string]any, total int) error {
		items := make([]source.Item, 0, len(raw))
		for _, m := range raw {
			items = append(items, toItem(m))
		}
		return fn(items, total)
	})
}

func toItem(m map[string]any) source.Item {
	return source.Item{
		Key:         int64(numValue(m["id"])),
		UUID:        strText(m["uuid"]),
		Name:        strText(m["name"]),
		Year:        int(numValue(m["year"])),
		Description: strings.TrimSpace(firstText(m, "description", "plot")),
		Genres:      strText(m["genre"]),
		Rating:      numValue(m["rating"]),
		Poster:      logoURL(m["logo"]),
		TMDBID:      strText(m["tmdb_id"]),
		Duration:    int(numValue(m["duration_secs"])),
	}
}

func logoURL(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case map[string]any:
		return firstText(x, "url", "cache_url")
	}
	return ""
}

func (c *Client) Versions(ctx context.Context, movieKey int64) ([]source.Version, error) {
	return c.MovieProviders(ctx, movieKey)
}

func (c *Client) Tech(ctx context.Context, movieKey, versionID int64) (source.Tech, error) {
	if versionID != 0 {
		return c.SourceTech(ctx, movieKey, versionID)
	}
	return c.MovieTech(ctx, movieKey)
}

func (c *Client) Episodes(ctx context.Context, seriesKey int64) ([]source.Episode, error) {
	return c.SeriesEpisodes(ctx, seriesKey)
}

// Stream renvoie un flux qui retient la session Dispatcharr obtenue à la première ouverture : les requêtes suivantes
// (sauts) la rejoignent au lieu de réserver une deuxième connexion chez le fournisseur.
func (c *Client) Stream(ref source.Ref) source.Stream {
	return &stream{c: c, ref: ref}
}

type stream struct {
	c   *Client
	ref source.Ref

	mu      sync.Mutex
	session string
}

func (s *stream) Open(ctx context.Context, rng string) (*http.Response, error) {
	s.mu.Lock()
	session := s.session
	s.mu.Unlock()
	if session != "" {
		resp, err := s.c.OpenURL(ctx, session, rng)
		if err == nil || ctx.Err() != nil || errors.Is(err, source.ErrBusy) {
			return resp, err
		}
		// Session expirée : nouvelle ouverture ci-dessous.
	}
	resp, err := s.c.Open(ctx, s.ref, rng)
	if err != nil {
		return nil, err
	}
	if u := resp.Request.URL.String(); s.c.Owns(u) && u != s.c.TargetURL(s.ref) {
		s.mu.Lock()
		s.session = u
		s.mu.Unlock()
	}
	return resp, nil
}

var imageClient = &http.Client{Timeout: 20 * time.Second}

// Image relaie une image : adresse de Dispatcharr (avec le jeton) ou adresse d'origine.
func (c *Client) Image(ctx context.Context, u string) (*http.Response, error) {
	if c.Owns(u) {
		return c.OpenURL(ctx, u, "")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	resp, err := imageClient.Do(req)
	if err == nil && resp.StatusCode >= 300 {
		resp.Body.Close()
		return nil, fmt.Errorf("image : HTTP %d", resp.StatusCode)
	}
	return resp, err
}
