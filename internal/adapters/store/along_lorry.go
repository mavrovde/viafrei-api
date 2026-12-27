package store

import (
	"context"
	"strconv"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// lorryAlong is the platform's lorry networks statement along a motorway
// (lorryAlongSql) for one ODbL database, the view relation: the place
// card's lorry rule with the line for its point. The restriction and
// priority rows of the families $3 within LorryAlongM metres of any line
// point ($1 longitudes, $2 latitudes), each once; the restrictions counted
// by kind (distinct features), the priority sections per family and
// category with their distinct routes; the families of the rows; each
// restriction once (its feature's first row along the line) with its facts
// and its point nearest that line point, the first LorryAlongItems along
// the line; each priority section as the first and last line points it
// reaches, the first LorryAlongSections; and both uncut counts.
//
// One relation per statement: an ODbL database is never joined to another.
// The feature, category and route keys are the place card's: SEVAS's route
// group (its category is its layer, its street its own column), ivm's own
// category and section. The points are walked by their subscripts, not
// unnested: an unnested parameter array is sized by a default in a generic
// plan and by its length in a custom one, by subscript both plans size the
// walk alike. The families are unnested (ruledFamilies), so they are read
// through a one-row subquery, whose length neither plan knows: known, the few
// families made the plan for the values asked look cheaper by the rules read
// for the others, and the server planned the statement at every call (about
// 1.2 ms beside the 0.4 ms the ivm network's ran, production 2026-12-26).
//
//nolint:misspell // materialized is the SQL keyword
func lorryAlong(relation string) string {
	feature, category, route, street, columns := "r.id::text", "r.category", "r.id::text", "null::text as street, null::text as municipality", "null::text as group_id, r.category"
	if relation == "lorry_sevas_live" {
		feature, category, route, street, columns = "coalesce('g:' || r.group_id, r.id::text)", "r.layer", "r.group_id", "r.street, r.municipality", "r.group_id, null::text as category"
	}
	return `
  with h as materialized (
    select r.id, r.layer, r.kind, r.source_feed, ` + feature + ` as feature, ` + category + ` as category, ` + route + ` as route, c.k
      from generate_subscripts($1::float8[], 1) as c(k)
      cross join lateral (
        select r.id, r.layer, r.kind, r.source_feed, ` + columns + `
          from ` + relation + ` r
         where ST_DWithin(r.geom, ST_SetSRID(ST_MakePoint(($1::float8[])[c.k], ($2::float8[])[c.k]), 4326)::geography, ` + strconv.Itoa(roads.LorryAlongM) + `::float8)
           and r.layer in ('restriction', 'priority_route')
           and r.source_feed = any((` + ruledFamilies("(select $3::text[])") + `)::text[])
      ) r
  ),
  y as materialized (select distinct on (h.id) h.id, h.layer, h.kind, h.source_feed, h.feature, h.category, h.route from h order by h.id, h.k),
  s as materialized (select h.id, min(h.k) as k0, max(h.k) as k1 from h group by h.id)
  select coalesce((
           select jsonb_agg(jsonb_build_object('kind', k.kind, 'n', k.n) order by k.n desc, k.kind)
             from (select y.kind, count(distinct y.feature)::int as n from y where y.layer = 'restriction' group by y.kind) k
         ), '[]'::jsonb) as kinds,
         coalesce((
           select jsonb_agg(jsonb_build_object('family', p.source_feed, 'category', p.category, 'segments', p.segments, 'route_count', p.route_count) order by p.source_feed, p.category)
             from (select y.source_feed, y.category, count(*)::int as segments, count(distinct y.route)::int as route_count from y where y.layer = 'priority_route' group by y.source_feed, y.category) p
         ), '[]'::jsonb) as priority,
         coalesce((select array_agg(distinct y.source_feed order by y.source_feed) from y), '{}'::text[]) as families,
         coalesce((
           select jsonb_agg(to_jsonb(i) order by i.k0, i.id)
             from (
               select r.id, r.source_feed as family, r.kind, r.sign, r.value::float8 as value, r.unit, r.exceptions, r.times, r.days, ` + street + `, d.k0, d.k1,
                      st_y(ST_ClosestPoint(r.geom::geometry, ST_SetSRID(ST_MakePoint(($1::float8[])[d.k0], ($2::float8[])[d.k0]), 4326))) as lat,
                      st_x(ST_ClosestPoint(r.geom::geometry, ST_SetSRID(ST_MakePoint(($1::float8[])[d.k0], ($2::float8[])[d.k0]), 4326))) as lon
                 from (
                   select f.id, f.k0, f.k1
                     from (
                       select distinct on (y.feature) y.id, s.k0, s.k1
                         from y join s on s.id = y.id
                        where y.layer = 'restriction'
                        order by y.feature, s.k0, y.id
                     ) f
                    order by f.k0, f.id
                    limit ` + strconv.Itoa(roads.LorryAlongItems) + `
                 ) d
                 join ` + relation + ` r on r.id = d.id
             ) i
         ), '[]'::jsonb) as items,
         coalesce((
           select jsonb_agg(jsonb_build_object('family', y.source_feed, 'category', y.category,
                                               'from', jsonb_build_object('lat', ($2::float8[])[y.k0], 'lon', ($1::float8[])[y.k0]),
                                               'to', jsonb_build_object('lat', ($2::float8[])[y.k1], 'lon', ($1::float8[])[y.k1])) order by y.k0, y.id)
             from (
               select y.id, y.source_feed, y.category, s.k0, s.k1
                 from y join s on s.id = y.id
                where y.layer = 'priority_route'
                order by s.k0, y.id
                limit ` + strconv.Itoa(roads.LorryAlongSections) + `
             ) y
         ), '[]'::jsonb) as sections,
         (select count(distinct y.feature)::int from y where y.layer = 'restriction') as items_total,
         (select count(*)::int from y where y.layer = 'priority_route') as sections_total`
}

// lorryAlongStatements are lorryAlong's statements, one per network of
// roads.LorryNetworks, in its order.
var lorryAlongStatements = []stmt{
	named("api_motorway_lorry_sevas", lorryAlong("lorry_sevas_live"), "float8[]", "float8[]", "text[]"),
	named("api_motorway_lorry_ivm", lorryAlong("lorry_ivm_live"), "float8[]", "float8[]", "text[]"),
}

// MotorwayLorry reads the two ODbL lorry networks along the road, each in
// its own read (a failed read costs its network, never the other, and is
// carried as its error), over the families given; its register, and its
// junctions when a network lists an entry. A road with no line reads no
// row; an error only when the line or the junctions fail.
func (s *Store) MotorwayLorry(ctx context.Context, road string, families []string) (roads.LorryRead, error) {
	shapes, err := s.roadShapes(ctx)
	if err != nil {
		return roads.LorryRead{}, err
	}
	reg := shapes[road].register
	out := roads.LorryRead{Networks: make([]roads.LorryNetworkRead, len(lorryAlongStatements)), Register: reg}
	lons, lats := lineArrays(reg)
	if len(lons) == 0 || len(families) == 0 {
		return out, nil
	}
	entries := false
	for i, st := range lorryAlongStatements {
		row, err := ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (roads.LorryAlongRow, error) {
			var v roads.LorryAlongRow
			err := runRow(ctx, tx, st, lons, lats, families).Scan(&v.Kinds, &v.Priority, &v.Families, &v.Items, &v.Sections, &v.ItemsTotal, &v.SectionsTotal)
			return v, err
		})
		if err != nil {
			out.Networks[i].Err = err
			continue
		}
		out.Networks[i].Row = &row
		entries = entries || len(row.Items)+len(row.Sections) > 0
	}
	if !entries {
		return out, nil
	}
	out.Exits, err = ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]roads.Junction, error) {
		rows, _ := run(ctx, tx, motorwayExitsWarm, road)
		exits, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (roads.Junction, error) {
			var j roads.Junction
			err := r.Scan(&j.ID, &j.Name, &j.Kind, &j.Number, &j.State, &j.Lat, &j.Lon)
			return j, err
		})
		if err == nil {
			roads.PlaceExits(reg, exits)
		}
		return exits, err
	})
	return out, err
}
