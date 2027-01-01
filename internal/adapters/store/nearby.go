package store

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/places"
)

// needPlaces is each need's statement: the nearest places of interest of
// its kinds (places.NeedKinds), with a name of their own or without, within $3 m of ($1, $2), of the
// families $4, at most $5, a distance tie broken by id; a post office named
// after a parcel service is no post office, as the platform's. Each need's
// kinds are its statement's own literal list, so its plan reads the need's
// own partial GiST (osm_pois_need_<need>_geom). Every row also carries
// the need's count (places.NeedFound.CountedM, Total and Counted): the
// radius places.PickNeed picks from the places read (the need's first
// radius, a literal of its statement, when places.NeedEnough lie inside,
// else the whole kilometre that holds the NeedEnough-th, at most $3), how
// many of its places lie within it, by the distance a listed place shows,
// and the families of those counted, so an answer can say how many of all
// it lists, in the same statement and over that radius alone (mcp #294).
var needPlaces = func() map[string]stmt {
	out := map[string]stmt{}
	for need, kinds := range places.NeedKinds {
		out[need] = needStatement(need, kinds)
	}
	return out
}()

// needWhere is the filter of a need's places with its kinds: open,
// placed, of the kinds, of the families $4, within $3 metres of ($1, $2).
//
// A narrow need (places.NeedWithin) carries the kinds of the need that
// holds its own, the predicate of that need's partial GiST, and its own
// kinds beside them: the planner reads a partial index only when the query
// carries the index's own literal.
func needWhere(need string, kinds []string) string {
	kindsIn := func(kinds []string) string {
		lits := make([]string, len(kinds))
		for i, k := range kinds {
			lits[i] = "'" + strings.ReplaceAll(k, "'", "''") + "'"
		}
		return `p.category || '=' || p.category_value = any(array[` + strings.Join(lits, ", ") + `])`
	}
	of := kindsIn(kinds)
	if within := places.NeedWithin[need]; within != "" {
		of = kindsIn(places.NeedKinds[within]) + `
  and ` + of
	}
	where := `p.closed_at is null and p.geom is not null
  and ` + of + `
  and ` + ofFamilies("osm_pois", "p", "(select $4::text[])::text[]") + `
  and st_dwithin(p.geom, ` + atPosition + `, (select $3::float8), false)`
	if need == "money" {
		where += `
  and not (p.category_value = 'post_office' and coalesce(p.name, '') ~* '\m(dpd|hermes|gls|ups|fedex)\M')`
	}
	return where
}

// needStatement is the statement of the need with its kinds: the nearest
// $5 through the GiST's nearest-neighbour scan (k) bound the distance, the
// places within it are ordered by distance and id (shown), the radius
// places.PickNeed picks from them is worked out (r), and the need's places
// within that radius alone are counted (t), each row carrying the count:
// on the spheroid, as the distance shown is, a metre past the radius so the
// index keeps every place whose distance rounds to it (the sphere's
// shorter or longer metre would drop or add one at its edge).
//
//nolint:misspell // materialized is the SQL keyword
func needStatement(need string, kinds []string) stmt {
	where := needWhere(need, kinds)
	base := strconv.Itoa(places.NeedBaseM(need))
	//nolint:misspell // materialized is the SQL keyword
	return named("api_nearby_need_"+need, `
with k as materialized (
  select p.geom <-> `+atPosition+` d from osm_pois p
  where `+where+`
  order by p.geom <-> `+atPosition+` limit (select $5::int8)),
shown as materialized (
  select 'osm:' || p.osm_type || p.osm_id id, p.name, p.category || '=' || p.category_value kind, p.street, p.house_number,
         st_y(p.geom::geometry) lat, st_x(p.geom::geometry) lon, round(st_distance(p.geom, `+atPosition+`))::int dm, p.source_id, p.brand, `+operatorShown("p")+` operator, `+osmFacts("p")+`,
         p.geom <-> `+atPosition+` knn
  from osm_pois p
  where `+where+`
    and st_dwithin(p.geom, `+atPosition+`, (select max(k.d) from k), false)
    and p.geom <-> `+atPosition+` <= (select max(k.d) from k)
  order by p.geom <-> `+atPosition+`, 'osm:' || p.osm_type || p.osm_id
  limit (select $5::int8)),
r as (
  select case when count(*) filter (where s.dm <= `+base+`) >= `+strconv.Itoa(places.NeedEnough)+` then `+base+`
              when count(*) >= `+strconv.Itoa(places.NeedEnough)+`
                then least((select $3::float8)::int, greatest(`+base+`,
                     ((select x.dm from shown x order by x.dm, x.name offset `+strconv.Itoa(places.NeedEnough-1)+` limit 1) + 999) / 1000 * 1000))
              else (select $3::float8)::int end m
  from shown s),
t as materialized (
  select count(*)::int n, coalesce(array_agg(distinct p.source_id order by p.source_id), '{}')::text[] f
  from osm_pois p, r
  where `+where+`
    and st_dwithin(p.geom, `+atPosition+`, r.m + 1)
    and round(st_distance(p.geom, `+atPosition+`))::int <= r.m)
select s.id, s.name, s.kind, s.street, s.house_number, s.lat, s.lon, s.dm, s.source_id, r.m, t.n, t.f, s.brand, s.operator, `+osmFacts("s")+`
from shown s, r, t
order by s.knn, s.id`, "float8", "float8", "float8", "text[]", "int8")
}

// junctionsOSM reads OpenStreetMap's motorway junction nodes within $3
// metres of ($1, $2), of the families $4, nearest first, at most $5, as
// today's JUNCTIONS_OSM_NEAR. No more than the first $5 of the index's own
// walk (k) and what lies as near are read: those are $5 nodes within d metres,
// so none farther than d is among the nearest $5. The walk measures on the
// sphere and the answer on the spheroid, so d is measured as the answer is,
// and a metre is added for the test at its very edge. Every node of the
// radius, 574 around a city, was measured before.
//
//nolint:misspell // materialized is the SQL keyword
var junctionsOSM = named("api_nearby_junctions_osm", `
with k as materialized (
  select st_distance(o.geom, `+atPosition+`) d
  from osm_pois o
  where `+junctionNodes+`
  order by o.geom <-> `+atPosition+`
  limit (select $5::int8))
select 'osm:' || o.osm_type || o.osm_id, o.name, st_y(o.geom::geometry), st_x(o.geom::geometry),
       round(st_distance(o.geom, `+atPosition+`))::int, o.source_id
from osm_pois o
where `+junctionNodes+`
  and st_dwithin(o.geom, `+atPosition+`, (select $3::float8))
  and st_dwithin(o.geom, `+atPosition+`, (select least($3::float8, max(k.d) + 1) from k))
order by st_distance(o.geom, `+atPosition+`), o.id
limit (select $5::int8)`, "float8", "float8", "float8", "text[]", "int8")

// junctionNodes are the open motorway junction nodes o of the families $4.
var junctionNodes = `o.closed_at is null and o.category = 'highway' and o.category_value = 'motorway_junction'
  and ` + ofFamilies("osm_pois", "o", "(select $4::text[])::text[]")

// junctionRoads reads, for each node ($1 longitudes, $2 latitudes), the
// five nearest LCL motorway points within places.LCLReachM, of the family
// bast_lcl where $3 holds it, as today's JUNCTION_ROAD_LCL, with each
// point's junction number (places.JunctionNumber). The column is read as
// stored (geography(Point,4326) already): cast, it kept the distance test
// and the order out of tmc_locations_motorway_points_gist, and the read
// walked all of the list's motorway points per node (prod 2026-12-02,
// four nodes: 16 400 buffers, 43 ms; read as stored 14 buffers, 0.27 ms,
// the same rows).
var junctionRoads = named("api_junction_roads_lcl", `
select u.ord::int, p.road, p.name, p.d, p.junction_no
from unnest((select $1::float8[]), (select $2::float8[])) with ordinality u(lon, lat, ord)
cross join lateral (
  select m.road_number road, m.name, m.junction_no, st_distance(m.geom, st_setsrid(st_makepoint(u.lon, u.lat), 4326)::geography) d
  from tmc_locations m
  where m.cid = 58 and m.tabcd = 1 and m.road_number ~ '^A[1-9][0-9]{0,2}$' and m.geom is not null
    and 'bast_lcl' = any((select $3::text[])::text[])
    and st_dwithin(m.geom, st_setsrid(st_makepoint(u.lon, u.lat), 4326)::geography, 1500)
  order by m.geom <-> st_setsrid(st_makepoint(u.lon, u.lat), 4326)::geography
  limit 5) p
order by u.ord, p.d`, "float8[]", "float8[]", "text[]")

// junctionsGazetteer reads the gazetteer's junction points within $3
// metres of ($1, $2), of the families $4, nearest first, at most $5, as
// today's findPlacesAround of kind junction.
var junctionsGazetteer = named("api_nearby_junctions_gazetteer", `
select g.id::text, g.name, g.road, st_y(g.geom::geometry), st_x(g.geom::geometry),
       round(st_distance(g.geom, `+atPosition+`))::int, g.source_id
from gazetteer_places g
where g.closed_at is null and g.geom is not null and g.kind = 'junction'
  and g.source_id = any((select $4::text[])::text[])
  and st_dwithin(g.geom, `+atPosition+`, (select $3::float8))
order by g.geom <-> `+atPosition+`
limit (select $5::int8)`, "float8", "float8", "float8", "text[]", "int8")

// junctionOverfetch is how many more junctions are read than shown, so the
// rest areas the platform drops leave enough.
const junctionOverfetch = 4

// NeedPlaces reads each need's places within places.NeedMaxM
// (features.Nearby). The read is held (askHeld): the places change with their
// extract alone, and nobody writes the map.
func (s *Store) NeedPlaces(ctx context.Context, q places.NearbyQuery, families []string) (map[string]places.NeedFound, error) {
	return heldOne(ctx, s, placeAsk{name: "api_nearby_needs", asked: []any{q.At, q.Needs, families}, families: families, now: s.nowFn()},
		func(ctx context.Context) (map[string]places.NeedFound, error) { return s.needPlaces(ctx, q, families) })
}

func (s *Store) needPlaces(ctx context.Context, q places.NearbyQuery, families []string) (map[string]places.NeedFound, error) {
	found, err := ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (map[string]places.NeedFound, error) {
		out := map[string]places.NeedFound{}
		var needs []string
		var calls []call
		for _, n := range q.Needs {
			st, ok := needPlaces[n]
			if !ok {
				// A need the platform does not know has no kinds, so no places.
				out[n] = places.NeedFound{Places: []places.NeedPlace{}}
				continue
			}
			needs, calls = append(needs, n), append(calls, call{st, []any{q.At.Lon, q.At.Lat, places.NeedMaxM, families, places.NeedRows}})
		}
		err := runAll(ctx, tx, calls, true, func(i int, rows pgx.Rows) (err error) {
			// Every row carries the need's count; no row is no place within
			// the widest radius, so none counted.
			f := places.NeedFound{}
			f.Places, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (places.NeedPlace, error) {
				var (
					p     places.NeedPlace
					facts factsRow
				)
				err := r.Scan(append([]any{&p.ID, &p.Name, &p.Kind, &p.Street, &p.HouseNumber, &p.Location.Lat, &p.Location.Lon, &p.DistanceM, &p.Family,
					&f.CountedM, &f.Total, &f.Counted, &p.Brand, &p.Operator}, facts.dest()...)...)
				p.Facts = facts.facts()
				return p, err
			})
			out[needs[i]] = f
			return err
		})
		if err != nil {
			return nil, err
		}
		return out, nil
	})
	if err != nil {
		return nil, err
	}
	return found, s.streetsOfUnnamed(ctx, families, func(yield func(placeWhere) bool) {
		for _, f := range found {
			for i := range f.Places {
				p := &f.Places[i]
				if !yield(placeWhere{p.Name, p.Street, p.Location, &p.NearStreet}) {
					return
				}
			}
		}
	})
}

// Junctions reads the junctions within q's radius, as today's
// nearestJunctions: OpenStreetMap's nodes, rest areas left out, same-named
// ones within places.SameJunctionM folded, at most q.Limit, each with the
// road the LCL places it on; with none, the gazetteer's junction points;
// with neither, none from OpenStreetMap (features.Nearby).
func (s *Store) Junctions(ctx context.Context, q places.NearbyQuery, families []string) (places.Junctions, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (places.Junctions, error) {
		return junctionsNearTx(ctx, tx, q, families)
	})
}

// junctionsNearTx reads the junctions near q.At in tx (Junctions).
func junctionsNearTx(ctx context.Context, tx pgx.Tx, q places.NearbyQuery, families []string) (places.Junctions, error) {
	out := places.Junctions{From: places.JunctionsFromOSM, Rows: []places.Junction{}}
	rows, _ := run(ctx, tx, junctionsOSM, q.At.Lon, q.At.Lat, float64(q.RadiusM), families, q.Limit*junctionOverfetch)
	js, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (places.Junction, error) {
		var j places.Junction
		err := r.Scan(&j.ID, &j.Name, &j.Location.Lat, &j.Location.Lon, &j.DistanceM, &j.Family)
		return j, err
	})
	if err != nil {
		return out, err
	}
	var nodes []places.Junction
	for _, j := range js {
		if j.Name == nil || !places.IsRestAreaName(*j.Name) {
			nodes = append(nodes, j)
		}
	}
	if len(nodes) > 0 {
		nodes = places.FoldSameNamed(nodes, places.SameJunctionM)
		if slices.ContainsFunc(nodes, func(j places.Junction) bool { return j.Name == nil }) {
			// A node without a name is told by its motorway and number, and is
			// no second junction beside another node of the same one.
			if err := junctionRoadsOf(ctx, tx, nodes, families); err != nil {
				return out, err
			}
			nodes = places.FoldSameNumbered(nodes, places.SameJunctionM)
			out.Rows = nodes[:min(len(nodes), q.Limit)]
			return out, nil
		}
		out.Rows = nodes[:min(len(nodes), q.Limit)]
		return out, junctionRoadsOf(ctx, tx, out.Rows, families)
	}
	rows, _ = run(ctx, tx, junctionsGazetteer, q.At.Lon, q.At.Lat, float64(q.RadiusM), families, q.Limit*junctionOverfetch)
	gs, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (places.Junction, error) {
		var j places.Junction
		err := r.Scan(&j.ID, &j.Name, &j.Road, &j.Location.Lat, &j.Location.Lon, &j.DistanceM, &j.Family)
		return j, err
	})
	for _, j := range gs {
		if (j.Name == nil || !places.IsRestAreaName(*j.Name)) && len(out.Rows) < q.Limit {
			out.Rows = append(out.Rows, j)
		}
	}
	if len(out.Rows) > 0 {
		out.From = places.JunctionsFromGazetteer
	}
	return out, err
}

// junctionRoadsOf sets the road each OpenStreetMap node lies on, read from
// the LCL points near it (places.JunctionRoad).
func junctionRoadsOf(ctx context.Context, tx pgx.Tx, js []places.Junction, families []string) error {
	lons, lats := make([]float64, len(js)), make([]float64, len(js))
	for i, j := range js {
		lons[i], lats[i] = j.Location.Lon, j.Location.Lat
	}
	rows, _ := run(ctx, tx, junctionRoads, lons, lats, families)
	near := make([][]places.LCLPoint, len(js))
	var (
		ord int
		p   places.LCLPoint
	)
	_, err := pgx.ForEachRow(rows, []any{&ord, &p.Road, &p.Name, &p.DistanceM, &p.Number}, func() error {
		near[ord-1] = append(near[ord-1], p)
		return nil
	})
	for i := range js {
		name := ""
		if js[i].Name != nil {
			name = *js[i].Name
		}
		if r := places.JunctionRoad(name, near[i]); r != nil {
			js[i].Road, js[i].RoadBy = r, "bast_lcl"
			js[i].Number = places.JunctionNumber(name, near[i])
		}
	}
	return err
}
