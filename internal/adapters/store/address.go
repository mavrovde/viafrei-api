package store

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/places"
)

// addressExact reads the addresses a typed address names, as the platform's
// address search does: the street and the house number in their search
// forms ($1, $2), in the postcode $3 or the town $4 (a town's addresses
// whose postcode is another are not it), those in the postcode first; $5
// the families (those their source rule gives the key, ruledFamilies), $6
// the limit.
var addressExact = named("api_address_exact", `
with fam as (`+ruledFamilies("(select $5::text[])")+`)
select 'osm:' || a.osm_type || a.osm_id address_id, a.street, a.house_number, a.postcode, a.place, a.land,
       st_y(a.geom::geometry), st_x(a.geom::geometry), a.extract_date, a.source_id
from osm_addresses a, fam
where a.street_norm = (select $1::text) and a.house_number_norm = (select $2::text)
  and a.closed_at is null and a.geom is not null
  and (((select $3::text) is not null and a.postcode = (select $3::text))
       or ((select $4::text) is not null and a.place_norm = (select $4::text)
           and ((select $3::text) is null or a.postcode is null or a.postcode = (select $3::text))))
  and `+ofFamilies("osm_addresses", "a", "(select f from fam)::text[]")+`
order by a.postcode is not distinct from (select $3::text) desc, address_id
limit (select $6::int)`, "text", "text", "text", "text", "text[]", "int")

// addressObjects reads the places of interest, with a name or without, within
// places.SameDoorM of the points ($1 longitudes, $2 latitudes) of one
// address whose house number ($3, its search form) is the address's or
// that carry none, of the families $4 (ruledFamilies): each once, at its
// distance from the nearest point, as the platform's objects at an address
// read their candidates (mcp #193). One with no house number of its own is
// read only within places.AtAddressM, the nearest first before the cap, so
// a dense block of such places never pushes the ones at the door out.
var addressObjects = named("api_address_objects", `
with fam as (`+ruledFamilies("(select $4::text[])")+`),
pts as (select st_setsrid(st_makepoint(u.lon, u.lat), 4326)::geography g
        from unnest((select $1::float8[]), (select $2::float8[])) u(lon, lat))
select y.id, y.name, y.kind, y.street, y.house_number, y.postcode, y.place, y.lat, y.lon, y.d, y.source_id, y.key, y.operator, y.brand from (
select distinct on (x.id) x.id, x.name, x.kind, x.street, x.house_number, x.postcode, x.place, x.lat, x.lon, x.d, x.source_id, x.key, x.operator, x.brand
from pts cross join lateral (
  select 'osm:' || p.osm_type || p.osm_id id, p.name, p.category || '=' || p.category_value kind, p.street, p.house_number,
         p.postcode, p.place, st_y(p.geom::geometry) lat, st_x(p.geom::geometry) lon, st_distance(p.geom, pts.g) d, p.source_id, p.id key, `+operatorShown("p")+` operator, p.brand
  from osm_pois p, fam
  where p.closed_at is null and p.geom is not null and `+ofFamilies("osm_pois", "p", "(select f from fam)::text[]")+`
    and st_dwithin(p.geom, pts.g, `+fmt.Sprint(places.SameDoorM)+`)
    and case when nullif(btrim(p.house_number), '') is null then st_dwithin(p.geom, pts.g, `+fmt.Sprint(places.AtAddressM)+`)
             else lower(replace(p.house_number, ' ', '')) = (select $3::text) end) x
order by x.id, x.d) y
order by y.d, y.id
limit 500`, "float8[]", "float8[]", "text", "text[]")

// addressNearest reads, for each point ($1 longitudes, $2 latitudes), the
// street and house number (their search forms) of the nearest open
// address within places.AtAddressM of the families $3: the address a
// place with none of its own belongs to. A read of its own, handed points
// as numbers, never joined to the places (ODbL: two OSM tables).
var addressNearest = named("api_address_nearest_door", `
with fam as (`+ruledFamilies("(select $3::text[])")+`)
select u.ord::int, a.street_norm, a.house_number_norm
from unnest((select $1::float8[]), (select $2::float8[])) with ordinality u(lon, lat, ord)
cross join lateral (
  select a.street_norm, a.house_number_norm from osm_addresses a, fam
  where a.closed_at is null and a.geom is not null and `+ofFamilies("osm_addresses", "a", "(select f from fam)::text[]")+`
    and st_dwithin(a.geom, st_setsrid(st_makepoint(u.lon, u.lat), 4326)::geography, `+fmt.Sprint(places.AtAddressM)+`)
  order by a.geom <-> st_setsrid(st_makepoint(u.lon, u.lat), 4326)::geography
  limit 1) a
order by 1`, "float8[]", "float8[]", "text[]")

// Addresses reads the addresses q names (features.Addresses): the rows of
// one door mapped more than once folded into one (places.FoldAddresses),
// at most q.Limit after the fold, each with what is mapped at it
// (places.ObjectsAt).
func (s *Store) Addresses(ctx context.Context, q places.AddressQuery, families []string) ([]places.Address, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]places.Address, error) {
		street, number := places.StreetFold(q.Street), places.HouseNumberFold(q.HouseNumber)
		rows, _ := run(ctx, tx, addressExact, street, number,
			nullText(q.Postcode), nullText(places.NameFold(q.Place)), families, q.Limit*places.AddressFetch)
		read, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (places.Address, error) {
			var v places.Address
			err := r.Scan(&v.ID, &v.Street, &v.HouseNumber, &v.Postcode, &v.Place, &v.Land, &v.Location.Lat, &v.Location.Lon, &v.DataAsOf, &v.Family)
			v.OSMType = osmType(v.ID)
			return v, err
		})
		if err != nil {
			return nil, err
		}
		out := places.FoldAddresses(read, q.Limit)
		var keys []int64
		for i := range out {
			if out[i].Objects, err = s.objectsAt(ctx, tx, out[i], street, number, families); err != nil {
				return nil, err
			}
			for _, o := range out[i].Objects {
				keys = append(keys, o.Keys...)
			}
		}
		d, err := detailsOfPlaces(ctx, tx, keys, nil, nil)
		for _, a := range out {
			for i := range a.Objects {
				a.Objects[i].Tell(d.Stated)
			}
		}
		return out, err
	})
}

// objectsAt reads what is mapped at the address a: the candidates around
// its points, then, for those with no house number of their own, whether a
// is their nearest address (street and number, the search forms).
func (s *Store) objectsAt(ctx context.Context, tx pgx.Tx, a places.Address, street, number string, families []string) ([]places.AddressObject, error) {
	lons, lats := make([]float64, len(a.Points)), make([]float64, len(a.Points))
	for i, p := range a.Points {
		lons[i], lats[i] = p.Location.Lon, p.Location.Lat
	}
	rows, _ := run(ctx, tx, addressObjects, lons, lats, number, families)
	cs, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (places.AddressCandidate, error) {
		var c places.AddressCandidate
		err := r.Scan(&c.ID, &c.Name, &c.Kind, &c.Street, &c.HouseNumber, &c.Postcode, &c.Place, &c.Location.Lat, &c.Location.Lon, &c.DistanceM, &c.Family, &c.Key, &c.Operator, &c.Brand)
		return c, err
	})
	if err != nil {
		return nil, err
	}
	var loose []int
	lons, lats = nil, nil
	for i, c := range cs {
		if c.Loose() && c.DistanceM <= places.AtAddressM {
			loose = append(loose, i)
			lons, lats = append(lons, c.Location.Lon), append(lats, c.Location.Lat)
		}
	}
	if len(loose) > 0 {
		rows, _ := run(ctx, tx, addressNearest, lons, lats, families)
		var ord int
		var st, hn *string
		if _, err := pgx.ForEachRow(rows, []any{&ord, &st, &hn}, func() error {
			cs[loose[ord-1]].NearestHere = st != nil && hn != nil && *st == street && *hn == number
			return nil
		}); err != nil {
			return nil, err
		}
	}
	return places.ObjectsAt(a, cs), nil
}

// osmType is the OpenStreetMap object type an id ("osm:" type number)
// names.
func osmType(id string) string {
	return strings.TrimRight(strings.TrimPrefix(id, "osm:"), "0123456789")
}

// The point-to-Land statements of LandsAt (parking_lands.go).

// landsByAddress reads, for each point ($1 longitudes, $2 latitudes), the
// Land extract of the nearest open address within landByAddressM.
var landsByAddress = named("api_parking_lands_address", `
select p.i::int, l.land
from unnest((select $1::float8[]), (select $2::float8[])) with ordinality as p(lon, lat, i)
cross join lateral (
  select a.land
  from osm_addresses a
  where a.closed_at is null and a.land is not null and a.geom is not null
    and st_dwithin(a.geom, st_setsrid(st_makepoint(p.lon, p.lat), 4326)::geography, `+landByAddressM+`)
  order by a.geom <-> st_setsrid(st_makepoint(p.lon, p.lat), 4326)::geography
  limit 1) l
order by 1`, "float8[]", "float8[]")

// landsByCentroid reads, for each point ($1 longitudes, $2 latitudes), the
// Land key of the nearest open Gemeinde within landByCentroidM, of any key
// of at least the Land's two digits.
var landsByCentroid = named("api_parking_lands_centroid", `
select p.i::int, l.land
from unnest((select $1::float8[]), (select $2::float8[])) with ordinality as p(lon, lat, i)
cross join lateral (
  select left(g.admin_code, 2) land
  from gazetteer_places g
  where g.closed_at is null and g.source_id = 'bkg_gvisys' and g.kind = 'city'
    and g.admin_code ~ '^[0-9]{2,}' and g.geom is not null
    and st_dwithin(g.geom, st_setsrid(st_makepoint(p.lon, p.lat), 4326)::geography, `+landByCentroidM+`)
  order by g.geom <-> st_setsrid(st_makepoint(p.lon, p.lat), 4326)::geography
  limit 1) l
order by 1`, "float8[]", "float8[]")
