package store

import (
	"context"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
)

// baysNear is the platform's on-street bay read (STREET_BAYS_NEAR): the
// open bays of kind $4 within $3 m of ($1, $2), nearest first, at most $7;
// a state counts only while the newest message is younger than $6 s by the
// request's clock $5, and never at a sensor-less site; the counts cover the
// whole radius; $9 keeps only the bays reported free. $8 the families.
var baysNear = named("api_bays_near", `with p as (select st_setsrid(st_makepoint((select $1::float8), (select $2::float8)), 4326)::geography as g),
m as (
  select b.bay_id, b.kind bay_kind, b.publisher_kind, b.street, b.house_number, b.postcode, b.city,
         st_y(b.geom::geometry) as lat, st_x(b.geom::geometry) as lon,
         round(st_distance(b.geom, p.g))::int as distance_m,
         case when b.spaces is null and t.message_at is not null
                   and t.message_at > (select $5::timestamptz) - make_interval(secs => (select $6::int))
              then t.state end as state,
         t.message_at state_at, b.spaces, b.reserved_when, b.source_feed source_ref
    from street_bays b
    cross join p
    left join street_bay_state t on t.bay_id = b.bay_id
   where b.closed_at is null and b.geom is not null and b.kind = (select $4::text)
     and b.source_feed = any((`+ruledFamilies("(select $8::text[])")+`)::text[])
     and st_dwithin(b.geom, p.g, (select $3::float8))
)
select m.bay_id, m.bay_kind, m.publisher_kind, m.street, m.house_number, m.postcode, m.city, m.lat, m.lon, m.distance_m,
       m.state, m.state_at, m.spaces, m.reserved_when, m.source_ref,
       count(*) over ()::int, (count(*) filter (where m.spaces is null) over ())::int,
       (count(*) filter (where m.spaces is not null) over ())::int, coalesce(sum(m.spaces) over (), 0)::int,
       (count(*) filter (where m.state = 'free') over ())::int, (count(*) filter (where m.state = 'occupied') over ())::int
  from m
 where not (select $9::bool) or m.state = 'free'
 order by m.distance_m, m.bay_id
 limit (select $7::bigint)`, "float8", "float8", "float8", "text", "timestamptz", "int", "bigint", "text[]", "bool")

// Bays reads the bays q asks for (features.Bays).
func (s *Store) Bays(ctx context.Context, q parking.BayQuery, families []string) (parking.Bays, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (parking.Bays, error) {
		var out parking.Bays
		rows, _ := runLast(ctx, tx, baysNear, q.At.Lon, q.At.Lat, float64(q.RadiusM), q.Kind, q.Now, parking.BayStateFreshS, q.Limit, families, q.OnlyFree)
		items, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (parking.Bay, error) {
			var b parking.Bay
			c := &out.Counts
			err := r.Scan(&b.ID, &b.Kind, &b.PublisherKind, &b.Street, &b.HouseNumber, &b.Postcode, &b.City, &b.Location.Lat, &b.Location.Lon,
				&b.DistanceM, &b.State, &b.MessageAt, &b.Spaces, &b.ReservedWhen, &b.Family,
				&c.Total, &c.Sensors, &c.StaticSites, &c.StaticSpaces, &c.Free, &c.Occupied)
			if b.MessageAt != nil {
				at := b.MessageAt.UTC()
				b.MessageAt = &at
			}
			return b, err
		})
		out.Items = items
		return out, err
	})
}

// chargingBays is the platform's read of the EV bays beside its chargers
// (STREET_BAYS_AT_POINTS, tallied as tallyBays tallies it): the open
// on-street EV bays of the families $6 with a sensor within $3 m of the
// positions ($1 longitudes, $2 latitudes), each counted at the position it
// is nearest to (then the first); a reading counts while younger than $5 s
// by the request's clock $4. Per position (its 1-based place in the list):
// the bays, those free and occupied, the newest and oldest current reading,
// and the families of the bays.
var chargingBays = named("api_charging_bays", `with pts as (
  select u.i::int as point, st_setsrid(st_makepoint(u.x, u.y), 4326)::geography as g
    from unnest((select $1::float8[]), (select $2::float8[])) with ordinality as u(x, y, i)),
m as (
  select distinct on (b.bay_id) pts.point, b.source_feed,
         case when t.message_at is not null
                   and t.message_at > (select $4::timestamptz) - make_interval(secs => (select $5::int))
              then t.state end as state,
         t.message_at
    from street_bays b
    join pts on st_dwithin(b.geom, pts.g, (select $3::float8))
    left join street_bay_state t on t.bay_id = b.bay_id
   where b.closed_at is null and b.geom is not null and b.kind = 'ev_charging' and b.spaces is null
     and b.source_feed = any((`+ruledFamilies("(select $6::text[])")+`)::text[])
   order by b.bay_id, st_distance(b.geom, pts.g), pts.point)
select m.point, count(*)::int, (count(*) filter (where m.state = 'free'))::int, (count(*) filter (where m.state = 'occupied'))::int,
       max(m.message_at) filter (where m.state is not null), min(m.message_at) filter (where m.state is not null),
       array_agg(distinct m.source_feed order by m.source_feed)
  from m
 group by m.point
 order by m.point`, "float8[]", "float8[]", "float8", "timestamptz", "int", "text[]")

// ChargingBays tallies the EV bays beside the positions (features.Bays).
func (s *Store) ChargingBays(ctx context.Context, at []geo.Point, families []string, now time.Time) (map[int]energy.Bay, error) {
	lons, lats := make([]float64, len(at)), make([]float64, len(at))
	for i, p := range at {
		lons[i], lats[i] = p.Lon, p.Lat
	}
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (map[int]energy.Bay, error) {
		rows, _ := runLast(ctx, tx, chargingBays, lons, lats, float64(energy.BayReachM), now, parking.BayStateFreshS, families)
		out := map[int]energy.Bay{}
		var (
			point          int
			b              energy.Bay
			newest, oldest *time.Time
		)
		_, err := pgx.ForEachRow(rows, []any{&point, &b.Sensors, &b.Free, &b.Occupied, &newest, &oldest, &b.Families}, func() error {
			v := b
			v.Families = slices.Clone(b.Families)
			if newest != nil {
				asOf := newest.UTC()
				v.AsOf = &asOf
			}
			if oldest != nil {
				until := oldest.Add(parking.BayStateFreshS * time.Second).UTC()
				v.Until = &until
			}
			out[point-1] = v
			return nil
		})
		return out, err
	})
}
