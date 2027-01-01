package places

import (
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/placefacts"
)

// TestWhatAPlaceWithoutANameIsCalled: its kind, its operator or else its brand,
// its street; where nobody is named, that is said, and why.
func TestWhatAPlaceWithoutANameIsCalled(t *testing.T) {
	atm := PoiHit{Category: "amenity", CategoryValue: "atm"}
	kind := poiCategoryWord("amenity", "atm", "de")
	with := func(f func(*PoiHit)) PoiHit {
		h := atm
		f(&h)
		return h
	}
	for what, c := range map[string]struct {
		h        PoiHit
		lang     string
		want     string
		nameless bool
	}{
		"its name":       {with(func(h *PoiHit) { h.Name, h.Operator = s("Bank am Markt"), s("Bank") }), "de", "Bank am Markt", false},
		"operator":       {with(func(h *PoiHit) { h.Operator = s("Sparkasse") }), "de", kind + ", Sparkasse", false},
		"operator first": {with(func(h *PoiHit) { h.Operator, h.Brand = s("Sparkasse KölnBonn"), s("Sparkasse") }), "de", kind + ", Sparkasse KölnBonn", false},
		"both alike":     {with(func(h *PoiHit) { h.Operator, h.Brand = s("Bank"), s("Bank") }), "de", kind + ", Bank", false},
		"brand, street":  {with(func(h *PoiHit) { h.Brand, h.Street, h.HouseNumber = s("Bank"), s("Markt"), s("3") }), "de", kind + ", Bank, Markt 3", false},
		"street alone":   {with(func(h *PoiHit) { h.Street = s("Markt") }), "de", kind + ", Markt, Betreiber unbekannt", true},
		"nothing":        {atm, "de", kind + ", Einzelheiten unbekannt", true},
		"nothing, en":    {atm, "en", poiCategoryWord("amenity", "atm", "en") + ", details are unknown", true},
		"withheld":       {with(func(h *PoiHit) { h.Mark = placefacts.OperatorWithheld }), "de", kind + ", Betreiber wird nicht angezeigt", true},
		"private, en":    {with(func(h *PoiHit) { h.Mark = placefacts.OperatorPrivate }), "en", poiCategoryWord("amenity", "atm", "en") + ", privately run", true},
	} {
		if got := c.h.called(c.lang); got != c.want || c.h.Nameless() != c.nameless {
			t.Errorf("%s: %q, nameless %v", what, got, c.h.Nameless())
		}
	}
	// The label names the town; what the name says already is no more a tier.
	h := with(func(h *PoiHit) { h.Brand, h.Place, h.Postcode = s("Bank"), s("Köln"), s("50667") })
	if r := poiRow(h, "de"); r.name != kind+", Bank, Köln" || r.tiers[0] != nil || *r.tiers[1] != "50667" || r.tiers[2] != nil {
		t.Errorf("row %+v", r)
	}
	if r := landmarkRow(h, "de"); r.name != kind+", Bank" || r.tiers[0] != nil {
		t.Errorf("landmark %+v", r)
	}
	if poiInTownLabel(atm, s("Köln"), "de") != kind+", Einzelheiten unbekannt, Köln" {
		t.Error(poiInTownLabel(atm, s("Köln"), "de"))
	}
}

// TestAPlaceWithoutANameIsNoNamesake: it is never one object with another, no
// name asks for it, and it does not make a named place doubtful.
func TestAPlaceWithoutANameIsNoNamesake(t *testing.T) {
	bare := PoiHit{ID: "1", Category: "amenity", CategoryValue: "atm", Brand: s("Bank"), Score: 1}
	twin := bare
	twin.ID = "2"
	if isSamePoi(bare, twin) {
		t.Error("two machines side by side are one")
	}
	if got := dedupePois([]PoiHit{bare, twin}, 5); len(got) != 2 {
		t.Errorf("folded %+v", got)
	}
	named := PoiHit{ID: "3", Name: s("Bank"), Category: "amenity", CategoryValue: "bank", Score: 1}
	if r := judgePois([]PoiHit{named, bare, twin}, nil, "de"); r.Kind != ResolvedPoint || r.Label != "Bank" {
		t.Errorf("the bank beside its machines %+v", r)
	}
	if r := judgePois([]PoiHit{bare, named}, nil, "de"); r.Kind != ResolvedCandidates || len(r.Options) != 2 {
		t.Errorf("a machine before the bank %+v", r)
	}
	if n := poiNaming(bare); len(n.names) != 1 || !n.is("Bank") {
		t.Errorf("named by its brand %+v", n)
	}
	if r := organisationOf([]PoiHit{{Category: "office", CategoryValue: "ngo"}}, "Bank", nil); r != nil {
		t.Errorf("an office without a name is %+v", r)
	}
	if landmarkGrade(PoiHit{Category: "tourism", CategoryValue: "museum"}, []string{"museum"}, nil) != 0 {
		t.Error("a museum without a name is a landmark of its town")
	}
	if compareNames(nil, s("a")) <= 0 || compareNames(s("a"), nil) >= 0 || compareNames(nil, nil) != 0 || compareNames(s("a"), s("b")) >= 0 {
		t.Error("a place without a name stands after the named ones")
	}
}

// TestAJunctionWithoutANameIsToldByItsNumber: the nearest points of the
// location code list give its road and number, where they agree; it is one with
// the named node of the same number beside it.
func TestAJunctionWithoutANameIsToldByItsNumber(t *testing.T) {
	near := []LCLPoint{{Road: "A4", Name: s("Köln-Ost"), DistanceM: 90, Number: s("15")}, {Road: "A3", DistanceM: 900, Number: s("27")}}
	if r, n := JunctionRoad("", near), JunctionNumber("", near); r == nil || *r != "A4" || n == nil || *n != "15" {
		t.Errorf("road %v, number %v", r, n)
	}
	if JunctionNumber(" ", near[1:]) != nil {
		t.Error("a point 900 m away gives its number")
	}
	near[1].DistanceM = 200
	if JunctionNumber("", near) != nil {
		t.Error("two motorways, one number")
	}
	if JunctionNumber("Kreuz", near[:1]) != nil {
		t.Error("a name of junction words alone takes the nearest number")
	}
	at := func(m float64) geo.Point { return geo.Point{Lat: 50 + m/111_000, Lon: 7} }
	j := func(name *string, number *string, m int) Junction {
		return Junction{Name: name, Road: s("A4"), Number: number, Location: at(float64(m)), DistanceM: m}
	}
	got := FoldSameNumbered([]Junction{j(nil, s("15"), 100), j(nil, nil, 150), j(s("Köln-Ost"), s("15"), 300), j(nil, s("15"), 400), j(s("Zwilling"), s("15"), 500), j(nil, s("15"), 9000)}, SameJunctionM)
	if len(got) != 4 || got[0].Name != nil || got[0].Number != nil || *got[1].Name != "Köln-Ost" || *got[2].Name != "Zwilling" || got[3].DistanceM != 9000 {
		t.Errorf("folded %+v", got)
	}
	if got := FoldSameNumbered([]Junction{j(nil, s("15"), 100), j(nil, s("15"), 300)}, SameJunctionM); len(got) != 1 || got[0].DistanceM != 100 {
		t.Errorf("two nodes without a name %+v", got)
	}
}
