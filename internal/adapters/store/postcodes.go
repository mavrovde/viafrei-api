package store

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/places"
)

// postcodesPage reads the postcodes from $2 to $3 (five digits each, the
// bounds of a typed prefix) that the open addresses of the families $1
// (ruledFamilies) carry, in postcode order, at most $4: each with the centre
// of its addresses and the town most of them name (addr:city), as the
// platform reads a typed postcode from the addresses that carry it. The
// postcodes are walked one by one down the open addresses' postcode index
// (a skip scan), so a prefix many addresses carry ("101": every address of
// Berlin-Mitte) reads one index entry per postcode, never every address,
// until the limit; only the addresses of the postcodes answered are read
// whole. A postcode that is not five digits is passed over. One relation
// (OpenStreetMap's), as ODbL asks.
var postcodesPage = named("api_postcodes_page", `
with recursive fam as (`+ruledFamilies("(select $1::text[])")+`),
codes(c) as (
  (select a.postcode from osm_addresses a, fam
   where a.closed_at is null and a.postcode >= (select $2::text) and a.postcode <= (select $3::text) and a.source_id = any(fam.f)
   order by a.postcode limit 1)
  union all
  select (select a.postcode from osm_addresses a, fam
          where a.closed_at is null and a.postcode > k.c and a.postcode <= (select $3::text) and a.source_id = any(fam.f)
          order by a.postcode limit 1)
  from codes k
  where k.c is not null)
select k.c, n.lat, n.lon, n.place
from (select c from codes where c ~ '^[0-9]{5}$' limit (select $4::int)) k
cross join lateral (
  select avg(st_y(a.geom::geometry)) lat, avg(st_x(a.geom::geometry)) lon, mode() within group (order by a.place) place
  from osm_addresses a, fam
  where a.closed_at is null and a.postcode = k.c and a.source_id = any(fam.f)) n
order by k.c`, "text[]", "text", "text", "int")

// postcodeTowns reads, for each point ($1 longitudes, $2 latitudes), the
// name of the nearest open Gemeinde of places.KreisFamily (an eight-digit
// key) within places.PostcodeTownReachM, of the families $3
// (ruledFamilies): the town of a postcode none of whose addresses names
// one, as the platform names it. A read of its own, handed the centres as
// numbers, never joined to the addresses (ODbL: one relation of
// OpenStreetMap's per statement).
var postcodeTowns = named("api_postcode_towns", `
with fam as (`+ruledFamilies("(select $3::text[])")+`)
select u.ord::int, n.name
from unnest((select $1::float8[]), (select $2::float8[])) with ordinality u(lon, lat, ord)
cross join lateral (
  select g.name from gazetteer_places g, fam
  where g.closed_at is null and g.source_id = '`+places.KreisFamily+`' and g.kind = 'city' and g.admin_code ~ '^[0-9]{8}$'
    and g.geom is not null and g.source_id = any(fam.f)
    and st_dwithin(g.geom, st_setsrid(st_makepoint(u.lon, u.lat), 4326)::geography, `+fmt.Sprint(places.PostcodeTownReachM)+`, false)
  order by g.geom <-> st_setsrid(st_makepoint(u.lon, u.lat), 4326)::geography
  limit 1) n
order by 1`, "float8[]", "float8[]", "text[]")

// Postcodes reads the postcodes q names of the families (features.Places,
// kind postcode), one more than the limit, to tell whether more answer: a
// town no address of a postcode names is its nearest Gemeinde's.
func (s *Store) Postcodes(ctx context.Context, q places.PostcodeQuery, families []string) ([]places.Postcode, bool, error) {
	lo, hi := q.Bounds()
	out, err := ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]places.Postcode, error) {
		rows, _ := run(ctx, tx, postcodesPage, families, lo, hi, q.Limit+1)
		ps, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (places.Postcode, error) {
			v := places.Postcode{Family: places.PostcodeFamily}
			var town *string
			err := r.Scan(&v.Code, &v.Location.Lat, &v.Location.Lon, &town)
			// The town most addresses name, trimmed; a blank one names none.
			if town != nil && strings.TrimSpace(*town) != "" {
				t := strings.TrimSpace(*town)
				v.Town = &t
			}
			return v, err
		})
		if err != nil {
			return nil, err
		}
		return ps, townsOf(ctx, tx, ps, families)
	})
	if err != nil {
		return nil, false, err
	}
	if len(out) > q.Limit {
		return out[:q.Limit], true, nil
	}
	return out, false, nil
}

// townsOf names the town of each postcode none of whose addresses names
// one by its nearest Gemeinde (postcodeTowns), in one statement, none when
// every postcode has its town.
func townsOf(ctx context.Context, tx pgx.Tx, ps []places.Postcode, families []string) error {
	var lons, lats []float64
	var at []int
	for i, p := range ps {
		if p.Town == nil {
			lons, lats, at = append(lons, p.Location.Lon), append(lats, p.Location.Lat), append(at, i)
		}
	}
	if len(at) == 0 {
		return nil
	}
	rows, _ := run(ctx, tx, postcodeTowns, lons, lats, families)
	var (
		ord  int
		name string
	)
	_, err := pgx.ForEachRow(rows, []any{&ord, &name}, func() error {
		p := &ps[at[ord-1]]
		town := name
		p.Town, p.TownFamily = &town, places.KreisFamily
		return nil
	})
	return err
}
