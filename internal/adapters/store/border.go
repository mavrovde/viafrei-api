package store

import (
	"context"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
)

// What a position that may lie abroad is told about Germany near it
// (places.BorderQuery), as the platform's place page reads it: the nearest
// German Gemeinde, and the motorway border crossings in two statements,
// never one, the location code list being the BASt's (CC BY 4.0) and the
// boundary OpenStreetMap's (ODbL).
var (
	// borderGemeinde is the open, keyed Gemeinde of the gazetteer nearest
	// ($1 lon, $2 lat) within $3 metres, of the families $4, with its
	// centroid, distance and place slug (GEMEINDE_NEAREST_SQL, limit one);
	// no row when none is.
	borderGemeinde = named("api_location_border_gemeinde", `select g.admin_code, g.name, st_y(g.geom::geometry), st_x(g.geom::geometry),
       st_distance(g.geom, st_point((select $1::float8), (select $2::float8))::geography), g.source_id,
       (select s.slug from place_slugs s where s.ags = g.admin_code)
from gazetteer_places g
where `+keyedGemeinde+` and g.geom is not null
  and g.source_id = any((select $4::text[])::text[])
  and st_dwithin(g.geom, st_point((select $1::float8), (select $2::float8))::geography, (select $3::float8))
order by g.geom <-> st_point((select $1::float8), (select $2::float8))::geography
limit 1`, "float8", "float8", "float8", "text[]")
	// borderCandidates are the location code list's motorway points
	// within $3 metres of ($1 lon, $2 lat), nearest first, at most $4, when
	// the families $5 hold the list (BORDER_CANDIDATES_SQL over the
	// motorway points, inlined: the reader reads no view).
	borderCandidates = named("api_border_candidates", `select p.road_number, p.name, st_y(p.geom::geometry), st_x(p.geom::geometry),
       st_distance(p.geom, st_point((select $1::float8), (select $2::float8))::geography) as metres
from tmc_locations p
where p.cid = 58 and p.tabcd = 1 and p.road_number ~ '^A[1-9][0-9]{0,2}$'
  and 'bast_lcl' = any((select $5::text[])::text[])
  and st_dwithin(p.geom, st_point((select $1::float8), (select $2::float8))::geography, (select $3::float8))
order by metres, p.road_number, p.lcd
limit (select $4::int4)`, "float8", "float8", "float8", "int4", "text[]")
	// nearNationalBorder are the 1-based positions of the points ($1
	// longitudes, $2 latitudes) within $3 metres of the national boundary
	// line, judged by the boundary parts of the families $4
	// (NEAR_NATIONAL_BORDER_SQL): the point, eight points at half the
	// distance and sixteen at the full distance are each asked whether a
	// part covers them, and a point with any sample uncovered lies near the
	// outside. A Land border is none: the neighbouring Land's part covers
	// the sample. Each row names the families of the parts that judged it.
	nearNationalBorder = named("api_near_national_border", `with f as (
  select array_agg(distinct b.source_id order by b.source_id) fams from osm_boundary_de b where `+ofFamilies("osm_boundary_de", "b", "(select $4::text[])::text[]")+`)
select c.i::int, f.fams
from unnest((select $1::float8[]), (select $2::float8[])) with ordinality as c(lon, lat, i), f
where f.fams is not null
  and exists (
        select 1
          from (select 0::float8 as m, 0::float8 as az
                union all select (select $3::float8) / 2, k * 45.0 from generate_series(0, 7) k
                union all select (select $3::float8), k * 22.5 from generate_series(0, 15) k) s
         where not exists (
                 select 1 from osm_boundary_de b
                  where `+ofFamilies("osm_boundary_de", "b", "(select $4::text[])::text[]")+`
                    and st_covers(b.geom, st_project(st_point(c.lon, c.lat, 4326)::geography, s.m, radians(s.az))::geometry)))
order by c.i`, "float8[]", "float8[]", "float8", "text[]")
)

// border reads what a position abroad is told about Germany near it
// (places.BorderQuery) into out.
func border(ctx context.Context, tx pgx.Tx, at geo.Point, q places.BorderQuery, families []string, out *places.Location) error {
	if q.NearM > 0 {
		rows, _ := run(ctx, tx, borderGemeinde, at.Lon, at.Lat, q.NearM, families)
		gs, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (places.BorderGemeinde, error) {
			var g places.BorderGemeinde
			err := r.Scan(&g.Code, &g.Name, &g.At.Lat, &g.At.Lon, &g.Metres, &g.Family, &g.Slug)
			return g, err
		})
		if err != nil {
			return err
		}
		out.BorderGemeinde = first(gs)
	}
	if !q.Crossings {
		return nil
	}
	rows, _ := run(ctx, tx, borderCandidates, at.Lon, at.Lat, q.CrossingsNearM, q.Candidates, families)
	cs, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (places.CrossingCandidate, error) {
		var c places.CrossingCandidate
		err := r.Scan(&c.Road, &c.Name, &c.At.Lat, &c.At.Lon, &c.Metres)
		return c, err
	})
	out.BorderCrossings = []places.BorderCrossing{}
	if err != nil || len(cs) == 0 {
		return err
	}
	lons, lats := make([]float64, len(cs)), make([]float64, len(cs))
	for i, c := range cs {
		lons[i], lats[i] = c.At.Lon, c.At.Lat
	}
	rows, _ = run(ctx, tx, nearNationalBorder, lons, lats, q.LineM, families)
	var (
		near []int
		fams []string
		pos  int
	)
	if _, err := pgx.ForEachRow(rows, []any{&pos, &fams}, func() error {
		near = append(near, pos)
		return nil
	}); err != nil {
		return err
	}
	out.BorderCrossings = places.PickCrossings(cs, near, q.CrossingsMax, q.CrossingsNearM)
	if len(out.BorderCrossings) > 0 {
		out.CrossingFamilies = slices.Concat([]string{"bast_lcl"}, fams)
	}
	return nil
}
