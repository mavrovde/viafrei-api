package roads_test

import (
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/weather"
)

// exitsNorth are three junctions 0.1 degrees of latitude (about 11.1 km)
// apart on one meridian.
var exitsNorth = []roads.Junction{
	{ID: "j1", Name: "Süd", Lat: 50.0, Lon: 8.0},
	{ID: "j2", Name: "Mitte", Lat: 50.1, Lon: 8.0},
	{ID: "j3", Name: "Nord", Lat: 50.2, Lon: 8.0},
}

func TestAPointIsPlacedAtItsNearestJunctionWithinReach(t *testing.T) {
	cases := []struct {
		name string
		at   geo.Point
		want int
	}{
		{"at a junction", geo.Point{Lat: 50.1, Lon: 8.0}, 1},
		{"nearer the first", geo.Point{Lat: 50.04, Lon: 8.0}, 0},
		{"just inside the reach", geo.Point{Lat: 50.2 + 0.1348, Lon: 8.0}, 2},
		{"beyond the reach", geo.Point{Lat: 50.2 + 0.1352, Lon: 8.0}, -1},
	}
	for _, c := range cases {
		if got := roads.NearestJunction(exitsNorth, c.at); got != c.want {
			t.Errorf("%s: %d, want %d (%.0f m to the last)", c.name, got, c.want, geo.MetresBetween(c.at, geo.Point{Lat: 50.2, Lon: 8.0}))
		}
	}
	tie := []roads.Junction{{ID: "w", Lat: 50, Lon: 7.9}, {ID: "e", Lat: 50, Lon: 8.1}}
	if roads.NearestJunction(tie, geo.Point{Lat: 50, Lon: 8}) != 1 {
		t.Error("halfway: the later one")
	}
	if roads.NearestJunction(nil, geo.Point{Lat: 50, Lon: 8}) != -1 {
		t.Error("no junction")
	}
}

func TestAWarningCoversTheStretchOfTheJunctionsItsPointsAreAt(t *testing.T) {
	pts := []geo.Point{{Lat: 50.2, Lon: 8.0}, {Lat: 50.01, Lon: 8.0}, {Lat: 51.0, Lon: 8.0}}
	got := roads.PlaceWarnings(roads.RoadWarnings{Exits: exitsNorth, Warnings: []roads.RoadWarning{
		{Warning: weather.Warning{ID: "dwd:1"}, Points: pts},
		{Warning: weather.Warning{ID: "dwd:2"}, Points: []geo.Point{{Lat: 50.1, Lon: 8.0}}},
		{Warning: weather.Warning{ID: "dwd:3"}, Points: []geo.Point{{Lat: 52, Lon: 8}}},
		{Warning: weather.Warning{ID: "dwd:4"}},
	}})
	if len(got) != 4 || got[0].ID != "dwd:1" || got[0].From.ID != "j1" || got[0].To.ID != "j3" || *got[0].At != pts[1] {
		t.Fatalf("first %+v", got[0])
	}
	if got[1].From.ID != "j2" || got[1].To.ID != "j2" || got[1].At.Lat != 50.1 {
		t.Errorf("one junction %+v", got[1])
	}
	if got[2].From != nil || got[2].To != nil || got[2].At == nil {
		t.Errorf("out of reach %+v", got[2])
	}
	if got[3].From != nil || got[3].At != nil {
		t.Errorf("no point %+v", got[3])
	}
	if w := roads.PlaceWarnings(roads.RoadWarnings{Warnings: []roads.RoadWarning{{Points: pts}}}); w[0].From != nil || w[0].At == nil {
		t.Errorf("no junctions %+v", w[0])
	}
}
