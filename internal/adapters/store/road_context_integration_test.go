//go:build integration

package store_test

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/answers"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// contextAt is a point in the North Sea no fixture row is near.
var contextAt = geo.Point{Lat: 54.7, Lon: 4.7}

// contextNearSeed: a street of the winter service in two pieces and two
// other streets, a detour running now, one not begun and one ended, and the
// traffic cameras, one closed and one 11 km off.
var contextNearSeed = []string{
	`insert into public.feed_catalog (feed_key, provider, display_name, licence_id, cadence_s) select k, 'p', k, (select licence_id from public.feed_catalog limit 1), 3600
	   from unnest(array['ctx_near', 'hh_verkehrskameras']) k on conflict (feed_key) do update set cadence_s = 3600, closed_at = null`,
	`insert into control.feed_state (ledger, key, updated_at, last_success_at) select 'feed', k, now(), now() from unnest(array['ctx_near', 'hh_verkehrskameras']) k
	   on conflict (ledger, key) do update set last_success_at = excluded.last_success_at`,
	`insert into public.road_context_features (source_feed, source_publisher, feature_id, kind, variant, name, props, geom, anchor, content_hash, first_seen_at, last_seen_at, provider_updated_at)
	 select 'ctx_near', 'p', v.id, v.kind, v.variant, v.name, v.props::jsonb, g.g, g.g, v.id, now(), '2026-11-10T04:00:00Z', case when v.id = 'd1' then timestamptz '2026-03-02T00:00:00Z' end
	   from (values ('w1', 'winter_service', 'priority_2', 'Ring', '{}', 0.001), ('w2', 'winter_service', 'priority_1', 'Ring', '{}', 0.004), ('w3', 'winter_service', 'priority_2', 'Gasse', '{}', 0.0005),
	                ('w4', 'winter_service', 'priority_2', 'Weit', '{}', 0.02), ('d1', 'detour', 'cars', 'B 5', '{"valid_from": "2020-01-01", "valid_to": "2999-12-31", "extra_km": 9.1}', 0.001),
	                ('d2', 'detour', 'cars', 'B 6', '{"valid_from": "2999-01-01"}', 0.001), ('d3', 'detour', 'cars', 'B 7', '{"valid_to": "2020-01-01"}', 0.001)) v(id, kind, variant, name, props, d)
	  cross join lateral (select st_setsrid(st_makepoint(4.7, 54.7 + v.d), 4326) g) g`,
	`insert into public.hh_cameras (camera_id, location_label, geom, first_seen_at, last_seen_at, provider_updated_at, closed_at, source_feed, source_publisher)
	 select v.id, v.id, st_setsrid(st_makepoint(4.7, 54.7 + v.d), 4326), now(), '2026-11-10T04:00:00Z', case when v.id = 'k2' then timestamptz '2026-03-02T00:00:00Z' end, v.closed, 'hh_verkehrskameras', 'p'
	   from (values ('k1', 0.002, null::timestamptz), ('k2', 0.001, null), ('k3', 0.0001, now()), ('k4', 0.1, null)) v(id, d, closed)`,
}

func contextQuery(now time.Time) roads.ContextQuery {
	return roads.ContextQuery{At: contextAt, Now: now, Limit: 5, CameraM: 5000, Rules: roads.ContextNearRules(roads.ContextRadii{WinterService: 1000, LoadingZone: 300, PedestrianZone: 500, TrafficSignal: 500, BorderCrossing: 25000, WorksDetour: 1500, MotorwayDetour: 1500})}
}

func TestRoadContextReadsEachKindAndTheCameras(t *testing.T) {
	req.Covers(t, "FR-ROAD-002")
	st, cp := private(t, contextNearSeed...)
	now, fams := time.Now(), []string{"ctx_near", "hh_verkehrskameras"}
	got, err := st.RoadContext(bounded(t), contextQuery(now), fams)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, r := range got.Rows {
		ids = append(ids, r.Kind+" "+r.ID)
	}
	// The kinds in the rules' order; the Ring once, by its first-priority
	// piece, before the nearer second-priority street; the detours not begun
	// and ended left out.
	if !slices.Equal(ids, []string{"detour d1", "winter_service w2", "winter_service w3"}) {
		t.Fatalf("rows %q", ids)
	}
	if d := got.Rows[0]; *d.Fact("valid_to") != "2999-12-31" || d.Facts["extra_km"] != 9.1 || *d.Name != "B 5" || d.Family != "ctx_near" || d.DistanceM < 100 || d.DistanceM > 120 || d.ProviderUpdatedAt == nil || !d.ProviderUpdatedAt.Equal(time.Date(2026, 3, 2, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("detour %+v", d)
	}
	if w := got.Rows[1]; w.Total != 2 || w.Variants["priority_1"] != 1 || w.Variants["priority_2"] != 1 || !w.SeenAt.Equal(time.Date(2026, 11, 10, 4, 0, 0, 0, time.UTC)) || w.ProviderUpdatedAt != nil || !w.ReadAt.After(w.SeenAt.Add(24*time.Hour)) {
		t.Errorf("winter %+v", w)
	}
	if c := got.Cameras; len(c) != 2 || c[0].ID != "k2" || c[1].ID != "k1" || got.CamerasTotal != 2 || *c[0].Label != "k2" || c[0].DistanceM < 100 || c[0].DistanceM > 120 || c[0].SeenAt.Location() != time.UTC ||
		!c[0].ReadAt.After(c[0].SeenAt.Add(24*time.Hour)) || c[1].ProviderUpdatedAt != nil || c[0].ProviderUpdatedAt == nil || !c[0].ProviderUpdatedAt.Equal(time.Date(2026, 3, 2, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("cameras %+v of %d", c, got.CamerasTotal)
	}
	// Where a kind counts its entries, each part is one.
	each := contextQuery(now)
	for i := range each.Rules {
		each.Rules[i].CountNamed = false
	}
	if got, err := st.RoadContext(bounded(t), each, fams); err != nil || got.Rows[1].Total != 3 || got.Rows[1].Variants["priority_2"] != 2 {
		t.Errorf("each part %+v %v", got, err)
	}
	// The limit bounds each list, not its total.
	q := contextQuery(now)
	q.Limit = 1
	if got, err = st.RoadContext(bounded(t), q, fams); err != nil || len(got.Rows) != 2 || len(got.Cameras) != 1 || got.CamerasTotal != 2 || got.Rows[1].Total != 2 {
		t.Errorf("limit %+v %v", got, err)
	}
	// One street, however its name is written: its total counts it alone,
	// and the other kinds hold none of that name.
	for _, asked := range []string{"Gasse", "GÄSSE", " gasse "} {
		q := contextQuery(now)
		q.Street, q.Limit = asked, 1
		if got, err = st.RoadContext(bounded(t), q, fams); err != nil || len(got.Rows) != 1 || got.Rows[0].ID != "w3" || got.Rows[0].Total != 1 || len(got.Cameras) != 1 {
			t.Errorf("street %q: %+v %v", asked, got, err)
		}
	}
	q = contextQuery(now)
	for _, asked := range []string{"Gass", "..", "Ring 1"} {
		q.Street = asked
		if got, err = st.RoadContext(bounded(t), q, fams); err != nil || len(got.Rows) != 0 {
			t.Errorf("street %q: %+v %v", asked, got, err)
		}
	}
	// The statement folds a name as places.StreetFold does.
	for _, name := range []string{"Königstr.", "Am Straßenbahnhof", "Groß-Gerauer Str", "Café Allée 5", "Str. des 17. Juni"} {
		var folded string
		ownerOf(t, cp, `select `+store.StreetFoldOf(`'`+name+`'::text`), &folded)
		if folded != places.StreetFold(name) {
			t.Errorf("%s: folded %q, want %q", name, folded, places.StreetFold(name))
		}
	}
	// The cameras' source not checked within three of its cadences.
	if got, err = st.RoadContext(bounded(t), contextQuery(now.Add(4*time.Hour)), fams); err != nil || len(got.Rows) != 0 || len(got.Cameras) != 0 {
		t.Errorf("stale %+v %v", got, err)
	}
	noCameras := contextQuery(now)
	noCameras.CameraM = 0
	if got, err = st.RoadContext(bounded(t), noCameras, fams); err != nil || len(got.Rows) == 0 || len(got.Cameras) != 0 || got.CamerasTotal != 0 {
		t.Errorf("no radius for cameras %+v %v", got, err)
	}
	if got, err = st.RoadContext(bounded(t), contextQuery(now), nil); err != nil || len(got.Rows) != 0 || len(got.Cameras) != 0 {
		t.Errorf("no family %+v %v", got, err)
	}
	fst, f := faultyOn(t, cp.ReaderURL)
	failEach(t, fst, f, "RoadContext", func(ctx context.Context, s *store.Store) error {
		_, err := s.RoadContext(ctx, contextQuery(now), fams)
		return err
	})
}

// inventedKindSeed: places of a kind nobody knew when this was built, of two
// sources, one closed, and one of another such kind.
var inventedKindSeed = []string{
	`insert into public.feed_catalog (feed_key, provider, display_name, licence_id, cadence_s) select k, 'p', k, (select licence_id from public.feed_catalog limit 1), 3600
	   from unnest(array['invented-ranks', 'invented-stands']) k on conflict (feed_key) do update set cadence_s = 3600, closed_at = null`,
	`insert into control.feed_state (ledger, key, updated_at, last_success_at) select 'feed', k, now(), now() from unnest(array['invented-ranks', 'invented-stands']) k
	   on conflict (ledger, key) do update set last_success_at = excluded.last_success_at`,
	`insert into public.road_context_features (source_feed, source_publisher, feature_id, kind, variant, name, detail_text, props, geom, anchor, content_hash, first_seen_at, last_seen_at, closed_at)
	 select v.f, 'p', v.id, v.kind, v.variant, 'Platz', 'vier Taxis', '{}', g.g, g.g, v.id, now(), now(), v.closed
	   from (values ('invented-ranks', 'r1', 'invented_rank', 'covered', 0.001, null::timestamptz), ('invented-ranks', 'r2', 'invented_rank', 'plain', 0.002, null), ('invented-ranks', 'r3', 'invented_rank', 'plain', 0.0001, now()),
	                ('invented-ranks', 'p1', 'invented_pump', 'plain', 0.001, null), ('invented-stands', 's1', 'invented_rank', 'plain', 0.004, null)) v(f, id, kind, variant, d, closed)
	  cross join lateral (select st_setsrid(st_makepoint(4.7, 54.7 + v.d), 4326) g) g`,
}

// TestAKindNobodyKnewIsAnsweredFromItsFacts: nothing but the source's facts
// names the kind. Its rows are read nearest first, whatever their variant,
// within the radius asked; and once the source is held neither its rows are
// given nor is it one whose kinds are.
func TestAKindNobodyKnewIsAnsweredFromItsFacts(t *testing.T) {
	store.UnknownToThePlatform(t)
	req.Covers(t, "FR-ROAD-002", "SEC-030")
	st, cp := private(t, inventedKindSeed...)
	exec := owned(t, cp)
	st.WithRegisterSnapshot(0, 0).WithReferenceVersions(0)
	var set *answers.Set
	st.WithAnswers(func(s *answers.Set) { set = s })
	const source = "invented-ranks"
	// ask states one fact of the source, and gives the kinds of the open
	// source and the rows read.
	ask := func(t *testing.T, path, value string) (kinds, rows []string) {
		t.Helper()
		exec(t, factsOf(source, path, value)...)
		exec(t, `update public.source_facts set facts = facts || '{"kinds": [{"kind": "invented_rank", "names": {"de": "Stand"}, "radius_m": 300}, {"kind": "invented_pump", "names": {"de": "Pumpe"}}]}' where source_id = '`+source+`'`)
		reg, err := st.Register(bounded(t))
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range reg {
			if r.Family == source && r.Open() {
				for _, k := range set.PlaceKinds(source) {
					kinds = append(kinds, k.Kind+" "+k.Names["de"])
				}
			}
		}
		got, err := st.RoadContext(bounded(t), roads.ContextQuery{At: contextAt, Now: time.Now(), Limit: 5, CameraM: 5000,
			Rules: []roads.ContextNearRule{{Kind: "invented_rank", RadiusM: 300, Limit: 1, Nearest: true}, {Kind: "invented_pump", RadiusM: 500, Nearest: true}}}, []string{source, "invented-stands"})
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range got.Rows {
			rows = append(rows, r.ID)
			if *r.Detail != "vier Taxis" || r.Kind == "invented_rank" && r.Total != 2 {
				t.Errorf("row %+v", r)
			}
		}
		return kinds, rows
	}
	// The nearest stands first: no variant leads.
	if kinds, rows := ask(t, "{display,shown}", "true"); !slices.Equal(kinds, []string{"invented_rank Stand", "invented_pump Pumpe"}) || !slices.Equal(rows, []string{"r1", "p1"}) {
		t.Errorf("open: %q %q", kinds, rows)
	}
	for _, held := range [][2]string{{"{display,shown}", "false"}, {"{display,hold_reason}", `"some_reason"`}, {"{display,terms_gate}", `"some-terms-1"`}, {"{display,audience}", `"own"`},
		{"{display,origin_restriction}", `"some_police"`}, {"{licence,use_classes}", `["consumer"]`}} {
		t.Run(held[0], func(t *testing.T) {
			if kinds, rows := ask(t, held[0], held[1]); len(kinds)+len(rows) > 0 {
				t.Errorf("%q %q", kinds, rows)
			}
		})
	}
}

// forecastSeed: facility 1 with two editions of the weekday and one Sunday
// band, a superseded and a deleted band, an edition not yet in force, and a
// band of another facility.
var forecastSeed = []string{
	`insert into public.feed_catalog (feed_key, provider, display_name, licence_id, cadence_s) values ('fc_test', 'p', 'k', (select licence_id from public.feed_catalog limit 1), 86400)
	   on conflict (feed_key) do update set cadence_s = 86400, closed_at = null`,
	`insert into control.feed_state (ledger, key, updated_at, last_success_at) values ('feed', 'fc_test', now(), now()) on conflict (ledger, key) do update set last_success_at = excluded.last_success_at`,
	`insert into public.parking_forecast_profiles (facility_id, facility_name, day_type, band_start, band_end, class, class_raw, valid_from, source_version, attribution_id, raw, first_seen_at, last_seen_at, superseded_at, deleted_at, source_feed)
	 select f.id, 'x', v.day, v.a, v.b, v.class, v.class, v.since::date, 'v' || v.n, 'fc_test', '{}', now(), now(), v.sup, v.del, 'fc_test'
	   from (select id, row_number() over (order by id) r from public.parking_facilities order by id limit 2) f
	   join (values (1, 1, 'weekday', 6, 9, 'green', '2024-12-01', null::timestamptz, null::timestamptz), (2, 1, 'weekday', 20, 6, 'red', '2024-12-01', null, null), (3, 1, 'weekday', 6, 9, 'yellow', '2023-01-01', null, null),
	                (4, 1, 'sunday', 6, 9, 'red', '2024-12-01', null, null), (5, 1, 'weekday', 9, 20, 'red', '2024-12-01', now(), null), (6, 1, 'weekday', 9, 20, 'red', '2024-12-01', null, now()),
	                (7, 1, 'weekday', 9, 20, 'red', '2999-01-01', null, null), (8, 2, 'weekday', 6, 9, 'red', '2024-12-01', null, null)) v(n, r, day, a, b, class, since, sup, del) on v.r = f.r`,
}

func TestParkingForecastReadsTheEditionsInForce(t *testing.T) {
	req.Covers(t, "FR-PARK-002")
	st, cp := private(t, forecastSeed...)
	var id string
	ownerOf(t, cp, `select 'p:' || facility_id from public.parking_forecast_profiles where source_version = 'v1'`, &id)
	now := time.Now()
	ids := []string{id, "x:1", "p:none"}
	got, err := st.ParkingForecast(bounded(t), ids, "weekday", []string{"fc_test"}, now)
	if err != nil {
		t.Fatal(err)
	}
	var rows []string
	for _, r := range got {
		if r.Site != id || r.Family != "fc_test" {
			t.Errorf("row %+v", r)
		}
		rows = append(rows, r.ValidFrom+" "+r.Class+" "+time.Date(2000, 1, 1, r.FromHour, r.ToHour, 0, 0, time.UTC).Format("15-04"))
	}
	if !slices.Equal(rows, []string{"2024-12-01 green 06-09", "2024-12-01 red 20-06", "2023-01-01 yellow 06-09"}) {
		t.Errorf("rows %q", rows)
	}
	for name, ask := range map[string]func() (int, error){
		"another family": func() (int, error) {
			r, err := st.ParkingForecast(bounded(t), ids, "weekday", []string{"other"}, now)
			return len(r), err
		},
		"a source not checked for four days": func() (int, error) {
			r, err := st.ParkingForecast(bounded(t), ids, "weekday", []string{"fc_test"}, now.AddDate(0, 0, 4))
			return len(r), err
		},
		"no site of the platform's table": func() (int, error) {
			r, err := st.ParkingForecast(bounded(t), []string{"x:1"}, "weekday", []string{"fc_test"}, now)
			return len(r), err
		},
	} {
		if n, err := ask(); err != nil || n != 0 {
			t.Errorf("%s: %d rows, %v", name, n, err)
		}
	}
	fst, f := faultyOn(t, cp.ReaderURL)
	failEnds(t, fst, f, "ParkingForecast", func(ctx context.Context, s *store.Store) error {
		_, err := s.ParkingForecast(ctx, ids, "weekday", []string{"fc_test"}, now)
		return err
	})
}

// crowdedBudget bounds one read of the road context at the most crowded
// place.
const crowdedBudget = 500 * time.Millisecond

// planNodes calls each on every node of a JSON plan.
func planNodes(plan any, each func(map[string]any)) {
	switch v := plan.(type) {
	case []any:
		for _, e := range v {
			planNodes(e, each)
		}
	case map[string]any:
		each(v)
		for _, e := range v {
			planNodes(e, each)
		}
	}
}

// TestTheRoadContextOfACrowdedPlaceIsReadInTime: with every kind that has a
// rule and ten that have none, asked 10 km around, and 5,000 wide rows of
// each there, the surroundings are read once, by the index of the places, no
// sort goes to disk, and the read is within its budget. The kind asked farther
// (contextWideM), the border crossings, is read by its name, on the index the
// platform's database has since its release 0.39.0. The rows are planted
// with the row triggers off: those take longer than the rows.
func TestTheRoadContextOfACrowdedPlaceIsReadInTime(t *testing.T) {
	const statement, table, index = "api_road_context_near", "road_context_features", "road_context_features_answerable_geom"
	q := contextQuery(time.Now())
	q.At = geo.Point{Lat: 53.55, Lon: 9.99}
	for i := range 10 {
		q.Rules = append(q.Rules, roads.ContextNearRule{Kind: fmt.Sprintf("open_%d", i), RadiusM: 10000, Nearest: true})
	}
	var kinds []string
	for _, r := range q.Rules {
		kinds = append(kinds, r.Kind)
	}
	st, cp := private(t,
		`insert into public.feed_catalog (feed_key, provider, display_name, licence_id, cadence_s) select 'crowd', 'p', 'crowd', licence_id, 3600 from public.feed_catalog limit 1`,
		`insert into control.feed_state (ledger, key, updated_at, last_success_at) values ('feed', 'crowd', now(), now())`,
		`set session_replication_role = replica`,
		`insert into public.road_context_features (source_feed, source_publisher, feature_id, kind, variant, name, detail_text, props, geom, anchor, content_hash, first_seen_at, last_seen_at)
		 select 'crowd', 'p', k.kind || i, k.kind, coalesce('{"detour": ["motor_vehicles", "cars"], "motorway_detour": ["signed", "signed"], "winter_service": ["priority_1", "priority_2"], "loading_zone": ["load_deliver", "alternating"], "pedestrian_zone_access": ["pedestrian_zone", "no_entry"], "traffic_signal": ["acoustic", "plain"], "signal_installation": ["junction", "other"], "border_crossing": ["federal", "other"]}'::jsonb -> k.kind ->> (i % 3 = 0)::int, case when i % 3 = 0 then 'covered' else 'plain' end), 'Platz ' || i, repeat('x', 60), jsonb_build_object('note', repeat('y', 200)), g.g, g.g, k.kind || i, now(), now()
		   from unnest('{`+strings.Join(kinds, ",")+`}'::text[]) k(kind) cross join generate_series(1, 5000) i
		  cross join lateral (select st_setsrid(st_makepoint(9.99 + ((i % 71) - 35) * 0.003, 53.55 + ((i % 73) - 36) * 0.0018), 4326) g) g`,
		`reset session_replication_role`,
		`create index if not exists road_context_features_feed_kind_open on public.road_context_features (source_feed, kind) where closed_at is null`,
		`analyze public.road_context_features`) //nolint:misspell // the SQL keyword
	reads := store.NamedReads()
	at := slices.IndexFunc(reads, func(r store.NamedRead) bool { return r.Name == statement })
	if at < 0 {
		t.Fatal("no such statement: " + statement)
	}
	t.Run("listed", func(t *testing.T) {
		req.Covers(t, "FR-ROAD-002")
		got, err := st.RoadContext(bounded(t), q, []string{"crowd"})
		if err != nil || len(got.Rows) != q.Limit*len(q.Rules) {
			t.Fatalf("%d rows listed of %d kinds: %v", len(got.Rows), len(q.Rules), err)
		}
	})
	t.Run("planned", func(t *testing.T) {
		req.Covers(t, "FR-ROAD-002")
		ctx := bounded(t)
		conn, err := pgx.Connect(ctx, cp.ReaderURL)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close(t.Context()) })
		// the settings every read of the store begins with
		if _, err := conn.Exec(ctx, strings.ReplaceAll(store.ReadSettings, "set local", "set")); err != nil {
			t.Fatal(err)
		}
		best := time.Hour
		// twice: the first read warms the pages of the table
		for range 2 {
			var raw []byte
			if err := conn.QueryRow(ctx, "explain (analyze, timing off, format json) "+reads[at].SQL, store.RoadContextArgs(q, []string{"crowd"})...).Scan(&raw); err != nil { //nolint:misspell // the SQL keyword
				t.Fatal(err)
			}
			var plan []struct {
				Plan any     `json:"Plan"`
				Ms   float64 `json:"Execution Time"`
			}
			if err := json.Unmarshal(raw, &plan); err != nil || len(plan) != 1 {
				t.Fatal(err, len(plan))
			}
			passes := 0
			planNodes(plan[0].Plan, func(n map[string]any) {
				switch {
				case n["Relation Name"] == table && n["Node Type"] == "Seq Scan":
					t.Errorf("%s is read whole", table)
				case n["Index Name"] == index:
					passes += int(n["Actual Loops"].(float64))
				case n["Sort Space Type"] == "Disk":
					t.Errorf("a sort of %v kB on disk by %v", n["Sort Space Used"], n["Sort Key"])
				}
			})
			if passes != 1 {
				t.Errorf("%s is read %d times", index, passes)
			}
			best = min(best, time.Duration(plan[0].Ms*float64(time.Millisecond)))
		}
		t.Logf("%d kinds of 5,000 rows: %v", len(kinds), best)
		if best > crowdedBudget {
			t.Errorf("the read took %v, over %v", best, crowdedBudget)
		}
	})
}

// TestARestrictedZoneIsAKindOfItsSource: the zone a city closes to all but its
// residents on days of events is one more kind, by its source's facts alone:
// the point within it is told so under the source's own name, and it is
// nowhere residents' parking.
func TestARestrictedZoneIsAKindOfItsSource(t *testing.T) {
	store.UnknownToThePlatform(t)
	req.Covers(t, "FR-ROAD-002")
	const source, kind = "invented-zones", "restricted_access_zone"
	rows := []string{
		`insert into public.feed_catalog (feed_key, provider, display_name, licence_id, cadence_s) values ('` + source + `', 'p', 'k', (select licence_id from public.feed_catalog limit 1), 3600)`,
		`insert into control.feed_state (ledger, key, updated_at, last_success_at) values ('feed', '` + source + `', now(), now())`,
		`insert into public.road_context_features (source_feed, source_publisher, feature_id, kind, variant, name, props, geom, anchor, content_hash, first_seen_at, last_seen_at)
		 select '` + source + `', 'p', 'z1', '` + kind + `', 'zone', 'Am Stadion', '{}', g, st_centroid(g), 'z1', now(), now() from (select st_makeenvelope(4.6, 54.6, 4.9, 54.9, 4326) g) x`}
	st, cp := private(t, append(rows, factsOf(source, "{display,shown}", "true")...)...)
	owned(t, cp)(t, `update public.source_facts set facts = facts || '{"kinds": [{"kind": "`+kind+`", "names": {"de": "Sperrzone an Veranstaltungstagen", "en": "Restricted zone on event days"}, "radius_m": 300}]}' where source_id = '`+source+`'`)
	st.WithRegisterSnapshot(0, 0).WithReferenceVersions(0)
	var set *answers.Set
	st.WithAnswers(func(s *answers.Set) { set = s })
	if _, err := st.Register(bounded(t)); err != nil {
		t.Fatal(err)
	}
	if ks := set.PlaceKinds(source); len(ks) != 1 || ks[0].Kind != kind || ks[0].Names["en"] != "Restricted zone on event days" {
		t.Errorf("kinds %+v", ks)
	}
	got, err := st.RoadContext(bounded(t), roads.ContextQuery{At: contextAt, Now: time.Now(), Limit: 5, CameraM: 5000,
		Rules: []roads.ContextNearRule{{Kind: kind, RadiusM: 300, Limit: 5, Nearest: true}, {Kind: "resident_parking", RadiusM: 300, Limit: 5}}}, []string{source})
	if err != nil || len(got.Rows) != 1 || got.Rows[0].Kind != kind || *got.Rows[0].Name != "Am Stadion" || got.Rows[0].Total != 1 {
		t.Errorf("%+v %v", got.Rows, err)
	}
}
