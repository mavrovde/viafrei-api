//go:build integration

package store_test

import (
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/fixtures"
	"github.com/mavrovde/viafrei-api/internal/runtime/wire"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// aheadSources are the Land roadworks families the regression reads, each
// made fresh and holding one site in the window; unregistered are those the
// test database's register does not hold, registered here.
var (
	aheadSources = []string{"bemas_bw", "roadworks_he", "roadworks_ald_th"}
	unregistered = []string{"roadworks_he", "roadworks_ald_th"}
)

// TestAWindowAheadListsTheLandsWorks is the regression of the
// roadworks-ahead answer off the motorways: over a dated window, a federal
// road's, a state road's and a place's works of the Länder's roadworks
// families are listed and credited, read with the configured families of
// each (the defaults), as the platform's roadworks-ahead answer reads them;
// before, every window ahead read the motorway planning families alone and
// answered that no roadworks were reported, the lamp amber for a sight it
// never needed. A motorway's planning site on the federal road is not read
// there.
func TestAWindowAheadListsTheLandsWorks(t *testing.T) {
	req.Covers(t, "FR-ROAD-003", "FR-ROAD-006")
	rows := make([]string, 0, len(aheadSources)+len(unregistered)+1)
	for _, src := range unregistered {
		rows = append(rows, `insert into vf_seed.source (source_ref, domain, licence_code, attribution_text, terms_url, use_classes, freshness_target_s, stale_after_s, register_version)
values ('`+src+`', 'roads', 'CC BY 4.0', 'Synthetic works of `+src+`.', 'https://example.org/`+src+`', '{consumer,non_commercial,commercial}', 900, 2700, current_date)`)
	}
	for _, src := range aheadSources {
		rows = append(rows,
			`insert into vf_seed.source_freshness (source_ref, data_as_of, confirmed_at, confirm_interval_s) values ('`+src+`', now(), now(), 900)`)
	}
	rows = append(rows, `insert into vf_seed.traffic_event (event_id, event_kind, road_ref, road_class, location, valid_from, valid_to, source_ref,
    origin_key, published_at, recorded_at, changed_at)
  select v.id, 'roadworks', v.road, v.class, st_setsrid(st_makepoint(v.lon, v.lat), 4326), now() + interval '1 day', now() + interval '3 days',
    v.src, substr(v.id, 11), now(), now(), now()
  from (values ('`+fixtures.PlantedEvent("ahead-b27-bw")+`', 'B 27', 'federal', 9.18, 48.78, 'bemas_bw'),
               ('`+fixtures.PlantedEvent("ahead-b27-he")+`', 'B 27', 'federal', 9.68, 50.55, 'roadworks_he'),
               ('`+fixtures.PlantedEvent("ahead-b27-bast")+`', 'B 27', 'federal', 9.20, 48.80, '`+fixtures.PlannedWorksFamily+`'),
               ('`+fixtures.PlantedEvent("ahead-l1025")+`', 'L 1025', 'state', 10.95, 50.98, 'roadworks_ald_th'),
               ('`+fixtures.PlantedEvent("ahead-place")+`', null, null, 8.6821, 50.1109, 'roadworks_he')) v(id, road, class, lon, lat, src)`)
	st, _ := private(t, rows...)
	reg, err := st.Register(bounded(t))
	if err != nil {
		t.Fatal(err)
	}
	var fams []string
	for _, r := range reg {
		fams = append(fams, r.Family)
	}
	for _, src := range aheadSources {
		if !slices.Contains(access.Answering(reg, "roads"), src) {
			t.Fatalf("%s is no roads family of the register", src)
		}
	}
	k := access.Record{Plan: access.Plan{Name: "t", UseClass: "consumer", Tier: "standard", Sources: fams, Scopes: []access.Scope{"roads", "weather"}}}
	svc := features.New(features.Repositories{Register: st, Roads: st}, wire.FeatureSettings(readerConfig(t)), time.Now)
	now := time.Now()
	window := roads.Filter{MinSeverity: roads.SeverityInfo, From: now, Until: now.Add(7 * 24 * time.Hour), Ahead: true}
	credits := func(c features.Conditions) []string {
		var out []string
		for _, f := range c.Families {
			out = append(out, f.Source.Family)
		}
		return out
	}
	for _, c := range []struct {
		road    string
		listed  []string
		credits []string
	}{
		{"B27", []string{fixtures.PlantedEvent("ahead-b27-bw"), fixtures.PlantedEvent("ahead-b27-he")}, []string{"bemas_bw", "roadworks_he"}},
		{"L1025", []string{fixtures.PlantedEvent("ahead-l1025")}, []string{"roadworks_ald_th"}},
	} {
		got, err := svc.MotorwayConditions(bounded(t), k, roads.CorridorQuery{Road: c.road, Direction: roads.DirectionBoth, Filter: window, Limit: 10})
		listed := ids(got.Items)
		slices.Sort(listed)
		// The road status beside the list credits the families it read
		// (MotorwayConditions); the list's own are credited among them.
		credited := credits(got)
		if err != nil || !slices.Equal(listed, c.listed) || slices.ContainsFunc(c.credits, func(f string) bool { return !slices.Contains(credited, f) }) {
			t.Errorf("%s over a window ahead lists %v, credits %v, want %v credited to %v: %v", c.road, listed, credited, c.listed, c.credits, err)
		}
		for _, s := range got.Sight {
			if s.Group != roads.GroupRoads {
				t.Errorf("%s: the lamp of a window ahead sees %+v, a group it does not read", c.road, s)
			}
		}
	}
	got, err := svc.RoadConditions(bounded(t), k, roads.AreaQuery{At: geo.Point{Lon: 8.6821, Lat: 50.1109}, RadiusM: 500, Filter: window, Limit: 10})
	if err != nil || !slices.Equal(ids(got.Items), []string{fixtures.PlantedEvent("ahead-place")}) || !slices.Contains(credits(got), "roadworks_he") {
		t.Errorf("a place over a window ahead lists %v, credits %v: %v", ids(got.Items), credits(got), err)
	}
}
