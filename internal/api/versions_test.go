package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"kinoria/internal/source"
	"kinoria/internal/store"
)

// versionsSource: channel 1 dead, 2 busy or alive depending on busy, 3 alive.
type versionsSource struct {
	source.Source
	busy   bool
	opened []string
}

type versionsStream struct {
	s  *versionsSource
	id string
}

func (v *versionsSource) Stream(r source.Ref) source.Stream { return versionsStream{v, r.ID} }

func (v versionsStream) Open(context.Context, string) (*http.Response, error) {
	v.s.opened = append(v.s.opened, v.id)
	switch {
	case v.id == "1":
		return nil, errors.New("lecture Xtream : HTTP 404")
	case v.s.busy:
		return nil, source.ErrBusy
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("chaîne " + v.id))}, nil
}

func TestVersionOpenerFallsBack(t *testing.T) {
	src := &versionsSource{}
	open := versionOpener(src, []store.Channel{{Key: 1, Name: "TF1 FHD"}, {Key: 2, Name: "TF1 HD"}, {Key: 3, Name: "TF1 SD"}})
	body, err := open(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(body)
	if string(b) != "chaîne 2" || strings.Join(src.opened, ",") != "1,2" {
		t.Fatalf("failover: %q, opens %v", b, src.opened)
	}
	// Resume: the version that works is tried first.
	src.opened = nil
	if _, err := open(context.Background()); err != nil || strings.Join(src.opened, ",") != "2" {
		t.Fatalf("resume: %v, opens %v", err, src.opened)
	}
	// Busy connection: no failover, the refusal is returned.
	src.busy, src.opened = true, nil
	if _, err := open(context.Background()); !errors.Is(err, source.ErrBusy) || len(src.opened) != 1 {
		t.Fatalf("busy: %v, opens %v", err, src.opened)
	}
}

func TestQualityRank(t *testing.T) {
	if !(qualityRank("TF1 FHD") < qualityRank("TF1 HD") && qualityRank("TF1 HD") < qualityRank("TF1 SD") && qualityRank("TF1 SD") < qualityRank("TF1")) {
		t.Fatal("version order")
	}
}
