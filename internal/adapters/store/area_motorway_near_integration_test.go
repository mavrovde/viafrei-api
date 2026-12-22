//go:build integration

package store_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// The situations near a point keep a motorway row by its point's distance
// alone: the motorway rows are narrowed to the radius's box before their
// situations are built (motorwayNear), and the box drops none the radius
// keeps. The seed's eleven points lie 0.01° (1.11 km) apart northwards of
// 47.6, 7.7: 5 km keeps the four nearest, 1.2 km the first, 20 km all.
func TestTheAreasMotorwayRowsAreKeptByTheirDistanceAlone(t *testing.T) {
	st, _ := private(t, autobahnListSeed...)
	now := time.Now()
	fams := roads.Families{Roads: []string{"autobahn"}}
	for _, c := range []struct {
		radius int
		want   []string
	}{
		{1200, []string{"c1"}},
		{5000, []string{"c1", "c2", "c3", "c4"}},
		{20000, []string{"b1", "b2", "b3", "c1", "c2", "c3", "c4", "c5", "c6", "r1", "w1"}},
	} {
		p, err := st.SituationsNear(bounded(t), roads.AreaQuery{At: geo.Point{Lat: 47.6, Lon: 7.7}, RadiusM: c.radius,
			Filter: roads.Filter{MinSeverity: roads.SeverityInfo}, Limit: 50}, fams, now)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, s := range p.Items {
			if id, ok := strings.CutPrefix(s.ID, "autobahn:"); ok {
				got = append(got, id)
			}
		}
		slices.Sort(got)
		if !slices.Equal(got, c.want) {
			t.Errorf("within %d m: %v, want %v", c.radius, got, c.want)
		}
		// The lamp reads the same situations, each by its own headline.
		var said []string
		for _, m := range p.Messages {
			if _, id, ok := strings.Cut(m.Headline, "A991 | "); ok {
				said = append(said, id)
			}
		}
		slices.Sort(said)
		if !slices.Equal(said, c.want) {
			t.Errorf("the lamp within %d m: %v, want %v", c.radius, said, c.want)
		}
	}
}
