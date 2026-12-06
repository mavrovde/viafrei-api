package roads

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

// lorryRegister is a straight road along latitude 52 with three junctions
// (codes 11, 12, 13 at longitudes 7.0, 7.1, 7.2) and a point between each.
func lorryRegister() (Register, []Junction) {
	reg := Register{Junctions: []RegisterJunction{
		{Code: 11, Name: "Ahausen", Lat: 52, Lon: 7.0},
		{Code: 12, Name: "Behausen", Lat: 52, Lon: 7.1},
		{Code: 13, Name: "Cehausen", Lat: 52, Lon: 7.2},
	}, Line: [][]RegisterPoint{{
		{Code: 11, Lat: 52, Lon: 7.0, Junction: 0}, {Code: 21, Lat: 52, Lon: 7.05, Junction: -1},
		{Code: 12, Lat: 52, Lon: 7.1, Junction: 1}, {Code: 22, Lat: 52, Lon: 7.15, Junction: -1},
		{Code: 13, Lat: 52, Lon: 7.2, Junction: 2},
	}}}
	exits := []Junction{{ID: "1:11", Name: "Ahausen"}, {ID: "1:12", Name: "Behausen"}, {ID: "1:13", Name: "Cehausen"}}
	return reg, exits
}

func f64(v float64) *float64 { return &v }

// Each network is its own block, counted apart, its restrictions and
// stretches placed on the junctions in the road's order; a network whose
// read failed, that holds no row the key may read or counts nothing is not
// listed; the location register is credited once a junction placed an entry.
func TestLorryAlongJudgesEachNetworkApart(t *testing.T) {
	reg, exits := lorryRegister()
	sevas := LorryAlongRow{
		Kinds:    []LorryKindCount{{Kind: "height", N: 2}, {Kind: "weight", N: 0}},
		Priority: []LorryPriorityCount{{Family: "lorry_sevas_nrw", Segments: 3, Routes: 1}},
		Families: []string{"lorry_sevas_nrw"},
		Items: []LorryAlongItem{
			{ID: 2, Family: "lorry_sevas_nrw", Kind: "height", Lat: f64(52.0005), Lon: f64(7.17)},
			{ID: 1, Family: "lorry_sevas_nrw", Kind: "height", Lat: f64(52), Lon: f64(7.03)},
			{ID: 3, Family: "lorry_sevas_nrw", Kind: "height"},                            // no point
			{ID: 4, Family: "lorry_sevas_nrw", Kind: "height", Lat: f64(55), Lon: f64(7)}, // off the line
			{ID: 5, Family: "lorry_other", Kind: "height", Lat: f64(52), Lon: f64(7.03)},  // a family the key may not read
		},
		Sections: []LorryAlongSection{
			{Family: "lorry_sevas_nrw", From: LatLon{52, 7.0}, To: LatLon{52, 7.1}},
			{Family: "lorry_sevas_nrw", From: LatLon{52, 7.1}, To: LatLon{52, 7.2}},
			{Family: "lorry_sevas_nrw", From: LatLon{52, 7.0}, To: LatLon{52, 7.0}},
			{Family: "lorry_sevas_nrw", From: LatLon{56, 7.0}, To: LatLon{56, 7.1}},
			{Family: "lorry_other", From: LatLon{52, 7.0}, To: LatLon{52, 7.2}},
		},
		ItemsTotal: 7, SectionsTotal: 4,
	}
	ivm := LorryAlongRow{Families: []string{"lorry_ivm_vorrangnetz"}, Kinds: []LorryKindCount{}, Priority: []LorryPriorityCount{{Family: "lorry_ivm_vorrangnetz", Segments: 2, Routes: 2}},
		Sections: []LorryAlongSection{{Family: "lorry_ivm_vorrangnetz", From: LatLon{52, 7.0}, To: LatLon{52, 7.0}}, {Family: "lorry_ivm_vorrangnetz", From: LatLon{52, 7.15}, To: LatLon{52, 7.2}}}, SectionsTotal: 2}
	answering := []string{"lorry_sevas_nrw", "lorry_ivm_vorrangnetz"}
	l := LorryAlong(LorryRead{Networks: []LorryNetworkRead{{Row: &sevas}, {Row: &ivm}}, Register: reg, Exits: exits}, answering)
	if l.Outcome != OutcomeOK || len(l.Blocks) != 2 || !slices.Equal(l.Credits, []string{"lorry_sevas_nrw", "lorry_ivm_vorrangnetz", TMCRegisterFamily}) {
		t.Fatalf("part %+v", l)
	}
	s := l.Blocks[0]
	if s.Network.Key != "sevas" || s.Restrictions != 2 || len(s.Kinds) != 1 || s.PrioritySegments != 3 || s.PriorityRoutes != 1 ||
		!slices.Equal(s.ODbLDatabases, []string{"SEVAS (NRW.Mobidrom)"}) || s.ItemsLeftOut != 2 || s.SectionsLeftOut != 0 {
		t.Errorf("sevas %+v", s)
	}
	// placed in the road's order: id 1 between Ahausen and Behausen, id 2 between Behausen and Cehausen
	if len(s.Items) != 2 || s.Items[0].ID != 1 || s.Items[0].From.Name != "Ahausen" || s.Items[0].To.Name != "Behausen" ||
		s.Items[1].ID != 2 || s.Items[1].From.Name != "Behausen" || s.Items[1].To.Name != "Cehausen" {
		t.Errorf("items %+v", s.Items)
	}
	// the sections meet (at Behausen, and one at Ahausen): one stretch; the far one is counted unplaced, as are the two items
	if len(s.Stretches) != 1 || s.Stretches[0].Sections != 3 || s.Stretches[0].From.Name != "Ahausen" || s.Stretches[0].To.Name != "Cehausen" ||
		s.Stretches[0].At != (LatLon{52, 7.1}) || s.Unplaced != 3 {
		t.Errorf("stretches %+v unplaced %d", s.Stretches, s.Unplaced)
	}
	// ivm's stretches do not meet: two, one at a junction
	v := l.Blocks[1]
	if v.Network.Key != "ivm" || v.Restrictions != 0 || len(v.Stretches) != 2 || v.Stretches[0].From.Name != "Ahausen" || v.Stretches[0].To.Name != "Ahausen" ||
		v.Stretches[1].From.Name != "Behausen" || v.Stretches[1].To.Name != "Cehausen" || len(v.Items) != 0 {
		t.Errorf("ivm %+v", v)
	}
	// one read failed: its block is absent, the other answers
	l = LorryAlong(LorryRead{Networks: []LorryNetworkRead{{Err: errors.New("boom")}, {Row: &ivm}}, Register: reg, Exits: exits}, answering)
	if l.Outcome != OutcomeOK || len(l.Blocks) != 1 || l.Blocks[0].Network.Key != "ivm" {
		t.Errorf("one failed %+v", l)
	}
	// both failed
	l = LorryAlong(LorryRead{Networks: []LorryNetworkRead{{Err: errors.New("a")}, {Err: errors.New("b")}}}, answering)
	if l.Outcome != OutcomeUnavailable || l.Blocks == nil || l.Credits == nil {
		t.Errorf("both failed %+v", l)
	}
	// no rows: no block says none; a row of a family the key may not read; a row counting nothing; counts without a placed entry
	empty := LorryAlongRow{Families: []string{"lorry_sevas_nrw"}}
	other := LorryAlongRow{Families: []string{"lorry_other"}, Kinds: []LorryKindCount{{Kind: "height", N: 1}}}
	l = LorryAlong(LorryRead{Networks: []LorryNetworkRead{{Row: &empty}, {Row: &other}}}, answering)
	if l.Outcome != OutcomeEmpty || len(l.Blocks) != 0 || len(l.Credits) != 0 {
		t.Errorf("empty %+v", l)
	}
	counted := LorryAlongRow{Families: []string{"lorry_ivm_vorrangnetz"}, Kinds: []LorryKindCount{{Kind: "ban", N: 1}}}
	l = LorryAlong(LorryRead{Networks: []LorryNetworkRead{{}, {Row: &counted}}}, answering)
	if l.Outcome != OutcomeOK || !slices.Equal(l.Credits, []string{"lorry_ivm_vorrangnetz"}) {
		t.Errorf("counts only %+v", l)
	}
	// fewer reads than networks
	if l = LorryAlong(LorryRead{Networks: []LorryNetworkRead{{Row: &counted}}}, answering); l.Outcome != OutcomeOK {
		t.Errorf("one read %+v", l)
	}
}

// The texts are the platform's, in both languages; the offer names only the
// databases with a block, singular for one, plural for several.
func TestLorryTexts(t *testing.T) {
	if LorryNote("en") == LorryNote("de") || !strings.Contains(LorryNote("de"), "Beschilderung") ||
		!strings.Contains(LorryPriorityPlain("en"), "not an obligation") || !strings.Contains(LorryPriorityPlain("de"), "keine Pflicht") {
		t.Fatal("note")
	}
	if LorryODbLOffer(nil, "de") != "" {
		t.Error("offer for none")
	}
	one := []string{"SEVAS (NRW.Mobidrom)"}
	if !strings.Contains(LorryODbLOffer(one, "de"), "aus „SEVAS (NRW.Mobidrom)“ abgeleiteten Datenbank") ||
		!strings.Contains(LorryODbLOffer(one, "en"), "derived from “SEVAS (NRW.Mobidrom)” (ODbL 1.0") {
		t.Errorf("one %q", LorryODbLOffer(one, "en"))
	}
	two := LorryODbLDatabases([]string{"lorry_ivm_vorrangnetz", "x", "lorry_sevas_nrw"})
	if !slices.Equal(two, []string{"SEVAS (NRW.Mobidrom)", "Lkw-Vorrangnetz Frankfurt RheinMain (ivm)"}) {
		t.Fatalf("databases %v", two)
	}
	if de := LorryODbLOffer(two, "de"); !strings.HasPrefix(de, "Die Einträge aus „SEVAS (NRW.Mobidrom)“ und „Lkw-Vorrangnetz Frankfurt RheinMain (ivm)“ auf dieser Karte") {
		t.Errorf("two de %q", de)
	}
	if en := LorryODbLOffer(two, "en"); !strings.HasPrefix(en, "The entries from “SEVAS (NRW.Mobidrom)” and “Lkw-Vorrangnetz Frankfurt RheinMain (ivm)” on this card") || !strings.HasSuffix(en, "in the Impressum.") {
		t.Errorf("two en %q", en)
	}
}
