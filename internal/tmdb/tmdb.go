package tmdb

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"kinoria/internal/store"
)

const (
	apiBase = "https://api.themoviedb.org/3"
	imgBase = "https://image.tmdb.org/t/p/"
	workers = 8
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
	OriginalLang string  `json:"original_language"`
	VoteAverage  float64 `json:"vote_average"`
	VoteCount    int     `json:"vote_count"`
	Popularity   float64 `json:"popularity"`
	Runtime      int     `json:"runtime"` // minutes (films)
	Adult        bool    `json:"adult"`
	// Classifications d'âge (profils enfants) : films (release_dates), séries (content_ratings).
	ReleaseDates   releaseDates   `json:"release_dates"`
	ContentRatings contentRatings `json:"content_ratings"`
	PosterPath     string         `json:"poster_path"`
	BackdropPath   string         `json:"backdrop_path"`
	Genres         []struct {
		Name string `json:"name"`
	} `json:"genres"`
	CreatedBy []struct {
		ID   int64  `json:"id"`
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
			ID   int64  `json:"id"`
			Name string `json:"name"`
		} `json:"cast"`
		Crew []struct {
			ID   int64  `json:"id"`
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
func (d *details) people() (cast, directors []store.Person) {
	for i, c := range d.Credits.Cast {
		if i == 10 {
			break
		}
		cast = append(cast, store.Person{ID: c.ID, Name: c.Name})
	}
	for _, c := range d.Credits.Crew {
		if c.Job == "Director" {
			directors = append(directors, store.Person{ID: c.ID, Name: c.Name})
		}
	}
	for _, c := range d.CreatedBy {
		directors = append(directors, store.Person{ID: c.ID, Name: c.Name})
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
		"append_to_response":     {"images,credits,videos," + map[bool]string{true: "content_ratings", false: "release_dates"}[kind == "series"]},
		"include_image_language": {lang + ",en,null"},
		"include_video_language": {lang + ",en"},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiBase+path+url.PathEscape(id), nil)
	if err != nil {
		return nil, err
	}
	c.authorize(req, q)

	for attempt := 0; ; attempt++ {
		resp, err := c.do(req)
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
		if d.Overview == "" && !strings.HasPrefix(c.lang, "en") {
			// Pas de résumé dans la langue choisie (fréquent pour les sorties récentes) : l'anglais plutôt que rien.
			d.Overview = c.overview(ctx, path, id, "en-US")
		}
		names := make([]string, 0, len(d.Genres))
		for _, g := range d.Genres {
			names = append(names, strings.ReplaceAll(g.Name, ",", " "))
		}
		cast, dirs := d.people()
		e := &store.Enrichment{
			Description: d.Overview, Genres: strings.Join(names, ","), Rating: d.VoteAverage,
			Cast: personNames(cast), Directors: personNames(dirs), People: append(cast, dirs...), Trailer: d.pickTrailer(), Popularity: d.Popularity, Votes: d.VoteCount,
			Lang: d.OriginalLang, Runtime: d.Runtime, CertAge: d.ReleaseDates.age(),
		}
		if kind == "series" {
			e.CertAge = d.ContentRatings.age()
		}
		if d.Adult {
			e.CertAge = 18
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

// overview lit seulement le résumé d'un titre dans une autre langue ("" en cas d'échec).
func (c *Client) overview(ctx context.Context, path, id, lang string) string {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiBase+path+url.PathEscape(id), nil)
	if err != nil {
		return ""
	}
	c.authorize(req, url.Values{"language": {lang}})
	resp, err := c.do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ""
	}
	var d struct {
		Overview string `json:"overview"`
	}
	if json.NewDecoder(resp.Body).Decode(&d) != nil {
		return ""
	}
	return d.Overview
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
					if e != nil {
						c.latinize(ctx, st, e) // noms en caractères latins (ticket #23)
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

const trendingPages = 5

// trending renvoie les ids TMDb de la tendance de la semaine (environ 100 titres), dans l'ordre.
func (c *Client) trending(ctx context.Context, kind string) ([]string, error) {
	media := "movie"
	if kind == "series" {
		media = "tv"
	}
	var ids []string
	for page := 1; page <= trendingPages; page++ {
		q := url.Values{"language": {c.lang}, "page": {strconv.Itoa(page)}}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiBase+"/trending/"+media+"/week", nil)
		if err != nil {
			return nil, err
		}
		c.authorize(req, q)
		resp, err := c.do(req)
		if err != nil {
			return nil, err
		}
		var body struct {
			Results []struct {
				ID int64 `json:"id"`
			} `json:"results"`
		}
		if resp.StatusCode >= 300 {
			resp.Body.Close()
			return nil, fmt.Errorf("tmdb trending %s: HTTP %d", media, resp.StatusCode)
		}
		err = json.NewDecoder(resp.Body).Decode(&body)
		resp.Body.Close()
		if err != nil {
			return nil, err
		}
		for _, r := range body.Results {
			ids = append(ids, strconv.FormatInt(r.ID, 10))
		}
	}
	return ids, nil
}

// RefreshTrending met à jour la tendance des films et des séries.
func (c *Client) RefreshTrending(ctx context.Context, st *store.Store) error {
	for _, kind := range []string{"movie", "series"} {
		ids, err := c.trending(ctx, kind)
		if err == nil {
			err = st.SetTrending(ctx, kind, ids)
		}
		if err != nil {
			return fmt.Errorf("tendance %s : %w", kind, err)
		}
		slog.Info("tmdb: tendance mise à jour", "type", kind, "titres", len(ids))
	}
	return nil
}

// Test vérifie la clé auprès de TMDb.
func (c *Client) Test(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiBase+"/configuration", nil)
	if err != nil {
		return err
	}
	c.authorize(req, url.Values{})
	resp, err := c.do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		return errors.New("clé TMDb refusée")
	case resp.StatusCode >= 300:
		return fmt.Errorf("TMDb : HTTP %d", resp.StatusCode)
	}
	return nil
}

// authorize ajoute la clé : v3 (32 caractères) en paramètre, jeton v4 (JWT) en Bearer.
func (c *Client) authorize(req *http.Request, q url.Values) {
	if strings.Count(c.key, ".") == 2 {
		req.Header.Set("Authorization", "Bearer "+c.key)
	} else {
		q.Set("api_key", c.key)
	}
	req.URL.RawQuery = q.Encode()
	req.Header.Set("Accept", "application/json")
}

// do envoie la requête ; une erreur réseau ne garde que l'hôte, pas l'adresse complète (la clé v3 est dans la
// requête : api_key=…), pour qu'elle n'aille ni dans les journaux ni à l'interface.
func (c *Client) do(req *http.Request) (*http.Response, error) {
	resp, err := c.http.Do(req)
	var ue *url.Error
	if errors.As(err, &ue) {
		return nil, fmt.Errorf("tmdb %s %s : %w", ue.Op, req.URL.Host, ue.Err)
	}
	return resp, err
}
