package places

import (
	"slices"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

func TestTurnedNames(t *testing.T) {
	req.Covers(t, "FR-PLACE-002")
	for text, want := range map[string][]string{
		"Neumarkt Köln":              {"koln neumarkt"},
		"Rathaus, Bad Köstritz":      {"bad kostritz rathaus", "kostritz rathaus bad"},
		"Neumarkt Koeln":             {"koeln neumarkt", "koln neumarkt"},
		"Neumarkt":                   nil,
		"eins zwei drei vier fünf 6": nil,
	} {
		if got := turnedNames(text); !slices.Equal(got, want) {
			t.Errorf("%s: %v, want %v", text, got, want)
		}
	}
}

// A stop is found with its town in front and behind, though a town bears the
// stop's own name; a text no stop bears turned round is read as before.
func TestResolveAStopWithItsTownBehind(t *testing.T) {
	req.Covers(t, "FR-PLACE-002")
	stop := withAdmin(row("s", "stop", "Alsdorf Neumarkt", 50.94, 6.95, 0, "delfi_zhv", 1), "05315000")
	street := row("p", "city", "Alsdorf Neumarkt", 48, 11, 0, "geonames", 1)
	world := func() *fakeReads {
		return &fakeReads{cands: map[string][]GazetteerRow{
			"alsdorf":          cityRows("Alsdorf", 50.93, 6.95, 1000000, "05315000"),
			"neumarkt":         cityRows("Neumarkt", 49.28, 11.46, 40000, "09373147"),
			"alsdorf neumarkt": {street, stop},
		}}
	}
	for _, asked := range []string{"Neumarkt Alsdorf", "Neumarkt, Alsdorf", "neumarkt alsdorf"} {
		r, err := resolveWith(world(), asked, "de")
		if err != nil || r.Kind != ResolvedPoint || r.PlaceKind != "stop" || r.Lat != 50.94 || r.similar {
			t.Errorf("%s: %+v %v", asked, r, err)
		}
	}
	for _, fail := range []string{"stop of names", "candidates:alsdorf neumarkt"} {
		f := world()
		f.fail = map[string]bool{fail: true}
		if r, err := resolveWith(f, "Neumarkt Alsdorf", "de"); err == nil {
			t.Errorf("%s failed: %+v", fail, r)
		}
	}
	// A name the candidates then hold no stop of is no answer.
	f := world()
	f.cands["alsdorf neumarkt"], f.stopNamed = []GazetteerRow{street}, "Alsdorf Neumarkt"
	if r, err := resolveWith(f, "Neumarkt Alsdorf", "de"); err != nil || r.PlaceKind == "stop" {
		t.Errorf("no stop held: %+v %v", r, err)
	}
}

// A stop called after its street is not what a text that says the street names.
func TestAStreetGoesBeforeTheStopNamedAfterIt(t *testing.T) {
	req.Covers(t, "FR-PLACE-002")
	world := func() *fakeReads {
		return &fakeReads{
			cands: map[string][]GazetteerRow{
				"alsdorf":                cityRows("Alsdorf", 50.87, 6.16, 47000, "05334004"),
				"alsdorf bonner strasse": {withAdmin(row("s", "stop", "Alsdorf Bonner Straße", 50.88, 6.17, 0, "delfi_zhv", 1), "05334004")},
				"alsdorf neumarkt":       {withAdmin(row("n", "stop", "Alsdorf Neumarkt", 50.88, 6.17, 0, "delfi_zhv", 1), "05334004")},
			},
			streets: map[string][]StreetHit{StreetByPlace: {{Street: "Bonner Straße", Place: sp("Alsdorf"), Addresses: 30, Lat: 50.861, Lon: 6.151}}},
		}
	}
	for asked, want := range map[string]string{"Bonner Straße Alsdorf": "address", "Bonner Straße, Alsdorf": "address", "Bonner Str. Alsdorf": "address", "Neumarkt Alsdorf": "gazetteer"} {
		if r, err := resolveWith(world(), asked, "de"); err != nil || r.Kind != ResolvedPoint || r.Via != want {
			t.Errorf("%s: %+v %v", asked, r, err)
		}
		f := world()
		f.fail = map[string]bool{"street:" + StreetByPlace: true}
		if r, err := resolveWith(f, asked, "de"); want == "address" && err == nil {
			t.Errorf("%s, no street read: %+v", asked, r)
		}
	}
	// A town that holds no such street has the stop.
	f := world()
	f.streets = nil
	if r, err := resolveWith(f, "Bonner Straße Alsdorf", "de"); err != nil || r.PlaceKind != "stop" {
		t.Errorf("no street: %+v %v", r, err)
	}
}
