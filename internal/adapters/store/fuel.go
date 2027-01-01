package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/energy"
)

// fuelNear reads the filling stations within a radius, nearest first: $1,
// $2 the position's longitude and latitude; $3 the radius in metres; $4 the
// families; $5 the most stations. Each carries its newest price per grade
// (a station with no price carries none), from fuel_price_latest as today's
// MCP fuel read takes it: one row per station and grade, its observed time
// restated by every poll that confirms the price unchanged, where the ticks
// (fuel_prices) gain a row only when the price changes; a retracted price
// (deleted_at) is not read. A family is read when its source
// rule gives it to the key (ruledFamilies): Tankerkönig's prices only to an
// own key. Each station carries its published address, as the platform's
// fuel card names it; its page slug is read apart (fuelSlugs), for the
// stations an answer keeps alone.
var fuelNear = named("api_fuel_near", fuelRead(`st_dwithin(f.geom, here.g, (select $3::float8))`), "float8", "float8", "float8", "text[]", "bigint")

// fuelOf reads the filling stations $3 as fuelNear does.
var fuelOf = named("api_fuel_of", fuelRead(`f.id = any((select $3::text[])::text[])`), "float8", "float8", "text[]", "text[]", "bigint")

// fuelRead is the statement of the filling stations which keeps.
func fuelRead(which string) string {
	return `
with here as (select st_setsrid(st_makepoint((select $1::float8), (select $2::float8)), 4326)::geography g),
fam as (` + ruledFamilies("(select $4::text[])") + `)
select f.id, f.name, f.brand, st_y(f.geom::geometry), st_x(f.geom::geometry),
       round(st_distance(f.geom, here.g))::int, coalesce(f.source_feed, f.source), ` + fuelHours + `,
       coalesce(p.products, '{}'), coalesce(p.prices, '{}'), coalesce(p.observed, '{}'), coalesce(p.open, '{}'),
       f.street, f.house_no, f.postcode, f.city
from fuel_stations f
cross join here
cross join fam
left join lateral (
  select array_agg(l.product order by l.product) products,
         array_agg(l.price::float8 order by l.product) prices,
         array_agg(l.observed_at order by l.product) observed,
         array_agg(l.is_open order by l.product) open
  from fuel_price_latest l
  where l.station_id = f.id and l.deleted_at is null and l.price is not null and l.source_feed = any(fam.f)) p on true
where f.deleted_at is null and f.geom is not null
  and coalesce(f.source_feed, f.source) = any(fam.f)
  and ` + which + `
order by st_distance(f.geom, here.g), f.id
limit (select $5::bigint)`
}

// fuelSlugs are the page slugs assigned to the filling stations $1 (a
// station's page slug is keyed by its id alone, of no source), one primary-key
// read each: read for the stations an answer keeps, not for every station
// it ranks.
var fuelSlugs = named("api_fuel_slugs", `
select eps.item_id, eps.slug
from energy_page_slugs eps
where eps.kind = 'fuel' and eps.source_feed = '' and eps.item_id = any((select $1::text[])::text[])`, "text[]")

// fuelSlugOwner is the filling station a fuel page slug $1 names: the
// station the slug table assigns it to, else, for an address published
// before slugs were stored, the open stations behind the ten-letter key $2
// it ends with (the page key's expression index), at most two: two are a
// collision, which names neither. The platform's page read, the slug
// history left out: the API's role reads its charging rows alone.
var fuelSlugOwner = named("api_fuel_slug_owner", `
with owner as (
  select c.item_id id from energy_page_slugs c where c.kind = 'fuel' and c.source_feed = '' and c.slug = $1::text),
keyed as (
  select s.id from fuel_stations s
   where not exists (select 1 from owner) and $2::text <> ''
     and vf_page_key('fuel:' || s.id) = $2::text
     and s.deleted_at is null
   limit 2)
select o.id from owner o union all select k.id from keyed k`, "text", "text")

// FuelStationOfSlug is the id of the filling station a page slug names
// (fuelSlugOwner); "" when the slug names none or its key names more than
// one.
func (s *Store) FuelStationOfSlug(ctx context.Context, slug string) (string, error) {
	if !energy.IsPageSlug(slug) {
		return "", nil
	}
	ids, err := ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]string, error) {
		res, _ := run(ctx, tx, fuelSlugOwner, slug, energy.PageKeyOfSlug(slug))
		return pgx.CollectRows(res, pgx.RowTo[string])
	})
	if err != nil || len(ids) != 1 {
		return "", err
	}
	return ids[0], nil
}

// fuelNotListed is a withdrawn filling station f whose source lists it no more,
// by the one reason its loader writes. A deleted_at of any other reason is a row
// the platform took back itself (a duplicate, a wrong parse): no station its
// source ended, so its address says nothing of one.
const fuelNotListed = `f.deleted_at is not null and f.deleted_reason = 'not_listed_by_source'`

// fuelSlugFormer is what the fuel page slug $1 named or names: the station's
// id and source, when it was withdrawn, and its present page slug, nil without
// a page. It is the only statement that reads the earlier fuel
// addresses, one row by the table's primary key (kind, slug), and it gives no
// datum of the station (data-steward ruling 2026-12-28). A station of no
// family of $2, by its source's rule (ruledFamilies), is no row, as a slug
// nobody had; so is one the platform took back itself (fuelNotListed), and one
// whose row is missing when no family may be shown.
var fuelSlugFormer = named("api_fuel_slug_former", `
with fam as (`+ruledFamilies("(select $2::text[])")+`),
asked as (
  select h.item_id, 1 rank from energy_page_slug_history h where h.kind = 'fuel' and h.slug = $1::text
  union all
  select c.item_id, 0 from energy_page_slugs c where c.kind = 'fuel' and c.source_feed = '' and c.slug = $1::text)
select a.item_id, coalesce(f.source_feed, f.source, ''), f.deleted_at,
       case when f.geom is not null then
         (select c.slug from energy_page_slugs c where c.kind = 'fuel' and c.source_feed = '' and c.item_id = f.id) end
from asked a
cross join fam
left join fuel_stations f on f.id = a.item_id
where case when f.id is null then cardinality(fam.f) > 0 else coalesce(f.source_feed, f.source) = any(fam.f) end
  and (f.deleted_at is null or `+fuelNotListed+`)
order by a.rank
limit 1`, "text", "text[]")

// FormerFuelStation is what the fuel page slug named or still names
// (features.Fuel, fuelSlugFormer).
func (s *Store) FormerFuelStation(ctx context.Context, slug string, families []string) (energy.Former, error) {
	if !energy.IsPageSlug(slug) {
		return energy.Former{}, nil
	}
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (energy.Former, error) {
		var v energy.Former
		err := runRow(ctx, tx, fuelSlugFormer, slug, families).Scan(&v.ID, &v.Family, &v.ClosedAt, &v.LastSlug)
		if errors.Is(err, pgx.ErrNoRows) {
			err = nil // a slug nobody had, or not theirs to know: an answer
		}
		return v, err
	})
}

// fuelWithdrawn reads the last facts of the withdrawn filling station $1 of
// the families $2 for its page's wait (data-steward ruling 2026-12-28, F3, F4,
// F6): name, brand, address, position, and when its source last reported it,
// the later of its last listing and its last price answer. No price, opening
// state or hours leaves the read. A station its source lists is no row, nor one
// the platform took back itself (fuelNotListed).
var fuelWithdrawn = named("api_fuel_withdrawn", `
with fam as (`+ruledFamilies("(select $2::text[])")+`)
select f.id, f.name, f.brand, st_y(f.geom::geometry), st_x(f.geom::geometry), coalesce(f.source_feed, f.source),
       f.street, f.house_no, f.postcode, f.city,
       greatest(f.last_seen_at, (select max(l.observed_at) from fuel_price_latest l
                                  where l.station_id = f.id and l.deleted_at is null and l.source_feed = any(fam.f)))
from fuel_stations f
cross join fam
where f.id = (select $1::text)
  and `+fuelNotListed+` and f.geom is not null
  and coalesce(f.source_feed, f.source) = any(fam.f)`, "text", "text[]")

// WithdrawnFuelStation reads the last facts of one withdrawn filling station
// (features.Fuel, fuelWithdrawn), or energy.ErrNotFound.
func (s *Store) WithdrawnFuelStation(ctx context.Context, id string, families []string) (energy.FuelStationPage, error) {
	out, err := ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (energy.FuelStationPage, error) {
		var v energy.FuelStationPage
		err := runRow(ctx, tx, fuelWithdrawn, id, families).Scan(&v.ID, &v.Name, &v.Brand, &v.Location.Lat, &v.Location.Lon, &v.Family,
			&v.Address.Street, &v.Address.HouseNumber, &v.Address.Postcode, &v.Address.City, &v.LastReported)
		if errors.Is(err, pgx.ErrNoRows) {
			err = nil // listed, or not theirs to know: an answer
		}
		return v, err
	})
	if err == nil && out.ID == "" {
		err = energy.ErrNotFound
	}
	return out, err
}

// FuelSlugs reads the page slugs of the filling stations ids; a station
// with none is not in the map.
func (s *Store) FuelSlugs(ctx context.Context, ids []string) (map[string]string, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (map[string]string, error) {
		rows, _ := run(ctx, tx, fuelSlugs, ids)
		out := map[string]string{}
		var id, slug string
		_, err := pgx.ForEachRow(rows, []any{&id, &slug}, func() error {
			out[id] = slug
			return nil
		})
		return out, err
	})
}

// fuelHours are a station's published hours, their exceptions and its Land,
// with the time the hours were last read from the provider: hours never read
// (no detail_refreshed_at) are none, so no 24 h claim is made without its
// date.
const fuelHours = `case when f.detail_refreshed_at is not null then f.whole_day end,
       case when f.detail_refreshed_at is not null then f.opening_times end, f.detail_refreshed_at,
       case when f.detail_refreshed_at is not null then f.overrides end, coalesce(f.land, '')`

// fuelPrices are a station's newest prices per grade, each with the open
// state the station reported with it.
func fuelPrices(products []string, prices []float64, observed []time.Time, open []*bool) []energy.FuelPrice {
	var out []energy.FuelPrice
	for i := range products {
		out = append(out, energy.FuelPrice{Product: products[i], Price: prices[i], ObservedAt: observed[i], Open: open[i]})
	}
	return out
}

// FuelNear reads the filling stations within q's radius (features.Fuel).
func (s *Store) FuelNear(ctx context.Context, q energy.FuelQuery, families []string) ([]energy.FuelStation, error) {
	return s.fuelStations(ctx, fuelNear, q, float64(q.RadiusM), families, s.reach.FuelNear)
}

// FuelOf reads the filling stations ids (features.Fuel).
func (s *Store) FuelOf(ctx context.Context, ids []string, q energy.FuelQuery, families []string) ([]energy.FuelStation, error) {
	return s.fuelStations(ctx, fuelOf, q, ids, families, len(ids))
}

// fuelStations runs st, the read of the filling stations which says, at most
// limit of them.
func (s *Store) fuelStations(ctx context.Context, st stmt, q energy.FuelQuery, which any, families []string, limit int) ([]energy.FuelStation, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]energy.FuelStation, error) {
		rows, _ := run(ctx, tx, st, q.At.Lon, q.At.Lat, which, families, limit)
		return pgx.CollectRows(rows, func(r pgx.CollectableRow) (energy.FuelStation, error) {
			var (
				v        energy.FuelStation
				products []string
				prices   []float64
				observed []time.Time
				open     []*bool
			)
			err := r.Scan(&v.ID, &v.Name, &v.Brand, &v.Location.Lat, &v.Location.Lon, &v.DistanceM, &v.Family,
				&v.Hours.WholeDay, &v.Hours.Times, &v.Hours.AsOf, &v.Hours.Exceptions, &v.Hours.Land, &products, &prices, &observed, &open,
				&v.Address.Street, &v.Address.HouseNumber, &v.Address.Postcode, &v.Address.City)
			v.Prices = fuelPrices(products, prices, observed, open)
			v.Open, v.OpenObservedAt = energy.Reported(v.Prices)
			return v, err
		})
	})
}

// fuelCoverage reads what the families $4 hold around the position $1, $2
// (longitude, latitude): the stations within $3 metres; the metres to the
// nearest one with a price for the grade $5 (null: any grade) within $6
// metres; and, for a grade, the stations within $3 with no price for it
// reported in the $7 seconds before the instant $8. As the platform's
// coverage read, by no filter but the grade. Each price check is a probe of
// one station's newest prices (fuel_price_latest's key), as the price
// read's.
//
//nolint:misspell // materialized is the SQL keyword
var fuelCoverage = named("api_fuel_coverage", `
with here as (select st_setsrid(st_makepoint((select $1::float8), (select $2::float8)), 4326)::geography g),
fam as (`+ruledFamilies("(select $4::text[])")+`),
held as not materialized (
  select f.id station_id, f.geom loc
  from fuel_stations f, fam
  where f.deleted_at is null and f.geom is not null and coalesce(f.source_feed, f.source) = any(fam.f))
select
  (select count(*)::int from held, here where st_dwithin(held.loc, here.g, (select $3::float8))),
  (select min(st_distance(held.loc, here.g)) from held, here
    where st_dwithin(held.loc, here.g, (select $6::float8))
      and exists (select 1 from fuel_price_latest o
                   where o.station_id = held.station_id and o.deleted_at is null and o.price is not null
                     and ((select $5::text) is null or o.product = (select $5::text)) and o.source_feed = any((select fam.f from fam)::text[]))),
  case when (select $5::text) is null then 0 else
  (select count(*)::int from held, here where st_dwithin(held.loc, here.g, (select $3::float8))
     and not exists (select 1 from fuel_price_latest o
                      where o.station_id = held.station_id and o.deleted_at is null and o.price is not null and o.product = (select $5::text)
                        and o.observed_at > (select $8::timestamptz) - make_interval(secs => (select $7::int))
                        and o.source_feed = any((select fam.f from fam)::text[]))) end`,
	"float8", "float8", "float8", "text[]", "text", "float8", "int", "timestamptz")

// FuelCoverage reads what the families hold around q's position
// (features.Fuel).
func (s *Store) FuelCoverage(ctx context.Context, q energy.FuelQuery, families []string, now time.Time) (energy.FuelCoverage, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (energy.FuelCoverage, error) {
		var (
			c     energy.FuelCoverage
			grade *string
		)
		if q.Fuel != "" {
			grade = &q.Fuel
		}
		rows, _ := run(ctx, tx, fuelCoverage, q.At.Lon, q.At.Lat, float64(q.RadiusM), families, grade, float64(energy.MaxFuelRadiusM),
			int(q.Fresh/time.Second), now)
		_, err := pgx.CollectOneRow(rows, func(r pgx.CollectableRow) (struct{}, error) {
			return struct{}{}, r.Scan(&c.StationsInRadius, &c.NearestPricedM, &c.WithoutCurrent)
		})
		return c, err
	})
}

// fuelByID reads one filling station by its id ($1) with its address and,
// per grade, its newest price (fuel_price_latest, as the price read's)
// reported in the held window ($3 seconds) up to the instant $4; $2 the
// families. Withdrawn, it is not found.
var fuelByID = named("api_fuel_by_id", `
with fam as (`+ruledFamilies("(select $2::text[])")+`)
select f.id, f.name, f.brand, st_y(f.geom::geometry), st_x(f.geom::geometry), coalesce(f.source_feed, f.source),
       `+fuelHours+`, f.street, f.house_no, f.postcode, f.city,
       coalesce(p.products, '{}'), coalesce(p.prices, '{}'), coalesce(p.observed, '{}'), coalesce(p.open, '{}')
from fuel_stations f
cross join fam
left join lateral (
  select array_agg(l.product order by l.product) products,
         array_agg(l.price::float8 order by l.product) prices,
         array_agg(l.observed_at order by l.product) observed,
         array_agg(l.is_open order by l.product) open
  from fuel_price_latest l
  where l.station_id = f.id and l.deleted_at is null and l.price is not null
    and l.observed_at > (select $4::timestamptz) - make_interval(secs => (select $3::int)) and l.observed_at <= (select $4::timestamptz)
    and l.source_feed = any(fam.f)) p on true
where f.id = (select $1::text)
  and f.deleted_at is null and f.geom is not null
  and coalesce(f.source_feed, f.source) = any(fam.f)`, "text", "text[]", "int", "timestamptz")

// FuelStation reads one filling station by its id (features.Fuel), or
// energy.ErrNotFound.
func (s *Store) FuelStation(ctx context.Context, id string, families []string, now time.Time, held time.Duration) (energy.FuelStationPage, error) {
	out, err := ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (energy.FuelStationPage, error) {
		var (
			v        energy.FuelStationPage
			products []string
			prices   []float64
			observed []time.Time
			open     []*bool
		)
		rows, _ := run(ctx, tx, fuelByID, id, families, int(held.Seconds()), now)
		_, err := pgx.CollectOneRow(rows, func(r pgx.CollectableRow) (struct{}, error) {
			return struct{}{}, r.Scan(
				&v.ID, &v.Name, &v.Brand, &v.Location.Lat, &v.Location.Lon, &v.Family, &v.Hours.WholeDay, &v.Hours.Times, &v.Hours.AsOf, &v.Hours.Exceptions, &v.Hours.Land,
				&v.Address.Street, &v.Address.HouseNumber, &v.Address.Postcode, &v.Address.City, &products, &prices, &observed, &open)
		})
		if errors.Is(err, pgx.ErrNoRows) {
			// No such station is an answer, not a failure of storage.
			return energy.FuelStationPage{}, nil
		}
		v.Prices = fuelPrices(products, prices, observed, open)
		v.Open, v.OpenObservedAt = energy.Reported(v.Prices)
		return v, err
	})
	if err == nil && out.ID == "" {
		err = energy.ErrNotFound
	}
	return out, err
}

// osmFuelUnpriced reads the OpenStreetMap filling stations of the families
// $4 within $3 metres of ($1, $2) that no station the prices are held for
// stands within 300 m of, nearest first, $5 at most, as today's
// OSM_FUEL_STATIONS_NEAR and its twin filter read them: the forty nearest
// fuel amenities in Germany's boundary whose name, where it has one, is not a gas dealer's
// ($6 the brand, $7 the name filter, as the station search spells them),
// then those without a held twin. No id, no state, no grade, no price.
//
//nolint:misspell // materialized is the SQL keyword
var osmFuelUnpriced = named("api_osm_fuel_unpriced", `
with cand as materialized (
  select p.name, p.brand, p.street, p.house_number, p.postcode, p.place, p.geom, p.source_id, p.id, `+operatorShown("p")+` operator, `+osmFacts("p")+`,
         st_distance(p.geom, `+atPosition+`) d
  from osm_pois p
  where p.closed_at is null and p.category = 'amenity' and p.category_value = 'fuel'
    and exists (select 1 from osm_boundary_de de_b where st_covers(de_b.geom, p.geom::geometry))
    and coalesce(p.name, '') !~* '(propan|fl(ü|ue)ssiggas(handel|vertrieb)|gashandel|gasflaschen)'
    and st_dwithin(p.geom, `+atPosition+`, (select $3::float8))
    and `+ofFamilies("osm_pois", "p", "(select $4::text[])::text[]")+`
    and ((select $6::text) is null or coalesce(p.brand, '') ilike '%' || (select $6::text) || '%' or p.name ilike '%' || (select $6::text) || '%')
    and ((select $7::text) is null or p.name ilike '%' || (select $7::text) || '%' or coalesce(p.brand, '') ilike '%' || (select $7::text) || '%')
  order by p.geom <-> `+atPosition+`
  limit 40)
select c.name, c.brand, c.street, c.house_number, c.postcode, c.place, st_y(c.geom::geometry), st_x(c.geom::geometry), round(c.d)::int, c.source_id, c.id, c.operator, `+osmFacts("c")+`
from cand c
where not exists (select 1 from fuel_stations s where s.deleted_at is null and s.geom is not null and st_dwithin(s.geom, c.geom, 300))
order by c.d
limit (select $5::bigint)`, "float8", "float8", "float8", "text[]", "bigint", "text", "text")

// OSMFuelNear reads the OpenStreetMap filling stations without a price
// within q's radius (features.FuelStations).
func (s *Store) OSMFuelNear(ctx context.Context, q energy.FuelQuery, families []string, limit int) ([]energy.OSMFuelStation, error) {
	out, err := ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]energy.OSMFuelStation, error) {
		rows, _ := runLast(ctx, tx, osmFuelUnpriced, q.At.Lon, q.At.Lat, float64(q.RadiusM), families, limit, nonEmpty(q.Brand), nonEmpty(q.Name))
		return pgx.CollectRows(rows, func(r pgx.CollectableRow) (energy.OSMFuelStation, error) {
			var (
				v     energy.OSMFuelStation
				facts factsRow
			)
			err := r.Scan(append([]any{&v.Name, &v.Brand, &v.Address.Street, &v.Address.HouseNumber, &v.Address.Postcode, &v.Address.City,
				&v.Location.Lat, &v.Location.Lon, &v.DistanceM, &v.Family, &v.Key, &v.Operator}, facts.dest()...)...)
			v.Facts = facts.facts()
			return v, err
		})
	})
	if err != nil {
		return nil, err
	}
	return out, s.streetsOfUnnamed(ctx, families, func(yield func(placeWhere) bool) {
		for i := range out {
			if !yield(placeWhere{out[i].Name, out[i].Address.Street, out[i].Location, &out[i].NearStreet}) {
				return
			}
		}
	})
}

// nonEmpty is s, or nil when it is empty.
func nonEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// fuelBoard reads the national fuel board as the platform's board read
// takes it: each station's newest price per grade (a positive price, the
// station not reported closed, not retracted), observed up to $1 and inside
// the held window $2 seconds; per Land, the current stations first (inside
// the cache window $4 seconds), cheapest E10, E5, then diesel, then the
// newest, then by their words; at most $3 a Land, with how many the Land
// holds. The platform reads it through a view granted to its own role
// alone; this is that view inlined on the base tables it reads, with the
// same retraction filter. The row of no Land carries the unplaced count.
// No family filter: the board is the platform's, read whole, as it does.
// Only the stations with a price inside the held window are grouped (their
// newest price is in it, or they are not on the board), found by the index
// of the prices' instants (fuel_price_latest_observed): every station's
// prices were grouped before the window was applied, a sequential scan of
// fuel_price_latest at each read (#338; 2 438 of 13 227 stations held a
// price in the 72 hours on prod, 2026-12-19).
var fuelBoard = named("api_fuel_board", `
with p as (
  select f.station_id, max(f.observed_at) observed_at,
         max(f.price) filter (where f.product = 'e5') e5,
         max(f.price) filter (where f.product = 'e10') e10,
         max(f.price) filter (where f.product = 'diesel') diesel
  from fuel_price_latest f
  where f.deleted_at is null and f.price is not null and f.price > 0 and f.is_open is not false
    and f.station_id in (select c.station_id from fuel_price_latest c
                          where c.deleted_at is null and c.price is not null
                            and c.observed_at <= (select $1::timestamptz)
                            and c.observed_at > (select $1::timestamptz) - make_interval(secs => (select $2::int8)))
  group by f.station_id
),
v as (
  select s.land, s.brand, s.name, s.street, s.house_no, s.postcode, s.city, p.e5, p.e10, p.diesel, p.observed_at, s.town_places
  from p join fuel_stations s on s.id = p.station_id and s.deleted_at is null
),
b as (
  select v.land, v.brand, v.name, v.street, v.house_no, v.postcode, v.city, v.e5, v.e10, v.diesel, v.observed_at, v.town_places,
         (v.observed_at > (select $1::timestamptz) - make_interval(secs => (select $4::int8))) as current
  from v
  where v.observed_at <= (select $1::timestamptz)
    and v.observed_at > (select $1::timestamptz) - make_interval(secs => (select $2::int8))
),
r as (
  select b.land, b.brand, b.name, b.street, b.house_no, b.postcode, b.city, b.e5, b.e10, b.diesel, b.observed_at, b.town_places, b.current,
         row_number() over (partition by b.land
                            order by b.current desc,
                                     case when b.current then b.e10 end asc nulls last,
                                     case when b.current then b.e5 end asc nulls last,
                                     case when b.current then b.diesel end asc nulls last,
                                     b.observed_at desc,
                                     b.brand, b.name, b.street, b.house_no, b.postcode) as rn,
         count(*) over (partition by b.land)::int as land_count
  from b
)
select land, brand, name, street, house_no, postcode, city,
       e5::text, e10::text, diesel::text,
       observed_at, current, land_count, town_places
from r
where rn <= (select $3::int8)
order by land nulls last, rn`, "timestamptz", "int8", "int8", "int8")

// FuelBoard reads the board at the instant at (features.FuelBoard): held is
// the held window, window the cache window.
func (s *Store) FuelBoard(ctx context.Context, at time.Time, held, window time.Duration) ([]energy.FuelBoardRow, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]energy.FuelBoardRow, error) {
		rows, _ := run(ctx, tx, fuelBoard, at, int64(held/time.Second), int64(energy.FuelBoardPerLand), int64(window/time.Second))
		var out []energy.FuelBoardRow
		var r energy.FuelBoardRow
		_, err := pgx.ForEachRow(rows, []any{&r.Land, &r.Brand, &r.Name, &r.Street, &r.HouseNo, &r.Postcode, &r.City,
			&r.E5, &r.E10, &r.Diesel, &r.ObservedAt, &r.Current, &r.LandCount, &r.TownPlaces}, func() error {
			out = append(out, r)
			// The next row's places are decoded afresh, never into this
			// row's array.
			r.TownPlaces = nil
			return nil
		})
		return out, err
	})
}

// fuelSummary reads the national summary as today's fuel tile reads it
// (the platform's FUEL_DIGEST_SQL): per active MTS-K grade, the cheapest
// current price (a positive price, the station not reported closed, not
// retracted, observed up to $1 and inside the cache window $2 seconds; the
// newer observation, then the station's name, breaking a tie) with its
// station's words, Land and stored Gemeinden; the median of those prices
// rounded to the tenth of a cent, how many there are and their window; and
// the newest price held for the grade at all. The platform reads it
// through views granted to its own role; this is them inlined on the base
// tables, with the same retraction filter. No family filter: the summary
// is the platform's, read whole, as the board is. The newest price of a
// grade is read per grade from the index of the prices' instants
// (fuel_price_latest_observed, newest first, the first of the grade): a
// grouping of every price of the table was a sequential scan of it at each
// read (#338). The cheapest is chosen on the window's prices alone, and
// only its candidates (the grade's lowest price, then its newest
// observation) take their station's words: a sort of every window price
// with its station's words, for a name that breaks a tie only, took a third
// of the read (on prod 1 255 prices in a 6-hour window, 20 ms; 13 ms).
var fuelSummary = named("api_fuel_summary", `
with fresh as (
  select f.product, f.price, f.observed_at, f.station_id
  from fuel_price_latest f
  join fuel_stations s on s.id = f.station_id and s.deleted_at is null
  where f.deleted_at is null and f.price is not null and f.price > 0 and f.is_open is not false
    and f.observed_at <= (select $1::timestamptz)
    and f.observed_at > (select $1::timestamptz) - make_interval(secs => (select $2::int8))
),
agg as (
  select product, percentile_cont(0.5) within group (order by price) median_price, count(*)::int station_count,
         min(observed_at) window_from, max(observed_at) window_to, min(price) low
  from fresh
  group by product
),
cheapest as (
  select distinct on (c.product) c.product, c.price, c.observed_at, s.name station, s.brand, s.street, s.house_no, s.postcode, s.city, s.land, s.town_places
  from (select fr.product, fr.price, fr.observed_at, fr.station_id,
               max(fr.observed_at) over (partition by fr.product) as newest
          from fresh fr join agg a on a.product = fr.product and fr.price = a.low) c
  join fuel_stations s on s.id = c.station_id
  where c.observed_at = c.newest
  order by c.product, s.name asc
)
select pr.code, pr.label, pr.unit, c.price::text, c.brand, c.station, c.street, c.house_no, c.postcode, c.city, c.land, c.town_places,
       c.observed_at, round(a.median_price::numeric, 3)::text, coalesce(a.station_count, 0), a.window_from, a.window_to,
       (select max(e.observed_at) from fuel_price_latest e
         where e.product = pr.code and e.deleted_at is null and e.price is not null) as last_seen_any
from fuel_products pr
left join cheapest c on c.product = pr.code
left join agg a on a.product = pr.code
where pr.active and pr.mtsk
order by pr.code`, "timestamptz", "int8")

// FuelSummary reads the national summary at the instant at
// (features.FuelBoard): window is the cache window.
func (s *Store) FuelSummary(ctx context.Context, at time.Time, window time.Duration) ([]energy.FuelSummaryRow, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]energy.FuelSummaryRow, error) {
		rows, _ := run(ctx, tx, fuelSummary, at, int64(window/time.Second))
		return pgx.CollectRows(rows, func(r pgx.CollectableRow) (energy.FuelSummaryRow, error) {
			var v energy.FuelSummaryRow
			err := r.Scan(&v.Product, &v.Label, &v.Unit, &v.Price, &v.Brand, &v.Name, &v.Street, &v.HouseNo, &v.Postcode, &v.City, &v.Land, &v.TownPlaces,
				&v.ObservedAt, &v.Median, &v.StationCount, &v.WindowFrom, &v.WindowTo, &v.LastSeen)
			return v, err
		})
	})
}

// townSlugs reads the stored page slug of each Gemeinde key of $1 that has
// one, as the API's other place links read it (place_slugs by its key).
var townSlugs = named("api_town_slugs", `
select s.ags, s.slug from place_slugs s where s.ags = any((select $1::text[])::text[]) order by s.ags`, "text[]")

// TownSlugs reads the stored page slug of each of the Gemeinde keys ags
// that has one; a key with none is absent.
func (s *Store) TownSlugs(ctx context.Context, ags []string) (map[string]string, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (map[string]string, error) {
		rows, _ := run(ctx, tx, townSlugs, ags)
		out := map[string]string{}
		var a, slug string
		_, err := pgx.ForEachRow(rows, []any{&a, &slug}, func() error { out[a] = slug; return nil })
		return out, err
	})
}
