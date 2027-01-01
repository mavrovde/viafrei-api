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
	if got := roads.Unplaced(items, 9); !slices.Equal(got, []geo.Point{a, b}) {
		t.Errorf("asked %v", got)
	}
	if got := roads.Unplaced(items, 1); !slices.Equal(got, []geo.Point{a}) {
		t.Errorf("asked one: %v", got)
	}
}

// The town of the nearest address is said whatever the Land; a centre that is
// only the nearest names a situation of its own Land alone.
func TestANeighboursCentreNamesNoSituation(t *testing.T) {
	req.Covers(t, "FR-ROAD-002")
	at := geo.Point{Lat: 53.49, Lon: 10.21}
	hamburg, holstein := "02", "01"
	placed := roads.Placement{From: &roads.RegisterJunction{Name: "Nord"}, To: &roads.RegisterJunction{Name: "Ost"}}
	items := func() []roads.Situation {
		return []roads.Situation{{Location: &at, State: &hamburg}, {Location: &at, State: &holstein}, {Location: &at}, {State: &holstein}, {Location: &at, State: &holstein, Place: placed}}
	}
	near := roads.NearMunicipality{Town: roads.Town{AGS: "01062060", Name: "Reinbek"}}
	address := roads.NearMunicipality{Town: roads.Town{AGS: "02000000", Name: "Hamburg"}, Inside: true, AddressFamily: "addr"}
	for name, c := range map[string]struct {
		near map[geo.Point]roads.NearMunicipality
		want []bool
		by   []string
	}{
		"the nearest centre": {map[geo.Point]roads.NearMunicipality{at: near}, []bool{false, true, false, false, false}, nil},
		"the address":        {map[geo.Point]roads.NearMunicipality{at: address}, []bool{true, true, true, false, false}, []string{"addr"}},
		"none":               {nil, make([]bool, 5), nil},
	} {
		v := items()
		by, some := roads.SetNear(v, c.near)
		if !slices.Equal(by, c.by) || some != slices.Contains(c.want, true) {
			t.Errorf("%s: by %v, some %v", name, by, some)
		}
		for i := range v {
			if (v[i].Near != nil) != c.want[i] {
				t.Errorf("%s: situation %d has %+v", name, i, v[i].Near)
			}
		}
	}
}
