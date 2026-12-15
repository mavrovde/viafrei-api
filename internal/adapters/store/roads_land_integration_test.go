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
// force by kind (the jam of three sweeps once, the roadworks published once
// per section, r1.de1 and r1.de2, once as the motorway page counts it, not
// the closure announced for later), whatever kinds the request keeps;
// a Land counts its own motorways alone; and every Autobahn item names its
// event key and the Land stored with it.
func TestALandCountsItsMotorwaysAndNamesEachSituationsLand(t *testing.T) {
	// The seed's A99 rows lie in Bavaria, stored with them.
	st, cp := private(t, append(slices.Clone(motorwaySeed[:3]), `update public.autobahn_events set land_code = '09' where road = 'A99'`)...)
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
	if got, want := p.Motorways[i].Counts, (roads.SituationCounts{Jams: 1, Roadworks: 1}); got != want {
		t.Errorf("A99 counts %+v, want %+v", got, want)
	}
	if !slices.IsSortedFunc(p.Motorways, func(a, b roads.MotorwayCount) int { return strings.Compare(a.Road, b.Road) }) {
		t.Errorf("not in road order: %+v", p.Motorways)
	}
	// The request's filters do not change the counts: closures alone count
	// the same motorways.
	closures, err := st.SituationsNear(bounded(t), roads.AreaQuery{State: "de", Filter: roads.Filter{MinSeverity: roads.SeverityInfo, Kinds: []roads.Kind{roads.KindClosure}}, Limit: 10}, fams, time.Now())
	if err != nil || !slices.Equal(closures.Motorways, p.Motorways) {
		t.Errorf("closures alone: %+v %v, want %+v", closures.Motorways, err, p.Motorways)
	}
	// A99 counts in the Land stored with its rows, in no other.
	if land == nil {
		t.Fatal("the seed's A99 rows store no Land")
	}
	other := "01"
	if *land == other {
		other = "02"
	}
	for _, c := range []struct {
		state string
		want  bool
	}{{*land, true}, {other, false}} {
		lp, err := st.SituationsNear(bounded(t), roads.AreaQuery{State: c.state, Filter: roads.Filter{MinSeverity: roads.SeverityInfo}, Limit: 10}, fams, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		j := slices.IndexFunc(lp.Motorways, func(m roads.MotorwayCount) bool { return m.Road == "A99" })
		if (j >= 0) != c.want || c.want && lp.Motorways[j] != p.Motorways[i] {
			t.Errorf("Land %s: %+v, want A99 counted %v", c.state, lp.Motorways, c.want)
		}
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
