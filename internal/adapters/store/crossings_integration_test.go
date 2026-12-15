//go:build integration

package store_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// crossingPoint is a location-code point of road of subtype stcd (1 a
// motorway crossing, 2 a fork, 3 an exit) named name (an SQL literal or
// null) at longitude lon on latitude 48.7, its positive neighbour next.
func crossingPoint(road, stcd, lcd, name, lon, next string) string {
	return `(58, 1, ` + lcd + `, '22.0', 'P', 1, ` + stcd + `, '` + road + `', null, ` + name + `, ` + next + `,
	  vf_test.point(st_setsrid(st_makepoint(` + lon + `, 48.7), 4326)))`
}

// crossingWarning copies a placed warning as one more, version n, of level
// 3, in force, whose area is a square of half side half degrees about lon.
func crossingWarning(n, lon, half string) string {
	return `insert into public.weather_warnings overriding system value
	select (jsonb_populate_record(null::public.weather_warnings, to_jsonb(w) || jsonb_build_object(
	  'id', (select max(id) from public.weather_warnings) + 1, 'version', w.version + 3000 + ` + n + `, 'level', 3,
	  'valid_from', '2101-12-31T23:00:00Z', 'valid_to', null, 'closed_at', null, 'closed_reason', null, 'deleted_at', null,
	  'area', st_multi(st_envelope(st_buffer(st_setsrid(st_makepoint(` + lon + `, 48.7), 4326), ` + half + `)))::geography))).*
	from public.weather_warnings w where w.area is not null order by w.id limit 1`
}

// crossingEvent is the road operator's closure id on road at lon.
func crossingEvent(id, road, lon string) string {
	return `insert into vf_seed.traffic_event (event_id, event_kind, road_ref, road_class, location, valid_from,
    headline, source_ref, origin_key, recorded_at, changed_at, subtitle)
  values ('autobahn:` + id + `', 'closure', '` + road + `', 'motorway', st_setsrid(st_makepoint(` + lon + `, 48.7), 4326), '2102-01-01T00:00:00Z',
          'Vollsperrung', 'autobahn', '` + id + `', '2102-01-01T00:00:00Z', '2102-01-01T00:00:00Z', 'Nord -> Süd')`
}

// crossingsSeed: the A97 runs from 970004 east to 970001 west (its
// positive neighbours), so its register's order is not its codes'. Its
// interchange Kreuz Neun (970002) meets the A96 at two points of that name
// (the first by code is the one read, not the nearer) and an exit of the
// A93 and a federal road's point of that name (neither a motorway's
// interchange); its triangle (970003) meets the A95 at an unnamed point 37 m
// away; its Fernkreuz (970004) meets nothing (the A94's point is 1.5 km away
// under another name); its unnamed interchange (970005) is none. The A96's
// interchange point 960001 has a closure placed at it and one at its exit
// Weit; a closure of the A97 lies at the same point. A warning holds
// 960001, another only 960005, nearer its own point than 960001. The
// points lie in the Land 08 of the one municipality planted, whose
// messages the road operator covers; the A91 and
// the A92 meet at Fernab, more than 20 km from it, in no Land; the A91
// (a road of the operator's register by its closure near Fernab) reads it.
var crossingsSeed = []string{
	`insert into public.tmc_locations (cid, tabcd, lcd, lcl_version, class, tcd, stcd, road_number, junction_no, name, pos_off_lcd, geom) values ` +
		strings.Join([]string{
			crossingPoint("A97", "3", "970001", "'Eins'", "9.00", "null"), crossingPoint("A97", "1", "970002", "'Kreuz Neun'", "9.10", "970001"),
			crossingPoint("A97", "2", "970003", "'Dreieck'", "9.20", "970002"), crossingPoint("A97", "1", "970004", "'Fernkreuz'", "9.30", "970003"),
			crossingPoint("A97", "1", "970005", "null", "9.40", "null"),
			crossingPoint("A96", "1", "960001", "'Kreuz Neun'", "9.11", "null"), crossingPoint("A96", "1", "960005", "'Kreuz Neun'", "9.101", "null"),
			crossingPoint("A96", "3", "960007", "'Weit'", "9.40", "null"), crossingPoint("A96", "1", "960008", "'Fuenf'", "9.4005", "null"),
			crossingPoint("A95", "2", "950003", "null", "9.2005", "null"),
			crossingPoint("A94", "1", "940004", "'Anders'", "9.32", "null"),
			crossingPoint("A93", "3", "930002", "'Kreuz Neun'", "9.10", "null"),
			crossingPoint("B9", "1", "90002", "'Kreuz Neun'", "9.10", "null"),
			crossingPoint("A91", "1", "910001", "'Fernab'", "9.90", "null"), crossingPoint("A92", "1", "920001", "'Fernab'", "9.901", "null"),
		}, ", "),
	// the Land of the points: the nearest municipality's
	`insert into public.gazetteer_places (kind, name, name_norm, source_id, external_id, admin_code, population, geom)
	 values ('city', 'Kreuzstadt', 'kreuzstadt', 'bkg_gvisys', 'vfr-08999001', '08999001', 5000, st_setsrid(st_makepoint(9.15, 48.7), 4326)::geography)`,
	// the road operator covers the Land's messages
	`insert into vf_seed.message_coverage (state_code, source_ref, coverage_role, current_only) values ('08', 'autobahn', 'own', true)`,
	crossingEvent("x-at", "A96", "9.111"), crossingEvent("x-weit", "A96", "9.399"), crossingEvent("x-a97", "A97", "9.111"), crossingEvent("x-a91", "A91", "9.95"),
	crossingWarning("1", "9.11", "0.004"), crossingWarning("2", "9.101", "0.002"),
	// the road operator's family read as any registered family is: through
	// a source rule (plantRule's, in one statement)
	`do $rule$ declare d text; begin
	  select pg_get_viewdef('public.contract_source_rules'::regclass) into d;
	  execute 'create or replace view public.contract_source_rules as
	    select * from (values (0, ''^autobahn$'', false, ''public'', ''open'', null::text, null::text, null::text))
	      t(priority, pattern, excluded, audience, display_class, terms_gate, hold_reason, origin_restriction)
	    union all ' || rtrim(trim(d), ';');
	end $rule$`,
}

// crossingsNow is the instant the crossings are read at: within the half
// hour of the operator's sweep the seed's rows are stamped with.
var crossingsNow = time.Date(2102, 1, 1, 0, 10, 0, 0, time.UTC)

// TestMotorwayCrossingsAreTheInterchangesOfTheRoad: the platform's
// interchange read, in the register's order with its kilometres, and the
// lamp page of each other motorway's named point: the situations and the
// warnings placed at that point, the sources read and its Land.
func TestMotorwayCrossingsAreTheInterchangesOfTheRoad(t *testing.T) {
	req.Covers(t, "FR-ROAD-004")
	st, cp := private(t, crossingsSeed...)
	fams := roads.Families{Roads: append(families(t, st, "roads"), "autobahn"), Weather: families(t, st, "weather")}
	now := crossingsNow
	read, err := st.MotorwayCrossings(bounded(t), "A97", fams, now)
	if err != nil {
		t.Fatal(err)
	}
	var at []string
	for _, c := range read.Crossings {
		at = append(at, c.Junction.ID)
	}
	if !slices.Equal(at, []string{"58:1:970003", "58:1:970002"}) {
		t.Fatalf("crossings at %v", at)
	}
	tri, kreuz := read.Crossings[0], read.Crossings[1]
	if tri.Junction.Kind != "triangle" || kreuz.Junction.Kind != "interchange" || kreuz.Junction.Name != "Kreuz Neun" || kreuz.Junction.Lon != 9.1 ||
		tri.Km == nil || kreuz.Km == nil || *tri.Km <= 0 || *kreuz.Km <= *tri.Km {
		t.Fatalf("junctions %+v %+v", tri, kreuz)
	}
	if len(kreuz.Roads) != 1 || kreuz.Roads[0].Road != "A96" || kreuz.Roads[0].Code != 960001 || kreuz.Roads[0].At.ID != "58:1:960001" ||
		kreuz.Roads[0].At.Name != "Kreuz Neun" || kreuz.Roads[0].At.Kind != "interchange" {
		t.Fatalf("the A96 at Kreuz Neun: %+v", kreuz.Roads)
	}
	if len(tri.Roads) != 1 || tri.Roads[0].Road != "A95" || tri.Roads[0].Judged() || tri.Roads[0].At.Kind != "triangle" {
		t.Fatalf("the A95 at the triangle: %+v", tri.Roads)
	}
	// The A97 ends at Fernkreuz, 1.47 km from the A94's point: it joins
	// the A94, lit at that point.
	if len(read.Related) != 1 || read.Related[0].Kind != roads.RelatedJoins || read.Related[0].Road != "A94" || read.Related[0].There.Code != 940004 {
		t.Fatalf("related %+v", read.Related)
	}
	if _, ok := read.Pages[roads.JunctionRef{Road: "A94", Code: 940004}]; len(read.Pages) != 2 || !ok {
		t.Fatalf("pages %+v", read.Pages)
	}
	p := read.Pages[roads.JunctionRef{Road: "A96", Code: 960001}]
	if len(p.Messages) != 1 || p.Messages[0].Kind != roads.KindClosure || len(p.Warnings) != 1 || p.Warnings[0].Level != 3 || len(p.Sources) == 0 {
		t.Fatalf("the A96's page: %+v", p)
	}
	if c, ok := p.Coverage["08"]; kreuz.Roads[0].At.State == nil || *kreuz.Roads[0].At.State != "08" || !slices.Equal(p.States, []string{"08"}) || kreuz.Junction.State == nil ||
		!ok || len(p.Coverage) != 1 || !slices.Contains(c.Own, "autobahn") {
		t.Errorf("its Land: %v %v", kreuz.Roads[0].At.State, p.States)
	}
	// No weather family: no warning read.
	read, err = st.MotorwayCrossings(bounded(t), "A97", roads.Families{Roads: fams.Roads}, now)
	if err != nil || len(read.Pages) != 2 || read.Pages[roads.JunctionRef{Road: "A96", Code: 960001}].Warnings != nil {
		t.Fatalf("no weather: %+v %v", read.Pages, err)
	}
	// Seen from the A96: both its points of Kreuz Neun meet the A97 at
	// 970002, whose page (its closure at its own point) is read once; its
	// Fuenf meets the A97's unnamed point, which has no page. Its points lie
	// apart, the A93's exit at Kreuz Neun bridging them: a related
	// motorway (an exit meets no interchange), with its own page.
	read, err = st.MotorwayCrossings(bounded(t), "A96", fams, now)
	if err != nil || len(read.Crossings) != 3 || len(read.Pages) != 2 || len(read.Related) != 1 || read.Related[0].Kind != roads.RelatedBridge ||
		read.Related[0].Road != "A93" {
		t.Fatalf("from the A96: %+v %d %v", read.Related, len(read.Pages), err)
	}
	for i, code := range []int{970002, 970002, 970005} {
		if o := read.Crossings[i].Roads; len(o) != 1 || o[0].Road != "A97" || o[0].Code != code {
			t.Errorf("from the A96, %d: %+v", i, o)
		}
	}
	if m := read.Pages[roads.JunctionRef{Road: "A97", Code: 970002}].Messages; len(m) != 1 {
		t.Errorf("the A97's page: %+v", m)
	}
	// A point in no Land: its page reads no Land's coverage.
	read, err = st.MotorwayCrossings(bounded(t), "A91", fams, now)
	if err != nil || len(read.Crossings) != 1 || read.Crossings[0].Junction.State != nil {
		t.Fatalf("Fernab: %+v %v", read, err)
	}
	if p := read.Pages[roads.JunctionRef{Road: "A92", Code: 920001}]; p.States == nil || len(p.States) != 0 || len(p.Coverage) != 0 || len(p.Sources) == 0 ||
		len(p.Messages) != 0 {
		t.Errorf("Fernab's page: %+v", p)
	}
	// A road with no crossing reads only its related motorway's page: the
	// A97, whose end the A94's one point is near, at Fernkreuz.
	if read, err = st.MotorwayCrossings(bounded(t), "A94", fams, now); err != nil || len(read.Crossings) != 0 || len(read.Pages) != 1 ||
		len(read.Related) != 1 || read.Related[0].Kind != roads.RelatedSpur || read.Related[0].There.Code != 970004 {
		t.Fatalf("none: %+v %d %v", read.Related, len(read.Pages), err)
	}
	// Every statement of the read failing fails it: the road's register,
	// the interchanges, and each of the pages' reads.
	fst, f := faultyOn(t, cp.ReaderURL)
	call := func(ctx context.Context, s *store.Store) error {
		_, err := s.MotorwayCrossings(ctx, "A97", fams, now)
		return err
	}
	failEnds(t, fst, f, "MotorwayCrossings", call)
	for _, name := range []string{"api_motorway_crossings", "api_crossing_lamp_messages", "api_crossing_lamp_warnings", "api_road_sources", "api_road_coverage"} {
		t.Run(name, func(t *testing.T) {
			f.armNamed(name)
			ctx, cancel := context.WithTimeout(context.Background(), testBound)
			defer cancel()
			err := call(ctx, fst)
			fired := f.hasFired()
			f.arm(0)
			if !fired || err == nil {
				t.Errorf("%s failed (%v) and the read answered %v", name, fired, err)
			}
		})
	}
}

// TestTheCatalogueNamesTheMotorwaysEachOneMeets: the platform's catalogue
// connections (MOTORWAY_INTERCHANGES_SQL): a road meets another at an
// interchange or triangle point of the same name within 3 km, or any within
// 200 m; a junction, a federal road or a point of another name farther off
// meets none. Symmetric, in road order, on the list and on one road.
func TestTheCatalogueNamesTheMotorwaysEachOneMeets(t *testing.T) {
	req.Covers(t, "FR-ROAD-004")
	st, _ := private(t, crossingsSeed...)
	ms, _, _, err := st.Motorways(bounded(t), roads.CatalogueQuery{Limit: 200}, nil, crossingsNow)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, m := range ms {
		got[m.Road] = strings.Join(m.Meets, ",")
		if m.Meets == nil {
			t.Errorf("%s: nil meets", m.Road)
		}
	}
	for road, want := range map[string]string{"A97": "A95,A96", "A96": "A97", "A95": "A97", "A94": "", "A93": "", "A91": "A92", "A92": "A91"} {
		if g, ok := got[road]; !ok || g != want {
			t.Errorf("%s meets %q (listed %v), want %q", road, g, ok, want)
		}
	}
	one, _, _, err := st.Motorways(bounded(t), roads.CatalogueQuery{Road: "A97", Limit: 200}, nil, crossingsNow)
	if err != nil || len(one) != 1 || !slices.Equal(one[0].Meets, []string{"A95", "A96"}) {
		t.Fatalf("one road: %+v %v", one, err)
	}
	// Its exits are placed along it by its register: the four named ones in
	// the order of the road from 1, each kilometre at least the one before.
	byOrder := map[int]float64{}
	for _, e := range one[0].Exits {
		if e.Order == nil || e.Km == nil {
			t.Errorf("%s %s unplaced", e.ID, e.Name)
			continue
		}
		byOrder[*e.Order] = *e.Km
	}
	if len(byOrder) != 4 || byOrder[1] != 0 {
		t.Errorf("orders %v", byOrder)
	}
	for o := 2; o <= 4; o++ {
		if byOrder[o] <= byOrder[o-1] {
			t.Errorf("km at %d: %v", o, byOrder)
		}
	}
	every, _, _, err := st.Motorways(bounded(t), roads.CatalogueQuery{Limit: 200, WithExits: true}, nil, crossingsNow)
	for _, m := range every {
		if m.Road == "A97" && (err != nil || !slices.EqualFunc(m.Exits, one[0].Exits, func(a, b roads.Junction) bool { return a.ID == b.ID && *a.Order == *b.Order && *a.Km == *b.Km })) {
			t.Errorf("every road's A97 %+v: %v", m.Exits, err)
		}
	}
}

// An interchange's points as the national read joins them: Kreuz Neun of
// the A97 is the A96's two points of that name and its own (not the A93's
// exit nor the federal road's point); from the A96 it is the same three;
// the triangle is its own point and the A95's unnamed one; the Fernkreuz
// itself alone; a point the list does not hold none.
func TestMotorwayInterchangeJoinsThePointsOfOneInterchange(t *testing.T) {
	st, pdb := private(t, crossingsSeed...)
	type pt struct {
		road string
		code int
		name string
	}
	read := func(road string, code int) []pt {
		t.Helper()
		ps, err := st.MotorwayInterchange(bounded(t), road, code)
		if err != nil {
			t.Fatal(err)
		}
		out := []pt{}
		for _, p := range ps {
			out = append(out, pt{p.Road, p.Code, p.Name})
		}
		return out
	}
	neun := []pt{{"A96", 960001, "Kreuz Neun"}, {"A96", 960005, "Kreuz Neun"}, {"A97", 970002, "Kreuz Neun"}}
	for _, c := range []struct {
		road string
		code int
		want []pt
	}{
		{"A97", 970002, neun}, {"A96", 960005, neun},
		{"A97", 970003, []pt{{"A95", 950003, ""}, {"A97", 970003, "Dreieck"}}},
		{"A97", 970004, []pt{{"A97", 970004, "Fernkreuz"}}},
		{"A91", 910001, []pt{{"A91", 910001, "Fernab"}, {"A92", 920001, "Fernab"}}},
		{"A97", 999999, []pt{}},
	} {
		if got := read(c.road, c.code); !slices.Equal(got, c.want) {
			t.Errorf("%s %d: %v, want %v", c.road, c.code, got, c.want)
		}
	}
	fst, f := faultyOn(t, pdb.ReaderURL)
	failEach(t, fst, f, "MotorwayInterchange", func(ctx context.Context, s *store.Store) error {
		_, err := s.MotorwayInterchange(ctx, "A97", 970002)
		return err
	})
}

// TestAJunctionsLampPlacesASituationFarAlongItsRoad: a junction's lamp
// places every situation of its road whose nearest junction it is within
// the reach, however far: the rows kept near the junctions asked
// (trafficEventsNearJunctions) are those the reach holds. A hazard 3.6 km
// east of the A97's Kreuz Neun (970002), nearer it than the triangle
// (970003), lights its page beside the closure at its point.
func TestAJunctionsLampPlacesASituationFarAlongItsRoad(t *testing.T) {
	req.Covers(t, "FR-ROAD-004")
	st, _ := private(t, append(slices.Clone(crossingsSeed),
		landEvent("x-far", "hazard", "A97", "motorway", "08", "9.149", "48.7", "2102-01-01T00:00:00Z", "null"))...)
	fams := roads.Families{Roads: append(families(t, st, "roads"), "autobahn")}
	read, err := st.MotorwayCrossings(bounded(t), "A96", fams, crossingsNow)
	if err != nil {
		t.Fatal(err)
	}
	var heads []string
	for _, m := range read.Pages[roads.JunctionRef{Road: "A97", Code: 970002}].Messages {
		heads = append(heads, m.Headline)
	}
	slices.Sort(heads)
	if !slices.Equal(heads, []string{"Meldung", "Vollsperrung"}) {
		t.Fatalf("the A97's page at Kreuz Neun: %v", heads)
	}
}
