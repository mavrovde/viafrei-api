package store

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
)

// nearbyAmenityCase maps an OpenStreetMap tag to the platform's amenity word.
const nearbyAmenityCase = `case when o.category || '=' || o.category_value in ('amenity=toilets') then 'toilet' when o.category || '=' || o.category_value in ('amenity=shower') then 'shower' when o.category || '=' || o.category_value in ('amenity=restaurant') then 'restaurant' when o.category || '=' || o.category_value in ('amenity=fast_food') then 'snack' when o.category || '=' || o.category_value in ('amenity=cafe') then 'cafe' when o.category || '=' || o.category_value in ('shop=convenience', 'shop=kiosk', 'shop=supermarket') then 'shop' when o.category || '=' || o.category_value in ('amenity=drinking_water') then 'drinking_water' end`

// parkingNearbyOSM reads, for each site ($1 longitudes, $2 latitudes, $3
// radii), the nearest OpenStreetMap place of each amenity within its radius,
// of the families $4, as today's PARKING_NEARBY_OSM.
var parkingNearbyOSM = named("api_parking_nearby_osm", `
select s.ord::int as site, x.amenity, x.name, x.metres, x.lat, x.lon, x.extract_date
  from unnest((select $1::float8[]), (select $2::float8[]), (select $3::float8[])) with ordinality as s(lon, lat, radius, ord)
  cross join lateral (
    select distinct on (k.amenity) k.amenity, k.name, k.metres, k.lat, k.lon, k.extract_date
      from (
        select `+nearbyAmenityCase+` as amenity, o.name,
               round(st_distance(o.geom, st_setsrid(st_makepoint(s.lon, s.lat), 4326)::geography))::int as metres,
               st_y(o.geom::geometry) as lat, st_x(o.geom::geometry) as lon, o.extract_date::text as extract_date
          from osm_pois o
         where o.closed_at is null and (o.category || '=' || o.category_value) in ('amenity=toilets', 'amenity=shower', 'amenity=restaurant', 'amenity=fast_food', 'amenity=cafe', 'shop=convenience', 'shop=kiosk', 'shop=supermarket', 'amenity=drinking_water')
           and `+ofFamilies("osm_pois", "o", "(select $4::text[])::text[]")+`
           and st_dwithin(o.geom, st_setsrid(st_makepoint(s.lon, s.lat), 4326)::geography, s.radius)
      ) k
     order by k.amenity, k.metres, k.name
  ) x
 order by s.ord, x.metres, x.amenity`, "float8[]", "float8[]", "float8[]", "text[]")

// parkingOSMNear reads OpenStreetMap's car parks within $3 m of ($1, $2)
// named after $4 (any name, or none, when null), of the families $6: those a
// visitor's car may use first (osmParkingClosed), in each part spaces along a
// street last (osmKerb), then nearest first, at most $5, with what states their
// rule, what they state of themselves and how many the radius holds in all.
//
// A town holds thousands and an answer lists a few, so where the radius holds
// more than are asked each part is walked from its centre outward and left as
// soon as the list is full (osmParkingParts); every row is judged and sorted only
// where they are few, or a name is asked.
//
//nolint:misspell // materialized is the SQL keyword
var parkingOSMNear = named("api_parking_osm_near", `
with total as materialized (
  select count(*)::int n from osm_pois o where `+osmParkingWithin+`),
few as materialized (
  select o.id, st_distance(o.geom, `+osmParkingAt+`) as distance_m, `+osmParkingClosed+` as closed, `+osmKerb+` as kerb
  from osm_pois o
  where `+osmParkingWithin+` and not (`+osmParkingMany+`)
  order by closed, kerb, distance_m, o.id
  limit (select $5::int8)),
`+osmParkingParts+`
select o.osm_type || '/' || o.osm_id::text as id, o.name, o.operator, o.street, o.house_number, o.postcode, o.place,
       st_y(o.geom::geometry) as lat, st_x(o.geom::geometry) as lon,
       o.extract_date::text as extract_date, st_distance(o.geom, `+osmParkingAt+`) as distance_m, o.access, `+osmParkingNames+` as names, n.closed, (select n from total), n.kerb, `+osmFacts("o")+`
from near n
join osm_pois o on o.id = n.id
order by n.closed, n.kerb, distance_m, n.id`, "float8", "float8", "float8", "text", "int8", "text[]")

const (
	osmParkingAt = `st_setsrid(st_makepoint((select $1::float8), (select $2::float8)), 4326)::geography`
	// osmParkingMany is whether the radius holds more than are asked, whatever
	// their names.
	osmParkingMany = `(select $4::text) is null and (select n from total) > (select $5::int8)`
)

// osmParkingWithin is whether o is a car park parkingOSMNear asks for.
var osmParkingWithin = `o.closed_at is null and o.category = 'amenity' and o.category_value = 'parking'
    and ((select $4::text) is null or o.name ~* (select $4::text))
    and ` + ofFamilies("osm_pois", "o", "(select $6::text[])::text[]") + `
    and st_dwithin(o.geom, ` + osmParkingAt + `, (select $3::float8))`

// osmParkingParts are the parts of parkingOSMNear's list in its order, each read
// nearest first for as many as the parts before it leave room for, and near, the
// rows of all.
//
//nolint:misspell // materialized is the SQL keyword
var osmParkingParts = func() string {
	var parts, all []string
	room := `(select $5::int8)`
	for _, closed := range []bool{false, true} {
		for _, kerb := range []bool{false, true} {
			name := "part" + strconv.Itoa(len(parts)+1)
			parts = append(parts, name+` as materialized (
  select o.id from osm_pois o
  where `+osmParkingWithin+` and `+osmParkingMany+`
    and (`+osmParkingClosed+`) = `+strconv.FormatBool(closed)+` and `+osmKerb+` = `+strconv.FormatBool(kerb)+`
  order by o.geom <-> `+osmParkingAt+`
  limit `+room+`)`)
			all = append(all, `select id, `+strconv.FormatBool(closed)+`, `+strconv.FormatBool(kerb)+` from `+name)
			room += ` - (select count(*) from ` + name + `)`
		}
	}
	return strings.Join(parts, ",\n") + `,
near(id, closed, kerb) as (select id, closed, kerb from few union all ` + strings.Join(all, " union all ") + `)`
}()

// roadContextNear reads, for each kind ($3, with its radius $4, count $5,
// preferred variant $7, one per name $8, parts counted $9 and flag $10), the
// open, answerable road context rows of the families $11 that their rule and
// their own facts leave open (openFamilies) within the radius
// of ($1, $2), whose period holds the Berlin day of $6 and whose feed was
// checked within three of its cycles, as today's ROAD_CONTEXT_NEAR over
// road_context_live.
var roadContextNear = named("api_parking_road_context", roadContextSQL("", "", ""), roadContextTypes...)

// roadContextTypes are the types of the road context statements' arguments.
var roadContextTypes = []string{"float8", "float8", "text[]", "float8[]", "int[]", "timestamptz", "text[]", "boolean[]", "boolean[]", "text[]", "text[]"}

// roadContextSQL is the road context read of roadContextNear, with the
// columns outer at the end of its list, read from the columns inner of a
// kind (d: its entries by name, one each, where the rule names a street or
// route once), of the rows w under the further condition where.
//
// The surroundings are read once, within the widest radius up to
// contextWideM, whatever the number of kinds: no index of the places holds the
// kind, so a read for each would pass every other kind's rows again. A kind
// asked farther is read by its name instead, from the index of the sources'
// kinds: people travel far for few things (the road border crossings), and
// reading the surroundings as far as for them passed every other kind's rows
// of a region for the entries of 1 500 metres. A row outside its own kind's box is
// dropped before its facts are read; a kind that is not asked has no place in
// the list of the kinds, so no box.
// That place (ord) is worked out once a row, in one object of the kinds asked:
// compared one by one, for the row, its box and its radius, the kinds were a
// third of the read of a crowded place.
// A row in its box is looked at on the plane before it is measured on the
// ellipsoid: a cycle route of 30 000 points whose box holds the point passes
// far from it, and its distance took 40 ms. A point is measured at once: that
// costs no more than the look. It is measured without turning it into a
// geography, and rounded as st_distance rounds. The plane's reach is a hundredth
// and 50 metres longer, and for a row past that whose lines may bend farther
// away from the plane's (planeBendM), as much as they may. The sources of the
// rows found are asked once whether they are open and checked, not once a row:
// asked of every source of the question they were most of the read of a place
// with few rows, which is most places. A long line is measured by the part of
// it that lies near (distanceNear). The rows are
// counted and ranked by a few narrow columns (m, t); the wide ones are read
// of the listed rows alone, by their key. A row is measured once: its
// distance decides whether it lies in its kind's radius, but for the
// hundredth at the edge, where st_dwithin does, which can differ from the
// distance there.
//
//nolint:misspell // materialized is the SQL keyword
func roadContextSQL(outer, inner, where string) string {
	const (
		point  = `st_setsrid(st_makepoint((select $1::float8), (select $2::float8)), 4326)`
		degree = ` / 111320.0 / greatest(cos(radians((select $2::float8))), 0.2)`
	)
	of := func(array string) string { return `((select ` + array + `))[r.ord]` }
	// near is the open rows of the sources asked that lie in the box of their
	// own kind and near the point on the plane, among those found finds.
	// Whether a row is of a source asked is asked once it is found, not to
	// find one (is true: no index condition).
	const ofKind = `((select $4::float8[]))[w.ord]`
	near := func(ord, found string) string {
		return `
  select w.ord, w.source_feed, w.feature_id, w.variant, w.name, w.props, w.geom
    from (select ` + ord + ` as ord, w.source_feed, w.feature_id, w.variant, w.name, w.props, w.geom
            from road_context_features w
           where w.closed_at is null and w.answerable
             and ` + found + `
             and (w.source_feed = any((select $11::text[])::text[])) is true
          offset 0) w
   where w.ord is not null
     and (w.geom && ((select array_agg(st_expand(` + point + `, b.r` + degree + `) order by b.ord) from unnest((select $4::float8[])) with ordinality b(r, ord)))[w.ord]) is true
     and case when st_geometrytype(w.geom) = 'ST_Point' then true
              when st_dwithin(w.geom, ` + point + `, (1.01 * ` + ofKind + ` + 50)` + degree + `) then true
              when ` + planeBendM("w.geom") + ` <= 50 then false
              else st_dwithin(w.geom, ` + point + `, (1.01 * ` + ofKind + ` + ` + planeBendM("w.geom") + `)` + degree + `) end
     and (w.props->>'valid_from' is null or w.props->>'valid_from' <= to_char((select $6::timestamptz) at time zone 'Europe/Berlin', 'YYYY-MM-DD'))
     and (w.props->>'valid_to' is null or w.props->>'valid_to' >= to_char((select $6::timestamptz) at time zone 'Europe/Berlin', 'YYYY-MM-DD'))` + where
	}
	const kinds = `unnest((select $3::text[]), (select $4::float8[])) with ordinality a(kind, r, ord) where a.r `
	return `
with near as materialized (
  (` + near(`((select jsonb_object_agg(a.kind, a.ord) from `+kinds+`<= `+contextWideM+`) ->> w.kind)::int`, `w.geom && (select st_expand(`+point+`, (select max(a.r) from `+kinds+`<= `+contextWideM+`)`+degree+`))`) + `
  offset 0)
  union all
  (select n.ord, n.source_feed, n.feature_id, n.variant, n.name, n.props, n.geom from (select a.kind, a.ord::int as ord from ` + kinds + `> ` + contextWideM + `) k cross join lateral (` + near("k.ord", `w.kind = k.kind and w.source_feed = any((select $11::text[])::text[])`) + `
  offset 0) n)
),
sources as materialized (
  select coalesce(array_agg(c.feed_key), '{}')::text[] keys from feed_checks c
   where c.feed_key = any((` + openFamilies("(select array(select distinct n.source_feed from near n))") + `)::text[])
     and (c.checked_at > (select $6::timestamptz) - make_interval(secs => 3 * coalesce(c.cadence_s, 86400)) or (c.paused and c.checked_at is not null))
),
measured as (
  select r.ord, r.source_feed, r.feature_id, r.variant, r.name, r.props, r.geom, ` + of("$4::float8[]") + ` as radius_m,
         case when st_geometrytype(r.geom) = 'ST_Point' then round(st_distancespheroid(r.geom, (select ` + point + `)) * 1e8) / 1e8 else ` + distanceNear("r.geom", point, of("$4::float8[]"), degree) + ` end as distance_m
    from near r
   where r.source_feed = any((select f.keys from sources f)::text[])
  offset 0
),
m as materialized (
  select r.ord, r.source_feed, r.feature_id, r.variant, r.distance_m,
         case when ` + of("$8::boolean[]") + ` then r.name end as name, case when ` + of("$8::boolean[]") + ` then r.props->>'valid_to' end as valid_to,
         case when ` + of("$9::boolean[]") + `
              then (select count(*)::int from st_dump(r.geom) d where st_dwithin(d.geom::geography, ` + point + `::geography, r.radius_m))
              else 1 end as parts_in,
         r.props->>` + of("$10::text[]") + ` = 'true' as flagged
    from measured r
   where case when r.distance_m < 0.99 * r.radius_m then true when r.distance_m > 1.01 * r.radius_m then false
              else st_dwithin(r.geom::geography, ` + point + `::geography, r.radius_m) end
),
t as materialized (
  select m.ord, m.variant, sum(m.parts_in)::int as n, (count(*) filter (where m.flagged))::int as flagged from m group by m.ord, m.variant
)
select k.kind, x.source_feed, x.feature_id, x.variant, w.name, w.ref, w.detail_text, w.props,
       st_y(w.at) as lat, st_x(w.at) as lon, x.distance_m, w.last_seen_at,
       (select sum(t.n)::int from t where t.ord = k.ord) as total,
       (select jsonb_object_agg(t.variant, t.n) filter (where t.variant is not null) from t where t.ord = k.ord) as variants, x.parts_in,
       case when k.flag is null then null else (select sum(t.flagged)::int from t where t.ord = k.ord) end as flagged,
       w.provider_updated_at, (select greatest(w.last_seen_at, c.checked_at) from feed_checks c where c.feed_key = x.source_feed) as read_at` + outer + `
  from unnest((select $3::text[]), (select $5::int[]), (select $7::text[]), (select $8::boolean[]), (select $10::text[]))
       with ordinality as k(kind, lim, prefer, one_per_name, flag, ord)
  cross join lateral (
    with d as (
      select distinct on (m.name) m.source_feed, m.feature_id, m.variant, m.distance_m, m.parts_in
        from m
       where m.ord = k.ord and k.one_per_name
       order by m.name, (m.variant is not distinct from k.prefer) desc, m.distance_m, m.valid_to desc nulls first, m.source_feed, m.feature_id
    )
    select l.source_feed, l.feature_id, l.variant, l.distance_m, l.parts_in` + inner + `
      from (select n.source_feed, n.feature_id, n.variant, n.distance_m, n.parts_in
              from (select d.source_feed, d.feature_id, d.variant, d.distance_m, d.parts_in from d
                    union all
                    select m.source_feed, m.feature_id, m.variant, m.distance_m, m.parts_in from m where m.ord = k.ord and not k.one_per_name) n
             order by (n.variant is not distinct from k.prefer) desc, n.distance_m, n.source_feed, n.feature_id
             limit k.lim) l
  ) x
  cross join lateral (
    select w.name, w.ref, w.detail_text, w.props, w.last_seen_at, w.provider_updated_at, st_closestpoint(w.geom, ` + point + `) as at
      from road_context_features w
     where w.source_feed = x.source_feed and w.feature_id = x.feature_id
    offset 0
  ) w
 order by k.ord, (x.variant is not distinct from k.prefer) desc, x.distance_m, x.source_feed, x.feature_id`
}

// planeBendM is how far, in metres, the shortest line on the ellipsoid
// between two points of the geometry geom may lie from the straight one in
// degrees at most: by the widths a and b of its box in degrees of longitude
// and latitude, an eighth of the Earth's radius times (a^2 / 2 + 2ab) in
// radians. It is 40 metres for a line 40 km to the east and 3 km for one
// across a Land; the box is stored with the geometry, its points are not read.
func planeBendM(geom string) string {
	b := `box2d(` + geom + `)::box3d`
	a, h := `(st_xmax(`+b+`) - st_xmin(`+b+`))`, `(st_ymax(`+b+`) - st_ymin(`+b+`))`
	return `242.6 * (` + a + ` * ` + a + ` / 2 + 2 * ` + a + ` * ` + h + `)`
}

// distanceNear is st_distance on the ellipsoid between the geometry geom and
// the point at (4326) for a geometry within r metres of it, or a hundredth
// more: degree turns metres into degrees. Every segment of a line is measured,
// so a line of many points, a long cycle route, is first cut to a box
// cutMarginM wider than that. A segment that is cut reaches the box's edge, so
// where no segment is as long as the margin (cutLineStep) a cut one lies past
// r whole, and what decides the distance is as it was; a line with a longer
// segment is measured whole, and so is one the cut leaves nothing of.
func distanceNear(geom, at, r, degree string) string {
	whole := `st_distance(` + geom + `::geography, (select ` + at + `::geography))`
	return `case when st_npoints(` + geom + `) > ` + cutLinePoints + ` and st_dimension(` + geom + `) = 1
                    and st_npoints(st_segmentize(` + geom + `, ` + cutLineStep + `)) = st_npoints(` + geom + `)
              then coalesce(st_distance(st_clipbybox2d(` + geom + `, st_expand((select ` + at + `), (1.01 * ` + r + ` + ` + cutMarginM + `)` + degree + `)::box2d)::geography, (select ` + at + `::geography)), ` + whole + `)
              else ` + whole + ` end`
}

// cutLinePoints is the count of points from which cutting a line costs less
// than measuring it.
const cutLinePoints = "200"

// cutMarginM is how much wider than the radius, in metres, a line is cut, and
// cutLineStep the longest segment, in degrees, of a line that is cut: 4.5
// kilometres at most, so shorter than the margin. A cycle route joins its
// parts by segments of a kilometre and more.
const (
	cutMarginM  = "5000"
	cutLineStep = "0.04"
)

// contextWideM is the radius, in metres, past which a kind is read by its
// name, not by the place (roadContextSQL).
const contextWideM = "10000"

// contextArgs are roadContextNear's arguments for the rules at a position.
func contextArgs(at geo.Point, now time.Time, rules []parking.ContextRule, families []string) []any {
	n := len(rules)
	kinds, prefer, flag := make([]string, n), make([]*string, n), make([]*string, n)
	radii, limits := make([]float64, n), make([]int, n)
	onePerName, countParts := make([]bool, n), make([]bool, n)
	for i, r := range rules {
		kinds[i], radii[i], limits[i], prefer[i], onePerName[i], countParts[i], flag[i] = r.Kind, r.RadiusM, r.Limit, r.Prefer, r.OnePerName, r.CountParts, r.Flag
	}
	return []any{at.Lon, at.Lat, kinds, radii, limits, now, prefer, onePerName, countParts, flag, families}
}

// contextRow scans a row of roadContextNear.
func contextRow(r pgx.CollectableRow) (parking.ContextRow, error) { return contextRowWith(r) }

// contextRowWith scans a row of roadContextSQL, its further columns to more.
func contextRowWith(r pgx.CollectableRow, more ...any) (parking.ContextRow, error) {
	var (
		v    parking.ContextRow
		seen time.Time
	)
	err := r.Scan(append([]any{&v.Kind, &v.Family, &v.ID, &v.Variant, &v.Name, &v.Ref, &v.Detail, &v.Facts, &v.At.Lat, &v.At.Lon, &v.DistanceM, &seen, &v.Total, &v.Variants, &v.PartsIn, &v.Flagged, &v.ProviderUpdatedAt, &v.ReadAt}, more...)...)
	v.LastSeenAt = seen.UTC()
	return v, err
}

// ParkingAround reads what q asks beside a parking list: each read is issued
// only when asked and not held (placeReads), those issued together in one
// snapshot, and a failed read fails the whole.
func (s *Store) ParkingAround(ctx context.Context, q parking.AroundQuery) (parking.AroundRead, error) {
	a := aroundReads{q: q, charging: len(q.ChargingSites) > 0 && len(q.ChargingFamilies) > 0}
	if len(q.Sites) > 0 && len(q.OSMFamilies) > 0 {
		lons, lats := lonsLats(q.Sites)
		a.nearbyArgs = []any{lons, lats, q.Radii, q.OSMFamilies}
		a.nearby = askHeld[parking.NearbyRow](ctx, s, placeAsk{name: parkingNearbyOSM.Name, asked: a.nearbyArgs, families: q.OSMFamilies, now: q.Now}, nil)
	}
	if q.CarParks && len(q.OSMFamilies) > 0 {
		a.carParksArgs = []any{q.At.Lon, q.At.Lat, q.CarParkRadiusM, q.Pattern, q.CarParkFetch, q.OSMFamilies}
		a.carParks = askHeld[parking.OSMCarPark](ctx, s, placeAsk{name: parkingOSMNear.Name, asked: a.carParksArgs, families: q.OSMFamilies, now: q.Now}, nil)
	}
	if q.Context && len(q.ContextFamilies) > 0 {
		rules := slices.Concat(parking.ContextRules, q.ContextOthers)
		a.contextArgs = contextArgs(q.At, q.Now, rules, q.ContextFamilies)
		a.context = s.askContext(ctx, roadContextNear.Name, []any{q.At, rules}, q.ContextFamilies, q.Now)
	}
	// What this request reads itself comes first; only then does it wait for
	// what others read, so that no two wait for each other.
	charging, err := a.readNow(ctx, s)
	if err != nil {
		return parking.AroundRead{}, err
	}
	a.charging = false
	if err := errors.Join(a.nearby.wait(ctx, s), a.carParks.wait(ctx, s), a.context.wait(ctx, s)); err != nil {
		return parking.AroundRead{}, err
	}
	if _, err = a.readNow(ctx, s); err != nil {
		return parking.AroundRead{}, err
	}
	return parking.AroundRead{Nearby: a.nearby.got(), CarParks: a.carParks.got(), Context: a.context.got(), Charging: charging}, nil
}

// lonsLats are the points as the statements take them.
func lonsLats(points []geo.Point) (lons, lats []float64) {
	lons, lats = make([]float64, len(points)), make([]float64, len(points))
	for i, p := range points {
		lons[i], lats[i] = p.Lon, p.Lat
	}
	return lons, lats
}

// aroundReads are the reads of one ParkingAround.
type aroundReads struct {
	q                                     parking.AroundQuery
	nearbyArgs, carParksArgs, contextArgs []any
	nearby                                *heldAsk[parking.NearbyRow]
	carParks                              *heldAsk[parking.OSMCarPark]
	context                               *heldAsk[parking.ContextRow]
	// charging is whether the charging sites are still to be read.
	charging bool
}

// readNow reads what is left to read in one snapshot, nothing when nothing is,
// and answers the charging sites.
func (a *aroundReads) readNow(ctx context.Context, s *Store) ([]parking.ChargingRow, error) {
	nearby, carParks, roadContext, charging, q := a.nearby.toRead(), a.carParks.toRead(), a.context.toRead(), a.charging, a.q
	if !nearby && !carParks && !roadContext && !charging {
		return nil, nil
	}
	end := func() { a.nearby.end(); a.carParks.end(); a.context.end() }
	got, err := inFlights(ctx, s, end, func(ctx context.Context, tx pgx.Tx) (parking.AroundRead, error) {
		var out parking.AroundRead
		var errs [4]error
		if nearby {
			out.Nearby, errs[0] = a.nearby.read(func() ([]parking.NearbyRow, error) {
				rows, _ := run(ctx, tx, parkingNearbyOSM, a.nearbyArgs...)
				return pgx.CollectRows(rows, func(r pgx.CollectableRow) (parking.NearbyRow, error) {
					var v parking.NearbyRow
					err := r.Scan(&v.Site, &v.Amenity, &v.Name, &v.Metres, &v.At.Lat, &v.At.Lon, &v.ExtractDate)
					return v, err
				})
			})
		}
		if carParks {
			out.CarParks, errs[1] = a.carParks.read(func() ([]parking.OSMCarPark, error) {
				rows, _ := run(ctx, tx, parkingOSMNear, a.carParksArgs...)
				return pgx.CollectRows(rows, func(r pgx.CollectableRow) (parking.OSMCarPark, error) {
					var (
						v      parking.OSMCarPark
						access *string
						names  []int
						closed bool
						facts  factsRow
					)
					err := r.Scan(append([]any{&v.ID, &v.Name, &v.Operator, &v.Street, &v.HouseNumber, &v.Postcode, &v.Place, &v.At.Lat, &v.At.Lon, &v.ExtractDate, &v.DistanceM,
						&access, &names, &closed, &v.InRadius, &v.StreetSide}, facts.dest()...)...)
					v.Rule, v.Facts = parking.RuleOf(access, names, closed), facts.facts()
					return v, err
				})
			})
		}
		if roadContext {
			out.Context, errs[2] = a.context.read(func() ([]parking.ContextRow, error) {
				rows, _ := run(ctx, tx, roadContextNear, a.contextArgs...)
				return pgx.CollectRows(rows, contextRow)
			})
		}
		if charging {
			lons, lats := lonsLats(q.ChargingSites)
			rows, _ := run(ctx, tx, parkingNearestCharging, lons, lats, q.ChargingRadiusM, q.ChargingFamilies)
			out.Charging, errs[3] = pgx.CollectRows(rows, func(r pgx.CollectableRow) (parking.ChargingRow, error) {
				var v parking.ChargingRow
				err := r.Scan(&v.Site, &v.Name, &v.Operator, &v.Family, &v.At.Lat, &v.At.Lon, &v.Metres, &v.MaxPowerKw)
				return v, err
			})
		}
		return out, errors.Join(errs[:]...)
	})
	if err != nil {
		return nil, err
	}
	if nearby {
		a.nearby.take(got.Nearby)
	}
	if carParks {
		a.carParks.take(got.CarParks)
	}
	if roadContext {
		a.context.take(got.Context)
	}
	return got.Charging, nil
}
