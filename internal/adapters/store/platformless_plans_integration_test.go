//go:build integration

package store_test

import (
	"context"
	"maps"
	"reflect"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
)

// platformlessFamilies are every family the register holds.
const platformlessFamilies = `(select array_agg(source_ref order by source_ref) from public.contract_sources)`

// platformlessCases are the argument sets of each named statement that has
// no platform statement to compare with (store.NoPlatformRead): every one
// has its cases, so none escapes the plan checks the parity gives the rest.
var platformlessCases = map[string]func(t *testing.T, ctx context.Context, c *pgx.Conn) [][]any{
	"api_schema_facts":           casesOf(`select`),
	"api_register_probe":         casesOf(`select`),
	"api_charging_feed_register": casesOf(`select ` + platformlessFamilies + ` union all select '{}'::text[]`),
	"api_stop_stations": func(t *testing.T, ctx context.Context, c *pgx.Conn) [][]any {
		t.Helper()
		var ids []string
		if err := c.QueryRow(ctx, `select coalesce(array_agg(k order by k), '{}') from (
  select gtfs_feed_key::text || ':' || id k from public.stops where deleted_at is null order by 1 limit 12) x`).Scan(&ids); err != nil {
			t.Fatal(err)
		}
		out := [][]any{}
		for _, id := range append(ids, "0:none") {
			out = append(out, []any{id, float64(transit.StationAroundM), transit.StationAroundModes, transit.StationAroundPerMode, float64(transit.StationDHIDRadiusM)})
		}
		return out
	},
	"api_state_events_english": casesOf(`select ` + platformlessFamilies + `, now(), l.l from (values ('de'), ('08'), ('09'), ('11')) l(l)`),
	"api_address_objects": func(t *testing.T, ctx context.Context, c *pgx.Conn) [][]any {
		fams := platformlessFamilyList(t, ctx, c)
		out := [][]any{}
		for _, at := range [][2]float64{{13.405, 52.52}, {-25, 72}} {
			for _, n := range []string{"1", "1a"} {
				out = append(out, []any{[]float64{at[0]}, []float64{at[1]}, n, fams})
			}
		}
		return out
	},
	"api_address_nearest_door": func(t *testing.T, ctx context.Context, c *pgx.Conn) [][]any {
		return [][]any{{[]float64{13.405, -25, -24.9995}, []float64{52.52, 72, 72}, platformlessFamilyList(t, ctx, c)}}
	},
	"api_feeding_holdings":          casesOf(`select now() union all select now() - interval '1 day'`),
	"api_area_punctuality_previous": casesOf(`select a.a, ` + platformlessFamilies + ` from (values ('de'), ('08'), ('09'), ('11'), ('none')) a(a)`),
	"api_location_land_area": casesOf(`select p.lat, p.lon, ` + platformlessFamilies + `
from (values (52.52::float8, 13.405::float8), (74.5, -19.5), (74.7, -19.7), (47.0, 6.0)) p(lat, lon)`),
	// The reader's own statements in this database, one run first so there
	// is one, and an identifier no statement has.
	"api_ops_statement_counters": func(t *testing.T, ctx context.Context, c *pgx.Conn) [][]any {
		t.Helper()
		var ids []int64
		if _, err := c.Exec(ctx, `select 1`); err != nil {
			t.Fatal(err)
		}
		if err := c.QueryRow(ctx, `select coalesce(array_agg(s.queryid order by s.queryid), '{}') from public.pg_stat_statements(false) s
 where s.userid = (select oid from pg_catalog.pg_roles where rolname = current_user)
   and s.dbid = (select oid from pg_catalog.pg_database where datname = current_database())`).Scan(&ids); err != nil {
			t.Fatal(err)
		}
		return [][]any{{ids}, {[]int64{0}}}
	},
	"api_ops_relation_sizes": casesOf(`select array['public.stops', 'pg_catalog.pg_class', 'public.none']::text[] union all select '{}'::text[]`),
	// The road's parking scope over the road list's own arguments, the
	// gated families ($11) in the limit's place.
	"api_parking_road_scope": casesOf(`with fam as (select array_agg(distinct f) f from (select source_feed f from public.parking_facilities union select source_feed from public.parking_facilities_bysa
       union select source_feed from public.parking_facilities_odbl union select source_feed from public.parking_facilities_sid) x),
occ as (select array_agg(distinct f) f from (select source_feed f from public.parking_occupancy union select source_feed from public.parking_occupancy_odbl
       union select source_feed from public.parking_occupancy_sid) x),
am as (select coalesce((select facilities[1:1] from public.parking_facilities where cardinality(facilities) > 0 limit 1), '{x}') a),
pt as (select r.road, l.line from (select distinct road from public.parking_facilities where road is not null union select 'A0') r(road),
       (select encode(st_asewkb(st_makeline(st_pointonsurface(geom::geometry) order by id)), 'hex') line from public.parking_facilities where geom is not null union all select null) l),
t as (select now() t union select max(observed_at) - interval '1 second' from public.parking_occupancy)
select 0::float8, 0::float8, fam.f, v.occ, 0::float8, v.free, t.t, v.k, v.am, pt.road, v.g, pt.line
from pt, t, fam, occ, am, lateral (values (occ.f, 0, null::text, null::text[], '{}'::text[]), (occ.f, 1, null, null, '{}'), (occ.f, 0, 'truck', null, '{}'),
  (occ.f, 0, null, am.a, '{}'), (occ.f, 0, null, null, fam.f[1:1]), ('{}'::text[], 0, null, null, '{}')) v(occ, free, k, am, g)`),
}

// platformlessFamilyList is every family the register holds.
func platformlessFamilyList(t *testing.T, ctx context.Context, c *pgx.Conn) []string {
	t.Helper()
	var fams []string
	if err := c.QueryRow(ctx, `select `+platformlessFamilies).Scan(&fams); err != nil {
		t.Fatal(err)
	}
	return fams
}

// platformlessDatabase is, for a statement whose rows the shared fixture
// lacks, the reader URL of a private copy that plants them, as the
// statement's own test does.
var platformlessDatabase = map[string]func(t *testing.T) string{
	// The holdings of viafrei-database 0363, as TestTheHoldingsCreditAsTheRowsDo
	// runs them, until 0.9.0 is pinned.
	"api_feeding_holdings": func(t *testing.T) string {
		_, pdb := private(t, holdingsMigration)
		return pdb.ReaderURL
	},
	// The statement statistics, granted to the reader as the database
	// release that serves the plan statistics grants them (#340).
	"api_ops_statement_counters": platformlessCopy(statementStatsGrant),
	"api_ops_relation_sizes":     platformlessCopy(statementStatsGrant),
	// The doors of TestAnAddressFoldsOneDoorAndNamesWhatIsMappedAtIt.
	"api_address_objects":      platformlessCopy(addressObjectsSeed...),
	"api_address_nearest_door": platformlessCopy(addressObjectsSeed...),
	// A Land's area, as TestTheLandAndAbroadAreReadFromTheLandAreas plants it.
	"api_location_land_area": func(t *testing.T) string {
		_, pdb := private(t, landArea(areaNames[0], 990101, -19.5, 74.5))
		return pdb.ReaderURL
	},
}

// platformlessCopy plants rows on a private copy and returns its reader URL.
func platformlessCopy(rows ...string) func(t *testing.T) string {
	return func(t *testing.T) string {
		_, pdb := private(t, rows...)
		return pdb.ReaderURL
	}
}

// platformlessNoRows are the statements whose rows the shared fixture may
// not hold, each with its reason; any other answers a row in some case.
var platformlessNoRows = map[string]string{
	"api_area_punctuality_previous": "the shared fixture keeps no previous punctuality window",
	"api_stop_stations":             "the shared fixture's stops lie near no station page",
	"api_state_events_english":      "the shared fixture keeps no English event name",
}

// TestThePlatformlessStatementsSettleAndAnswerAsEitherPlan: every named
// statement with no platform statement to compare with (store.NoPlatformRead)
// settles on a generic plan under the plan cache's own choice, and answers
// the same rows under a custom plan as under the generic one, as the parity
// holds every other named statement to.
func TestThePlatformlessStatementsSettleAndAnswerAsEitherPlan(t *testing.T) {
	byName := map[string]store.NamedRead{}
	for _, r := range store.NamedReads() {
		if store.NoPlatformRead(r.Name) != "" {
			byName[r.Name] = r
		}
	}
	if !slices.Equal(slices.Sorted(maps.Keys(byName)), slices.Sorted(maps.Keys(platformlessCases))) {
		t.Fatalf("the platformless statements %v, their cases %v", slices.Sorted(maps.Keys(byName)), slices.Sorted(maps.Keys(platformlessCases)))
	}
	for _, name := range slices.Sorted(maps.Keys(byName)) {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), statementBound)
			defer cancel()
			url := db.ReaderURL
			if copyOf := platformlessDatabase[name]; copyOf != nil {
				url = copyOf(t)
			}
			c, err := pgx.Connect(ctx, url)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = c.Close(context.WithoutCancel(ctx)) }()
			argSets := platformlessCases[name](t, ctx, c)
			tx, err := c.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
			if _, err := tx.Exec(ctx, "set local statement_timeout = '1min'"); err != nil {
				t.Fatal(err)
			}
			if _, err := tx.Conn().Prepare(ctx, name, byName[name].SQL); err != nil {
				t.Fatal(err)
			}
			if err := settlesGeneric(ctx, tx, name, argSets[0]); err != nil {
				t.Error(err)
			}
			rows := 0
			for _, args := range argSets {
				var want []string
				for _, plan := range []string{"force_custom_plan", "force_generic_plan"} {
					if _, err := tx.Exec(ctx, "set local plan_cache_mode = "+plan); err != nil {
						t.Fatal(err)
					}
					got := collect(t, ctx, tx, name, args)
					if plan == "force_custom_plan" {
						want = got
					} else if !reflect.DeepEqual(got, want) {
						t.Errorf("%v: the generic plan's rows\n %q\nthe custom plan's\n %q", args, got, want)
					}
				}
				rows += len(want)
			}
			if rows == 0 && platformlessNoRows[name] == "" {
				t.Error("no case answered a row: the check proves nothing")
			}
			t.Logf("%d cases, %d rows under each plan", len(argSets), rows)
		})
	}
	for name := range platformlessNoRows {
		if _, ok := byName[name]; !ok {
			t.Errorf("platformlessNoRows names %s, no platformless statement", name)
		}
	}
}

// statementStatsGrant lets the reader read the statement statistics, as the
// database release that serves the plan statistics does (#340): until it is
// pinned, the tests that read them grant it on a copy of their own.
const statementStatsGrant = `grant execute on function public.pg_stat_statements(boolean) to api_reader`
