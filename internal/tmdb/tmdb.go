package tmdb

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"bingarr/internal/store"
)

const (
	apiBase = "https://api.themoviedb.org/3"
	imgBase = "https://image.tmdb.org/t/p/"
	workers = 6
)

var ErrNotFound = errors.New("not found")

type Client struct {
	key  string
	lang string
	http *http.Client
}

func New(key, lang string) *Client {
	return &Client{key: key, lang: lang, http: &http.Client{Timeout: 20 * time.Second}}
}

type details struct {
	Overview     string  `json:"overview"`
	VoteAverage  float64 `json:"vote_average"`
	PosterPath   string  `json:"poster_path"`
	BackdropPath string  `json:"backdrop_path"`
	Genres       []struct {
		Name string `json:"name"`
	} `json:"genres"`
}

func (c *Client) get(ctx context.Context, kind, id string) (*store.Enrichment, error) {
	path := "/movie/"
	if kind == "series" {
		path = "/tv/"
	}
	q := url.Values{"language": {c.lang}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiBase+path+url.PathEscape(id)+"?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	// Clé v3 (32 caractères) en paramètre, jeton v4 (JWT) en Bearer.
	if strings.Count(c.key, ".") == 2 {
		req.Header.Set("Authorization", "Bearer "+c.key)
	} else {
		q.Set("api_key", c.key)
		req.URL.RawQuery = q.Encode()
	}
	req.Header.Set("Accept", "application/json")

	for attempt := 0; ; attempt++ {
		resp, err := c.http.Do(req)
		if err != nil {
			return nil, err
		}
		switch {
		case resp.StatusCode == http.StatusNotFound:
			resp.Body.Close()
			return nil, ErrNotFound
		case resp.StatusCode == http.StatusTooManyRequests && attempt < 5:
			resp.Body.Close()
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(time.Duration(attempt+1) * 2 * time.Second):
			}
			continue
		case resp.StatusCode >= 300:
			resp.Body.Close()
			return nil, fmt.Errorf("tmdb %s%s: HTTP %d", path, id, resp.StatusCode)
		}
		var d details
		err = json.NewDecoder(resp.Body).Decode(&d)
		resp.Body.Close()
		if err != nil {
			return nil, err
		}
		names := make([]string, 0, len(d.Genres))
		for _, g := range d.Genres {
			names = append(names, strings.ReplaceAll(g.Name, ",", " "))
		}
		e := &store.Enrichment{Description: d.Overview, Genres: strings.Join(names, ","), Rating: d.VoteAverage}
		if d.PosterPath != "" {
			e.Poster = imgBase + "w500" + d.PosterPath
		}
		if d.BackdropPath != "" {
			e.Backdrop = imgBase + "w1280" + d.BackdropPath
		}
		return e, nil
	}
}

// Enrich complète par lots les titres jamais enrichis. Les erreurs réseau laissent le titre en attente.
func (c *Client) Enrich(ctx context.Context, st *store.Store) {
	start := time.Now()
	done, failed := 0, 0
	for ctx.Err() == nil {
		batch, err := st.PendingEnrich(ctx, 500)
		if err != nil {
			slog.Error("tmdb: lecture des titres à enrichir", "err", err)
			return
		}
		if len(batch) == 0 {
			break
		}
		jobs := make(chan store.EnrichTarget)
		var mu sync.Mutex
		var wg sync.WaitGroup
		batchFailed := 0
		for range workers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for t := range jobs {
					e, err := c.get(ctx, t.Kind, t.TMDBID)
					if err != nil && !errors.Is(err, ErrNotFound) {
						mu.Lock()
						batchFailed++
						mu.Unlock()
						continue
					}
					if err := st.SetEnriched(ctx, t.ID, e); err != nil {
						slog.Error("tmdb: écriture", "id", t.ID, "err", err)
					}
				}
			}()
		}
		for _, t := range batch {
			jobs <- t
		}
		close(jobs)
		wg.Wait()
		done += len(batch) - batchFailed
		failed += batchFailed
		slog.Info("tmdb: enrichissement en cours", "faits", done, "échecs", failed)
		if batchFailed == len(batch) {
			slog.Warn("tmdb: lot entièrement en échec, arrêt (clé invalide ou TMDb injoignable ?)")
			break
		}
	}
	slog.Info("tmdb: enrichissement terminé", "faits", done, "échecs", failed, "durée", time.Since(start).Round(time.Second))
}
