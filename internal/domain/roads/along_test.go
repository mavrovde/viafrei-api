package roads

import (
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/places"
)

func TestTownClassesFollowThePopulation(t *testing.T) {
	n := func(v int) *int { return &v }
	if TownClass(n(100_000)) != "big" || TownClass(n(99_999)) != "mid" || TownClass(n(20_000)) != "mid" || TownClass(n(19_999)) != "small" || TownClass(nil) != "small" {
		t.Error("the classes")
	}
}

// The towns card's order: each town at its junction of the register, in the
// order of the road, then the larger first, then by key; a junction the
// register does not hold leaves its town out.
func TestTownsAlongFollowTheRoad(t *testing.T) {
	n := func(v int) *int { return &v }
	s := func(v string) *string { return &v }
	k0, k1, no := 0.0, 7.5, "12"
	r := Register{Junctions: []RegisterJunction{{Code: 30, Name: "Erste", Km: &k0, Lat: 50, Lon: 8}, {Code: 10, No: &no, Name: "Zweite", Km: &k1, Lat: 50.1, Lon: 8.1}}}
	town := func(key string, pop *int, code int) AlongPlace {
		return AlongPlace{Place: places.Place{OfficialKey: s(key), Population: pop}, ExitCode: code}
	}
	got := AlongInRoadOrder(r, []AlongPlace{
		town("00000004", n(500_000), 10), town("00000003", nil, 30), town("00000002", n(9), 30), town("00000001", n(9), 30), town("00000009", n(1), 99),
	})
	var keys []string
	for _, p := range got {
		keys = append(keys, *p.Place.OfficialKey)
	}
	if len(keys) != 4 || keys[0] != "00000001" || keys[1] != "00000002" || keys[2] != "00000003" || keys[3] != "00000004" {
		t.Fatalf("order %v", keys)
	}
	e := got[3].Exit
	if e.ID != "58:1:10" || e.Name != "Zweite" || *e.Number != "12" || *e.Km != 7.5 || *e.Order != 2 || e.Kind != "junction" || e.Lat != 50.1 || e.Lon != 8.1 {
		t.Errorf("exit %+v", e)
	}
	if *got[0].Exit.Order != 1 || got[0].Exit.Number != nil {
		t.Errorf("first exit %+v", got[0].Exit)
	}
	// Two register entries of one code: the first is the town's.
	r.Junctions = append(r.Junctions, RegisterJunction{Code: 30, Name: "Wieder"})
	if got := AlongInRoadOrder(r, []AlongPlace{town("00000001", nil, 30)}); got[0].Exit.Name != "Erste" {
		t.Errorf("repeated code %+v", got[0].Exit)
	}
	// A town without a key sorts first among equals.
	if got := AlongInRoadOrder(r, []AlongPlace{town("00000001", nil, 30), {ExitCode: 30}}); got[0].Place.OfficialKey != nil {
		t.Errorf("no key %+v", got)
	}
	if got := AlongInRoadOrder(Register{}, nil); len(got) != 0 {
		t.Errorf("none %v", got)
	}
	lamp := LampRed
	if l := (AlongPlace{Roads: []NeighbourRoad{{Road: "A1", Lamp: &lamp}}}).Neighbour().Lamp(); l == nil || *l != LampRed {
		t.Errorf("lamp %v", l)
	}
}
