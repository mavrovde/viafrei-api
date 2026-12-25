package store

import (
	"context"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// osmPublicParking is the platform's osmPublicParkingSql over o.access: a
// car park whose access tags name only values closed to a driver who asks
// is not listed.
const osmPublicParking = `(cardinality(array_remove(array(select lower(btrim(v)) from unnest(string_to_array(o.access, ';')) v), '')) = 0 or not (array_remove(array(select lower(btrim(v)) from unnest(string_to_array(o.access, ';')) v), '') <@ array['private', 'no', 'customers', 'permit', 'residents', 'delivery', 'agricultural', 'forestry', 'military', 'emergency', 'employees', 'staff']::text[]))`

// motorwayCarParks reads, at each junction ($1 longitudes, $2 latitudes, $3
// location codes), the $5 OpenStreetMap car parks nearest it within $4
// metres (each named: the platform's table holds no blank name), not after $6, open to the public, of the families $7,
// by location code, then distance (then id), as the platform's
// MOTORWAY_OSM_PARKING_SQL. The junctions' points are a filter: no column
// of their register is read.
var motorwayCarParks = named("api_motorway_car_parks", `
select j.ord::int, o.osm_type || '/' || o.osm_id::text, o.name, o.street, o.house_number,
       st_y(o.geom::geometry), st_x(o.geom::geometry), o.extract_date::text,
       round(st_distance(o.geom, st_setsrid(st_makepoint(j.lon, j.lat), 4326)::geography))::int as metres
  from unnest((select $1::float8[]), (select $2::float8[]), (select $3::int[])) with ordinality as j(lon, lat, lcd, ord)
  cross join lateral (
    select o.osm_type, o.osm_id, o.name, o.street, o.house_number, o.geom, o.extract_date
      from osm_pois o
     where o.closed_at is null and o.category = 'amenity' and o.category_value = 'parking'
       and o.name !~* (select $6::text)
       and `+osmPublicParking+`
       and `+ofFamilies("osm_pois", "o", "(select $7::text[])::text[]")+`
       and st_dwithin(o.geom, st_setsrid(st_makepoint(j.lon, j.lat), 4326)::geography, (select $4::float8))
     order by o.geom <-> st_setsrid(st_makepoint(j.lon, j.lat), 4326)::geography
     limit (select $5::int)
  ) o
 order by j.lcd, metres, 2`, "float8[]", "float8[]", "int[]", "float8", "int", "text", "text[]")

// lcdOf is the location code of a junction id (cid:tabcd:lcd), parsed
// within int32, the int[] element the statement binds; a code that does not
// parse or does not fit is 0, which no junction carries.
func lcdOf(id string) int32 {
	n, err := strconv.ParseInt(id[strings.LastIndexByte(id, ':')+1:], 10, 32)
	if err != nil {
		return 0
	}
	return int32(n)
}

// CarParksAlong reads the junctions of road and OpenStreetMap's car parks
// at each, of the given families (features.CarParksAlong).
func (s *Store) CarParksAlong(ctx context.Context, road string, families []string) (roads.CarParksAlong, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (roads.CarParksAlong, error) {
		var out roads.CarParksAlong
		rows, _ := run(ctx, tx, motorwayExitsWarm, road)
		exits, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (roads.Junction, error) {
			var j roads.Junction
			err := r.Scan(&j.ID, &j.Name, &j.Kind, &j.Number, &j.State, &j.Lat, &j.Lon)
			return j, err
		})
		if err != nil || len(exits) == 0 {
			return out, err
		}
		lons, lats, lcds := make([]float64, len(exits)), make([]float64, len(exits)), make([]int32, len(exits))
		for i, j := range exits {
			lons[i], lats[i], lcds[i] = j.Lon, j.Lat, lcdOf(j.ID)
		}
		rows, _ = run(ctx, tx, motorwayCarParks, lons, lats, lcds, float64(roads.CarParkJunctionM), roads.CarParksPerJunction, parking.OSMRestrictedNamePattern, families)
		out.CarParks, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (roads.JunctionCarPark, error) {
			var c roads.JunctionCarPark
			var at geo.Point
			err := r.Scan(&c.Junction, &c.ID, &c.Name, &c.Street, &c.HouseNumber, &at.Lat, &at.Lon, &c.ExtractDate, &c.Metres)
			c.Junction--
			c.At = at
			return c, err
		})
		out.Exits = exits
		return out, err
	})
}
