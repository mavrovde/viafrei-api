//go:build integration

package store_test

import (
	"context"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
)

// rewrittenBefore are the statements #338 rewrote off a sequential scan,
// each with the replacements that give back its text before: the fragment
// as it reads now, then as it read.
var rewrittenBefore = map[string][][2]string{
	"api_fuel_summary": {
		// the cheapest chosen on the window's prices, its candidates alone
		// taking their station's words (the plan gate's fix): back to every
		// window price with its station's words, sorted whole
		{`select f.product, f.price, f.observed_at, f.station_id
  from fuel_price_latest f`, `select f.product, f.price, f.observed_at, s.name station, s.brand, s.street, s.house_no, s.postcode, s.city, s.land, s.town_places
  from fuel_price_latest f`},
		{`agg as (
  select product, percentile_cont(0.5) within group (order by price) median_price, count(*)::int station_count,
         min(observed_at) window_from, max(observed_at) window_to, min(price) low
  from fresh
  group by product
),
cheapest as (
  select distinct on (c.product) c.product, c.price, c.observed_at, s.name station, s.brand, s.street, s.house_no, s.postcode, s.city, s.land, s.town_places
  from (select fr.product, fr.price, fr.observed_at, fr.station_id,
               max(fr.observed_at) over (partition by fr.product) as newest
          from fresh fr join agg a on a.product = fr.product and fr.price = a.low) c
  join fuel_stations s on s.id = c.station_id
  where c.observed_at = c.newest
  order by c.product, s.name asc
)`, `cheapest as (
  select distinct on (product) product, price, observed_at, station, brand, street, house_no, postcode, city, land, town_places
  from fresh
  order by product, price asc, observed_at desc, station asc
),
agg as (
  select product, percentile_cont(0.5) within group (order by price) median_price, count(*)::int station_count,
         min(observed_at) window_from, max(observed_at) window_to
  from fresh
  group by product
)`},
		{`agg as (`, `ever as (
  select product, max(observed_at) last_seen_any
  from fuel_price_latest
  where deleted_at is null and price is not null
  group by product
),
agg as (`},
		{`a.window_from, a.window_to,
       (select max(e.observed_at) from fuel_price_latest e
         where e.product = pr.code and e.deleted_at is null and e.price is not null) as last_seen_any`, `a.window_from, a.window_to, e.last_seen_any`},
		{`left join agg a on a.product = pr.code`, `left join agg a on a.product = pr.code
left join ever e on e.product = pr.code`},
	},
	"api_map_towns":    townsBefore,
	"api_map_towns_in": townsBefore,
	"api_catalogue_exits": {
		{`btrim(t.name) as name, t.geom`, `btrim(t.name) as name`},
		{`   where st_dwithin(b.geom, a.geom, 0.5)),`, `    join tmc_locations ta on ta.cid = 58 and ta.tabcd = 1 and ta.lcd = a.lcd
    join tmc_locations tb on tb.cid = 58 and tb.tabcd = 1 and tb.lcd = b.lcd
   where st_dwithin(tb.geom, ta.geom, 0.5)),`},
	},
}

// townsBefore gives back the towns' read before #338: the slug joined to
// every town, not read for the towns the limit keeps.
var townsBefore = [][2]string{
	{`select t.admin_code, t.name, (select s.slug from place_slugs s where s.ags = t.admin_code), t.lat, t.lon
from (
  select g.admin_code, g.name, g.population, st_y(g.geom::geometry) as lat, st_x(g.geom::geometry) as lon
  from gazetteer_places g
  where`, `select g.admin_code, g.name, s.slug, st_y(g.geom::geometry), st_x(g.geom::geometry)
from gazetteer_places g
left join place_slugs s on s.ags = g.admin_code
where`},
	{`
  order by g.population desc nulls last, g.name, g.admin_code
  limit $3::integer) t
order by t.population desc nulls last, t.name, t.admin_code`, `
order by g.population desc nulls last, g.name, g.admin_code
limit $3::integer`},
}

// tiedTowns are the statements whose order leaves ties: towns of one key
// and name (the fixture holds several Gemeinden of one code and name),
// which either text answers in the order its plan meets them.
var tiedTowns = map[string]bool{"api_map_towns": true, "api_map_towns_in": true}

// townKeys is the order of rows by their key and name, the first two
// columns, which both texts order by.
func townKeys(rows []string) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		f := strings.SplitN(r, "\x1f", 3)
		out[i] = f[0] + "\x1f" + f[1]
	}
	return out
}

// #338: a statement rewritten off a sequential scan answers the rows its
// text before answered, in order, over its platformless cases and
// database, under the public audience and the key's own; the towns' rows
// of one key and name, a tie of its order, in any order among them.
func TestTheRewrittenStatementsAnswerAsBefore(t *testing.T) {
	byName := map[string]string{}
	for _, r := range store.NamedReads() {
		byName[r.Name] = r.SQL
	}
	for name, reps := range rewrittenBefore {
		t.Run(name, func(t *testing.T) {
			now := byName[name]
			before := now
			for _, r := range reps {
				if !strings.Contains(before, r[0]) {
					t.Fatalf("the text no longer holds %q", r[0])
				}
				before = strings.Replace(before, r[0], r[1], 1)
			}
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
			argSets := distinctCases(platformlessCases[name](t, ctx, c))
			tx, err := c.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
			if _, err := tx.Exec(ctx, store.ReadSettings); err != nil {
				t.Fatal(err)
			}
			rows := 0
			for _, own := range []string{"off", "on"} {
				if _, err := tx.Exec(ctx, "select set_config('viafrei_api.own_key', $1, true)", own); err != nil {
					t.Fatal(err)
				}
				for _, args := range argSets {
					want := collect(t, ctx, tx, before, args)
					got := collect(t, ctx, tx, now, args)
					if tiedTowns[name] && reflect.DeepEqual(townKeys(got), townKeys(want)) {
						got, want = slices.Sorted(slices.Values(got)), slices.Sorted(slices.Values(want))
					}
					if !reflect.DeepEqual(got, want) {
						t.Errorf("own key %s, %v: now\n %q\nbefore\n %q", own, args, got, want)
					}
					rows += len(want)
				}
			}
			if rows == 0 {
				t.Error("no case answered a row: the check proves nothing")
			}
			t.Logf("%d cases, %d rows alike", len(argSets), rows)
		})
	}
}
