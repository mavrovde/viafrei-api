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

// placeNeighbours is the platform's "Nachbarorte" read: the open BKG
// Gemeinden of at least $4 inhabitants within $5 metres of the point ($1
// longitude, $2 latitude), the Gemeinde of the place $3 (a gazetteer id; its
// own key, or the key of the municipality it is part of) left out, nearest
// first (then by key), at most $6; each with its id, name, kind, point,
// region (its Kreis, else its Land), family, distance, key, population
// (above zero) and place slug.
var placeNeighbours = named("api_place_neighbours", `
with here as (select st_point((select $1::float8), (select $2::float8))::geography g),
own as (
  select coalesce((select coalesce(case when g.admin_code ~ '^[0-9]{8}$' then g.admin_code end,
                                   case when g.part_of ~ '^[0-9]{8}$' then g.part_of end)
                   from gazetteer_places g
                   where g.id = (select case when $3::text ~ '^[0-9]{1,18}$' then $3::text::bigint end)), '') ags)
select g.id::text, g.name, `+placeKind+`, st_y(g.geom::geometry), st_x(g.geom::geometry),
       (select a.ags from ags_regions a where a.ags = any(array[left(g.admin_code, 5), left(g.admin_code, 2)]) order by length(a.ags) desc limit 1),
       g.source_id, round(st_distance(g.geom, here.g))::int, g.admin_code, case when g.population > 0 then g.population end,
       (select s.slug from place_slugs s where s.ags = g.admin_code)
from here, own, gazetteer_places g
where `+keyedGemeinde+` and g.geom is not null
  and coalesce(g.population, 0) >= (select $4::int4)
  and g.admin_code <> own.ags
  and st_dwithin(g.geom, here.g, (select $5::float8))
order by g.geom <-> here.g, g.admin_code
limit (select $6::int4)`, "float8", "float8", "text", "int4", "float8", "int4")

// placesMotorways is the inverse of the motorway page's towns card, as the
// platform reads it for the towns $1 (their keys): every motorway with a
// named junction within the town's class reach of its point (a Großstadt
// from $2 inhabitants $4 metres, a Mittelstadt from $3 $5, any other $6),
// once per motorway at its nearest junction (then by location code; a road
// whose nearest is unnamed is none), with that junction's Land (the
// platform's, contract_junction_land); by town, nearest first, then road.
var placesMotorways = named("api_places_motorways", `
with g as (
  select distinct on (g.admin_code) g.admin_code, g.geom,
         case when coalesce(g.population, 0) >= (select $2::int4) then (select $4::float8)
              when coalesce(g.population, 0) >= (select $3::int4) then (select $5::float8)
              else (select $6::float8) end reach
  from gazetteer_places g
  where `+keyedGemeinde+` and g.geom is not null and g.admin_code = any((select $1::text[])::text[])
  order by g.admin_code, g.external_id)
select g.admin_code, n.road_number, n.lcd, contract_junction_land(n.geom)
from g
join lateral (
  select distinct on (t.road_number) t.road_number, t.lcd, t.name, t.geom, st_distance(t.geom, g.geom) metres
  from tmc_locations t
  where t.cid = 58 and t.tabcd = 1 and t.road_number ~ '^A[1-9][0-9]{0,2}$' and t.tcd = 1 and t.stcd = 3
    and st_dwithin(t.geom, g.geom, g.reach)
  order by t.road_number, t.geom <-> g.geom, t.lcd) n on coalesce(n.name, '') <> ''
order by g.admin_code, n.metres, n.road_number`, "text[]", "int4", "int4", "float8", "float8", "float8")

// PlaceNeighbours reads the towns of q around the place at; with along, the
// motorways each is along and the lamp page of each of their junctions of
// the families fams at now.
//
// The read is held (askHeld), as of its read with along (provenance.NoteHeldRead):
// the lamps rest on every road source, one of which moves every few seconds,
// and the pages of all that stands in a town ask for the same towns. The towns
// around a bare position are not held: no other page asks by the same one.
func (s *Store) PlaceNeighbours(ctx context.Context, at places.Place, q roads.NeighboursQuery, along bool, fams roads.Families, now time.Time) (roads.NeighboursRead, error) {
	if at.ID == "" {
		return s.placeNeighbours(ctx, at, q, along, fams, now)
	}
	ask := placeAsk{name: placeNeighbours.Name, asked: []any{at.ID, at.Location, q, along, fams}, families: []string{places.KreisFamily}, now: now}
	if along {
		ask.families, ask.lasts = slices.Concat(ask.families, fams.Roads, fams.Weather), s.movingFor()
	}
	out, err := heldOne(ctx, s, ask, func(ctx context.Context) (roads.NeighboursRead, error) {
		return s.placeNeighbours(ctx, at, q, along, fams, now)
	})
	return cloneNeighbours(out), err
}

// cloneNeighbours copies what a caller may change of a held read of a place's
// towns: their order and the lamps of the motorways each is along.
func cloneNeighbours(r roads.NeighboursRead) roads.NeighboursRead {
	r.Neighbours = slices.Clone(r.Neighbours)
	for i := range r.Neighbours {
		r.Neighbours[i].Roads = slices.Clone(r.Neighbours[i].Roads)
	}
	return r
}

func (s *Store) placeNeighbours(ctx context.Context, at places.Place, q roads.NeighboursQuery, along bool, fams roads.Families, now time.Time) (roads.NeighboursRead, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (roads.NeighboursRead, error) {
		out := roads.NeighboursRead{Pages: map[roads.JunctionRef]roads.Page{}}
		rows, _ := run(ctx, tx, placeNeighbours, at.Location.Lon, at.Location.Lat, at.ID, q.MinPopulation, float64(q.RadiusM), q.Limit)
		ps, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (places.Place, error) {
			var (
				v    places.Place
				kind string
			)
			err := r.Scan(&v.ID, &v.Name, &kind, &v.Location.Lat, &v.Location.Lon, &v.RegionCode, &v.Family, &v.DistanceM, &v.OfficialKey, &v.Population, &v.Slug)
			v.Kind = places.MapKind(kind)
			return v, err
		})
		if err != nil {
			return out, err
		}
		if err := nameKreise(ctx, tx, ps, []string{places.KreisFamily}); err != nil {
			return out, err
		}
		keys := make([]string, len(ps))
		index := map[string]int{}
		for i, p := range ps {
			out.Neighbours = append(out.Neighbours, roads.Neighbour{Place: p})
			keys[i], index[*p.OfficialKey] = *p.OfficialKey, i
		}
		if !along || len(ps) == 0 {
			return out, nil
		}
		for i := range out.Neighbours {
			out.Neighbours[i].Roads = []roads.NeighbourRoad{}
		}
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
			n := &out.Neighbours[index[ags]]
			n.Roads = append(n.Roads, r)
			k := roads.JunctionRef{Road: r.Road, Code: r.Code}
			// A junction two towns are along is read once.
			if _, read := out.Pages[k]; !read {
				p := roads.Page{States: []string{}, Coverage: map[string]ampel.Coverage{}}
				if r.State != nil {
					p.States = []string{*r.State}
					lands = append(lands, *r.State)
				}
				out.Pages[k] = p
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
