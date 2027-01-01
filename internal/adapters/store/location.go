package store

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
)

// atPosition is the position ($1 lon, $2 lat) on the sphere, read through
// subqueries so a custom plan sees no more than the generic one.
const atPosition = `st_setsrid(st_makepoint((select $1::float8), (select $2::float8)), 4326)::geography`

// statedM is a distance from the position on the sphere, as the platform
// measures and states it: metres under 50 m, else to 100 m.
func statedM(col string) string {
	d := `st_distance(` + col + `::geography, ` + atPosition + `, false)::numeric`
	return `(case when ` + d + ` < 50 then round(` + d + `) else round(` + d + ` / 100) * 100 end)::int`
}

// placeRegion is the region code of the gazetteer place g: the longest of
// its key's district and Land that the region register holds.
const placeRegion = `(select a.ags from ags_regions a
   where a.ags = any(array[left(g.admin_code, 5), left(g.admin_code, 2)]) order by length(a.ags) desc limit 1)`

// nearestPlace reads the nearest open place of the kind $3 within $4 metres
// of ($1, $2), of the families $5, by its point on the sphere, a tie broken
// by id. Each place kind (municipality, district or state: the kinds a
// position is named by) is a branch of its own with the gazetteer's kind as
// a literal, so each is planned on that kind's own rows; only the branch of
// $3 runs. The gazetteer's own GiST keeps the candidates within the reach (a
// place's point lies on its shape, so no place within the reach is left
// out); the reach and the order are then the point's, as the platform states
// a place's distance.
var nearestPlace = named("api_location_place",
	placeOfKind("municipality", "city", true)+"\nunion all\n"+placeOfKind("district", "district", false)+"\nunion all\n"+
		placeOfKind("state", "admin", false),
	"float8", "float8", "text", "float8", "text[]")

// placeOfKind is nearestPlace's branch of the place kind, the gazetteer's
// kind gkind. A kind with many places (spatial) is read through the
// gazetteer's GiST; one with few (the 800 districts, the 70 Länder) is read
// by its kind, which a GiST read of the reach would only slow. A place's
// point (l.p) is its stored point (gazetterPoint).
func placeOfKind(kind, gkind string, spatial bool) string {
	within := ""
	if spatial {
		within = `
  and st_dwithin(g.geom, ` + atPosition + `, least((select $4::float8), ` + nearestPointBound(gkind) + `))`
	}
	return `(select g.id::text, g.name, (select $3::text), st_y(l.p), st_x(l.p), ` + placeRegion + `, g.source_id,
       ` + statedM("l.p") + `, g.admin_code
from gazetteer_places g
cross join lateral (select ` + gazetteerPoint + ` p) l
where (select $3::text) = '` + kind + `' and g.kind = '` + gkind + `' and g.closed_at is null and g.geom is not null` + within + `
  and st_dwithin(l.p::geography, ` + atPosition + `, (select $4::float8))
  and g.source_id = any((select $5::text[])::text[])
order by l.p::geography <-> ` + atPosition + `, g.id::text
limit 1)`
}

// gazetteerPoint is a gazetteer place's point: gazetteer_places.geom is a
// geography(Point,4326), and a point's point on the surface is the point
// itself, so it is the value st_pointonsurface(g.geom::geometry) gave,
// without computing it for each of a kind's places a branch read by its
// kind tests (the 800 districts: 6.1 ms to 4.7 ms on prod, 2026-12-21).
const gazetteerPoint = `g.geom::geometry(Point,4326)`

// nearestPointBound is how far the place of the gazetteer kind gkind whose
// point is nearest the position can lie at most, of the families $5: the
// distance of the point of the place whose geometry is nearest (the GiST's
// own order, one place read), widened by one in a hundred. That place's
// point is no nearer than the nearest point, and a geometry is no farther
// than its point (the gazetteer holds points, so the two are one), so the
// place nearest by its point lies within the bound; the widening covers the
// sphere's distance the order is stated in against the spheroid's the reach
// is tested in (a few in a thousand). Null without such a place within the
// reach $4, where the walk ends: families without a place of the kind would
// else walk every place. A read of
// the whole reach found thousands of candidates in a city and worked out
// each one's point (Hamburg: 15 190 places tested, 2 207 points, 72 to
// 179 ms on prod, 2026-12-15).
func nearestPointBound(gkind string) string {
	return `(select 1.01 * (st_pointonsurface(b.geom::geometry)::geography <-> ` + atPosition + `)
   from gazetteer_places b
   where b.kind = '` + gkind + `' and b.closed_at is null and b.geom is not null and b.source_id = any((select $5::text[])::text[])
     and st_dwithin(b.geom, ` + atPosition + `, (select $4::float8))
   order by b.geom <-> ` + atPosition + `
   limit 1)`
}

// addressSectors reads, for each wedge of $1 (WKT), whether it holds an open
// address of the families $2.
var addressSectors = named("api_location_sectors", `
select w.i::int, exists (select 1 from osm_addresses a
  where a.closed_at is null and a.geom is not null and `+ofFamilies("osm_addresses", "a", "(select $2::text[])::text[]")+`
    and st_intersects(a.geom, st_geogfromtext(w.wkt)))
from unnest((select $1::text[])::text[]) with ordinality as w(wkt, i)
order by w.i`, "text[]", "text[]")

// nearestOpenAddress is the sphere distance from the position to the open
// address of the families $n nearest it: the GiST's nearest-neighbour scan,
// which a second sort key would turn into a sort of every address. within is
// a further condition, starting with and: the reach the walk ends at.
func nearestOpenAddress(n, within string) string {
	return `(select a.geom <-> ` + atPosition + ` from osm_addresses a
   where a.closed_at is null and a.geom is not null and ` + ofFamilies("osm_addresses", "a", `(select $`+n+`::text[])::text[]`) + within + `
   order by a.geom <-> ` + atPosition + ` limit 1)`
}

// addressesAtNearest are the open addresses of the families $n at the
// distance of the nearest one, read from a metre around it through the GiST:
// the nearest address and those that tie with it.
func addressesAtNearest(n, within string) string {
	return addressesAt(n, nearestOpenAddress(n, within))
}

// addressesAt are the open addresses of the families $n at the distance d.
func addressesAt(n, d string) string {
	return `a.closed_at is null and a.geom is not null and ` + ofFamilies("osm_addresses", "a", `(select $`+n+`::text[])::text[]`) + `
  and st_dwithin(a.geom, ` + atPosition + `, ` + d + ` + 1, false)
  and a.geom <-> ` + atPosition + ` = ` + d
}

// nearestAddressFamily reads the family of the open address of the families
// $3 nearest to ($1, $2) on the sphere, however far, a tie broken by id.
// The nearest-neighbour scan reads the first nearestWindow addresses, and
// those at the nearest one's distance come first; only when every one of
// them ties is the tie read from around it (addressesAtNearest). Far from
// any address (at sea) a metre around the nearest one is a box that, on
// prod, held a hundred thousand addresses and took seconds cold.
//
//nolint:misspell // materialized is the SQL keyword
var nearestAddressFamily = named("api_location_abroad_family", `
with c as materialized (
  select a.source_id, 'osm:' || a.osm_type || a.osm_id as id, a.geom <-> `+atPosition+` as d
  from osm_addresses a
  where a.closed_at is null and a.geom is not null and `+ofFamilies("osm_addresses", "a", "(select $3::text[])::text[]")+`
  order by a.geom <-> `+atPosition+`
  limit `+nearestWindow+`),
t as (select c.source_id, c.id from c where c.d = (select min(c.d) from c))
select x.source_id from (
  select t.source_id, t.id from t where (select count(*) from t) < `+nearestWindow+`
  union all
  select a.source_id, 'osm:' || a.osm_type || a.osm_id from osm_addresses a
  where (select count(*) from t) >= `+nearestWindow+` and `+addressesAtNearest("3", "")+`) x
order by x.id
limit 1`, "float8", "float8", "text[]")

// nearestWindow is how many addresses nearestAddressFamily reads nearest
// first.
const nearestWindow = "100"

// nearestLandArea reads the Land area of the families $3 nearest ($1, $2):
// the name it is held under, its family, whether it covers the position (a
// point on its border included) and the stated distance to it on the
// sphere. The areas' GiST finds the nearest parts on the plane; of those
// the nearest on the sphere is taken, a tie broken by the name. No row when
// no Land area is held.
//
//nolint:misspell // materialized is the SQL keyword
var nearestLandArea = named("api_location_land_area", `
with c as materialized (
  select b.land, b.source_id, b.geom
  from osm_boundary_de b
  where `+ofFamilies("osm_boundary_de", "b", "(select $3::text[])::text[]")+`
  order by b.geom <-> st_setsrid(st_makepoint((select $1::float8), (select $2::float8)), 4326)
  limit `+landAreaWindow+`)
select c.land, c.source_id, st_covers(c.geom, st_setsrid(st_makepoint((select $1::float8), (select $2::float8)), 4326)), `+statedM("c.geom")+`
from c
order by st_distance(c.geom::geography, `+atPosition+`, false), c.land
limit 1`, "float8", "float8", "text[]")

// landAreaWindow is how many of the Land areas' parts nearest on the plane
// nearestLandArea measures on the sphere.
const landAreaWindow = "8"

// stateOf reads the Land whose key is the first two digits of the region
// code $1, of the families $2: the open gazetteer row of kind admin keyed by
// those two digits, never a Regierungsbezirk (a three-digit key under it),
// through the key's index.
var stateOf = named("api_location_state", `
select g.id::text, g.name, 'state', st_y(l.p), st_x(l.p), `+placeRegion+`, g.source_id, null::int, g.admin_code
from gazetteer_places g
cross join lateral (select st_pointonsurface(g.geom::geometry)::geometry(Point,4326) p) l
where g.admin_code = left((select $1::text), 2) and g.kind = 'admin' and g.closed_at is null and g.geom is not null
  and g.source_id = any((select $2::text[])::text[])
order by g.id::text
limit 1`, "text", "text[]")

// nearestAddress reads the open address of the families $4 nearest ($1, $2)
// on the sphere, a tie broken by id, when it lies within $3 metres. Within
// the reach the nearest is the GiST's nearest neighbour, so the read never
// sorts the addresses within the reach.
var nearestAddress = named("api_location_address", `
select 'osm:' || a.osm_type || a.osm_id, a.street, a.house_number, a.postcode, a.place, a.land,
       st_y(a.geom::geometry), st_x(a.geom::geometry), a.extract_date, a.source_id,
       round(st_distance(a.geom, `+atPosition+`))::int`+nearestAddressRow(nearestOpenAddress("4", withinReach)), "float8", "float8", "float8", "text[]")

// withinReach is the reach of the nearest address.
const withinReach = ` and st_dwithin(a.geom, ` + atPosition + `, (select $3::float8))`

// nearestAddressRow is where nearestAddress reads its one row from: of the
// addresses at the distance d of the nearest, the first by id.
func nearestAddressRow(d string) string {
	return `
from osm_addresses a
where ` + addressesAt("4", d) + `
 ` + withinReach + `
order by 'osm:' || a.osm_type || a.osm_id
limit 1`
}

// townNearEach is the town and the family of the nearest address, as
// nearestAddress chooses it, of each of the points ($1 longitudes, $2
// latitudes); a point with no address within $3 metres has no row. The distance
// of the nearest (d) is read once a point.
var townNearEach = named("api_town_near_each", `
select q.n, a.place, a.source_id
from (select v.n, st_setsrid(st_makepoint(v.lon, v.lat), 4326)::geography g
        from unnest((select $1::float8[]), (select $2::float8[])) with ordinality v(lon, lat, n) offset 0) q
cross join lateral (select `+strings.ReplaceAll(nearestOpenAddress("4", withinReach), atPosition, "q.g")+` d offset 0) n
cross join lateral (select a.place, a.source_id`+strings.ReplaceAll(nearestAddressRow("n.d"), atPosition, "q.g")+`) a`, "float8[]", "float8[]", "float8", "text[]")

func scanPlace(r pgx.CollectableRow) (places.Place, error) {
	var v places.Place
	var kind string
	err := r.Scan(&v.ID, &v.Name, &kind, &v.Location.Lat, &v.Location.Lon, &v.RegionCode, &v.Family, &v.DistanceM, &v.OfficialKey)
	v.Kind = places.MapKind(kind)
	return v, err
}

func first[T any](v []T) *T {
	if len(v) == 0 {
		return nil
	}
	return &v[0]
}

// Location reads what lies at q.At (features.Location): the nearest
// address, municipality and district within the platform's reaches, the
// Land of the district (with none, the nearest Land), and whether the
// position may lie outside Germany; for one that may, what q.Border asks.
// The read of a page's point, which q.Page says, is held (askHeld).
func (s *Store) Location(ctx context.Context, q places.LocationQuery, families []string) (places.Location, error) {
	if !q.Page {
		return s.location(ctx, q, families)
	}
	ask := placeAsk{name: "api_location", asked: []any{q, families}, families: families, now: s.nowFn()}
	return heldOne(ctx, s, ask, func(ctx context.Context) (places.Location, error) { return s.location(ctx, q, families) })
}

func (s *Store) location(ctx context.Context, q places.LocationQuery, families []string) (places.Location, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (places.Location, error) {
		out, err := locationFacts(ctx, tx, q, families)
		switch {
		case err != nil:
		case !out.MayLieAbroad:
			out.Gemeinde, err = gemeinde(ctx, tx, q, out.Address, families)
		default:
			// A position that may lie abroad is told the nearest German
			// Gemeinde and, when asked, the border crossings near it.
			err = border(ctx, tx, q.At, q.Border, families, &out)
		}
		if err != nil {
			return out, err
		}
		out.Withheld = out.Withheld || s.unlisted.Load()
		// The nearest motorway junction, as today's description names it
		// (nearestJunctions, one within 100 km).
		js, err := junctionsNearTx(ctx, tx, places.NearbyQuery{At: q.At, RadiusM: places.JunctionReachM, Limit: 1}, families)
		if len(js.Rows) > 0 {
			out.Junction, out.JunctionFrom = &js.Rows[0], js.From
		}
		return out, err
	})
}

// GemeindeKeyAt reads the official key of the Gemeinde at lies in, by the two
// reads Location names it by (features.Locations). The key is held (askHeld):
// each answer about a place asks it for the statements of the town's sources.
func (s *Store) GemeindeKeyAt(ctx context.Context, at geo.Point, families []string) (string, error) {
	return heldOne(ctx, s, placeAsk{name: "api_location_gemeinde_key", asked: []any{at, families}, families: families, now: s.nowFn()},
		func(ctx context.Context) (string, error) { return s.gemeindeKeyAt(ctx, at, families) })
}

func (s *Store) gemeindeKeyAt(ctx context.Context, at geo.Point, families []string) (string, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (string, error) {
		addr, err := addressAt(ctx, tx, at, families)
		if err != nil {
			return "", err
		}
		g, err := gemeinde(ctx, tx, places.LocationQuery{At: at}, addr, families)
		if g == nil {
			return "", err
		}
		return g.Code, err
	})
}

// addressAt reads the nearest address within places.AddressReachM; nil when
// there is none.
func addressAt(ctx context.Context, tx pgx.Tx, at geo.Point, families []string) (*places.Address, error) {
	rows, _ := run(ctx, tx, nearestAddress, at.Lon, at.Lat, places.AddressReachM, families)
	addr, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (places.Address, error) {
		var v places.Address
		err := r.Scan(&v.ID, &v.Street, &v.HouseNumber, &v.Postcode, &v.Place, &v.Land, &v.Location.Lat, &v.Location.Lon, &v.DataAsOf, &v.Family, &v.DistanceM)
		return v, err
	})
	return first(addr), err
}

// locationFacts reads the address, the places, the Land and the judgement
// that the position may lie abroad.
func locationFacts(ctx context.Context, tx pgx.Tx, q places.LocationQuery, families []string) (places.Location, error) {
	var out places.Location
	var err error
	if out.Address, err = addressAt(ctx, tx, q.At, families); err != nil {
		return out, err
	}
	var rows pgx.Rows
	for _, k := range []struct {
		kind  string
		reach int
		into  **places.Place
	}{{"municipality", places.MunicipalityReachM, &out.Municipality}, {"district", places.DistrictReachM, &out.District}} {
		rows, _ = run(ctx, tx, nearestPlace, q.At.Lon, q.At.Lat, k.kind, k.reach, families)
		ps, err := pgx.CollectRows(rows, scanPlace)
		if err != nil {
			return out, err
		}
		*k.into = first(ps)
	}
	rows, _ = run(ctx, tx, nearestLandArea, q.At.Lon, q.At.Lat, families)
	areas, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (places.LandArea, error) {
		var v places.LandArea
		err := r.Scan(&v.Name, &v.Family, &v.Covers, &v.DistanceM)
		return v, err
	})
	if err != nil {
		return out, err
	}
	area := first(areas)
	if out.State, err = stateAt(ctx, tx, q, out.District, area, families); err != nil {
		return out, err
	}
	if out.State != nil && out.State.DistanceM != nil && area != nil {
		out.StateArea = area.Family
	}
	// A Land area held decides whether the position lies in Germany: an
	// address read beyond the border (the extracts reach into Basel) is no
	// sign that it does (#299).
	if area != nil {
		if !area.Covers {
			out.MayLieAbroad, out.AbroadFamily = true, area.Family
		}
		return out, nil
	}
	if out.Address != nil && *out.Address.DistanceM <= places.AbroadNearestM {
		return out, nil
	}
	// Without the addresses, no address near is no sign of lying abroad.
	if out.Address == nil {
		if out.Withheld, err = addressesWithheld(ctx, tx, families); err != nil || out.Withheld {
			return out, err
		}
	}
	rows, _ = run(ctx, tx, addressSectors, places.SectorWedges(q.At, places.AbroadScanM, places.AbroadSectors), families)
	hits, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (bool, error) {
		var (
			i   int
			hit bool
		)
		err := r.Scan(&i, &hit)
		return hit, err
	})
	if err != nil || places.LongestEmptyRun(hits) < places.AbroadEmptyRun {
		return out, err
	}
	out.MayLieAbroad = true
	rows, _ = run(ctx, tx, nearestAddressFamily, q.At.Lon, q.At.Lat, families)
	fam, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if v := first(fam); v != nil {
		out.AbroadFamily = *v
	}
	return out, err
}

// stateAt reads the Land of a position: the district's, else the Land
// whose area is nearest within StateReachM, stated at the area's distance
// (the nearest Land's point named Bremen for the North Sea, #299), else,
// with no Land area held, the Land whose point is nearest.
func stateAt(ctx context.Context, tx pgx.Tx, q places.LocationQuery, district *places.Place, area *places.LandArea, families []string) (*places.Place, error) {
	var rows pgx.Rows
	switch {
	case district != nil && district.RegionCode != nil:
		rows, _ = run(ctx, tx, stateOf, *district.RegionCode, families)
	case area == nil:
		rows, _ = run(ctx, tx, nearestPlace, q.At.Lon, q.At.Lat, "state", places.StateReachM, families)
	case area.DistanceM > places.StateReachM:
		return nil, nil
	default:
		// The table's check admits the sixteen names alone, each a Land's
		// (TestEveryLandAreaNameIsALands).
		key, _ := places.LandOfArea(area.Name)
		rows, _ = run(ctx, tx, stateOf, key, families)
	}
	ps, err := pgx.CollectRows(rows, scanPlace)
	state := first(ps)
	if state != nil && area != nil && (district == nil || district.RegionCode == nil) {
		state.DistanceM = &area.DistanceM
	}
	return state, err
}

// gemeindeAt reads the Gemeinde the position ($2, $3) lies in, as today's
// GEMEINDE_AT_POINT: $1 the nearest address's town folded (nil for none),
// named within $4 metres, else the nearest within $5, of the families $6;
// with its Kreis and Regierungsbezirk by key. The nearest is read in the
// Gemeinden index's distance order, the point a parameter of the scan (not a
// joined row), so the scan stops at the first row whatever the radius: a
// radius joined from pt was a box read and a sort, eleven times the rows at
// 50 km than at 15 km (#391).
var gemeindeAt = named("api_location_gemeinde", `
with pt as (select st_setsrid(st_makepoint((select $2::float8), (select $3::float8)), 4326)::geography g),
gem as (
  `+gemeindeRule("", "(select $1::text)", "gazetteer_places g, pt", "pt.g", "(select pt.g from pt)")+`)
select gem.pref = 1, gem.admin_code, gem.name,
       (select d.name from gazetteer_places d
         where d.closed_at is null and d.source_id = 'bkg_gvisys' and d.kind = 'district' and d.admin_code = left(gem.admin_code, 5)
         limit 1),
       (select r.name from gazetteer_places r
         where r.closed_at is null and r.source_id = 'bkg_gvisys' and r.kind = 'admin' and r.admin_code = left(gem.admin_code, 3)
         limit 1),
       gem.source_id,
       (select s.slug from place_slugs s where s.ags = gem.admin_code)
from gem
where gem.source_id = any((select $6::text[])::text[])`, "text", "float8", "float8", "float8", "float8", "text[]")

// gemeindeRule chooses the Gemeinde of a point: the one its nearest address
// names as its town (town, folded; pref 1), nearest to the point (named, over
// from) within $4 metres, else the one whose centre is nearest (at) within $5
// (pref 2). cols are further columns of the Gemeinde g, each after a comma.
func gemeindeRule(cols, town, from, named, at string) string {
	out := strings.NewReplacer("g.id::text id", "x.id", "g.geom", "x.geom").Replace(cols)
	return `select x.pref, x.admin_code, x.name, x.source_id` + out + ` from (
    (select 1 pref, g.admin_code, g.name, g.source_id` + cols + `
       from ` + from + `
      where ` + town + ` is not null
        and ` + keyedGemeinde + ` and g.name_norm = ` + town + `
        and st_dwithin(g.geom, ` + named + `, (select $4::float8))
      order by g.geom <-> ` + named + `
      limit 1)
    union all
    (select 2 pref, g.admin_code, g.name, g.source_id` + cols + `
       from gazetteer_places g
      where ` + keyedGemeinde + `
        and st_dwithin(g.geom, ` + at + `, (select $5::float8))
      order by g.geom <-> ` + at + `
      limit 1)
  ) x
  order by pref
  limit 1`
}

// keyedGemeinde is an open BKG Gemeinde row g with its eight-digit key, as
// the platform's keyedGemeinde.
const keyedGemeinde = `g.closed_at is null and g.source_id = 'bkg_gvisys' and g.kind = 'city' and g.admin_code ~ '^[0-9]{8}$'`

// gemeinde reads the Gemeinde the position lies in, by the nearest
// address's town; nil when none.
func gemeinde(ctx context.Context, tx pgx.Tx, q places.LocationQuery, addr *places.Address, families []string) (*places.Gemeinde, error) {
	var town *string
	if addr != nil {
		town = places.GemeindeFold(addr.Place)
	}
	rows, _ := run(ctx, tx, gemeindeAt, town, q.At.Lon, q.At.Lat, float64(places.GemeindeByNameM), float64(places.GemeindeNearestM), families)
	gs, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (places.Gemeinde, error) {
		var g places.Gemeinde
		err := r.Scan(&g.Inside, &g.Code, &g.Name, &g.Kreis, &g.Bezirk, &g.Family, &g.Slug)
		return g, err
	})
	return first(gs), err
}
