package store

import (
	"context"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/ampel"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// motorwayPlaces is the platform's towns card of a motorway page
// (MOTORWAY_CITIES_SQL): the open BKG Gemeinden whose point lies within
// their class's reach of a junction (Anschlussstelle, type 1, subtype 3) of
// the road $1 (a Großstadt from $2 inhabitants $4 metres, a Mittelstadt from
// $3 $5, any other $6), each once (its row of the lowest external id) at its
// nearest such junction (then by location code), the largest first, then by
// key, at most $7; each with its gazetteer id, name, kind, point, region,
// population (above zero), place slug, the junction's location code, the
// distance to it, and the town's official website where place_websites holds
// one. The junctions are the location code list's motorway points, inlined:
// api_reader reads no view.
var motorwayPlaces = named("api_motorway_places", `
with x as (
  select t.lcd, t.geom
  from tmc_locations t
  where t.cid = 58 and t.tabcd = 1 and t.road_number ~ '^A[1-9][0-9]{0,2}$'
    and t.road_number = (select $1::text) and t.tcd = 1 and t.stcd = 3),
c as (
  select distinct on (g.admin_code) g.id, g.admin_code, g.name, g.kind, g.population, g.geom, g.source_id
  from x
  join gazetteer_places g on `+keyedGemeinde+` and g.geom is not null and st_dwithin(g.geom, x.geom, (select $4::float8))
  order by g.admin_code, g.external_id)
select c.id::text, c.name, `+placeKindOf("c")+`, st_y(c.geom::geometry), st_x(c.geom::geometry),
       (select a.ags from ags_regions a where a.ags = any(array[left(c.admin_code, 5), left(c.admin_code, 2)]) order by length(a.ags) desc limit 1),
       c.source_id, c.admin_code, case when c.population > 0 then c.population end,
       (select s.slug from place_slugs s where s.ags = c.admin_code),
       n.lcd, round(n.metres)::int, w.url
from c
cross join lateral (
  select x.lcd, st_distance(x.geom, c.geom) metres
  from x
  order by x.geom <-> c.geom, x.lcd
  limit 1) n
left join place_websites w on w.ags = c.admin_code
where n.metres <= case when coalesce(c.population, 0) >= (select $2::int4) then (select $4::float8)
                       when coalesce(c.population, 0) >= (select $3::int4) then (select $5::float8)
                       else (select $6::float8) end
order by coalesce(c.population, 0) desc, c.admin_code
limit (select $7::int4)`, "text", "int4", "int4", "float8", "float8", "float8", "int4")

// placeKindOf is placeKind over the gazetteer row of the alias a.
func placeKindOf(a string) string {
	return `case ` + a + `.kind when 'city' then 'municipality' when 'district' then 'district' when 'admin' then 'state'
  when 'station' then 'station_area' when 'stop' then 'station_area' when 'island' then 'locality'
  when 'motorway' then 'motorway' when 'junction' then 'junction' else 'other' end`
}

// MotorwayPlaces reads the towns along the road, as its page's towns card
// lists them (roads.AlongInRoadOrder over the road's register), of at most
// roads.AlongPlacesMax read; each with the motorways it is
// along and the lamp page of each of their junctions of the families fams at
// now (placesMotorways, crossingPages).
//
// It is answered from its kept read while it holds one (motorwayKeptRead),
// as of that read: the instant is noted on ctx (provenance.NoteKeptRead).
func (s *Store) MotorwayPlaces(ctx context.Context, road string, fams roads.Families, now time.Time) (roads.AlongRead, error) {
	r, _, err := motorwayKeptRead(ctx, s, "motorway_places", []string{road, familiesOf(fams)}, now,
		func(ctx context.Context, at time.Time) (roads.AlongRead, error) {
			return s.motorwayPlacesAt(ctx, road, fams, at)
		}, cloneAlong)
	return r, err
}

// cloneAlong copies what a caller may change of a kept read of the towns
// along a road: each town's motorways, whose lamps the answer sets.
func cloneAlong(r roads.AlongRead) roads.AlongRead {
	r.Places = slices.Clone(r.Places)
	for i := range r.Places {
		r.Places[i].Roads = slices.Clone(r.Places[i].Roads)
	}
	return r
}

// motorwayPlacesAt reads the towns along the road at now (MotorwayPlaces).
func (s *Store) motorwayPlacesAt(ctx context.Context, road string, fams roads.Families, now time.Time) (roads.AlongRead, error) {
	shapes, err := s.roadShapes(ctx)
	if err != nil {
		return roads.AlongRead{}, err
	}
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (roads.AlongRead, error) {
		out := roads.AlongRead{Pages: map[roads.JunctionRef]roads.Page{}}
		rows, _ := run(ctx, tx, motorwayPlaces, road, roads.BigTownPopulation, roads.MidTownPopulation,
			float64(roads.BigTownReachM), float64(roads.MidTownReachM), float64(roads.SmallTownReachM), roads.AlongPlacesMax)
		ps, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (roads.AlongPlace, error) {
			var (
				v    roads.AlongPlace
				kind string
			)
			err := r.Scan(&v.Place.ID, &v.Place.Name, &kind, &v.Place.Location.Lat, &v.Place.Location.Lon, &v.Place.RegionCode, &v.Place.Family,
				&v.Place.OfficialKey, &v.Place.Population, &v.Place.Slug, &v.ExitCode, &v.ExitM, &v.Website)
			v.Place.Kind = places.MapKind(kind)
			return v, err
		})
		if err != nil {
			return out, err
		}
		ps = roads.AlongInRoadOrder(shapes[road].register, ps)
		if len(ps) == 0 {
			out.Places = ps
			return out, nil
		}
		keys := make([]string, len(ps))
		index := map[string]int{}
		for i, p := range ps {
			ps[i].Roads = []roads.NeighbourRoad{}
			keys[i], index[*p.Place.OfficialKey] = *p.Place.OfficialKey, i
		}
		out.Places = ps
		res, _ := run(ctx, tx, placesMotorways, keys, roads.BigTownPopulation, roads.MidTownPopulation,
			float64(roads.BigTownReachM), float64(roads.MidTownReachM), float64(roads.SmallTownReachM))
		var (
			ags   string
			r     roads.NeighbourRoad
			refs  []string
			codes []int
			lands []string
		)
		if _, err := pgx.ForEachRow(res, []any{&ags, &r.Road, &r.Code, &r.State}, func() error {
			p := &out.Places[index[ags]]
			p.Roads = append(p.Roads, r)
			k := roads.JunctionRef{Road: r.Road, Code: r.Code}
			// A junction two towns are along is read once.
			if _, read := out.Pages[k]; !read {
				pg := roads.Page{States: []string{}, Coverage: map[string]ampel.Coverage{}}
				if r.State != nil {
					pg.States = []string{*r.State}
					lands = append(lands, *r.State)
				}
				out.Pages[k] = pg
				refs, codes = append(refs, r.Road), append(codes, r.Code)
			}
			r = roads.NeighbourRoad{}
			return nil
		}); err != nil {
			return out, err
		}
		if len(refs) == 0 {
			return out, nil
		}
		return out, s.crossingPages(ctx, tx, out.Pages, refs, codes, lands, fams, now)
	})
}
