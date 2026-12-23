package store

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/parking"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// trafficCamerasNear reads the open public traffic cameras within $3 m of
// ($1, $2), of the families $5 whose source was checked within three of its
// cadences before $6 (or is paused with its rows held), nearest first, at
// most $4; the last column counts every one in the radius.
var trafficCamerasNear = named("api_traffic_cameras_near", `
select c.camera_id, c.source_feed, c.location_label, st_y(c.geom), st_x(c.geom), round(st_distance(c.geom::geography, `+atPoint+`))::int as metres,
       c.last_seen_at, (count(*) over ())::int
  from hh_cameras c
 where c.closed_at is null
   and c.source_feed = any((`+openFamilies("(select $5::text[])")+`)::text[])
   and st_dwithin(c.geom::geography, `+atPoint+`, (select $3::float8))
   and exists (select 1 from feed_checks k
                where k.feed_key = c.source_feed
                  and (k.checked_at > (select $6::timestamptz) - make_interval(secs => 3 * coalesce(k.cadence_s, 86400)) or (k.paused and k.checked_at is not null)))
 order by metres, c.camera_id
 limit (select $4::bigint)`, "float8", "float8", "float8", "bigint", "text[]", "timestamptz")

// contextNearRules are the rules of q as the context statement takes them.
func contextNearRules(q roads.ContextQuery) []parking.ContextRule {
	out := make([]parking.ContextRule, len(q.Rules))
	for i, r := range q.Rules {
		out[i] = parking.ContextRule{Kind: r.Kind, RadiusM: r.RadiusM, Limit: q.Limit, OnePerName: r.OnePerName}
		if r.Prefer != "" {
			out[i].Prefer = &r.Prefer
		}
	}
	return out
}

// RoadContext reads the road context and the traffic cameras q asks for, in
// one snapshot (features.RoadContext): the context by the statement the
// parking search reads its own kinds with.
func (s *Store) RoadContext(ctx context.Context, q roads.ContextQuery, families []string) (roads.ContextNear, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (roads.ContextNear, error) {
		var out roads.ContextNear
		rows, _ := run(ctx, tx, roadContextNear, contextArgs(q.At, q.Now, contextNearRules(q), families)...)
		read, err := pgx.CollectRows(rows, contextRow)
		if err != nil {
			return out, err
		}
		for _, r := range read {
			out.Rows = append(out.Rows, roads.ContextEntry{Kind: r.Kind, Family: r.Family, ID: r.ID, Variant: r.Variant, Name: r.Name, Ref: r.Ref,
				Detail: r.Detail, Facts: r.Facts, At: r.At, DistanceM: r.DistanceM, SeenAt: r.LastSeenAt, Total: r.Total, Variants: r.Variants})
		}
		rows, _ = run(ctx, tx, trafficCamerasNear, q.At.Lon, q.At.Lat, q.CameraM, q.Limit, families, q.Now)
		out.Cameras, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (roads.TrafficCamera, error) {
			var v roads.TrafficCamera
			err := r.Scan(&v.ID, &v.Family, &v.Label, &v.At.Lat, &v.At.Lon, &v.DistanceM, &v.SeenAt, &out.CamerasTotal)
			v.SeenAt = v.SeenAt.UTC()
			return v, err
		})
		return out, err
	})
}
