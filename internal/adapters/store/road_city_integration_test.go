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
	"github.com/mavrovde/viafrei-api/internal/runtime/wire"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// cityFamilies are the city roadworks families the regression plants,
// registered here where the test database's register does not hold them.
var cityFamilies = []string{"hh_bauweiser", "kiel_baustellen"}

// The planted places: a Hamburg street like Steinstraße and a Kiel point.
var (
	hamburg = geo.Point{Lat: 53.5508, Lon: 10.0013}
	kiel    = geo.Point{Lat: 54.3233, Lon: 10.1228}
)

// TestAPlaceListsTheCityRoadworks is the regression of a place's roadworks
// answer in a city: the platform's place answer reads Hamburg's Bauweiser
// sites and the cities' open roadworks portals around the place, with a
// window and without, and credits each to its own family; before, the
// API read neither and a Hamburg or Kiel street answered that no roadworks
// were reported. A site outside the radius, one whose works begin after the
// window, an ended one and an unreleased Bauweiser site are not listed;
// the copies of one Bauweiser site are one.
func TestAPlaceListsTheCityRoadworks(t *testing.T) {
	req.Covers(t, "FR-ROAD-003", "FR-ROAD-006")
	st, _ := private(t, citySeed()...)
	reg, err := st.Register(bounded(t))
	if err != nil {
		t.Fatal(err)
	}
	var fams []string
	for _, r := range reg {
		fams = append(fams, r.Family)
	}
	k := access.Record{Plan: access.Plan{Name: "t", UseClass: "consumer", Tier: "standard", Sources: fams, Scopes: []access.Scope{"roads", "weather"}}}
	svc := features.New(features.Repositories{Register: st, Roads: st}, wire.FeatureSettings(readerConfig(t)), time.Now)
	now := time.Now()
	window := roads.Filter{MinSeverity: roads.SeverityInfo, From: now, Until: now.Add(7 * 24 * time.Hour), Ahead: true}
	for _, c := range []struct {
		name   string
		at     geo.Point
		filter roads.Filter
		listed []string
		family string
	}{
		{"Hamburg over a window ahead", hamburg, window, []string{"roadworks:hh_bauweiser:hh-near"}, "hh_bauweiser"},
		{"Hamburg now", hamburg, roads.Filter{MinSeverity: roads.SeverityInfo}, []string{"roadworks:hh_bauweiser:hh-near"}, "hh_bauweiser"},
		{"Kiel over a window ahead", kiel, window, []string{"roadworks:kiel_baustellen:kiel-closure", "roadworks:kiel_baustellen:kiel-works"}, "kiel_baustellen"},
		{"Kiel now", kiel, roads.Filter{MinSeverity: roads.SeverityInfo}, []string{"roadworks:kiel_baustellen:kiel-closure", "roadworks:kiel_baustellen:kiel-works"}, "kiel_baustellen"},
	} {
		got, err := svc.RoadConditions(bounded(t), k, roads.AreaQuery{At: c.at, RadiusM: 3000, Filter: c.filter, Limit: 10})
		listed := ids(got.Items)
		credited := make([]string, 0, len(got.Families))
		for _, f := range got.Families {
			credited = append(credited, f.Source.Family)
		}
		if err != nil || !slices.Equal(listed, c.listed) || !slices.Contains(credited, c.family) {
			t.Errorf("%s lists %v, credits %v, want %v credited to %s: %v", c.name, listed, credited, c.listed, c.family, err)
			continue
		}
		for _, s := range got.Items {
			if s.Family != c.family || s.Location == nil || s.DistanceM == nil || *s.DistanceM > 3000 {
				t.Errorf("%s: %+v is not placed and credited as its family's site", c.name, s)
			}
		}
	}
	// The closure is the first by severity, a closure; the works stay works.
	got, err := svc.RoadConditions(bounded(t), k, roads.AreaQuery{At: kiel, RadiusM: 3000, Filter: roads.Filter{MinSeverity: roads.SeverityInfo}, Limit: 10})
	if err != nil || len(got.Items) != 2 || got.Items[0].Kind != roads.KindClosure || got.Items[1].Kind != roads.KindRoadworks ||
		got.Items[0].Headline != "Vollsperrung" || got.Items[1].Until == nil {
		t.Errorf("Kiel now: %+v: %v", got.Items, err)
	}
	// A Bauweiser site runs from the start of its first Berlin day to the
	// end of its last.
	got, err = svc.RoadConditions(bounded(t), k, roads.AreaQuery{At: hamburg, RadiusM: 3000, Filter: roads.Filter{MinSeverity: roads.SeverityInfo}, Limit: 10})
	if err != nil || len(got.Items) != 1 || got.Items[0].Until == nil || got.Items[0].Description == nil ||
		got.Items[0].Until.In(berlin(t)).Hour() != 0 || got.Items[0].From.In(berlin(t)).Hour() != 0 {
		t.Errorf("Hamburg now: %+v: %v", got.Items, err)
	}
	// A road's answer does not read them: the platform reads a city's
	// roadworks by a point alone.
	road, err := svc.MotorwayConditions(bounded(t), k, roads.CorridorQuery{Road: "B76", Direction: roads.DirectionBoth, Filter: window, Limit: 10})
	if err != nil || slices.ContainsFunc(road.Items, func(s roads.Situation) bool { return slices.Contains(cityFamilies, s.Family) }) {
		t.Errorf("a road's answer lists the city roadworks: %v: %v", ids(road.Items), err)
	}
}

// citySeed plants the city roadworks of the two places in the stores' own
// tables, and registers and freshens their families.
func citySeed() []string {
	rows := make([]string, 0, 2*len(cityFamilies)+2)
	for _, src := range cityFamilies {
		rows = append(rows, `insert into vf_seed.source (source_ref, domain, licence_code, attribution_text, terms_url, use_classes, freshness_target_s, stale_after_s, register_version)
select '`+src+`', 'roads', 'CC BY 4.0', 'Synthetic works of `+src+`.', 'https://example.org/`+src+`', '{consumer,non_commercial,commercial}', 900, 2700, current_date
where not exists (select 1 from contract_sources where source_ref = '`+src+`')`,
			`insert into vf_seed.source_freshness (source_ref, data_as_of, confirmed_at, confirm_interval_s) values ('`+src+`', now(), now(), 900)`)
	}
	berlinDay := `(now() at time zone 'Europe/Berlin')::date`
	rows = append(rows, `insert into hh_roadworks (site_id, title, released, props, geom, content_hash, first_seen_at, last_seen_at,
    source_feed, source_publisher, starts_on, ends_on, cause, scope)
  select v.id, v.title, v.released, '{}', st_setsrid(st_makepoint(v.lon, v.lat), 4326), md5(v.id), now() - interval '2 days', now(),
    'hh_bauweiser', 'Synthetic city', `+berlinDay+` + v.starts, `+berlinDay+` + v.ends, 'Leitungsbau', 'halbseitig'
  from (values ('hh-near', 'Steinstraße', true, 10.0020, 53.5510, -1, 10),
               ('hh-near-copy', 'Steinstraße', true, 10.0020, 53.5510, -1, 10),
               ('hh-later', 'Mönckebergstraße', true, 10.0030, 53.5505, 30, 40),
               ('hh-far', 'Langenhorner Chaussee', true, 10.0013, 53.6000, -1, 10),
               ('hh-unreleased', 'Spitalerstraße', false, 10.0015, 53.5509, -1, 10)) v(id, title, released, lon, lat, starts, ends)`,
		`insert into opendata_roadworks (source_feed, source_publisher, site_id, kind, title, closure, props, geom, anchor, content_hash,
    first_seen_at, last_seen_at, starts_at, ends_at, place_text)
  select 'kiel_baustellen', 'Synthetic city', v.id, 'roadworks', v.title, v.closure, '{}',
    st_makeline(st_setsrid(st_makepoint(v.lon, v.lat), 4326), st_setsrid(st_makepoint(v.lon + 0.001, v.lat), 4326)),
    st_setsrid(st_makepoint(v.lon, v.lat), 4326), md5(v.id), now() - interval '2 days', now(),
    now() + v.starts * interval '1 hour', now() + v.ends * interval '1 hour', 'Holstenstraße'
  from (values ('kiel-works', 'Leitungsarbeiten', false, 10.1240, 54.3240, -24, 480),
               ('kiel-closure', 'Vollsperrung', true, 10.1250, 54.3230, -24, 480),
               ('kiel-later', 'Fahrbahnerneuerung', false, 10.1230, 54.3235, 720, 960),
               ('kiel-ended', 'Kanalarbeiten', false, 10.1235, 54.3236, -48, -1),
               ('kiel-far', 'Ostring', false, 10.2600, 54.3233, -24, 480)) v(id, title, closure, lon, lat, starts, ends)`)
	return rows
}

// berlin is the platform's time zone.
func berlin(t *testing.T) *time.Location {
	t.Helper()
	l, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	return l
}
