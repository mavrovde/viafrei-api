package features_test

import (
	"context"
	"slices"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/ampel"
	"github.com/mavrovde/viafrei-api/internal/domain/answers"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// TestAnAnswerWithoutItsSourcesValuesIsNotComplete: a process that starts
// while the sources' values are lost cannot tell that a source with tables of
// its own belongs to the road status. The answer names it, to the key that may
// read it alone, and the lamp's sight is limited; with the values it is whole.
func TestAnAnswerWithoutItsSourcesValuesIsNotComplete(t *testing.T) {
	req.Covers(t, "FR-ROAD-003", "ENV-003")
	read := []answers.Registered{{Source: "r1", Rows: []string{answers.RowsRoadEvents}}, {Source: "r2"}, {Source: "e1"}, {Source: "w1"}}
	lost, _ := answers.NewSet(answers.Restricted(read, nil))
	whole, _ := answers.NewSet(read)
	limited := func(c []ampel.SightEntry) bool {
		return slices.Contains(c, ampel.SightEntry{Group: roads.GroupRoads, State: ampel.SightMissing})
	}
	for name, c := range map[string]struct {
		set     *answers.Set
		class   access.UseClass
		want    []string
		limited bool
	}{
		"lost":                          {lost, "consumer", []string{"r2"}, true},
		"lost, a key that may not read": {lost, "commercial", []string{}, true}, // r2 is withheld from it: partial as ever
		"whole":                         {whole, "consumer", []string{}, false},
	} {
		t.Run(name, func(t *testing.T) {
			before := answers.Use(c.set)
			t.Cleanup(func() { answers.Use(before) })
			k := key(c.class, roadsScope, "r1", "r2")
			f := &roadFake{fake: &fake{reg: roadRegister}, road: roads.Road{Ref: "A8", Class: roads.ClassMotorway}}
			on, err := roadService(f).MotorwayConditions(context.Background(), k, roads.CorridorQuery{Road: "A8", Limit: 5})
			if err != nil || !slices.Equal(on.Missing, c.want) || limited(on.Sight) != c.limited {
				t.Errorf("on a road: missing %v, sight %v, %v", on.Missing, on.Sight, err)
			}
			near, err := roadService(f).RoadConditions(context.Background(), k, roads.AreaQuery{At: geo.Point{Lat: 48, Lon: 11}, RadiusM: 1000, Limit: 5})
			if err != nil || !slices.Equal(near.Missing, c.want) || limited(near.Sight) != c.limited {
				t.Errorf("near a place: missing %v, sight %v, %v", near.Missing, near.Sight, err)
			}
		})
	}
}
