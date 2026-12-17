package store

import (
	"context"
	"slices"
	"strconv"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
)

// placesPage reads the places that answer a name: $1 the families; $2 the
// folded text; $3 the kind, empty for any; $4, $5 the position's latitude
// and longitude, both null for none; $6 the radius, 0 for none; $7 the
// limit; $8 the stop families; $9 the roads families, which answer with
// their junction places and, for $10 a motorway's number (places.RoadForm,
// empty for none), the motorway itself at its first junction by chainage, or
// a point on it where the road holds no junction (G5). A place is found by
// any of its names (the gazetteer's name and English name), a stop by its
// name (kind station_area), as the platform's place search finds the
// timetable's stops; a whole name before the start of one, the start before
// a part, then the more prominent, then the nearer. The distance is on the
// sphere, as the platform's place search measures it. A place carries its
// official key and its English name, the platform's nameEn, when it differs
// from the name (a stop and a motorway neither). The folded text holds
// letters and digits only, so it carries no LIKE wildcard. $11 are the
// main-station spellings of the text (transit.MainStationSpellings), empty
// for none: a name starting with or holding one answers as one with the
// text does, so "Berlin Hbf" finds "S+U Berlin Hauptbahnhof" (#526). Every parameter
// is read through a subquery, so a custom plan sees no more than the
// generic one and the cached generic plan is taken after five custom ones:
// on prod (2026-11-23) the statement settled on it at 10-40 ms a search
// where the view statement re-planned every call at about 230 ms. A text of
// fewer than three letters has no trigram and reads every name (A7: 8.5 s
// on prod, as before).
var placesPageText = `
with here as (
  select case when (select $4::float8) is null then null
              else st_setsrid(st_makepoint((select $5::float8), (select $4::float8)), 4326)::geography end g),
named_as as (
  select g.id, case when contract_search_fold(g.name) = any((select $2::text) || (select $11::text[])) then 0 else 1 end rank
  from gazetteer_places g
  where ` + foldStarts("contract_search_fold(g.name)") + ` and ` + placeHeld + `
  union all
  select g.id, case when contract_search_fold(g.name_en) = any((select $2::text) || (select $11::text[])) then 0 else 1 end
  from gazetteer_places g
  where g.name_en is not null and ` + foldStarts("contract_search_fold(g.name_en)") + ` and ` + placeHeld + `),
found as (
  ` + placeRows("(select n.id, min(n.rank) rank from named_as n group by n.id)") + `
  union all
  ` + stopRows("case when contract_search_fold(s.name) = any((select $2::text) || (select $11::text[])) then 0 else 1 end",
	foldStarts("contract_search_fold(s.name)")) + `
  union all
  select r.road, r.road, 'motorway', pt.location, null, false, 'autobahn', 0, null, null, null, null, null, null
  from autobahn_roads r
  cross join lateral (
    select coalesce((select t.geom::geometry(Point,4326) from tmc_locations t
                      where t.road_number = r.road and t.cid = 58 and t.tabcd = 1 and t.tcd = 1
                        and t.road_number ~ '^A[1-9][0-9]{0,2}$' and t.name is not null and t.geom is not null
                        and 'bast_lcl' = any((select $9::text[])::text[]) and ` + sourceRuled("'bast_lcl'") + `
                      order by (((t.cid || ':') || t.tabcd) || ':') || t.lcd limit 1),
                    (select st_pointonsurface(c.line) from contract_road_shape(r.road) c(line, length_km, states))) location) pt
  where (select $10::text) <> '' and r.road = (select $10::text) and pt.location is not null and 'autobahn' = any((select $9::text[])::text[])
    and ` + sourceRuled("'autobahn'") + `),
first as (` + placesPicked("found", "true") + `),
named_part as (
  select g.id
  from gazetteer_places g
  where ` + placesShort + ` and ` + foldHolds("contract_search_fold(g.name)") + ` and ` + notStartingPlace + ` and ` + placeHeld + `
  union
  select g.id
  from gazetteer_places g
  where ` + placesShort + ` and g.name_en is not null and ` + foldHolds("contract_search_fold(g.name_en)") + `
    and ` + notStartingPlace + ` and ` + placeHeld + `),
found_part as (
  ` + placeRows("(select n.id, 2 rank from named_part n)") + `
  union all
  ` + stopRows("2", placesShort+" and "+foldHolds("contract_search_fold(s.name)")+" and not "+foldStarts("contract_search_fold(s.name)")) + `),
rest as (` + placesPicked("found_part", placesShort) + `)
select f.id, f.name, f.kind, st_y(f.location), st_x(f.location),
       ` + regionCode("f") + `,
       f.source_ref, f.dist, f.official_key,
       case when btrim(f.name_en) <> '' and f.name_en <> f.name then f.name_en end,
       f.part_of,
       (select min(m.name) from gazetteer_places m
         where f.part_of is not null and m.admin_code = f.part_of and m.kind = 'city' and m.closed_at is null and m.source_id = '` + places.KreisFamily + `' and m.source_id = any($1::text[])),
       case when f.population > 0 then f.population end,
       (select s.slug from place_slugs s where f.kind = 'municipality' and s.ags = f.official_key),
       f.geoname_id
from (
  select id, name, kind, location, region_key, stop, source_ref, rank, prominence, official_key, name_en, part_of, population, geoname_id, dist from first
  union all
  select id, name, kind, location, region_key, stop, source_ref, rank, prominence, official_key, name_en, part_of, population, geoname_id, dist from rest
  order by rank, prominence desc nulls last, dist nulls last, name, id
  limit (select $7::int)) f
order by f.rank, f.prominence desc nulls last, f.dist nulls last, f.name, f.id`

// placesTypes are the place search's parameter types.
var placesTypes = []string{"text[]", "text", "text", "float8", "float8", "int", "int", "text[]", "text[]", "text", "text[]", "text"}

// placesPage is the place search (placesPageText); placesPageFolded its twin
// over the stops' stored search fold (foldedStops), read where the database
// carries it.
var (
	placesPage       = named("api_places_page", placesPageText, placesTypes...)
	placesPageFolded = named("api_places_page_folded", foldedStops(placesPageText), placesTypes...)
)

// placeHeld is a gazetteer row g the place search may answer with: placed,
// open, and of a family of $1, a junction of a roads family of $9, or a
// station of a stop family of $8. The station register is a transit family,
// not a places one, so without the last test "Berlin Alexanderplatz" found
// nothing (prod 2.0.2, 2026-11-26), where the platform's place search answers
// the register's station first.
const placeHeld = `g.geom is not null and g.closed_at is null and (g.source_id = any((select $1::text[])::text[]) or g.kind = 'junction' and g.source_id = any((select $9::text[])::text[]) or g.kind = 'station' and g.source_id = any((select $8::text[])::text[]))`

// notStartingPlace is a gazetteer row g none of whose names starts with the
// folded text $2: a place one of whose names does is ranked by that name
// among the names that start with it, and so is no part match.
var notStartingPlace = `not coalesce(` + foldStarts("contract_search_fold(g.name)") + `, false) and not coalesce(` + foldStarts("contract_search_fold(g.name_en)") + `, false)`

// foldStarts and foldHolds are a folded name col that starts with or holds
// the folded text $2 or one of its main-station spellings $11.
func foldStarts(col string) string {
	return `(` + col + ` like (select $2::text) || '%' or ` + col + ` like any(array(select x || '%' from unnest((select $11::text[])) x)))`
}

func foldHolds(col string) string {
	return `(` + col + ` like '%' || (select $2::text) || '%' or ` + col + ` like any(array(select '%' || x || '%' from unnest((select $11::text[])) x)))`
}

// placesShort holds while the names that are the text or start with it give
// fewer answers than the limit $7, which is the only case in which a name
// holding the text as a part can be among the answers: every such name
// ranks after them. A text many names start with ("Berlin": about 1 000
// stops start with it, about 21 000 hold it) is answered from the starting
// names alone, without reading and sorting every name that holds it (prod
// 2026-11-24: 0.7 to 3.7 s a search, the 503s of /v1/places?q=Berlin).
const placesShort = `(select count(*) from first) < (select $7::int)`

// placeRows are the gazetteer places of the ranked ids h (id, rank) in the
// columns of the place search's candidates. A city district (liveDistrict)
// carries its GeoNames id (geoname_id: the gazetteer row's external id when
// it is one), the key the platform's district picker names it by; any other
// place none.
//
// The rows reaching it already pass placeHeld (open, placed), so the first
// and last tests of liveDistrict hold for every one of them; they stay so
// that the predicate reads as the site's, whole.
func placeRows(h string) string {
	return `select g.id::text id, g.name,
         case g.kind when 'city' then case when g.part_type is not null then 'locality' else 'municipality' end
                     when 'district' then 'district' when 'admin' then 'state'
                     when 'station' then 'station_area' when 'stop' then 'station_area' when 'island' then 'locality'
                     when 'motorway' then 'motorway' when 'junction' then 'junction' else 'other' end kind,
         st_pointonsurface(g.geom::geometry)::geometry(Point,4326) location, coalesce(g.admin_code, case when g.kind = 'city' then g.part_of end) region_key, false stop,
         g.source_id source_ref, case when g.kind = 'city' and g.part_type is not null then greatest(h.rank, 1) else h.rank end rank,
         case when g.kind = 'city' and g.part_type is not null then -1 else coalesce(g.rank, 0) end prominence, g.admin_code official_key, g.name_en,
         case when g.kind = 'city' and g.part_type is not null then g.part_of end part_of, g.population,
         case when ` + liveDistrict + ` and g.external_id ~ '^[1-9][0-9]{0,8}$' then g.external_id::int end geoname_id
  from ` + h + ` h
  join gazetteer_places g on g.id = h.id`
}

// stopRows are the stops of a stop family of $8 whose name meets match,
// ranked by rank, in the columns of the place search's candidates. A stop
// of another station (ownStation: a platform DELFI files under a station's
// DHID) is that station, not a place of its own, as the station search
// collapses it (#192: "Marienplatz" listed Stuttgart's Marienplatz and two
// of its platforms, 100 m apart, as three places).
func stopRows(rank, match string) string {
	return `select s.gtfs_feed_key::text || ':' || s.id, s.name, 'station_area', s.geom::geometry(Point,4326), split_part(s.id, ':', 2), true,
         f.source_feed, ` + rank + `, null, null, null, null, null, null
  from stops s
  join feeds f on f.gtfs_feed_key = s.gtfs_feed_key
  where ` + match + `
    and s.deleted_at is null and s.geom is not null and s.name is not null
    and (s.location_type = 1 or coalesce(s.location_type::integer, 0) = 0 and s.parent_id is null)
    and f.source_feed = any((select $8::text[])::text[])
    and ` + ownStation("(s.gtfs_feed_key::text || ':' || s.id)")
}

// liveDistrict is a gazetteer row g that is a city district the platform's
// district picker resolves by its GeoNames id (dst:<geonameid>): the same
// predicate as the site's liveDistrict, closed_at is null, source geonames,
// kind city, part_type stadtteil or ortsteil, part_of a Gemeinde's eight
// digits, geom not null.
const liveDistrict = `g.closed_at is null and g.source_id = 'geonames' and g.kind = 'city' and g.part_type in ('stadtteil', 'ortsteil')
           and g.part_of ~ '^[0-9]{8}$' and g.geom is not null`

// placesPicked are the first $7 candidates of c of the kind $3 within the
// radius $6 of the position, in the search's order, while gate holds.
func placesPicked(c, gate string) string {
	return `select f.id, f.name, f.kind, f.location, f.region_key, f.stop, f.source_ref, f.rank, f.prominence, f.official_key, f.name_en,
         f.part_of, f.population, f.geoname_id,
         case when here.g is null then null else round(st_distance(f.location::geography, here.g, false))::int end dist
  from ` + c + ` f
  cross join here
  where ` + gate + ` and ((select $3::text) = '' or f.kind = (select $3::text))
    and (here.g is null or (select $6::int) = 0 or st_dwithin(f.location::geography, here.g, (select $6::int), false))
    and ((select $12::text) = '' or left(` + regionCode("f") + `, length((select $12::text))) = (select $12::text))
  order by f.rank, f.prominence desc nulls last, dist nulls last, f.name, f.id
  limit (select $7::int)`
}

// regionCode is the region a candidate of the place search (alias f) lies
// in, as the platform resolves it: a stop's key when it is a known region, a
// place's Kreis or else its Land. The region the search is narrowed to ($12)
// is matched against this code, as the view did, never against the raw key:
// a stop whose key is no known region lies in none.
func regionCode(f string) string {
	return `case when ` + f + `.stop then (select a.ags from ags_regions a where a.ags = ` + f + `.region_key)
            when ` + f + `.region_key is not null then (select a.ags from ags_regions a
              where a.ags = any(array[left(` + f + `.region_key, 5), left(` + f + `.region_key, 2)]) order by length(a.ags) desc limit 1) end`
}

// districtByGeonameText reads the one city district (liveDistrict) of a
// family of $1 whose GeoNames id is $2 (its external id, the digits), in the
// place search's columns, as the platform's district picker resolves a
// picked district by its GeoNames id (dst:<geonameid>, #385): none for an
// unknown id, a closed row or one liveDistrict refuses. Should two open rows
// carry the id, the first by id answers, one row at most.
var districtByGeonameText = `
with found as (
  ` + placeRows(`(select g.id, 0 rank from gazetteer_places g
     where `+liveDistrict+` and g.external_id = (select $2::text) and g.source_id = any((select $1::text[])::text[]))`) + `)
select f.id, f.name, f.kind, st_y(f.location), st_x(f.location),
       ` + regionCode("f") + `,
       f.source_ref, null::int, f.official_key,
       case when btrim(f.name_en) <> '' and f.name_en <> f.name then f.name_en end,
       f.part_of,
       (select min(m.name) from gazetteer_places m
         where f.part_of is not null and m.admin_code = f.part_of and m.kind = 'city' and m.closed_at is null and m.source_id = '` + places.KreisFamily + `' and m.source_id = any($1::text[])),
       case when f.population > 0 then f.population end,
       null::text,
       f.geoname_id
from found f
-- the id-pattern guard, not dead code: placeRows gives geoname_id only to an
-- external id of 1 to 9 digits ('^[1-9][0-9]{0,8}$'), so a row whose id the
-- pattern refuses (a caller of the store may ask any int, ten digits too) is
-- never answered without the id it was asked by
where f.geoname_id is not null
order by f.id
limit 1`

// districtByGeoname is the district read by GeoNames id (districtByGeonameText).
var districtByGeoname = named("api_district_by_geoname", districtByGeonameText, "text[]", "text")

// kreisNames are the names of the districts of the five-digit keys $1 that
// a family of $2 holds, as the platform names a place's Kreis: the open
// district rows of places.KreisFamily.
var kreisNames = namedOpaque("api_kreis_names", `
select g.admin_code, min(g.name)
from gazetteer_places g
where g.kind = 'district' and g.admin_code = any($1::text[]) and g.closed_at is null and g.geom is not null
  and g.source_id = '`+places.KreisFamily+`' and g.source_id = any($2::text[])
group by g.admin_code`, "text[]", "text[]")

// Places reads the places of families, the stops of stops and the motorway
// places of roads that answer q
// (features.Places), one more than the limit, to tell whether more answer.
func (s *Store) Places(ctx context.Context, q places.Query, families, stops, roads []string) ([]places.Place, bool, error) {
	var lat, lon *float64
	if q.At != nil {
		lat, lon = &q.At.Lat, &q.At.Lon
	}
	out, err := ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]places.Place, error) {
		var rows pgx.Rows
		if q.GeonameID != 0 {
			rows, _ = run(ctx, tx, districtByGeoname, families, strconv.Itoa(q.GeonameID))
		} else {
			page, err := s.pick(ctx, tx, placesPage, placesPageFolded)
			if err != nil {
				return nil, err
			}
			rows, _ = run(ctx, tx, page, families, transit.Fold(q.Text), string(q.Kind), lat, lon, q.RadiusM, q.Limit+1, stops, roads, places.RoadForm(q.Text), spellingsOf(q.Text), q.Region)
		}
		ps, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (places.Place, error) {
			var (
				v    places.Place
				kind string
			)
			err := r.Scan(&v.ID, &v.Name, &kind, &v.Location.Lat, &v.Location.Lon, &v.RegionCode, &v.Family, &v.DistanceM, &v.OfficialKey, &v.NameEn,
				&v.PartOfKey, &v.PartOf, &v.Population, &v.Slug, &v.GeonameID)
			v.Kind = places.MapKind(kind)
			return v, err
		})
		if err != nil {
			return nil, err
		}
		return ps, nameKreise(ctx, tx, ps, families)
	})
	if err != nil {
		return nil, false, err
	}
	if len(out) > q.Limit {
		return out[:q.Limit], true, nil
	}
	return out, false, nil
}

// nameKreise sets each place's Kreis (places.KreisOf), reading the district
// names its keys need in one statement, none when no place needs one.
func nameKreise(ctx context.Context, tx pgx.Tx, ps []places.Place, families []string) error {
	var keys []string
	for _, p := range ps {
		if k := places.KreisKey(p.Kind, p.GemeindeKey()); k != nil && !slices.Contains(keys, *k) {
			keys = append(keys, *k)
		}
	}
	names := map[string]string{}
	if len(keys) > 0 {
		rows, _ := run(ctx, tx, kreisNames, keys, families)
		var key, name string
		if _, err := pgx.ForEachRow(rows, []any{&key, &name}, func() error { names[key] = name; return nil }); err != nil {
			return err
		}
	}
	for i := range ps {
		ps[i].Kreis = places.KreisOf(ps[i].Kind, ps[i].GemeindeKey(), names)
		if k := places.KreisKey(ps[i].Kind, ps[i].GemeindeKey()); k != nil && ps[i].Kreis != nil {
			ps[i].KreisFamily = places.KreisFamily
		}
	}
	return nil
}
