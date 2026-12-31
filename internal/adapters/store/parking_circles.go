package store

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/answers"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
)

// errParkingCircles is a read asked for circles it cannot answer together.
var errParkingCircles = errors.New("store: these parking lists are not circles around one position")

// parkingInRing is what a position read keeps of the facilities f past the
// asked kind and circle: open, placed, of the families kept (the array
// expression fams), not confidential, within radius of here.
func parkingInRing(fams, radius string) string {
	return `f.closed_at is null and f.geom is not null
    and f.source_feed = any(` + fams + `) and coalesce(f.confidentiality, 'noRestriction') = 'noRestriction'
    and st_dwithin(` + parkingLocation + `::geography, here.g, ` + radius + `)`
}

// parkingCircles reads the parking lists of several circles around one
// position in one statement, each as parkingNear and parkingNextNear read
// one without a free-space or amenity filter: $1, $2 the position, $3 the
// families listed, $4 those a report is read from, $5, $6 and $7 each
// circle's radius, stored kind (empty for every kind) and limit, $8 the
// instant, $9 the withheld families. Every circle answers a row at least:
// its number (from 1) and its earliest report after $8, and a site in each
// of its rows, or none.
//
// The families' rules (those of $4 only when it is not $3, as it is for most
// reads) and the ring of the widest circle are read once (kept,
// ring), a site's report only for the sites a circle lists (reports) and its
// next report once a site (later), where the two statements of each circle
// read all of them again, a report for every site before the limit.
//
//nolint:misspell // materialized is the SQL keyword
var parkingCircles = func() stmt {
	const reported = `t.source_feed = any((select k.reported from kept k)::text[]) and coalesce(t.confidentiality, 'noRestriction') = 'noRestriction'`
	sql := parkingHere + `,
kept as materialized (
  select k.listed, case when $4 = $3 then k.listed else (` + heldFamilies("$4") + `) end reported
  from (select (` + heldFamilies("$3") + `) listed offset 0) k),
asked as materialized (
  select a.n::int n, a.radius, a.kind, a.most
  from unnest($5, $6, $7) with ordinality a(radius, kind, most, n)),
ring as materialized (
  select f.tbl, f.raw_id, f.facility_id, f.name, f.kind, f.operator, f.road, f.geom, f.source_feed,
         f.facilities, f.facilities_absent, f.external_id, f.capacity_truck,
         round(st_distance(` + parkingLocation + `::geography, here.g))::int metres,
         array(select a.n from asked a where (a.kind = '' or f.kind = a.kind) and st_dwithin(` + parkingLocation + `::geography, here.g, a.radius)) circles
  from ` + parkingFacilities + ` f
  cross join here
  where ` + parkingInRing(`(select k.listed from kept k)::text[]`, `(select max(a.radius) from asked a)`) + `
    and (f.kind = any(array(select a.kind from asked a)) or exists (select from asked a where a.kind = ''))),
listed as materialized (
  select a.n, l.tbl, l.raw_id, l.place
  from asked a
  cross join lateral (
    select f.tbl, f.raw_id, row_number() over (order by f.metres, f.facility_id) place
    from ring f where a.n = any(f.circles)
    order by f.metres, f.facility_id
    limit a.most) l),
reports as materialized (
  select f.tbl, f.raw_id, o.free_spaces, o.total_spaces, o.occupancy_status, o.observed_at, o.source_ref, o.occupancy_pct, o.unchanged_since
  from (select distinct l.tbl, l.raw_id from listed l) f
  cross join lateral (
    select o.spaces_free free_spaces, o.spaces_total total_spaces, ` + parkingStatus + ` occupancy_status, ` + parkingReadAt("$10", "$11") + `, o.source_feed source_ref,
           o.occupancy_pct::float8 occupancy_pct
    from ` + parkingOccupancy(reported+` and `+parkingReading("t", "$8"), true) + ` o
    order by o.observed_at desc
    limit 1) o),
later as materialized (
  select f.circles, o.observed_at
  from ring f
  cross join lateral (
    select min(o.observed_at) observed_at
    from ` + parkingOccupancy(reported+` and t.observed_at > $8 and t.source_feed <> all($9)`, false) + ` o) o
  where o.observed_at is not null)
select a.n, (select min(x.observed_at) from later x where a.n = any(x.circles)),
       f.facility_id, coalesce(f.source_feed, ''), f.name, f.operator,
       case f.kind when 'car_park' then 'garage' when 'rest_area' then 'rest_area' when 'park_and_ride' then 'park_and_ride' when 'truck' then 'truck_parking' else 'other' end,
       coalesce(st_y(` + parkingLocation + `), 0), coalesce(st_x(` + parkingLocation + `), 0),
       coalesce(f.metres, 0),
       o.free_spaces, o.total_spaces, o.occupancy_status, o.observed_at, o.source_ref,
       f.facilities, f.facilities_absent, coalesce(f.kind, ''), f.external_id, coalesce(f.tbl in ('bysa', 'odbl'), false),
       case when o.observed_at is not null then o.observed_at < $8 - make_interval(secs => coalesce((select max(s.stale_after_s) from (` + parkingStale("$10", "$12") + `) s), ` + strconv.Itoa(parking.UnknownStaleS) + `)) end,
       f.road, case when f.capacity_truck > 0 then f.capacity_truck end, o.occupancy_pct, o.unchanged_since,
       ` + parkingStated + `
from asked a
left join listed l on l.n = a.n
left join ring f on f.tbl = l.tbl and f.raw_id = l.raw_id
left join reports o on o.tbl = l.tbl and o.raw_id = l.raw_id
` + parkingStatedOf("l", parking.TablesAll) + `
order by a.n, l.place`
	types := []string{"float8", "float8", "text[]", "text[]", "float8[]", "text[]", "bigint[]", "timestamptz", "text[]", "text[]", "bigint[]", "bigint[]"}
	return named("api_parking_circles", opaqued(sql, types...), types...)
}()

// parkingNearFamilies are the families of the sites a position read lists,
// one a site in the list's order, without a filter but the kind: $1 to $3
// as parkingCircles', $4 the radius, $5 the stored kind (empty for every
// kind), $6 the limit.
var parkingNearFamilies = func() stmt {
	sql := parkingHere + `
select f.source_feed
from ` + parkingFacilities + ` f
cross join here
where ` + parkingInRing(`(`+heldFamilies("$3")+`)::text[]`, "$4") + ` and ($5 = '' or f.kind = $5)
order by round(st_distance(` + parkingLocation + `::geography, here.g))::int, f.facility_id
limit $6`
	types := []string{"float8", "float8", "text[]", "float8", "text", "bigint"}
	return named("api_parking_near_families", opaqued(sql, types...), types...)
}()

// ParkingFamilies reads the family of each site of the listed families that
// q's circle holds of its kind, nearest first, at most q.Limit: what a
// coverage read names, with no site's report looked for.
func (s *Store) ParkingFamilies(ctx context.Context, q parking.Query, listed []string) ([]string, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]string, error) {
		rows, _ := runLast(ctx, tx, parkingNearFamilies, q.At.Lat, q.At.Lon, listed, float64(q.RadiusM), parking.FilterKind(q.Kind), q.Limit)
		return pgx.CollectRows(rows, pgx.RowTo[string])
	})
}

// ParkingCircles reads the lists of several circles around one position
// (parking.Query.Circle) in one read, each as ParkingNear answers it alone.
func (s *Store) ParkingCircles(ctx context.Context, qs []parking.Query, listed, occupancy []string, now time.Time) ([]parking.Near, error) {
	radii, kinds, limits := make([]float64, len(qs)), make([]string, len(qs)), make([]int64, len(qs))
	for i, q := range qs {
		if !q.Circle() || q.At != qs[0].At {
			return nil, errParkingCircles
		}
		radii[i], kinds[i], limits[i] = float64(q.RadiusM), parking.FilterKind(q.Kind), int64(q.Limit)+1
	}
	if len(qs) == 0 {
		return nil, nil
	}
	type row struct {
		n      int
		next   *time.Time
		site   parking.Site
		listed bool
	}
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]parking.Near, error) {
		stamps := answers.Current().Readings()
		rows, _ := runLast(ctx, tx, parkingCircles, qs[0].At.Lat, qs[0].At.Lon, listed, occupancy, radii, kinds, limits, now, parkingWithheld(qs[0]), stamps.Source, stamps.UnchangedMaxS, stamps.StaleS)
		read, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (v row, err error) {
			v.site, v.listed, err = scanParkingSite(r, &v.n, &v.next)
			return v, err
		})
		out := make([]parking.Near, len(qs))
		for _, v := range read {
			a := &out[v.n-1]
			if v.next != nil {
				next := v.next.UTC()
				a.Next = &next
			}
			if v.listed {
				a.Sites = append(a.Sites, v.site)
			}
		}
		for i, q := range qs {
			out[i].Cut(q.Limit)
		}
		return out, err
	})
}
