package app

import (
	"context"
	"errors"
	"strconv"
	"testing"

	"kinoria/internal/source"
	"kinoria/internal/store"
)

// fakeSource records what the router hands it.
type fakeSource struct {
	source.Source
	kind   string
	stream source.Ref
	series int64
}

func (f *fakeSource) Kind() string { return f.kind }

func (f *fakeSource) Stream(ref source.Ref) source.Stream {
	f.stream = ref
	return nil
}

func (f *fakeSource) Episodes(_ context.Context, key int64) ([]source.Episode, error) {
	f.series = key
	return []source.Episode{{ID: 7, UUID: "7"}, {ID: 8, UUID: "ep-8"}}, nil
}

func (f *fakeSource) Versions(_ context.Context, key int64) ([]source.Version, error) {
	return []source.Version{{ID: key}}, nil
}

func testApp() (*App, *fakeSource, *fakeSource) {
	one, two := &fakeSource{kind: "xtream"}, &fakeSource{kind: "m3u"}
	a := &App{src: one, extra: extraState{
		list:    []store.ExtraSource{{ID: 2, MaxStreams: 3, Enabled: true}, {ID: 3, Kind: "m3u", Enabled: true}},
		clients: map[int64]source.Source{2: two},
	}}
	return a, one, two
}

// The router sends each request to the source its key carries, with that source's own ID (audit of 3 December
// 2026, ticket #161: internal/app had no tests).
func TestRouterDispatch(t *testing.T) {
	a, one, two := testApp()
	r := router{a}
	ctx := context.Background()

	r.Stream(source.Ref{Kind: "movie", ID: "42"})
	if one.stream.ID != "42" {
		t.Fatalf("source 1 keys unchanged: %+v", one.stream)
	}
	r.Stream(source.Ref{Kind: "movie", ID: itoa(store.EncodeKey(2, 55)), Version: itoa(store.EncodeKey(2, 56))})
	if two.stream.ID != "55" || two.stream.Version != "56" {
		t.Fatalf("source 2 stream: %+v", two.stream)
	}
	if _, err := r.Versions(ctx, store.EncodeKey(9, 1)); !errors.Is(err, errNoSource) {
		t.Fatalf("unknown source: %v", err)
	}

	eps, err := r.Episodes(ctx, store.EncodeKey(2, 70))
	if err != nil || two.series != 70 {
		t.Fatalf("episodes asked of source 2 with %d: %v", two.series, err)
	}
	if eps[0].ID != store.EncodeKey(2, 7) || eps[0].UUID != itoa(store.EncodeKey(2, 7)) || eps[1].UUID != "ep-8" {
		t.Fatalf("episode keys carry their source: %+v", eps)
	}
	if r.Kind() != "xtream" {
		t.Fatalf("kind %q", r.Kind())
	}
}

func TestStreamLimitFor(t *testing.T) {
	a, _, _ := testApp()
	a.settings.MaxStreams = 2
	ctx := context.Background()
	if n := a.StreamLimitFor(ctx, 1); n != 2 {
		t.Fatalf("source 1: %d", n)
	}
	if n := a.StreamLimitFor(ctx, 2); n != 3 {
		t.Fatalf("source 2 (set by the administrator): %d", n)
	}
	if n := a.StreamLimitFor(ctx, 3); n != 1 {
		t.Fatalf("M3U source without a limit: one connection, got %d", n)
	}
	if n := a.StreamLimitFor(ctx, 9); n != 0 {
		t.Fatalf("unknown source: %d", n)
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }
