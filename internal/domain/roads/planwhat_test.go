package roads

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func strOr(s *string) string {
	if s == nil {
		return "<nil>"
	}
	return *s
}

// A planning title's measure is said once: without the road number, the
// stretch, a version tail and its edge marks; a later, longer half replaces
// an earlier one it contains.
func TestMeasureOf(t *testing.T) {
	for _, c := range []struct {
		title *string
		want  string
	}{
		{sp("A3 von Montabaur (AS) nach Dernbach (AD) Fahrbahninstandhaltung - A3 Fahrbahninstandhaltung 1.0"), "Fahrbahninstandhaltung"},
		{sp("Erneuerung - Erneuerung der   Fahrbahn"), "Erneuerung der Fahrbahn"},
		{sp("BAB 3: Grünpflege - Markierung - grünpflege"), "Grünpflege · Markierung"},
		{sp("A3, : Arbeiten ,"), "Arbeiten"},
		{sp("A3 A3 x"), "<nil>"},
		{sp("A 3 - BAB3"), "<nil>"},
		{sp("A30 Arbeiten"), "A30 Arbeiten"},
		{sp("  "), "<nil>"},
		{nil, "<nil>"},
	} {
		if got := strOr(MeasureOf(c.title, "A3")); got != c.want {
			t.Errorf("%q: %q", strOr(c.title), got)
		}
	}
}

// The terms are read on whole words, the longest spelling first, each once
// and in order; a word part or a mark is no term.
func TestMeasureTerms(t *testing.T) {
	for _, c := range []struct {
		measure *string
		want    []string
	}{
		{sp("Fahrbahninstandhaltung"), []string{"surfaceRepair"}},
		{sp("Instandsetzung auf/an der Deckschicht · Grünpflege · Grünpflege"), []string{"surfaceRepair", "vergeCare"}},
		{sp("Auf- und Abbau der Verkehrssicherung Arbeiten"), []string{"trafficSafety", "works"}},
		{sp("Auf- und Abbau der Verkehrssicherung, Arbeiten"), []string{"installation", "works"}},
		{sp("BW-Prüfung Bauwerksarbeitenx - Erneuerung der"), []string{}},
		{nil, []string{}},
	} {
		if got := MeasureTerms(c.measure); !slices.Equal(got, c.want) || got == nil {
			t.Errorf("%q: %v", strOr(c.measure), got)
		}
	}
}

// What: the works type where it states one, else the title's measure; the
// record type as its code only when it is one; never a code as the measure.
func TestWhatOf(t *testing.T) {
	title := sp("A3 von Nord (AS) nach Süd (AD) Grünpflege")
	w := WhatOf(sp("maintenanceWorks"), title, sp("Fahrbahnerneuerung"), "A3")
	if strOr(w.Code) != "maintenanceWorks" || strOr(w.Measure) != "Fahrbahnerneuerung" || !slices.Equal(w.Terms, []string{"surfaceRenewal"}) {
		t.Errorf("typed: %+v", w)
	}
	for _, works := range []*string{sp("Sonstiges"), sp(strings.Repeat("x", 81)), nil} {
		if w = WhatOf(sp("MaintenanceWorks"), title, works, "A3"); w.Code != nil || strOr(w.Measure) != "Grünpflege" || !slices.Equal(w.Terms, []string{"vergeCare"}) {
			t.Errorf("title: %+v", w)
		}
	}
	if w = WhatOf(nil, sp("laneClosures"), nil, "A3"); w.Measure != nil || len(w.Terms) != 0 || w.Code != nil {
		t.Errorf("a code: %+v", w)
	}
}

// The stretch's own names leave the measure: a half that is one, and one
// leading a half before its comma; anything else stays.
func TestMeasureWithout(t *testing.T) {
	m := sp("Ort 2 · AS Ort 6, Nord, Fahrbahnerneuerung · Arbeiten, Ort 2")
	if got := strOr(measureWithout(m, []string{"Ort 2", "Ort 6 (12)", "Nord"})); got != "Fahrbahnerneuerung · Arbeiten, Ort 2" {
		t.Errorf("without: %q", got)
	}
	if measureWithout(m, nil) != m || measureWithout(nil, []string{"x"}) != nil {
		t.Error("nothing to take")
	}
	if got := measureWithout(sp("Ort 2 · Ort 6"), []string{"Ort 2", "Ort 6", "(1)"}); got != nil {
		t.Errorf("all names: %q", *got)
	}
	r := reg()
	w := What{Code: sp("maintenanceWorks"), Measure: sp("Nord · Fahrbahnerneuerung"), Terms: []string{"surfaceRenewal"}}
	if got := w.withoutStretch(r.place(0, 0)); strOr(got.Measure) != "Fahrbahnerneuerung" || !slices.Equal(got.Terms, []string{"surfaceRenewal"}) || strOr(got.Code) != "maintenanceWorks" {
		t.Errorf("at: %+v", got)
	}
	if got := (What{Measure: sp("Nord · Süd"), Terms: []string{}}).withoutStretch(r.place(3, 0)); got.Measure != nil || len(got.Terms) != 0 {
		t.Errorf("pair: %+v", got)
	}
	if got := w.withoutStretch(Placement{}); got.Measure != w.Measure {
		t.Errorf("unplaced: %+v", got)
	}
}

// The direction by the senses: both, toward the end one sense points to
// (its town, else its name), unknown otherwise.
func TestPlanDirection(t *testing.T) {
	r := reg()
	tail := Register{Junctions: r.Junctions[1:]}
	one := Register{Junctions: r.Junctions[:1]}
	for _, c := range []struct {
		r      *Register
		senses []string
		want   string
	}{
		{&r, []string{"both"}, "both"},
		{nil, []string{"positive", "negative"}, "both"},
		{&r, []string{"positive"}, "toward Beta Stadt"},
		{&r, []string{"negative"}, "toward Alpha"},
		{&tail, []string{"negative"}, "toward Mitte"},
		{nil, []string{"positive"}, "unknown"},
		{&one, []string{"positive"}, "unknown"},
		{&r, nil, "unknown"},
	} {
		d := planDirection(c.r, c.senses)
		got := d.Kind
		if d.Toward != nil {
			got += " " + *d.Toward
		}
		if got != c.want {
			t.Errorf("%v: %q", c.senses, got)
		}
	}
}

// Who placed a plan, its map point and the Land of its stretch.
func TestPlacePlanSaysWhoPlacedItAndWhere(t *testing.T) {
	r := reg()
	r.Junctions[1].Land, r.Junctions[3].Land = sp("07"), sp("06")
	pt := func(p Placement) string {
		if p.Point == nil {
			return "<nil>"
		}
		f := func(x float64) string { return strconv.FormatFloat(math.Round(x*1e6)/1e6, 'f', -1, 64) }
		return f(p.Point.Lat) + "," + f(p.Point.Lon)
	}
	for _, c := range []struct {
		name          string
		r             Register
		at            *LatLon
		title         *string
		f             *EntryFacts
		by, point, ld string
	}{
		{"codes", r, nil, nil, &EntryFacts{LcdFrom: ip(4), LcdTo: ip(1)}, "viafrei", "50,9.15", "<nil>"},
		{"a point at a junction", r, &LatLon{50, 9.3}, nil, nil, "viafrei", "50,9.3", "<nil>"},
		{"a point between", r, &LatLon{50, 9.25}, nil, nil, "viafrei", "50,9.25", "<nil>"},
		{"line ends", r, nil, nil, &EntryFacts{Ends: []LatLon{{50, 9.2}, {50, 9.4}}}, "viafrei", "50,9.3", "06"},
		{"title ends", r, nil, sp("A3 von Nord (AS) nach Mitte (AK) Arbeiten"), nil, "publisher", "50,9.1", "07"},
		{"unplaced", r, &LatLon{52, 13}, sp("Arbeiten"), nil, "", "52,13", "<nil>"},
		{"no register", Register{}, nil, nil, &EntryFacts{Ends: []LatLon{{51, 8}, {51, 9}}}, "", "51,8", "<nil>"},
		{"not finite", r, &LatLon{math.NaN(), 9}, nil, nil, "", "<nil>", "<nil>"},
		{"infinite", Register{}, &LatLon{50, math.Inf(1)}, nil, nil, "", "<nil>", "<nil>"},
	} {
		p := PlacePlan(c.r, c.at, c.title, c.f)
		if p.By != c.by || pt(p) != c.point || strOr(p.Land) != c.ld {
			t.Errorf("%s: by %q, point %q, land %q", c.name, p.By, pt(p), strOr(p.Land))
		}
	}
}
