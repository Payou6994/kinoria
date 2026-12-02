package tmdb

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"kinoria/internal/store"
)

// Classification d'âge (profils enfants, ticket #22) : celle de la France, sinon celle des États-Unis convertie en
// âge minimal ; -1 si TMDb n'en donne aucune.

type releaseDates struct {
	Results []struct {
		Country string `json:"iso_3166_1"`
		Dates   []struct {
			Cert string `json:"certification"`
		} `json:"release_dates"`
	} `json:"results"`
}

type contentRatings struct {
	Results []struct {
		Country string `json:"iso_3166_1"`
		Rating  string `json:"rating"`
	} `json:"results"`
}

// usAges : classifications américaines (cinéma, puis télévision) en âge minimal.
var usAges = map[string]int{
	"G": 0, "PG": 10, "PG-13": 13, "R": 17, "NC-17": 18,
	"TV-Y": 0, "TV-Y7": 7, "TV-G": 0, "TV-PG": 10, "TV-14": 14, "TV-MA": 17,
}

// frAge lit une classification française (« U », « TP », « 10 », « -12 », « 16 », « 18 »…).
func frAge(c string) (int, bool) {
	c = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(c), "-"))
	switch strings.ToUpper(c) {
	case "":
		return 0, false
	case "U", "TP", "TOUS PUBLICS", "0", "ALL":
		return 0, true
	}
	if n, err := strconv.Atoi(strings.TrimSuffix(c, "+")); err == nil && n >= 0 && n <= 18 {
		return n, true
	}
	return 0, false
}

// certAge choisit l'âge minimal parmi les classifications par pays (France d'abord, États-Unis ensuite).
func certAge(byCountry map[string][]string) int {
	for _, c := range byCountry["FR"] {
		if n, ok := frAge(c); ok {
			return n
		}
	}
	for _, c := range byCountry["US"] {
		if n, ok := usAges[strings.ToUpper(strings.TrimSpace(c))]; ok {
			return n
		}
	}
	return -1
}

func (r releaseDates) age() int {
	m := map[string][]string{}
	for _, res := range r.Results {
		for _, d := range res.Dates {
			m[res.Country] = append(m[res.Country], d.Cert)
		}
	}
	return certAge(m)
}

func (r contentRatings) age() int {
	m := map[string][]string{}
	for _, res := range r.Results {
		m[res.Country] = append(m[res.Country], res.Rating)
	}
	return certAge(m)
}

// Cert lit seulement la classification d'un titre (rattrapage des fiches déjà enrichies).
func (c *Client) Cert(ctx context.Context, kind, id string) (int, error) {
	path := "/movie/" + url.PathEscape(id) + "/release_dates"
	if kind == "series" {
		path = "/tv/" + url.PathEscape(id) + "/content_ratings"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiBase+path, nil)
	if err != nil {
		return -1, err
	}
	c.authorize(req, url.Values{})
	resp, err := c.do(req)
	if err != nil {
		return -1, err
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return -1, nil
	case resp.StatusCode >= 300:
		return -1, fmt.Errorf("tmdb classification %s : HTTP %d", id, resp.StatusCode)
	}
	if kind == "series" {
		var r contentRatings
		if err := json.NewDecoder(resp.Body).Decode(&r); err != nil {
			return -1, err
		}
		return r.age(), nil
	}
	var r releaseDates
	if err := json.NewDecoder(resp.Body).Decode(&r); err != nil {
		return -1, err
	}
	return r.age(), nil
}

// RefreshCerts lit la classification des titres enrichis qui n'en ont pas encore (une fois par titre TMDb), au
// rythme permis par TMDb, jusqu'à épuisement ou arrêt du serveur.
func (c *Client) RefreshCerts(ctx context.Context, st *store.Store) {
	start, done := time.Now(), 0
	for ctx.Err() == nil {
		batch, err := st.CertPending(ctx, 200)
		if err != nil || len(batch) == 0 {
			break
		}
		for _, t := range batch {
			if ctx.Err() != nil {
				return
			}
			age, err := c.Cert(ctx, t.Kind, t.TMDBID)
			if err != nil {
				slog.Warn("tmdb : classification", "titre", t.TMDBID, "err", err)
				age = -1 // essai compté : pas de boucle sur un titre en échec
			}
			if err := st.SetCert(ctx, t.Kind, t.TMDBID, age); err != nil {
				slog.Error("tmdb : enregistrement de la classification", "err", err)
				return
			}
			done++
			time.Sleep(50 * time.Millisecond) // une vingtaine de demandes par seconde au plus
		}
	}
	if done > 0 {
		slog.Info("tmdb : classifications lues", "titres", done, "durée", time.Since(start).Round(time.Second))
	}
}
