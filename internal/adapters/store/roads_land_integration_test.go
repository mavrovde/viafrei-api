//go:build integration

package store_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// TestALandCountsItsMotorwaysAndNamesEachSituationsLand: a Land's answer
// (de, every Land) counts, per motorway, the Autobahn GmbH situations in
// force by kind (the jam of three sweeps once, the two roadworks sections,
// not the closure announced for later), and every Autobahn item names its
// event key and the Land stored with it.
func TestALandCountsItsMotorwaysAndNamesEachSituationsLand(t *testing.T) {
	st, cp := private(t, motorwaySeed[:3]...)
	var land *string
	ownerOf(t, cp, `select max(land_code) from public.autobahn_events where road = 'A99'`, &land)
	fams := roads.Families{Roads: families(t, st, "roads")}
	p, err := st.SituationsNear(bounded(t), roads.AreaQuery{State: "de", Filter: roads.Filter{MinSeverity: roads.SeverityInfo}, Limit: 10000}, fams, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(p.Motorways, func(m roads.MotorwayCount) bool { return m.Road == "A99" })
	if i < 0 {
		t.Fatalf("no A99 in %+v", p.Motorways)
	}
	if got, want := p.Motorways[i].Counts, (roads.SituationCounts{Jams: 1, Roadworks: 2}); got != want {
		t.Errorf("A99 counts %+v, want %+v", got, want)
	}
	if !slices.IsSortedFunc(p.Motorways, func(a, b roads.MotorwayCount) int { return strings.Compare(a.Road, b.Road) }) {
		t.Errorf("not in road order: %+v", p.Motorways)
	}
	seen := 0
	for _, v := range p.Items {
		if v.Family != "autobahn" || v.Road == nil || *v.Road != "A99" {
			continue
		}
		seen++
		if k := v.EventKey; k == nil || *k != "autobahn:autobahn#"+v.OriginKey {
			t.Errorf("%s: event key %v", v.ID, k)
		}
		if (v.State == nil) != (land == nil) || v.State != nil && *v.State != *land {
			t.Errorf("%s: Land %v, stored %v", v.ID, v.State, land)
		}
	}
	if seen == 0 {
		t.Fatal("no A99 item listed")
	}
	// A key that may not read the Autobahn family counts no motorway.
	p, err = st.SituationsNear(bounded(t), roads.AreaQuery{State: "de", Filter: roads.Filter{MinSeverity: roads.SeverityInfo}, Limit: 10},
		roads.Families{Roads: slices.DeleteFunc(slices.Clone(fams.Roads), func(f string) bool { return f == "autobahn" })}, time.Now())
	if err != nil || len(p.Motorways) != 0 {
		t.Errorf("without the family: %+v %v", p.Motorways, err)
	}
}
