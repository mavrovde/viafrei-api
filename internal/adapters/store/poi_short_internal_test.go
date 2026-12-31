package store

import (
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// TestAShortTextIsReadByItsOwnStatement: a text's letters are counted, not its
// bytes, and only the reads that have a short text's own statement take it.
func TestAShortTextIsReadByItsOwnStatement(t *testing.T) {
	req.Covers(t, "FR-PLACE-001")
	for _, c := range []struct{ statement, text, want string }{
		{places.PoiNear, "k", "api_place_poi_near_one"}, {places.PoiAnywhere, "ж", "api_place_poi_anywhere_one"},
		{places.PoiNear, "dom", "api_place_poi_near"}, {places.PoiAnywhere, "dom", "api_place_poi_anywhere"},
		{places.PoiByPlace, "a1", "api_place_poi_by_place"}, {places.PoiNearFuzzy, "a1", "api_place_poi_near_fuzzy"},
	} {
		got, err := (&Store{}).poiStatement(t.Context(), nil, places.PoiRead{Statement: c.statement, Args: []any{c.text}})
		if err != nil || got.Name != c.want {
			t.Errorf("%s of %q is read by %s (%v), want %s", c.statement, c.text, got.Name, err, c.want)
		}
	}
}

// TestAShortReadIsMadeOfOneThatHoldsTheTextTest: a statement without the text
// test gets no short text's twin that would silently ask the same as it does.
func TestAShortReadIsMadeOfOneThatHoldsTheTextTest(t *testing.T) {
	req.Covers(t, "FR-PLACE-001")
	defer func() {
		if recover() == nil {
			t.Error("a statement without the text test got a short text's twin")
		}
	}()
	poiShort("api_place_poi_near_one", poiCategoryNearest, poiHoldsOne)
}
