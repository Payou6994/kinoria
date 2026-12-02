package app

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"kinoria/internal/source"
	"kinoria/internal/store"
)

// router se présente comme une seule source au reste de Kinoria et aiguille chaque demande vers la source d'où vient
// le flux, d'après sa clé (store.EncodeKey) : fiches, épisodes, lectures. Les identifiants d'épisodes rendus portent
// eux aussi leur source, pour que leur lecture et leur position retrouvent le bon fournisseur. Pour la source n° 1,
// clés et identifiants sont ceux du fournisseur, inchangés.
type router struct{ a *App }

var errNoSource = errors.New("source de ce flux absente ou hors service")

func (r router) Kind() string {
	if s := r.a.SourceByID(1); s != nil {
		return s.Kind()
	}
	return "multi"
}

// Each n'est pas aiguillé : la synchro parcourt les sources une à une (App.Sources).
func (r router) Each(context.Context, string, func([]source.Item, int) error) error {
	return errors.New("parcours du catalogue : par source")
}

func (r router) Versions(ctx context.Context, movieKey int64) ([]source.Version, error) {
	src, k := r.a.SourceFor(movieKey)
	if src == nil {
		return nil, errNoSource
	}
	return src.Versions(ctx, k)
}

func (r router) Tech(ctx context.Context, movieKey, versionID int64) (source.Tech, error) {
	src, k := r.a.SourceFor(movieKey)
	if src == nil {
		return source.Tech{}, errNoSource
	}
	_, v := store.DecodeKey(versionID)
	return src.Tech(ctx, k, v)
}

func (r router) Episodes(ctx context.Context, seriesKey int64) ([]source.Episode, error) {
	sid, k := store.DecodeKey(seriesKey)
	src := r.a.SourceByID(sid)
	if src == nil {
		return nil, errNoSource
	}
	eps, err := src.Episodes(ctx, k)
	for i := range eps {
		eps[i].ID = store.EncodeKey(sid, eps[i].ID)
		// L'UUID sert à ouvrir l'épisode (Ref.ID) : marqué de la même source quand c'est l'identifiant numérique.
		if n, err := strconv.ParseInt(eps[i].UUID, 10, 64); err == nil {
			eps[i].UUID = strconv.FormatInt(store.EncodeKey(sid, n), 10)
		}
	}
	return eps, err
}

func (r router) Stream(ref source.Ref) source.Stream {
	n, err := strconv.ParseInt(ref.ID, 10, 64)
	if err != nil {
		if src := r.a.SourceByID(1); src != nil {
			return src.Stream(ref)
		}
		return failedStream{errNoSource}
	}
	sid, k := store.DecodeKey(n)
	src := r.a.SourceByID(sid)
	if src == nil {
		return failedStream{errNoSource}
	}
	ref.ID = strconv.FormatInt(k, 10)
	if v, err := strconv.ParseInt(ref.Version, 10, 64); err == nil {
		_, vk := store.DecodeKey(v)
		ref.Version = strconv.FormatInt(vk, 10)
	}
	return src.Stream(ref)
}

// Image : une image vient du serveur d'une source ; celle dont l'hôte correspond la relaie, sinon la première.
func (r router) Image(ctx context.Context, u string) (*http.Response, error) {
	host := ""
	if p, err := url.Parse(u); err == nil {
		host = p.Hostname()
	}
	var first source.Source
	for _, e := range r.a.Sources() {
		if first == nil {
			first = e.Src
		}
		if host != "" && strings.EqualFold(sourceHost(r.a, e.ID), host) {
			return e.Src.Image(ctx, u)
		}
	}
	if first == nil {
		return nil, errNoSource
	}
	return first.Image(ctx, u)
}

// sourceHost : hôte du serveur d'une source ("" si inconnu).
func sourceHost(a *App, sid int64) string {
	raw := ""
	if sid == 1 {
		raw = a.Settings().XtreamURL
	} else {
		for _, x := range a.ExtraSources() {
			if x.ID == sid {
				raw = x.URL
			}
		}
	}
	if p, err := url.Parse(raw); err == nil {
		return p.Hostname()
	}
	return ""
}

// failedStream : flux d'une source absente.
type failedStream struct{ err error }

func (f failedStream) Open(context.Context, string) (*http.Response, error) { return nil, f.err }

// Channels : le router se déclare « TV en direct » quand une source l'est ; la liste est lue par source (synchro).
func (r router) Channels(context.Context) ([]source.Channel, error) {
	return nil, errors.New("chaînes : par source")
}
