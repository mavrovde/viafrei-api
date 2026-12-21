package store

import (
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/transit"
)

// TestStopPagesAreThePickedFamiliesTheSiteAnswers: each station's picked
// stop families become <station>/<key> pages, by slug, once each, with the
// station's instant and the station's and the family's families; a family
// whose key the site does not answer is no page.
func TestStopPagesAreThePickedFamiliesTheSiteAnswers(t *testing.T) {
	at := time.Date(2026, 12, 21, 8, 0, 0, 0, time.UTC)
	near := func(root string, m float64) transit.StopNear {
		return transit.StopNear{Root: root, Name: root, Metres: m, Modes: []string{"bus"}, Family: "delfi_static"}
	}
	b := &stopStation{around: transit.StationAround{Slug: "b-hbf", Near: []transit.StopNear{near("de:05315:2", 20), near("x:odd", 30)},
		Stops: map[string][]string{}}, at: &at, family: "db_stada"}
	a := &stopStation{around: transit.StationAround{Slug: "a-hbf", Near: []transit.StopNear{near("de:05315:1", 10)},
		Stops: map[string][]string{}}, family: "delfi_static"}
	got := stopPages([]*stopStation{b, a, a})
	var slugs []string
	for _, p := range got {
		slugs = append(slugs, p.slug)
	}
	if !slices.Equal(slugs, []string{"a-hbf/de-05315-1", "b-hbf/de-05315-2"}) {
		t.Fatalf("pages %v", slugs)
	}
	if got[1].at != &at || got[0].at != nil || !slices.Equal(got[1].families, []string{"db_stada", "delfi_static"}) {
		t.Errorf("%+v", got)
	}
	if len(stopPages(nil)) != 0 {
		t.Error("no station, a page")
	}
}

// A root two timetables hold keeps its first row's stop ids: the later
// copy is the one the pick drops.
func TestTheFirstCopyOfARootKeepsItsStops(t *testing.T) {
	stops := map[string][]string{}
	keepFirstStops(stops, "de:05315:1", []string{"a"})
	keepFirstStops(stops, "de:05315:1", []string{"b"})
	keepFirstStops(stops, "de:05315:2", nil)
	if !slices.Equal(stops["de:05315:1"], []string{"a"}) || len(stops) != 2 {
		t.Errorf("%v", stops)
	}
}
