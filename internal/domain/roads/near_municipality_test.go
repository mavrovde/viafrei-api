package roads_test

import (
	"slices"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

func TestOnlyAnUnplacedPointAsksAMunicipality(t *testing.T) {
	req.Covers(t, "FR-ROAD-002")
	a, b := geo.Point{Lat: 52, Lon: 9}, geo.Point{Lat: 50, Lon: 8}
	items := []roads.Situation{
		{ID: "1", Location: &a}, {ID: "2"}, {ID: "3", Location: &a}, {ID: "4", Location: &b},
		{ID: "5", Location: &b, Place: roads.Placement{From: &roads.RegisterJunction{Name: "Nord"}, To: &roads.RegisterJunction{Name: "Ost"}}},
	}
	if got := roads.Unplaced(items); !slices.Equal(got, []geo.Point{a, b}) {
		t.Errorf("asked %v", got)
	}
	if roads.SetNear(items, nil) {
		t.Error("none near, and one is set")
	}
	if !roads.SetNear(items, map[geo.Point]roads.NearMunicipality{a: {DistanceM: 7}}) {
		t.Error("one near, and none is set")
	}
	for i, v := range items {
		if (v.Near != nil) != (i == 0 || i == 2) {
			t.Errorf("%s: %+v", v.ID, v.Near)
		}
	}
}
