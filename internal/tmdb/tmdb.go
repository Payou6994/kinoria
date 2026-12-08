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
	Runtime      int     `json:"runtime"` // minutes (movies)
	Adult        bool    `json:"adult"`
	// Age ratings (kids profiles): movies (release_dates), series (content_ratings).
	ReleaseDates   releaseDates   `json:"release_dates"`
	ContentRatings contentRatings `json:"content_ratings"`
	PosterPath     string         `json:"poster_path"`
	BackdropPath   string         `json:"backdrop_path"`
	// Collection (saga) of a movie, ticket #235.
	BelongsToCollection *struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	} `json:"belongs_to_collection"`
	Genres []struct {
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

// pickLogo prefers a French logo, then English, then one without text.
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

// pickTrailer prefers an official YouTube trailer in French, then in English.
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
			// No overview in the chosen language (common for recent releases): English rather than nothing.
			d.Overview = c.overview(ctx, path, id, "en-US")
		}
		names := make([]string, 0, len(d.Genres))
		for _, g := range d.Genres {
			names = append(names, strings.ReplaceAll(g.Name, ",", " "))
		}
		cast, dirs := d.people()
		e := &store.Enrichment{
			Description: d.Overview, Genres: store.CanonGenres(strings.Join(names, ",")), Rating: d.VoteAverage,
			Cast: personNames(cast), Directors: personNames(dirs), People: append(cast, dirs...), Trailer: d.pickTrailer(), Popularity: d.Popularity, Votes: d.VoteCount,
			Lang: d.OriginalLang, Runtime: d.Runtime, CertAge: d.ReleaseDates.age(),
		}
		if kind == "series" {
			e.CertAge = d.ContentRatings.age()
		}
		if d.Adult {
			e.CertAge = 18
		}
		if c := d.BelongsToCollection; c != nil && kind == "movie" {
			e.CollectionID, e.Collection = c.ID, SagaName(c.Name)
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

// overview reads only a title's overview in another language ("" on failure).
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

// Enrich completes never-enriched titles in batches. Network errors leave the title pending.
func (c *Client) Enrich(ctx context.Context, st *store.Store) {
	start := time.Now()
	done, failed := 0, 0
	for ctx.Err() == nil {
		batch, err := st.PendingEnrich(ctx, 500)
		if err != nil {
			slog.Error("tmdb: reading titles to enrich", "err", err)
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
						c.latinize(ctx, st, e) // names in Latin script (ticket #23)
					}
					if err := st.SetEnriched(ctx, t.ID, e); err != nil {
						slog.Error("tmdb: write", "id", t.ID, "err", err)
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
		slog.Info("tmdb: enrichment in progress", "done", done, "failed", failed)
		if batchFailed == len(batch) {
			slog.Warn("tmdb: whole batch failed, stopping (invalid key or TMDb unreachable?)")
			break
		}
	}
	slog.Info("tmdb: enrichment finished", "done", done, "failed", failed, "duration", time.Since(start).Round(time.Second))
}

const trendingPages = 5

// trending returns the TMDb ids of the week's trending titles (about 100 titles), in order.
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

// RefreshTrending updates the trending movies and series.
func (c *Client) RefreshTrending(ctx context.Context, st *store.Store) error {
	for _, kind := range []string{"movie", "series"} {
		ids, err := c.trending(ctx, kind)
		if err == nil {
			err = st.SetTrending(ctx, kind, ids)
		}
		if err != nil {
			return fmt.Errorf("tendance %s : %w", kind, err)
		}
		slog.Info("tmdb: trending updated", "type", kind, "titles", len(ids))
	}
	return nil
}

// Test checks the key with TMDb.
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

// authorize adds the key: v3 (32 characters) as a parameter, v4 token (JWT) as Bearer.
func (c *Client) authorize(req *http.Request, q url.Values) {
	if strings.Count(c.key, ".") == 2 {
		req.Header.Set("Authorization", "Bearer "+c.key)
	} else {
		q.Set("api_key", c.key)
	}
	req.URL.RawQuery = q.Encode()
	req.Header.Set("Accept", "application/json")
}

// do sends the request; a network error keeps only the host, not the full address (the v3 key is in the
// request: api_key=…), so that it reaches neither the logs nor the interface.
func (c *Client) do(req *http.Request) (*http.Response, error) {
	resp, err := c.http.Do(req)
	var ue *url.Error
	if errors.As(err, &ue) {
		return nil, fmt.Errorf("tmdb %s %s : %w", ue.Op, req.URL.Host, ue.Err)
	}
	return resp, err
}
