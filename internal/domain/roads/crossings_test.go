package roads

import (
	"slices"
	"testing"
)

// The crossings are the register's junctions in road order that the read
// pairs, each once with every motorway it meets in the read's order and the
// register's kilometre; a pair at a point the register does not hold is left
// out, and a junction the register lists twice is one crossing.
func TestCrossingsFollowTheRegister(t *testing.T) {
	km3, km5 := 7.1, 21.4
	r := Register{Junctions: []RegisterJunction{
		{Code: 5, Name: "Süd", Km: &km5}, {Code: 1, Name: "Nord"}, {Code: 3, Name: "Mitte", Km: &km3}, {Code: 5, Name: "Süd"},
	}}
	row := func(code int, road string, at int, name string) CrossingRow {
		return CrossingRow{Code: code, Junction: Junction{ID: "j" + road}, Meets: JunctionRef{Road: road, Code: at}, MeetsAt: Junction{Name: name}}
	}
	got := CrossingsOf(r, []CrossingRow{
		row(3, "A5", 30, "Mitte"), row(3, "A66", 31, ""), row(5, "A7", 50, "Süd"), row(9, "A9", 90, "Fern"),
	})
	if len(got) != 2 || got[0].Km != &km5 || got[1].Km != &km3 || got[0].Junction.ID != "jA7" || got[1].Junction.ID != "jA5" {
		t.Fatalf("crossings %+v", got)
	}
	var roads []string
	for _, o := range got[1].Roads {
		roads = append(roads, o.Road)
	}
	if !slices.Equal(roads, []string{"A5", "A66"}) || got[1].Roads[1].Code != 31 || len(got[0].Roads) != 1 {
		t.Fatalf("roads %v %+v", roads, got)
	}
	if !got[1].Roads[0].Judged() || got[1].Roads[1].Judged() {
		t.Errorf("judged: %+v", got[1].Roads)
	}
	if CrossingsOf(Register{}, []CrossingRow{row(3, "A5", 30, "Mitte")}) != nil {
		t.Error("a register with no junction holds a crossing")
	}
}

func TestExitsArePlacedByTheRegister(t *testing.T) {
	k0, k1 := 0.0, 12.5
	r := Register{Junctions: []RegisterJunction{{Code: 970003, Km: &k0}, {Code: 970001, Km: &k1}, {Code: 970009}}}
	exits := []Junction{{ID: "58:1:970001"}, {ID: "58:1:970003"}, {ID: "58:1:970002"}, {ID: "58:1:970009"}}
	PlaceExits(r, exits)
	if *exits[0].Km != 12.5 || *exits[0].Order != 2 || *exits[1].Km != 0 || *exits[1].Order != 1 || exits[2].Km != nil || exits[2].Order != nil ||
		exits[3].Km != nil || *exits[3].Order != 3 {
		t.Errorf("%+v", exits)
	}
	PlaceExits(Register{}, nil)
}
