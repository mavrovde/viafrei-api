package store

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// motorwayContext reads, for each kind of the motorway rules (with its
// radius, count, one per name and whether it keeps to the road $4 itself),
// the open, answerable road context rows of the families $5 within the
// radius of the line points ($1 longitudes, $2 latitudes), whose period
// holds the Berlin day of $3 and whose feed was checked within three of its
// cycles: the platform's ROAD_CONTEXT_ALONG over road_context_live under the
// motorway rules, which prefer no variant (a row without one first), count
// no parts and flag none; the distance to the line as a whole and the
// candidates by the box of each point.
//
// The candidates are a list of their own (near), read by the index of the
// boxes, each with the points whose box it meets, and is measured against
// these alone: the planner, which expects one row either way, had measured
// every open row of the kind against the whole line first and looked at the
// boxes last (215 ms on prod, 942 of 980 rows for nothing, 2026-12-25). A box
// reaches twice the radius each way in degrees of latitude, which in Germany
// is more than the radius in degrees of longitude too, so for a row within
// the radius its nearest point is among them, on the sphere and in the plane.
// Whether a source is open and checked is asked once, not once a row.
//
// The rules are the statement's own constants (contextRules), not
// parameters: an unnested parameter array is sized by a default in a
// generic plan but by its length in a custom one, so the custom plans would
// always undercut the generic one. The points are walked by their
// subscripts, not unnested, for the same reason: by subscript, both plans
// size the walk alike.
//
//nolint:misspell // materialized is the SQL keyword
var motorwayContext = named("api_motorway_context", `
with along_points as materialized (
  select i, st_setsrid(st_makepoint(($1::float8[])[i], ($2::float8[])[i]), 4326) as g
    from generate_subscripts($1::float8[], 1) as i
),
near as materialized (
  select q.source_feed, q.feature_id, st_collect(p.g order by p.i) as line
    from (values `+contextRules()+`) as k(kind, radius_m, lim, one_per_name, same_road, ord)
    cross join along_points p
    join road_context_features q on q.geom && st_expand(p.g, k.radius_m / 111320.0 * 2)
   where q.closed_at is null and q.answerable and q.kind = k.kind
     and (not k.same_road or q.ref = $4::text)
     and q.source_feed = any((select coalesce(array_agg(c.feed_key), '{}') from feed_checks c
                               where c.feed_key = any((`+ruledFamilies("$5::text[]")+`)::text[])
                                 and (c.checked_at > $3::timestamptz - make_interval(secs => 3 * coalesce(c.cadence_s, 86400)) or (c.paused and c.checked_at is not null)))::text[])
   group by q.source_feed, q.feature_id
),
given as materialized (
  select w.kind, w.source_feed, w.feature_id, w.variant, w.name, w.ref, w.detail_text, w.props, w.last_seen_at, w.provider_updated_at, w.geom, c.line
    from near c
    join road_context_features w on w.source_feed = c.source_feed and w.feature_id = c.feature_id
   where (w.props->>'valid_from' is null or w.props->>'valid_from' <= to_char($3::timestamptz at time zone 'Europe/Berlin', 'YYYY-MM-DD'))
     and (w.props->>'valid_to' is null or w.props->>'valid_to' >= to_char($3::timestamptz at time zone 'Europe/Berlin', 'YYYY-MM-DD'))
)
select k.kind, x.source_feed, x.feature_id, x.variant, x.name, x.ref, x.detail_text, x.props,
       st_y(x.at) as lat, st_x(x.at) as lon, x.distance_m, x.last_seen_at, x.provider_updated_at, (select greatest(x.last_seen_at, k.checked_at) from feed_checks k where k.feed_key = x.source_feed) as read_at
  from (values `+contextRules()+`) as k(kind, radius_m, lim, one_per_name, same_road, ord)
  cross join lateral (
    with m as (
      select w.source_feed, w.feature_id, w.variant, w.name, w.ref, w.detail_text, w.props, w.last_seen_at, w.provider_updated_at,
             st_closestpoint(w.geom, w.line) as at,
             st_distance(w.geom::geography, w.line::geography) as distance_m
        from given w
       where w.kind = k.kind
         and st_dwithin(w.geom::geography, w.line::geography, k.radius_m)
    ),
    n as (
      select distinct on (case when k.one_per_name then m.name else m.source_feed || ':' || m.feature_id end)
             m.source_feed, m.feature_id, m.variant, m.name, m.ref, m.detail_text, m.props, m.last_seen_at, m.provider_updated_at, m.at, m.distance_m
        from m
       order by case when k.one_per_name then m.name else m.source_feed || ':' || m.feature_id end,
                (m.variant is null) desc, m.distance_m, m.props->>'valid_to' desc nulls first, m.source_feed, m.feature_id
    )
    select n.source_feed, n.feature_id, n.variant, n.name, n.ref, n.detail_text, n.props, n.last_seen_at, n.provider_updated_at, n.at, n.distance_m from n
     order by (n.variant is null) desc, n.distance_m, n.source_feed, n.feature_id
     limit k.lim
  ) x
 order by k.ord, (x.variant is null) desc, x.distance_m, x.source_feed, x.feature_id`,
	"float8[]", "float8[]", "timestamptz", "text", "text[]")

// motorwayStandingDetours reads the open standing detours of the
// register's newest version on the motorway $1, while its source was
// checked within three of its cadences before $2 and its source rule gives
// it to the key among the families $3: the platform's DETOURS_ON_ROADS
// over the register's open rows, for one motorway, in the register's order.
var motorwayStandingDetours = named("api_motorway_standing_detours", `
select d.u_number, d.direction, d.extra, d.from_junction_no, d.from_junction,
       d.to_junction_no, d.to_junction, d.route, to_char(d.version_date, 'YYYY-MM-DD') as version_date, d.source_feed
  from bw_detours d
 where d.closed_at is null
   and d.autobahn = $1::text
   and d.source_feed = any((`+ruledFamilies("$3::text[]")+`)::text[])
   and exists (select 1 from feed_checks c
                where c.feed_key = d.source_feed
                  and (c.checked_at > $2::timestamptz - make_interval(secs => 3 * coalesce(c.cadence_s, 600)) or (c.paused and c.checked_at is not null)))
 order by d.u_number, d.id`,
	"text", "timestamptz", "text[]")

// contextRules is roads.ContextRules as the rows of a values list: kind,
// radius, count, one per name, on the road itself, and the rule's order.
func contextRules() string {
	rows := make([]string, len(roads.ContextRules))
	for i, r := range roads.ContextRules {
		rows[i] = fmt.Sprintf("('%s', %s::float8, %d, %t, %t, %d)", r.Kind, strconv.FormatFloat(r.RadiusM, 'f', -1, 64), r.Limit, r.OnePerName, r.SameRoad, i+1)
	}
	return strings.Join(rows, ", ")
}

// MotorwayContext reads the road context along the road: the rows of the
// families along its register line, its standing detours when the families
// hold their register, the Länder of its junctions in its order, its
// register's junctions, and its junctions when a row or a standing detour
// is read. A road with no line reads no row.
func (s *Store) MotorwayContext(ctx context.Context, road string, families []string, at time.Time) (roads.ContextRead, error) {
	shapes, err := s.roadShapes(ctx)
	if err != nil {
		return roads.ContextRead{}, err
	}
	lons, lats := lineArrays(shapes[road].register)
	lands := s.lands.current(s.nowFn(), s.roads.staleFor)
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (roads.ContextRead, error) {
		out := roads.ContextRead{Rows: []roads.ContextRow{}, Standing: []roads.StandingRow{}, Lands: []string{}}
		if len(lons) > 0 && len(families) > 0 {
			rows, _ := run(ctx, tx, motorwayContext, lons, lats, at, road, families)
			var err error
			if out.Rows, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (roads.ContextRow, error) {
				var v roads.ContextRow
				err := r.Scan(&v.Kind, &v.Family, &v.ID, &v.Variant, &v.Name, &v.Ref, &v.Detail, &v.Facts, &v.At.Lat, &v.At.Lon, &v.DistanceM, &v.LastSeenAt, &v.ProviderUpdatedAt, &v.ReadAt)
				v.LastSeenAt = v.LastSeenAt.UTC()
				return v, err
			}); err != nil {
				return out, err
			}
		}
		if len(families) > 0 {
			rows, _ := run(ctx, tx, motorwayStandingDetours, road, at, families)
			var err error
			if out.Standing, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (roads.StandingRow, error) {
				var v roads.StandingRow
				err := r.Scan(&v.UNumber, &v.Direction, &v.Extra, &v.FromNo, &v.From, &v.ToNo, &v.To, &v.Route, &v.VersionDate, &v.Family)
				return v, err
			}); err != nil {
				return out, err
			}
		}
		reg, err := registerOf(ctx, tx, shapes, lands, road)
		if err != nil || reg == nil {
			return out, err
		}
		out.Register = reg.Junctions
		for _, j := range reg.Junctions {
			if j.Land != nil && !slices.Contains(out.Lands, *j.Land) {
				out.Lands = append(out.Lands, *j.Land)
			}
		}
		if len(out.Rows) == 0 && len(out.Standing) == 0 {
			return out, nil
		}
		rows, _ := run(ctx, tx, motorwayExitsWarm, road)
		if out.Exits, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (roads.Junction, error) {
			var j roads.Junction
			err := r.Scan(&j.ID, &j.Name, &j.Kind, &j.Number, &j.State, &j.Lat, &j.Lon)
			return j, err
		}); err != nil {
			return out, err
		}
		roads.PlaceExits(*reg, out.Exits)
		return out, nil
	})
}
