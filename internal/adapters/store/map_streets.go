package store

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/streets"
)

// streetsTiles is the platform's tiled street statement of one band
// (streetsTilesSql): the cells of relation whose collected box meets the
// frame $1-$4 (EPSG:25832 metres), a cell inside the frame taken whole and
// one on its edge dumped to the ways whose own box meets it; per class (the
// band's literal predicate cls, which its partial index carries; never class
// 1), the ways merged, simplified to $5 metres, moved into the maps' km frame
// by $6/$7 and written as absolute SVG path data; the path itself only when
// it is at most $8 bytes, its length always.
func streetsTiles(name, relation, cls string) stmt {
	env := `st_makeenvelope((select $1::float8), (select $2::float8), (select $3::float8), (select $4::float8), 25832)`
	return named(name, strings.NewReplacer("{rel}", relation, "{cls}", cls, "{env}", env).Replace(`
select q.cls, q.ways, case when length(q.svg) <= (select $8::int4) then q.svg end, coalesce(length(q.svg), 0)::int
from (select d.cls::int cls, sum(d.n)::int ways,
             st_assvg(st_affine(st_simplify(st_linemerge(st_collectionextract(st_collect(d.g), 2)), (select $5::float8)),
                      0.001, 0, 0, 0.001, (select $6::float8), (select $7::float8)), 0, 3) svg
      from (select t.cls, t.geom g, st_numgeometries(t.geom) n
            from {rel} t
            where {cls} and t.geom @ {env}
            union all
            select e.cls, e.g, 1
            from (select t.cls, (st_dump(t.geom)).geom g
                  from {rel} t
                  where {cls} and t.geom && {env} and not t.geom @ {env}) e
            where e.g && {env}) d
      group by d.cls) q
order by q.cls`), "float8", "float8", "float8", "float8", "float8", "float8", "float8", "int4")
}

// The statements of the bands (STREET_BANDS): the place map's 1 km cells of
// classes 2-6, the radius map's 10 km cells of classes 2-4, and the trunk
// roads alone for a stretch of a motorway and a motorway's own map.
var (
	mapStreetsPlace  = streetsTiles("api_map_streets_place", "osm_street_tiles", "t.cls >= 2")
	mapStreetsRadius = streetsTiles("api_map_streets_radius", "osm_street_tiles_lo", "t.cls between 2 and 4")
	mapStreetsTrunk  = streetsTiles("api_map_streets_trunk", "osm_street_tiles_lo", "t.cls = 2")
)

// MapStreets reads the streets of the frame f in its band, per class, as
// the platform's maps read them (readStreets, before drawableStreets).
func (s *Store) MapStreets(ctx context.Context, f streets.Frame) ([]streets.Class, error) {
	st := mapStreetsTrunk
	switch streets.BandOf(f).Name {
	case "place":
		st = mapStreetsPlace
	case "radius":
		st = mapStreetsRadius
	}
	w, so, e, n, tol, oe, on := f.Envelope()
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]streets.Class, error) {
		rows, _ := run(ctx, tx, st, w, so, e, n, tol, oe, on, streets.RawCap)
		return pgx.CollectRows(rows, func(r pgx.CollectableRow) (streets.Class, error) {
			var c streets.Class
			err := r.Scan(&c.Class, &c.Ways, &c.D, &c.Bytes)
			return c, err
		})
	})
}
