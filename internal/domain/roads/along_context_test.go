package roads

import (
	"slices"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
)

// Each kind's rows in the statement's order, at their nearest junction
// within reach, each family credited once; a part with none is empty; the
// border line is said where a Land with a national border is on the road.
func TestContextAlong(t *testing.T) {
	row := func(kind, family, id string, lat float64) ContextRow {
		return ContextRow{Kind: kind, Family: family, ID: id, At: geo.Point{Lat: lat, Lon: 14.4}}
	}
	r := ContextRead{
		Rows: []ContextRow{
			row(BorderKind, "bb_grenzuebergaenge", "b1", 53.3), row(BorderKind, "bb_grenzuebergaenge", "b2", 53.31),
			row(MotorwayDetourKind, "hh_bedarfsumleitungen", "d1", 50), row("traffic_signal", "x", "s", 53.3),
		},
		Lands: []string{"13", "12"},
		Exits: []Junction{{ID: "j", Name: "Pomellen", Lat: 53.3, Lon: 14.4}},
	}
	b, d := ContextAlong(r)
	if b.Outcome != OutcomeOK || len(b.Items) != 2 || b.Items[0].ID != "b1" || b.Items[1].Junction == nil || b.Items[1].Junction.Name != "Pomellen" ||
		!b.BorderLand || !slices.Equal(b.Credits, []string{"bb_grenzuebergaenge"}) {
		t.Errorf("borders %+v", b)
	}
	if d.Outcome != OutcomeOK || len(d.Items) != 1 || d.Items[0].Junction != nil || !slices.Equal(d.Credits, []string{"hh_bedarfsumleitungen"}) {
		t.Errorf("detours %+v", d)
	}
	b, d = ContextAlong(ContextRead{Lands: []string{"02", "06"}})
	if b.Outcome != OutcomeEmpty || b.BorderLand || b.Items == nil || b.Credits == nil || d.Outcome != OutcomeEmpty || d.Items == nil || d.Credits == nil {
		t.Errorf("none %+v %+v", b, d)
	}
}
