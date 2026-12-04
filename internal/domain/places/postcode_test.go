package places_test

import (
	"regexp"
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// TestParsePostcode: a whole postcode, five digits, alone or with a town
// before or after it that holds no digit, names a postcode, as the
// platform's search reads one (#364); anything else names none, a part of a
// postcode (three or four digits) among it: data-steward ruling 2026-12-04,
// whole postcode only.
func TestParsePostcode(t *testing.T) {
	req.Covers(t, "FR-PLACE-001")
	for text, want := range map[string]places.PostcodeQuery{
		"10115":                  {Code: "10115"},
		" 10115 ":                {Code: "10115"},
		"34121 Kassel":           {Code: "34121", Town: "Kassel"},
		"34121,  Bad  Wildungen": {Code: "34121", Town: "Bad Wildungen"},
		"Kassel 34121":           {Code: "34121", Town: "Kassel"},
		"Kassel, 34121":          {Code: "34121", Town: "Kassel"},
	} {
		if got, ok := places.ParsePostcode(text); !ok || got != want {
			t.Errorf("%q: %+v %v, want %+v", text, got, ok, want)
		}
	}
	for _, text := range []string{"101", "1011", "1011 Berlin", "Berlin 1011", "10", "101155", "Berlin", "A9", "101 Berlin", "Dachsweg 12, 52477", "34121 Kassel 2", "1a115"} {
		if got, ok := places.ParsePostcode(text); ok {
			t.Errorf("%q named %+v", text, got)
		}
	}
}

// TestAPostcodeKeepsATypedTownOfItsOwn: a town typed with a postcode is its
// own when either folded name starts with the other; no town typed, or a
// postcode without a town, always answers.
func TestAPostcodeKeepsATypedTownOfItsOwn(t *testing.T) {
	req.Covers(t, "FR-PLACE-001")
	kassel := "Kassel"
	p := places.Postcode{Code: "34121", Town: &kassel}
	for typed, want := range map[string]bool{"": true, "kassel": true, "Kas": true, "Kassel-Wilhelmshöhe": true, "Köln": false} {
		if got := (places.PostcodeQuery{Code: "34121", Town: typed}).TownAnswers(p); got != want {
			t.Errorf("%q: %v, want %v", typed, got, want)
		}
	}
	if !(places.PostcodeQuery{Code: "34121", Town: "Köln"}).TownAnswers(places.Postcode{Code: "34121"}) {
		t.Error("a postcode without a town refused a typed one")
	}
}

// TestAPostcodeAsAPlace: a postcode is a place of kind postcode named by its
// town, else by its code, with its distance from a position when one is
// asked.
func TestAPostcodeAsAPlace(t *testing.T) {
	req.Covers(t, "FR-PLACE-001")
	berlin := "Berlin"
	at := geo.Point{Lat: 52.53, Lon: 13.38}
	v := places.Postcode{Code: "10115", Town: &berlin, Location: at, Family: "osm"}.Place(&at)
	if v.ID != "postcode:10115" || v.Name != "Berlin" || v.Kind != places.KindPostcode || v.Family != "osm" || *v.Postcode != "10115" || *v.DistanceM != 0 {
		t.Errorf("%+v", v)
	}
	if v := (places.Postcode{Code: "99999"}).Place(nil); v.Name != "99999" || v.DistanceM != nil || places.MapKind("postcode") != places.KindPostcode {
		t.Errorf("without a town: %+v", v)
	}
}

// FuzzParsePostcode: whatever is typed, a postcode read is five digits,
// never a part of one, and a town read with it holds no digit and is
// trimmed.
func FuzzParsePostcode(f *testing.F) {
	for _, s := range []string{"10115", "101", "1011", "34121 Kassel", "Kassel, 34121", "Dachsweg 12, 52477", "", " , "} {
		f.Add(s)
	}
	digits, digit := regexp.MustCompile(`^[0-9]{5}$`), regexp.MustCompile(`[0-9]`)
	f.Fuzz(func(t *testing.T, s string) {
		q, ok := places.ParsePostcode(s)
		if !ok {
			if q != (places.PostcodeQuery{}) {
				t.Fatalf("ParsePostcode(%q) named none but read %+v", s, q)
			}
			return
		}
		if !digits.MatchString(q.Code) || digit.MatchString(q.Town) || strings.TrimSpace(q.Town) != q.Town {
			t.Fatalf("ParsePostcode(%q) = %+v", s, q)
		}
	})
}
