//go:build integration

package store_test

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// tileFuelDigest is the platform's home fuel tile statement (the digest's
// FUEL_DIGEST_SQL), frozen: its two views inlined as the database defines
// them (the rows not retracted), and its towns step left out, as the API
// names a station's town by the Gemeinden the station stores (asserted in
// TestFuelSummaryReadsTheTilesFigures). Every figure it states is compared.
const tileFuelDigest = `
with fresh as (
  select p.product, p.price, p.observed_at, s.name as station, s.brand as brand, s.street as street, s.house_no as house_no,
         s.postcode as postcode, s.city as city, s.geom as geom
    from (select * from public.fuel_price_latest where deleted_at is null) p
    join (select * from public.fuel_stations where deleted_at is null) s on s.id = p.station_id
   where p.price is not null
     and p.price > 0
     and p.is_open is not false
     and p.observed_at <= $1::timestamptz
     and p.observed_at >  $1::timestamptz - make_interval(secs => $2::int)
),
cheapest as (
  select distinct on (product) product, price, observed_at, station, brand, street, house_no, postcode, city, geom
    from fresh
   order by product, price asc, observed_at desc, station asc
),
agg as (
  select product,
         percentile_cont(0.5) within group (order by price) as median_price,
         count(*)::int                                     as station_count,
         min(observed_at)                                  as window_from,
         max(observed_at)                                  as window_to
    from fresh
   group by product
),
ever as (
  select product, max(observed_at) as last_seen_any
    from (select * from public.fuel_price_latest where deleted_at is null) l
   where price is not null
   group by product
)
select pr.code, pr.label, pr.unit, c.price::text, c.station, c.brand, c.street, c.house_no, c.postcode, c.city, c.observed_at,
       round(a.median_price::numeric, 3)::text, coalesce(a.station_count, 0), a.window_from, a.window_to, e.last_seen_any
  from public.fuel_products pr
  left join cheapest c on c.product = pr.code
  left join agg      a on a.product = pr.code
  left join ever     e on e.product = pr.code
 where pr.active and pr.mtsk
 order by pr.code`

// The national figure's rows are the home fuel tile's on the same instant:
// the same grades, medians, cheapest prices and stations, samples and
// windows, read by the platform's own statement beside the API's (ruling
// condition 13). The figure states each of them that reaches the least
// sample, unchanged, and none that does not.
func TestFuelNationalIsTheTilesFigures(t *testing.T) {
	req.Covers(t, "FR-ENERGY-008")
	st, cp := private(t)
	ctx := bounded(t)
	plantFuelBoard(t, ctx, cp.OwnerURL)
	o, err := pgx.Connect(ctx, cp.OwnerURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = o.Close(context.WithoutCancel(ctx)) }()
	for _, c := range fuelNationalCases {
		at, window := c.at, c.window
		rows, err := st.FuelSummary(ctx, at, window)
		if err != nil {
			t.Fatal(err)
		}
		tile, _ := o.Query(ctx, tileFuelDigest, at, int64(window/time.Second))
		want, err := pgx.CollectRows(tile, func(r pgx.CollectableRow) (energy.FuelSummaryRow, error) {
			var v energy.FuelSummaryRow
			err := r.Scan(&v.Product, &v.Label, &v.Unit, &v.Price, &v.Name, &v.Brand, &v.Street, &v.HouseNo, &v.Postcode, &v.City, &v.ObservedAt,
				&v.Median, &v.StationCount, &v.WindowFrom, &v.WindowTo, &v.LastSeen)
			return v, err
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != len(want) || len(want) != 3 {
			t.Fatalf("at %v over %v: %d grades, the tile %d", at, window, len(rows), len(want))
		}
		for i, w := range want {
			r := rows[i]
			if r.Product != w.Product || r.Label != w.Label || r.Unit != w.Unit || !eqp(r.Price, w.Price) || !eqp(r.Name, w.Name) || !eqp(r.Brand, w.Brand) ||
				!eqp(r.Street, w.Street) || !eqp(r.HouseNo, w.HouseNo) || !eqp(r.Postcode, w.Postcode) || !eqp(r.City, w.City) ||
				!eqt(r.ObservedAt, w.ObservedAt) || !eqp(r.Median, w.Median) || r.StationCount != w.StationCount ||
				!eqt(r.WindowFrom, w.WindowFrom) || !eqt(r.WindowTo, w.WindowTo) || !eqt(r.LastSeen, w.LastSeen) {
				t.Errorf("at %v over %v, %s:\n api  %+v\n tile %+v", at, window, w.Product, r, w)
			}
		}
		// The figure over the least sample of one states every grade the
		// tile prices, its figures the tile's; over a least of four, none
		// (the planted samples are three at most).
		n := energy.BuildFuelNational(rows, window, 1)
		priced := 0
		for _, w := range want {
			if w.Median == nil {
				continue
			}
			g := n.Grades[priced]
			priced++
			if g.Product != w.Product || g.Median != *w.Median || g.Price != *w.Price || g.Stations != w.StationCount || !g.From.Equal(*w.WindowFrom) ||
				!g.To.Equal(*w.WindowTo) || !g.ObservedAt.Equal(*w.ObservedAt) || !eqp(g.Name, w.Name) {
				t.Errorf("at %v over %v, the figure's %s %+v", at, window, w.Product, g)
			}
		}
		if len(n.Grades) != priced || n.WindowS != int64(window/time.Second) || len(energy.BuildFuelNational(rows, window, 4).Grades) != 0 {
			t.Errorf("at %v over %v: %d grades stated, %d priced, window %d s", at, window, len(n.Grades), priced, n.WindowS)
		}
		// Each grade's sample is its stations, each counted once with its
		// newest price, the planted ones the window holds.
		for i, w := range want {
			if got := rows[i].StationCount; got != c.stations[w.Product] {
				t.Errorf("at %v over %v, %s: %d stations, want %d", at, window, w.Product, got, c.stations[w.Product])
			}
		}
	}
}

// fuelNationalCases are the national figure's cases: the planted instant
// under the cache window of 30 minutes and under the national window of 6
// hours (fuel.national_window), which takes in station 05's diesel of two
// hours ago; ten minutes earlier, when station 04's e5 is observed at the
// instant itself; a month on, when no price is in either.
// stations is each grade's sample: one per station (fuel_price_latest
// holds each station's newest price of a grade), positive, open or not
// reported closed, not retracted, the station not deleted.
var fuelNationalCases = []struct {
	at       time.Time
	window   time.Duration
	stations map[string]int
}{
	{fuelBoardAt, 30 * time.Minute, map[string]int{"diesel": 1, "e10": 3, "e5": 3}},
	{fuelBoardAt, 6 * time.Hour, map[string]int{"diesel": 2, "e10": 3, "e5": 3}},
	{fuelBoardAt.Add(-10 * time.Minute), 30 * time.Minute, map[string]int{"e5": 1}},
	{fuelBoardAt.Add(-10 * time.Minute), 6 * time.Hour, map[string]int{"diesel": 1, "e5": 1}},
	{fuelBoardAt.Add(720 * time.Hour), 30 * time.Minute, map[string]int{}},
	{fuelBoardAt.Add(720 * time.Hour), 6 * time.Hour, map[string]int{}},
}

// eqp is whether two optional words are the same.
func eqp(a, b *string) bool { return (a == nil) == (b == nil) && (a == nil || *a == *b) }

// eqt is whether two optional instants are the same.
func eqt(a, b *time.Time) bool { return (a == nil) == (b == nil) && (a == nil || a.Equal(*b)) }
