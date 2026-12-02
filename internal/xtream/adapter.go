package xtream

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"kinoria/internal/source"
)

// Le client Xtream est une source.Source. Chaque entrée du catalogue est une publication (stream_id ou series_id) :
// Kinoria regroupe lui-même les publications d'un même titre (Grouped renvoie faux).
var _ source.Source = (*Client)(nil)

func (c *Client) Kind() string { return "xtream" }

// batchSize : taille des lots transmis à la synchro (la liste complète arrive en une seule réponse).
const batchSize = 1000

// Each lit tout le catalogue d'un type en un appel (comme Jellyfin.Xtream), plus la liste des
// catégories pour en connaître les noms.
func (c *Client) Each(ctx context.Context, kind string, fn func([]source.Item, int) error) error {
	var items []source.Item
	if kind == "series" {
		cats, err := c.SeriesCategories(ctx)
		if err != nil {
			return err
		}
		names := categoryNames(cats)
		list, err := c.SeriesList(ctx, "")
		if err != nil {
			return err
		}
		items = make([]source.Item, 0, len(list))
		for _, s := range list {
			items = append(items, source.Item{
				Key: s.SeriesID, Name: s.Name, Year: s.Year, Description: s.Plot, Genres: s.Genre, Rating: rating(s.Rating),
				Poster: s.Cover, TMDBID: s.TMDBID, IMDBID: s.IMDBID, Category: categoryName(names, s.CategoryID), Modified: s.LastModified,
			})
		}
	} else {
		cats, err := c.VODCategories(ctx)
		if err != nil {
			return err
		}
		names := categoryNames(cats)
		list, err := c.Movies(ctx, "")
		if err != nil {
			return err
		}
		items = make([]source.Item, 0, len(list))
		for _, m := range list {
			items = append(items, source.Item{
				Key: m.StreamID, Name: m.Name, Year: m.Year, Description: m.Plot, Genres: m.Genre, Rating: rating(m.Rating),
				Poster: m.Icon, TMDBID: m.TMDBID, IMDBID: m.IMDBID, Category: categoryName(names, m.CategoryID), Container: m.Container,
				Added: m.Added,
			})
		}
	}
	if len(items) == 0 {
		return fn(nil, 0)
	}
	for i := 0; i < len(items); i += batchSize {
		if err := fn(items[i:min(i+batchSize, len(items))], len(items)); err != nil {
			return err
		}
	}
	return nil
}

// NoCategory nomme les publications que le fournisseur ne range dans aucune catégorie connue : elles restent ainsi
// visibles et excluables dans l'administration.
const NoCategory = "Sans catégorie"

func categoryName(names map[string]string, id string) string {
	if n := names[id]; n != "" {
		return n
	}
	return NoCategory
}

// rating ramène une note du fournisseur sur 10 (certains l'envoient sur 100).
func rating(v float64) float64 {
	for v > 10 {
		v /= 10
	}
	return v
}

func categoryNames(cats []Category) map[string]string {
	m := make(map[string]string, len(cats))
	for _, c := range cats {
		m[c.ID] = c.Name
	}
	return m
}

// Versions : sans objet, les versions sont les publications regroupées par Kinoria (table streams).
func (c *Client) Versions(context.Context, int64) ([]source.Version, error) { return nil, nil }

// Tech lit la fiche d'une publication (movieKey = stream_id ; versionID ignoré). Appel au fournisseur.
func (c *Client) Tech(ctx context.Context, movieKey, _ int64) (source.Tech, error) {
	in, err := c.MovieInfo(ctx, movieKey)
	if err != nil {
		return source.Tech{}, err
	}
	return in.Tech, nil
}

// Episodes lit les épisodes d'une publication de série (seriesKey = series_id). Appel au fournisseur.
func (c *Client) Episodes(ctx context.Context, seriesKey int64) ([]source.Episode, error) {
	info, err := c.SeriesInfo(ctx, seriesKey)
	if err != nil {
		return nil, err
	}
	out := make([]source.Episode, 0, len(info.Episodes))
	for _, e := range info.Episodes {
		ep := source.Episode{
			ID: e.ID, UUID: strconv.FormatInt(e.ID, 10), Season: e.Season, Number: e.Number, Name: e.Title, Plot: e.Plot,
			Duration: e.Duration, Image: e.Image, AirDate: e.AirDate, Rating: e.Rating, Container: e.Container,
		}
		if tc := e.Tech.Clean(); tc.VideoCodec != "" || tc.AudioCodec != "" {
			ep.Tech = &tc
		}
		out = append(out, ep)
	}
	return out, nil
}

// Stream lit un film ou un épisode (ref.ID = stream_id ou id d'épisode, ref.Container = extension). Après une
// redirection vers un serveur de diffusion, les sauts suivants vont directement à l'adresse finale.
func (c *Client) Stream(ref source.Ref) source.Stream {
	return &stream{c: c, ref: ref}
}

type stream struct {
	c   *Client
	ref source.Ref

	mu    sync.Mutex
	final string
}

func (s *stream) Open(ctx context.Context, rng string) (*http.Response, error) {
	id, err := strconv.ParseInt(s.ref.ID, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("identifiant de flux Xtream invalide")
	}
	s.mu.Lock()
	final := s.final
	s.mu.Unlock()
	if final != "" {
		resp, err := s.c.openURL(ctx, final, rng)
		if err == nil || ctx.Err() != nil {
			return resp, err
		}
		// Adresse de diffusion expirée : on repart de l'adresse du compte.
	}
	start := s.c.StreamURL(s.ref.Kind, id, s.ref.Container)
	resp, err := s.c.openURL(ctx, start, rng)
	if err != nil {
		return nil, err
	}
	if u := resp.Request.URL.String(); u != start {
		s.mu.Lock()
		s.final = u
		s.mu.Unlock()
	}
	return resp, nil
}

// imageClient : images servies par le fournisseur lui-même (même hôte que le compte, éventuellement sur le réseau
// local : relais installé à côté de Kinoria).
var imageClient = &http.Client{Timeout: 20 * time.Second}

// publicImageClient : images d'autres sites (logos de chaînes, affiches indiquées par le catalogue). Ces adresses
// viennent du fournisseur : elles ne doivent pas servir à faire sonder par le serveur son propre réseau local. La
// connexion est refusée vers une adresse locale, privée ou réservée, y compris après une redirection ou un nom qui
// s'y résout (contrôle au moment de se connecter, sur l'adresse réelle).
var publicImageClient = &http.Client{
	Timeout: 20 * time.Second,
	Transport: &http.Transport{
		Proxy:                 nil,
		DialContext:           (&net.Dialer{Timeout: 10 * time.Second, Control: publicOnly}).DialContext,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 15 * time.Second,
		MaxIdleConnsPerHost:   2,
	},
}

// errLocalAddress : image d'un autre site que le fournisseur, sur une adresse locale.
var errLocalAddress = errors.New("adresse locale refusée")

func publicOnly(_, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return err
	}
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() ||
		netip.MustParsePrefix("100.64.0.0/10").Contains(ip) { // CGNAT, Tailscale
		return errLocalAddress
	}
	return nil
}

// sameHost indique si l'adresse u est sur l'hôte du compte du fournisseur.
func (c *Client) sameHost(u string) bool {
	a, err1 := url.Parse(u)
	b, err2 := url.Parse(c.base)
	return err1 == nil && err2 == nil && a.Hostname() != "" && strings.EqualFold(a.Hostname(), b.Hostname())
}

// Image relaie une image : celles du fournisseur (vignettes d'épisodes) depuis son hôte, les autres (logos, affiches)
// seulement depuis Internet.
func (c *Client) Image(ctx context.Context, u string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", c.userAgent)
	client := publicImageClient
	if c.sameHost(u) {
		client = imageClient
	}
	resp, err := client.Do(req)
	if errors.Is(err, errLocalAddress) {
		return nil, fmt.Errorf("image : %w", errLocalAddress)
	}
	if err != nil {
		return nil, fmt.Errorf("image : %s", c.redact(err.Error()))
	}
	if resp.StatusCode >= 300 {
		resp.Body.Close()
		return nil, fmt.Errorf("image : HTTP %d", resp.StatusCode)
	}
	return resp, nil
}
