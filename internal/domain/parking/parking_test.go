package parking_test

import (
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/parking"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

func TestMappings(t *testing.T) {
	req.Covers(t, "ENV-051")
	for _, k := range parking.Kinds[:6] {
		if got := parking.MapKind(string(k)); got != k {
			t.Errorf("MapKind(%q) = %q", k, got)
		}
	}
	for _, raw := range []string{"x_unmapped", "other", "", "Garage"} {
		if got := parking.MapKind(raw); got != parking.KindOther {
			t.Errorf("MapKind(%q) = %q", raw, got)
		}
		if got := parking.MapState(raw); got != parking.StateOther {
			t.Errorf("MapState(%q) = %q", raw, got)
		}
	}
	for _, s := range parking.States[:5] {
		if got := parking.MapState(string(s)); got != s {
			t.Errorf("MapState(%q) = %q", s, got)
		}
	}
	if parking.Other != "other" || len(parking.Kinds) != 7 || len(parking.States) != 6 {
		t.Error("the enumerations changed")
	}
}

func TestWithheld(t *testing.T) {
	req.Covers(t, "FR-PARK-003", "SEC-030")
	free := 3
	s := parking.Site{ID: "p", Occupancy: &parking.Occupancy{Free: &free, State: parking.StateFree, ObservedAt: time.Now()}}
	w := s.Withheld()
	if w.Occupancy != nil || !w.TermsRequired || w.ID != "p" {
		t.Errorf("Withheld = %+v", w)
	}
	if s.Occupancy == nil || s.TermsRequired {
		t.Error("Withheld changed the original")
	}
}

func TestFilterKindAnswersARestAreaUnfiltered(t *testing.T) {
	req.Covers(t, "FR-PARK-002")
	for _, k := range parking.FilterKinds {
		want := k
		if k == "rest_area" {
			want = ""
		}
		if got := parking.FilterKind(k); got != want {
			t.Errorf("FilterKind(%q) = %q, want %q", k, got, want)
		}
	}
}

// The stated amenities are the vocabulary's, in the platform's order, once;
// one stated both ways is present (storedAmenitiesOf).
func TestStatedOfReadsAsThePlatform(t *testing.T) {
	req.Covers(t, "FR-PARK-003")
	s := parking.StatedOf([]string{"shower", "sauna", "toilet", "shower"}, []string{"wifi", "toilet", "accessible_toilet"})
	if !slices.Equal(s.Present, []string{"toilet", "shower"}) || !slices.Equal(s.Absent, []string{"accessible_toilet", "wifi"}) {
		t.Errorf("%+v", s)
	}
	if n := parking.StatedOf(nil, nil); n.Present == nil || n.Absent == nil || len(n.Present)+len(n.Absent) != 0 {
		t.Errorf("none %+v", n)
	}
}

// A regional register speaks for its own Land: P+R NRW's row in
// Baden-Württemberg is outside it, one in NRW or of no known Land is not,
// and a national register is never outside.
func TestOutsideRegisterLand(t *testing.T) {
	for _, c := range []struct {
		family, land string
		want         bool
	}{
		{"park_nrw_pr", "08", true},
		{"park_nrw_pr", "05", false},
		{"park_nrw_pr", "", false},
		{"park_trucklounge_static", "08", false},
	} {
		if got := parking.OutsideRegisterLand(c.family, c.land); got != c.want {
			t.Errorf("%s in %q: %v", c.family, c.land, got)
		}
	}
	if land, ok := parking.RegisterLandOf("park_nrw_pr"); !ok || land != "05" {
		t.Errorf("P+R NRW's Land %q %v", land, ok)
	}
}

// A circle is a position read by distance and kind alone, over every table.
func TestACircleIsAPositionReadWithoutAFilter(t *testing.T) {
	for name, c := range map[string]struct {
		q    parking.Query
		want bool
	}{
		"a circle":     {parking.Query{RadiusM: 5000, Limit: 3}, true},
		"of a kind":    {parking.Query{RadiusM: 5000, Kind: "truck", Withheld: []string{"x"}}, true},
		"along a road": {parking.Query{Road: "A1"}, false},
		"free spaces":  {parking.Query{FreeMin: 1}, false},
		"an amenity":   {parking.Query{Amenities: []string{"toilet"}}, false},
		"some tables":  {parking.Query{Tables: parking.TablesOwn}, false},
	} {
		if got := c.q.Circle(); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

func TestANearListIsCutToItsLimit(t *testing.T) {
	for _, c := range []struct {
		have, want int
		more       bool
	}{{0, 0, false}, {2, 2, false}, {3, 2, true}} {
		n := parking.Near{Sites: make([]parking.Site, c.have)}
		if n.Cut(2); len(n.Sites) != c.want || n.More != c.more {
			t.Errorf("%d sites: %d, more %v", c.have, len(n.Sites), n.More)
		}
	}
}
