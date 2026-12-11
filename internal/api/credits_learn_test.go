package api

import (
	"testing"

	"kinoria/internal/play"
	"kinoria/internal/source"
	"kinoria/internal/store"
)

// The episode's own credits (black) end where the shared music starts with colourful logos.
func TestCreditsByPicture(t *testing.T) {
	spans := []play.Span{{Start: 1300, End: 1330}, {Start: 1370, End: 1440}, {Start: 1446, End: 1449}, {Start: 1475, End: 1560}}
	if _, _, further := creditsByPicture(spans, 1452, 1442); !further {
		t.Fatal("nothing heard before the music: listen further back")
	}
	start, ok, further := creditsByPicture(spans, 1452, 1322)
	if !ok || start != 1370 || further {
		t.Fatalf("got %v %v %v, want 1370 found", start, ok, further)
	}
	if _, ok, _ := creditsByPicture([]play.Span{{Start: 1000, End: 1100}}, 1452, 1322); ok {
		t.Fatal("a black stretch far before the music is not the credits")
	}
	if start, ok, further := creditsByPicture([]play.Span{{Start: 1325, End: 1450}}, 1452, 1322); !ok || start != 1325 || !further {
		t.Fatalf("black from the start of the window: %v %v %v", start, ok, further)
	}
}

func TestChapters(t *testing.T) {
	chs := []play.Chapter{{Start: 0, End: 247.08}, {Start: 247.08, End: 967}, {Start: 967, End: 3432.262}, {Start: 3432.262, End: 3486.5}}
	if k := chapterAt(chs, 246.976); k != 1 {
		t.Fatalf("opening credits end on chapter 1, got %d", k)
	}
	if k := chapterAt(chs, 0.3); k != -1 {
		t.Fatalf("the first chapter does not count, got %d", k)
	}
	if c, ok := creditsChapterOf(chs, 3486); !ok || c != 3432.262 {
		t.Fatalf("last short chapter is the end credits: %v %v", c, ok)
	}
	long := append(chs[:3:3], play.Chapter{Start: 2900, End: 3486.5})
	if _, ok := creditsChapterOf(long, 3486); ok {
		t.Fatal("a ten-minute last chapter is not the end credits")
	}
	if _, ok := creditsChapterOf(chs, 4000); ok {
		t.Fatal("a last chapter ending long before the file's end is not the end credits")
	}
}

func TestSeasonToLearn(t *testing.T) {
	eps := []source.Episode{
		{ID: 1, UUID: "a", Season: 1, Number: 2}, {ID: 2, UUID: "b", Season: 1, Number: 1},
		{ID: 3, UUID: "c", Season: 2, Number: 1}, {ID: 4, UUID: "d", Season: 2, Number: 2},
		{ID: 5, UUID: "s", Season: 0, Number: 1},
	}
	got := seasonToLearn(eps, 0, nil)
	if len(got) != 2 || got[0].UUID != "b" || got[1].UUID != "a" {
		t.Fatalf("first season, in order: %+v", got)
	}
	if got := seasonToLearn(eps, 3, nil); len(got) != 2 || got[0].Season != 2 {
		t.Fatalf("the season being watched first: %+v", got)
	}
	if got := seasonToLearn(eps, 2, map[string]bool{"a": true, "b": true}); len(got) != 2 || got[0].Season != 2 {
		t.Fatalf("season watched learned: the next one: %+v", got)
	}
	if got := seasonToLearn(eps, 0, map[string]bool{"a": true, "b": true}); got != nil {
		t.Fatalf("nothing left in the first season: %+v", got)
	}
}

func TestSlice(t *testing.T) {
	fp := make([]uint32, 100)
	for i := range fp {
		fp[i] = uint32(i)
	}
	got := slice(fp, 10*play.FingerprintHop, 5*play.FingerprintHop)
	if len(got) != 5 || got[0] != 10 {
		t.Fatalf("got %v", got)
	}
	if got := slice(fp, 98*play.FingerprintHop, 10*play.FingerprintHop); len(got) != 2 {
		t.Fatalf("cut at the end: %v", got)
	}
}

// The file's named chapters win over what was heard; what they do not give is kept.
func TestWithNamed(t *testing.T) {
	heard := store.Markers{IntroStart: 10, IntroEnd: 40, CreditsStart: 1500}
	named, ok := chapterMarkers([]play.Chapter{{Start: 0, End: 60}, {Start: 60, End: 90, Title: "Intro"}, {Start: 90, End: 1600}}, 1700)
	if !ok {
		t.Fatal("named intro chapter not read")
	}
	got := withNamed(heard, named)
	if got.IntroStart != 60 || got.IntroEnd != 90 || got.CreditsStart != 1500 {
		t.Fatalf("got %+v", got)
	}
}

// End credits from the picture alone: the last stretch of pages reaching the end of the file.
func TestCreditsEndPages(t *testing.T) {
	spans := []play.Span{{Start: 2400, End: 2430}, {Start: 2600, End: 2640}, {Start: 2655, End: 2680}}
	start, ok, further := creditsEndPages(spans, 2688, 2508)
	if !ok || start != 2600 || further {
		t.Fatalf("got %v %v %v", start, ok, further)
	}
	if _, ok, _ := creditsEndPages([]play.Span{{Start: 2400, End: 2430}}, 2688, 2508); ok {
		t.Fatal("pages far from the end are not the end credits")
	}
	if _, _, further := creditsEndPages([]play.Span{{Start: 2570, End: 2685}}, 2688, 2568); !further {
		t.Fatal("pages from the start of what was heard: listen further back")
	}
}
