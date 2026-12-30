package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// motorwayFuel reads the filling stations along a motorway as the
// platform's motorway fuel card reads them (MOTORWAY_FUEL_SQL): around each
// anchor (lon $1, lat $2, radius $3 metres, service area $4, place on the
// line $5, location code $6) the $10 nearest (fuel.motorway_per_anchor)
// stations of the families $9 within the radius, each station once, at the
// anchor first in road order (then the nearer); with its page slug and,
// per grade of the fuel products, its newest price of those families
// reported in the held window ($8 seconds) up to the instant $7. Service
// areas first, then road order, distance and id. Withdrawn stations and
// prices are not read.
//
//nolint:misspell // materialized is the SQL keyword
var motorwayFuel = named("api_motorway_fuel", `
with fam as (`+ruledFamilies("(select $9::text[])")+`),
a as materialized (
  select a.lon, a.lat, a.radius, a.service, a.ord, a.lcd
  from unnest((select $1::float8[]), (select $2::float8[]), (select $3::float8[]), (select $4::boolean[]), (select $5::int[]), (select $6::int[]))
       as a(lon, lat, radius, service, ord, lcd)),
near as materialized (
  select distinct on (s.id) s.id, s.name, s.brand, s.lat, s.lon, s.family, s.whole_day, s.opening_times, s.detail_refreshed_at, s.overrides, s.land,
         s.street, s.house_no, s.postcode, s.city, s.metres, s.ord, s.lcd, s.service
  from a
  cross join fam
  cross join lateral (
    select f.id, f.name, f.brand, st_y(f.geom::geometry) lat, st_x(f.geom::geometry) lon, coalesce(f.source_feed, f.source) family,
           case when f.detail_refreshed_at is not null then f.whole_day end whole_day,
           case when f.detail_refreshed_at is not null then f.opening_times end opening_times, f.detail_refreshed_at,
           case when f.detail_refreshed_at is not null then f.overrides end overrides, coalesce(f.land, '') land, f.street, f.house_no, f.postcode, f.city,
           st_distance(f.geom, st_setsrid(st_makepoint(a.lon, a.lat), 4326)::geography) metres, a.ord, a.lcd, a.service
    from fuel_stations f
    where f.deleted_at is null and f.geom is not null
      and coalesce(f.source_feed, f.source) = any(fam.f)
      and st_dwithin(f.geom, st_setsrid(st_makepoint(a.lon, a.lat), 4326)::geography, a.radius)
    order by f.geom <-> st_setsrid(st_makepoint(a.lon, a.lat), 4326)::geography
    limit $10::int) s
  order by s.id, s.ord, s.metres)
select n.id, n.name, n.brand, n.lat, n.lon, n.family, n.whole_day, n.opening_times, n.detail_refreshed_at, n.overrides, n.land,
       n.street, n.house_no, n.postcode, n.city, n.metres, n.ord, n.lcd, n.service,
       (select eps.slug from energy_page_slugs eps where eps.kind = 'fuel' and eps.source_feed = '' and eps.item_id = n.id),
       coalesce(p.products, '{}'), coalesce(p.prices, '{}'), coalesce(p.observed, '{}'), coalesce(p.open, '{}')
from near n
cross join fam
left join lateral (
  select array_agg(l.product order by l.product) products,
         array_agg(l.price::float8 order by l.product) prices,
         array_agg(l.observed_at order by l.product) observed,
         array_agg(l.is_open order by l.product) open
  from fuel_price_latest l
  join fuel_products pr on pr.code = l.product
  where l.station_id = n.id and l.deleted_at is null and l.price is not null
    and l.source_feed = any(fam.f)
    and l.observed_at > (select $7::timestamptz) - make_interval(secs => (select $8::int)) and l.observed_at <= (select $7::timestamptz)) p on true
order by n.service desc, n.ord, n.metres, n.id`, "float8[]", "float8[]", "float8[]", "boolean[]", "int[]", "int[]", "timestamptz", "int", "text[]", "int")

// MotorwayFuel reads the filling stations along the motorway road, or
// along the stretch q of it (nil: the whole road), as the platform's
// motorway fuel card reads them (features.FuelBoards): the anchors on the
// road's register (roads.FuelAnchorsOf), then the stations of the families
// around them with their prices held at at. A road with no line, or a
// stretch with no anchor, reads none; an exit that is no junction of the
// road is roads.ErrUnknownExit.
func (s *Store) MotorwayFuel(ctx context.Context, road string, q *roads.StretchQuery, families []string, at time.Time, held time.Duration) (roads.FuelAlong, []energy.MotorwayFuelRow, error) {
	shapes, err := s.roadShapes(ctx)
	if err != nil {
		return roads.FuelAlong{}, nil, err
	}
	reg := shapes[road].register
	var st *roads.Stretch
	if q != nil {
		if st, err = roads.StretchOf(reg, *q); err != nil {
			return roads.FuelAlong{}, nil, err
		}
	}
	a := roads.FuelAnchorsOf(reg, st, s.reach.Fuel)
	along := roads.FuelAlong{Junctions: reg.Junctions, ServiceNames: a.ServiceNames}
	if len(a.Ord) == 0 {
		return along, nil, nil
	}
	rows, err := ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]energy.MotorwayFuelRow, error) {
		rs, _ := run(ctx, tx, motorwayFuel, a.Lons, a.Lats, a.Radius, a.Service, a.Ord, a.Codes, at, int(held.Seconds()), families, s.reach.PerAnchor)
		return pgx.CollectRows(rs, func(r pgx.CollectableRow) (energy.MotorwayFuelRow, error) {
			var (
				v        energy.MotorwayFuelRow
				products []string
				prices   []float64
				observed []time.Time
				open     []*bool
			)
			err := r.Scan(&v.ID, &v.Name, &v.Brand, &v.Location.Lat, &v.Location.Lon, &v.Family, &v.Hours.WholeDay, &v.Hours.Times, &v.Hours.AsOf, &v.Hours.Exceptions, &v.Hours.Land,
				&v.Address.Street, &v.Address.HouseNumber, &v.Address.Postcode, &v.Address.City, &v.Metres, &v.Ord, &v.Code, &v.Service,
				&v.Slug, &products, &prices, &observed, &open)
			v.Prices = fuelPrices(products, prices, observed, open)
			return v, err
		})
	})
	return along, rows, err
}
