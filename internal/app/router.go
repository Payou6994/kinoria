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

// router presents itself as a single source to the rest of Kinoria and dispatches each request to the source the
// stream comes from, based on its key (store.EncodeKey): details, episodes, playback. Returned episode IDs carry
// their source too, so that their playback and position find the right provider. For source #1,
// keys and IDs are the provider's, unchanged.
type router struct{ a *App }

var errNoSource = errors.New("source de ce flux absente ou hors service")

func (r router) Kind() string {
	if s := r.a.SourceByID(1); s != nil {
		return s.Kind()
	}
	return "multi"
}

// Each is not dispatched: the sync walks the sources one by one (App.Sources).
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
		// The UUID is used to open the episode (Ref.ID): tagged with the same source when it is the numeric ID.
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

// Image: an image comes from a source's server; the one whose host matches relays it, otherwise the first.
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

// sourceHost: host of a source's server ("" if unknown).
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

// failedStream: stream of a missing source.
type failedStream struct{ err error }

func (f failedStream) Open(context.Context, string) (*http.Response, error) { return nil, f.err }

// Channels: the router declares itself "live TV" when a source does; the list is read per source (sync).
func (r router) Channels(context.Context) ([]source.Channel, error) {
	return nil, errors.New("chaînes : par source")
}
