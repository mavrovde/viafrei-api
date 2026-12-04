package places_test

import (
	"regexp"
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// TestParsePostcode: three to five digits alone, or a whole postcode with a
// town before or after it that holds no digit, name a postcode, as the
// platform's search reads one (#364); anything else names none.
func TestParsePostcode(t *testing.T) {
	req.Covers(t, "FR-PLACE-001")
	for text, want := range map[string]places.PostcodeQuery{
		"10115":                  {Prefix: "10115", Limit: 5},
		" 101 ":                  {Prefix: "101", Limit: 5},
		"1011":                   {Prefix: "1011", Limit: 5},
		"34121 Kassel":           {Prefix: "34121", Town: "Kassel", Limit: 5},
		"34121,  Bad  Wildungen": {Prefix: "34121", Town: "Bad Wildungen", Limit: 5},
		"Kassel 34121":           {Prefix: "34121", Town: "Kassel", Limit: 5},
		"Kassel, 34121":          {Prefix: "34121", Town: "Kassel", Limit: 5},
	} {
		if got, ok := places.ParsePostcode(text, 5); !ok || got != want {
			t.Errorf("%q: %+v %v, want %+v", text, got, ok, want)
		}
	}
	for _, text := range []string{"10", "101155", "Berlin", "A9", "101 Berlin", "Dachsweg 12, 52477", "34121 Kassel 2", "1a115"} {
		if got, ok := places.ParsePostcode(text, 5); ok {
			t.Errorf("%q named %+v", text, got)
		}
	}
}

// TestPostcodeBounds: a prefix stands for the five-digit postcodes from its
// least to its greatest.
func TestPostcodeBounds(t *testing.T) {
	req.Covers(t, "FR-PLACE-001")
	for prefix, want := range map[string][2]string{"101": {"10100", "10199"}, "1011": {"10110", "10119"}, "10115": {"10115", "10115"}} {
		if lo, hi := (places.PostcodeQuery{Prefix: prefix}).Bounds(); lo != want[0] || hi != want[1] {
			t.Errorf("%s: %s..%s, want %v", prefix, lo, hi, want)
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
		if got := (places.PostcodeQuery{Prefix: "34121", Town: typed}).TownAnswers(p); got != want {
			t.Errorf("%q: %v, want %v", typed, got, want)
		}
	}
	if !(places.PostcodeQuery{Prefix: "34121", Town: "Köln"}).TownAnswers(places.Postcode{Code: "34121"}) {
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

// FuzzParsePostcode: whatever is typed, a postcode read is three to five
// digits, and a town is read only with a whole postcode, holds no digit and
// is trimmed.
func FuzzParsePostcode(f *testing.F) {
	for _, s := range []string{"10115", "101", "34121 Kassel", "Kassel, 34121", "Dachsweg 12, 52477", "", " , "} {
		f.Add(s)
	}
	digits, digit := regexp.MustCompile(`^[0-9]{3,5}$`), regexp.MustCompile(`[0-9]`)
	f.Fuzz(func(t *testing.T, s string) {
		q, ok := places.ParsePostcode(s, 5)
		if !ok {
			if q != (places.PostcodeQuery{}) {
				t.Fatalf("ParsePostcode(%q) named none but read %+v", s, q)
			}
			return
		}
		if !digits.MatchString(q.Prefix) || q.Limit != 5 || q.Town != "" && (len(q.Prefix) != 5 || digit.MatchString(q.Town) || strings.TrimSpace(q.Town) != q.Town) {
			t.Fatalf("ParsePostcode(%q) = %+v", s, q)
		}
	})
}
