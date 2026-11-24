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
	Popularity   float64 `json:"popularity"`
	PosterPath   string  `json:"poster_path"`
	BackdropPath string  `json:"backdrop_path"`
	Genres       []struct {
		Name string `json:"name"`
	} `json:"genres"`
	CreatedBy []struct {
		Name string `json:"name"`
	} `json:"created_by"`
	Images struct {
		Logos []struct {
			FilePath string  `json:"file_path"`
			Lang     *string `json:"iso_639_1"`
		} `json:"logos"`
	} `json:"images"`
	Credits struct {
		Cast []struct {
			Name string `json:"name"`
		} `json:"cast"`
		Crew []struct {
			Name string `json:"name"`
			Job  string `json:"job"`
		} `json:"crew"`
	} `json:"credits"`
	Videos struct {
		Results []struct {
			Key      string `json:"key"`
			Site     string `json:"site"`
			Type     string `json:"type"`
			Lang     string `json:"iso_639_1"`
			Official bool   `json:"official"`
		} `json:"results"`
	} `json:"videos"`
}

// pickLogo préfère un logo français, puis anglais, puis sans texte.
func (d *details) pickLogo() string {
	best, bestRank := "", 99
	for _, l := range d.Images.Logos {
		rank := 2
		if l.Lang != nil {
			rank = langRank(*l.Lang, 0, 1, 4)
		}
		if rank < bestRank {
			best, bestRank = l.FilePath, rank
		}
	}
	return best
}

// pickTrailer préfère une bande-annonce YouTube officielle en français, puis en anglais.
func (d *details) pickTrailer() string {
	best, bestRank := "", 99
	for _, v := range d.Videos.Results {
		if v.Site != "YouTube" || (v.Type != "Trailer" && v.Type != "Teaser") {
			continue
		}
		rank := langRank(v.Lang, 0, 2, 4)
		if v.Type == "Teaser" {
			rank++
		}
		if !v.Official {
			rank += 5
		}
		if rank < bestRank {
			best, bestRank = v.Key, rank
		}
	}
	return best
}

func langRank(lang string, fr, en, other int) int {
	switch lang {
	case "fr":
		return fr
	case "en":
		return en
	}
	return other
}
func (d *details) people() (cast, directors []string) {
	for i, c := range d.Credits.Cast {
		if i == 10 {
			break
		}
		cast = append(cast, c.Name)
	}
	for _, c := range d.Credits.Crew {
		if c.Job == "Director" {
			directors = append(directors, c.Name)
		}
	}
	for _, c := range d.CreatedBy {
		directors = append(directors, c.Name)
	}
	if len(directors) > 3 {
		directors = directors[:3]
	}
	return cast, directors
}

func (c *Client) get(ctx context.Context, kind, id string) (*store.Enrichment, error) {
	path := "/movie/"
	if kind == "series" {
		path = "/tv/"
	}
	lang := strings.SplitN(c.lang, "-", 2)[0]
	q := url.Values{
		"language":               {c.lang},
		"append_to_response":     {"images,credits,videos"},
		"include_image_language": {lang + ",en,null"},
		"include_video_language": {lang + ",en"},
	}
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
		cast, dirs := d.people()
		e := &store.Enrichment{
			Description: d.Overview, Genres: strings.Join(names, ","), Rating: d.VoteAverage,
			Cast: cast, Directors: dirs, Trailer: d.pickTrailer(), Popularity: d.Popularity,
		}
		if l := d.pickLogo(); l != "" {
			e.Logo = imgBase + "w500" + l
		}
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
