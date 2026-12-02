package features_test

import (
	"context"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// marked is each family's AnsweredLive and Labels, by name.
func marked(fams []provenance.Family) map[string][2]bool {
	out := map[string][2]bool{}
	for _, f := range fams {
		out[f.Source.Family] = [2]bool{f.AnsweredLive, f.Labels}
	}
	return out
}

// A charging list whose points carry a live report states that report's
// family as answered live, for meta.asOf; the site register, and a family
// whose report is past its limit, are not (#305). The fake's families have
// no threshold, so a report counts live at its own instant only.
func TestChargingAsOfIsTheLiveReports(t *testing.T) {
	req.Covers(t, "ENV-004")
	live := energy.Site{ID: "a", Family: "e1", Points: []energy.ChargePoint{
		{Availability: &energy.Availability{State: energy.StateAvailable, ObservedAt: now, Family: "e2"}}}}
	old := energy.Site{ID: "b", Family: "e1", Points: []energy.ChargePoint{
		{Availability: &energy.Availability{State: energy.StateAvailable, ObservedAt: now.Add(-2 * time.Hour), Family: "p1"}}}}
	k := key("consumer", allScopes, everything...)
	a, err := service(&fake{sites: []energy.Site{live, old}}, nil).Charging(context.Background(), k, energy.Query{Limit: 5, Filter: energy.Filter{StatusMaxAge: time.Hour}})
	if err != nil {
		t.Fatal(err)
	}
	if m := marked(a.Families); !m["e2"][0] || m["e1"][0] || m["p1"][0] {
		t.Errorf("answered live %v", m)
	}
	// The site read, one site with its live report.
	a, err = service(&fake{sites: []energy.Site{live}}, nil).ChargingSite(context.Background(), k, "e2:a", time.Hour)
	if m := marked(a.Families); err != nil || !m["e2"][0] || m["e1"][0] {
		t.Errorf("the site: answered live %v, %v", m, err)
	}
}

// Only the free sites kept: a family is live by the reports of the sites
// the answer states, not of a site it only examined and dropped (#305).
func TestChargingOnlyAvailableAsOfIsTheKeptReports(t *testing.T) {
	req.Covers(t, "ENV-004")
	report := func(id, fam, by string, s energy.State) energy.Site {
		return energy.Site{ID: id, Family: fam, Points: []energy.ChargePoint{{Availability: &energy.Availability{State: s, ObservedAt: now, Family: by}}}}
	}
	sites := []energy.Site{report("kept", "e2", "e1", energy.StateAvailable), report("dropped", "e1", "e2", energy.StateOccupied)}
	q := energy.Query{Limit: 5, Filter: energy.Filter{OnlyAvailable: true, StatusMaxAge: time.Hour}}
	a, err := service(&fake{sites: sites}, nil).Charging(context.Background(), key("consumer", allScopes, everything...), q)
	if m := marked(a.Families); err != nil || len(a.Items) != 1 || !m["e1"][0] || m["e2"][0] {
		t.Errorf("answered live %v, items %d, %v", m, len(a.Items), err)
	}
}

// The charging places read states as answered live the status source whose
// fresh state a place carries; with only a stale state, none (#305).
func TestChargingPlacesAsOfIsTheLiveStatusSource(t *testing.T) {
	req.Covers(t, "ENV-004")
	k := key("commercial", []access.Scope{"energy"}, "op", "lsr", "st")
	q := features.PlaceQuery{At: cpCentre, RadiusM: 5000, Limit: 5}
	a, err := cpService(&cpFake{recs: cpRecords()[:1]}).ChargingPlaces(context.Background(), k, q)
	if m := marked(a.Families); err != nil || !m["st"][0] || m["op"][0] {
		t.Errorf("fresh: answered live %v, %v", m, err)
	}
	stale := cpRecords()[:1]
	observed := now.Add(-time.Hour)
	stale[0].Points = []energy.PlacePoint{{StatusSource: cpStr("st"), Status: cpStr("available"), ObservedAt: &observed}}
	a, err = cpService(&cpFake{recs: stale}).ChargingPlaces(context.Background(), k, q)
	if m := marked(a.Families); err != nil || m["st"][0] || m["op"][0] {
		t.Errorf("stale: answered live %v, %v", m, err)
	}
}

// The gazetteer that names a place's district labels the place: its load
// does not stand for the place's own; a family that also lists a place is
// no label (#305).
func TestPlacesAsOfLeavesTheDistrictsGazetteerOut(t *testing.T) {
	req.Covers(t, "ENV-004")
	k := key("commercial", []access.Scope{"places"}, "pl", "st")
	f := &fake{place: places.Place{ID: "x", Family: "pl", KreisFamily: "st"}}
	a, err := service(f, nil).Places(context.Background(), k, places.Query{Text: "nn", Limit: 1})
	if m := marked(a.Families); err != nil || !m["st"][1] || m["pl"][1] {
		t.Errorf("labels %v, %v", m, err)
	}
	f = &fake{place: places.Place{ID: "x", Family: "st", KreisFamily: "st"}}
	a, err = service(f, nil).Places(context.Background(), k, places.Query{Text: "nn", Limit: 1})
	if m := marked(a.Families); err != nil || m["st"][1] {
		t.Errorf("a listing family: labels %v, %v", m, err)
	}
}

// The register that names a railway station, the district that places a
// station and the gazetteer that names its town label the timetable's
// stations: their loads do not stand for the stations' own (#305).
func TestStationsAsOfLeavesTheirLabelsOut(t *testing.T) {
	req.Covers(t, "ENV-004")
	p, g, nm := "p1", "g1", "Frankfurt (Main) Hbf"
	k := key("commercial", []access.Scope{"transit"}, "t1")
	f := &trFake{stations: []transit.Station{{ID: "a", Family: "t1", PlacedBy: &p, InTown: true, TownBy: &g}}}
	a, err := trService(f).Stations(context.Background(), k, transit.Query{Text: "town nam", Limit: 5})
	if m := marked(a.Families); err != nil || !m["p1"][1] || !m["g1"][1] || m["t1"][1] {
		t.Errorf("placed: labels %v, %v", m, err)
	}
	reg := "t2"
	k = key("consumer", []access.Scope{"transit"}, "t1", "t2")
	f = &trFake{stations: []transit.Station{{ID: "a", Name: "Frankfurt Hbf", Family: "t1", RegisterName: &nm, RegisterBy: &reg}}}
	a, err = trService(f).Stations(context.Background(), k, transit.Query{Railway: true, Limit: 5})
	if m := marked(a.Families); err != nil || !m["t2"][1] || m["t1"][1] {
		t.Errorf("named: labels %v, %v", m, err)
	}
}
