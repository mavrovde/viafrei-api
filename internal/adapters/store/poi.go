package store

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
)

// poiMatch reads the places of interest whose name or brand holds $1 (both
// in their search form), or, in a town or within poiOperatorM of a point, whose
// operator does: in the town $2, or within $5 metres of ($3, $4),
// or anywhere; in the family $6 when set. Around a position the nearest
// first (a pharmacy asked near a point is the closest one, whatever its
// name); else the name spelt as asked first, then one that begins with it,
// then the closest in trigrams and by name, as the platform ranks equal
// matches, one without a name (found by its brand or operator) after them; at most
// places.PoiReach+1 from the start, so the total says whether more matched;
// $7 the families.
// Every parameter is opaque (opaqued), as in every other read, so the plan
// cache settles on one generic plan and does not plan each call. That one
// plan holds a branch for each way the match is asked (poiCandidates), and
// only the branch the parameters name runs (a one-time filter on them).
var poiMatchText = `select ` + poiRef("p") + ` poi_id, p.name, p.category, p.category_value, p.brand, p.operator,
       p.street, p.house_number, p.postcode, p.place, st_y(p.geom::geometry), st_x(p.geom::geometry), p.distance_m,
       p.extract_date, p.source_id, p.id,
       ` + osmRuleOf + `
from (
  select ` + poiColumns + `, case when $3::float8 is null then null
                   else round(st_distance(p.geom, st_setsrid(st_makepoint($3::float8, $4::float8), 4326)::geography))::int end distance_m
  from ` + poiCandidates + ` p
  where p.closed_at is null and p.geom is not null
    and ($2::text is null or p.place_norm = $2::text)
    and ($3::float8 is null or st_dwithin(p.geom, st_setsrid(st_makepoint($3::float8, $4::float8), 4326)::geography, $5::float8))
    and ($6::text is null or p.category = $6::text)
    and ` + heldBy("osm_pois", "$7::text[]") + ` and p.source_id = any((` + ruledFamilies("$7::text[]") + `)::text[])) p
order by case when $3::float8 is not null then p.distance_m end nulls last,
         case when p.name_norm = $1::text then 0 when p.name_norm like $1::text || '%' then 1 else 2 end,
         p.distance_m nulls last, similarity(p.name_norm, $1::text) desc nulls last, p.name, poi_id
limit $8::int`

// poiMatch is the match (poiMatchText); poiMatchBigrams its twin whose
// branches of a two-letter text off a town's tag read the places' two-letter index
// (poiShortIndexed), where the database carries it (mcp #196): a text of
// fewer than three letters has no trigram, and the plain branch reads the
// whole table (about 2 M rows, 0.9-2.9 s on prod for "dm").
var (
	poiMatch        = namedOpaque("api_poi_match", poiMatchText, poiTypes...)
	poiMatchBigrams = namedOpaque("api_poi_match_bigrams",
		strings.Replace(poiMatchText, poiShortScan, poiShortIndexed, 1), poiTypes...)
)

// poiOperatorM is how far from a point a place is found by its operator: no
// index holds the operators, so every place of the circle is looked at. In a
// town the town's places are. Anywhere, and by a text of fewer than three
// letters around a point, no place is found by its operator.
const poiOperatorM = `5000`

// poiCandidates are the places the match then filters, from the one branch
// its parameters name: the town's places through its index; else those
// within the radius of the point through the GiST; else those whose name or
// brand holds the text, a BitmapOr of the two trigram indexes. A text of fewer
// than three characters, of no trigram, has a branch of its own in each: there
// the text is found by strpos (anywhere, a read of the table), which no trigram index serves (a pattern
// of no trigram matches every entry of one) and which holds the same rows as
// the like test, as the search form holds no wildcard (places.NameFold keeps
// letters, digits and spaces). Each branch holds the
// text test itself (the match's own filters hold none, as the planner pushes
// them into every branch, and the short text's branch would take the trigram
// index again). The branches never overlap and together hold every row the
// match keeps, so the answer is the match's own.
const poiCandidates = `(
  select ` + poiColumns + ` from osm_pois p
  where $2::text is not null and length($1::text) >= 3 and p.closed_at is null and p.place_norm = $2::text
    and (p.name_norm like '%' || $1::text || '%' or lower(p.brand) like '%' || $1::text || '%' or lower(p.operator) like '%' || $1::text || '%')
  union all
  select ` + poiColumns + ` from osm_pois p
  where $2::text is null and $3::float8 is not null and length($1::text) >= 3 and p.closed_at is null
    and st_dwithin(p.geom, st_setsrid(st_makepoint($3::float8, $4::float8), 4326)::geography, $5::float8)
    and (p.name_norm like '%' || $1::text || '%' or lower(p.brand) like '%' || $1::text || '%')
  union all
  select ` + poiColumns + ` from osm_pois p
  where $2::text is null and $3::float8 is null and length($1::text) >= 3 and p.closed_at is null
    and (p.name_norm like '%' || $1::text || '%' or lower(p.brand) like '%' || $1::text || '%')
  union all
  select ` + poiColumns + ` from osm_pois p
  where $2::text is not null and length($1::text) < 3 and p.closed_at is null and p.place_norm = $2::text
    and (strpos(p.name_norm, $1::text) > 0 or strpos(lower(p.brand), $1::text) > 0 or strpos(lower(p.operator), $1::text) > 0)
  union all
  select ` + poiColumns + ` from osm_pois p
  where $2::text is null and $3::float8 is not null and length($1::text) >= 3 and p.closed_at is null
    and st_dwithin(p.geom, st_setsrid(st_makepoint($3::float8, $4::float8), 4326)::geography, least($5::float8, ` + poiOperatorM + `))
    and lower(p.operator) like '%' || $1::text || '%'
    and (p.name_norm like '%' || $1::text || '%' or lower(p.brand) like '%' || $1::text || '%') is not true
  union all` + poiShortScan + `)`

// poiShortScan is poiCandidates' branches of a text of fewer than three
// letters around a point, by the points' index, and anywhere: a read of the
// table.
const poiShortScan = `
  select ` + poiColumns + ` from osm_pois p
  where $2::text is null and $3::float8 is not null and length($1::text) < 3 and p.closed_at is null
    and st_dwithin(p.geom, st_setsrid(st_makepoint($3::float8, $4::float8), 4326)::geography, $5::float8)
    and (strpos(p.name_norm, $1::text) > 0 or strpos(lower(p.brand), $1::text) > 0)
  union all
  select ` + poiColumns + ` from osm_pois p
  where $2::text is null and $3::float8 is null and length($1::text) < 3 and p.closed_at is null
    and (strpos(p.name_norm, $1::text) > 0 or strpos(lower(p.brand), $1::text) > 0)`

// poiShortIndexed is poiShortScan over the places' two-letter index: a text
// of two letters is held by a name or brand exactly when it is one of their
// two-letter parts (contract_bigrams, the expression the GIN index holds,
// viafrei-database), so the index finds the same rows; a text of one letter
// still reads the table, and around a point every place in the circle, so its
// time grows with the radius and the places held: listPois asks for two letters
// at least (minLength), and one is left only of a text like "K.".
const poiShortIndexed = `
  select ` + poiColumns + ` from osm_pois p
  where $2::text is null and $3::float8 is not null and length($1::text) = 2 and p.closed_at is null
    and st_dwithin(p.geom, st_setsrid(st_makepoint($3::float8, $4::float8), 4326)::geography, $5::float8)
    and contract_bigrams(p.name_norm, lower(p.brand)) @> array[$1::text]
    and (strpos(p.name_norm, $1::text) > 0 or strpos(lower(p.brand), $1::text) > 0)
  union all
  select ` + poiColumns + ` from osm_pois p
  where $2::text is null and $3::float8 is not null and length($1::text) < 2 and p.closed_at is null
    and st_dwithin(p.geom, st_setsrid(st_makepoint($3::float8, $4::float8), 4326)::geography, $5::float8)
    and (strpos(p.name_norm, $1::text) > 0 or strpos(lower(p.brand), $1::text) > 0)
  union all
  select ` + poiColumns + ` from osm_pois p
  where $2::text is null and $3::float8 is null and length($1::text) = 2 and p.closed_at is null
    and contract_bigrams(p.name_norm, lower(p.brand)) @> array[$1::text]
    and (strpos(p.name_norm, $1::text) > 0 or strpos(lower(p.brand), $1::text) > 0)
  union all
  select ` + poiColumns + ` from osm_pois p
  where $2::text is null and $3::float8 is null and length($1::text) < 2 and p.closed_at is null
    and (strpos(p.name_norm, $1::text) > 0 or strpos(lower(p.brand), $1::text) > 0)`

// poiColumns are the columns of a place the match reads.
const poiColumns = `p.osm_type, p.osm_id, p.name, p.name_norm, p.category, p.category_value, p.brand, p.operator, p.street,
         p.house_number, p.postcode, p.place, p.place_norm, p.geom, p.extract_date, p.source_id, p.closed_at, p.id, p.access`

// poiRef is the answer's id of the place of interest p: osm:, its
// OpenStreetMap type and its id.
func poiRef(p string) string {
	return `'osm:' || ` + p + `.osm_type || ` + p + `.osm_id`
}

// poiTypes are the match's parameter types.
var poiTypes = []string{"text", "text", "double precision", "double precision", "double precision", "text", "text[]", "integer"}

// Pois reads the places of interest q asks for, from the first, at most
// places.PoiReach+1 (features.Pois).
func (s *Store) Pois(ctx context.Context, q places.PoiQuery, families []string) ([]places.Poi, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]places.Poi, error) {
		var lon, lat *float64
		if q.At != nil {
			lon, lat = &q.At.Lon, &q.At.Lat
		}
		match, err := s.pickBy(ctx, tx, &s.facts.bigrams, poiMatch, poiMatchBigrams)
		if err != nil {
			return nil, err
		}
		rows, _ := run(ctx, tx, match, places.NameFold(q.Name), nullText(places.NameFold(q.In)), lon, lat, float64(q.RadiusM),
			nullText(q.Category), families, places.PoiReach+1)
		out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (places.Poi, error) {
			var (
				v    places.Poi
				rule osmRule
			)
			err := r.Scan(&v.ID, &v.Name, &v.Category, &v.CategoryValue, &v.Brand, &v.Operator, &v.Street, &v.HouseNumber,
				&v.Postcode, &v.Place, &v.Location.Lat, &v.Location.Lon, &v.DistanceM, &v.DataAsOf, &v.Family, &v.Key,
				&rule.access, &rule.names, &rule.closed)
			v.Rule = rule.rule()
			return v, err
		})
		if err != nil {
			return nil, err
		}
		keys := make([]int64, len(out))
		for i, p := range out {
			keys[i] = p.Key
		}
		return out, poiDetails(ctx, tx, out, keys, families)
	})
}

// poiDetails sets what each place of keys states of itself, and the street that
// says where each place without a name is.
func poiDetails(ctx context.Context, tx pgx.Tx, pois []places.Poi, keys []int64, families []string) error {
	var (
		at     []geo.Point
		wanted []int
	)
	for i, p := range pois {
		if p.Name != nil {
			continue
		}
		if pois[i].NearStreet = p.Street; p.Street == nil {
			at, wanted = append(at, p.Location), append(wanted, i)
		}
	}
	d, err := detailsOfPlaces(ctx, tx, keys, at, families)
	if err != nil {
		return err
	}
	for i, p := range pois {
		if len(keys) > 0 {
			pois[i].Facts = d.Stated[p.Key].Facts
		}
	}
	for i, n := range wanted {
		pois[n].NearStreet = d.Streets[i]
	}
	return nil
}

// poiByKey reads the open places of interest whose keys are $1 (poi:<key>) of
// the families $2, as the platform's pick reads one (POI_BY_ID_SQL): a road
// or rail feature is never a pick.
var poiByKey = named("api_poi_by_key", `select `+poiRef("p")+` poi_id, p.name, p.category, p.category_value, p.brand, p.operator,
       p.street, p.house_number, p.postcode, p.place, st_y(p.geom::geometry), st_x(p.geom::geometry), p.extract_date, p.source_id, p.id,
       `+osmRuleOf+`, `+osmFacts("p")+`
from osm_pois p
where p.id = any($1::int8[]) and p.closed_at is null and p.geom is not null and p.category not in ('highway', 'railway')
  and `+heldBy("osm_pois", "(select $2::text[])::text[]")+` and p.source_id = any((`+ruledFamilies("(select $2::text[])")+`)::text[])`, "int8[]", "text[]")

// PoisByKey reads the places of interest with the keys of the families, by key
// (features.Pois); one that is closed, or no place of theirs, is left out.
func (s *Store) PoisByKey(ctx context.Context, keys []int64, families []string) (map[int64]places.Poi, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (map[int64]places.Poi, error) {
		read, err := poisByKey(ctx, tx, keys, families)
		out := make(map[int64]places.Poi, len(read))
		for _, p := range read {
			out[p.Key] = p
		}
		return out, err
	})
}

func poisByKey(ctx context.Context, tx pgx.Tx, keys []int64, families []string) ([]places.Poi, error) {
	rows, _ := run(ctx, tx, poiByKey, keys, families)
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (places.Poi, error) {
		var (
			v     places.Poi
			rule  osmRule
			facts factsRow
		)
		err := r.Scan(append([]any{&v.ID, &v.Name, &v.Category, &v.CategoryValue, &v.Brand, &v.Operator, &v.Street, &v.HouseNumber,
			&v.Postcode, &v.Place, &v.Location.Lat, &v.Location.Lon, &v.DataAsOf, &v.Family, &v.Key,
			&rule.access, &rule.names, &rule.closed}, facts.dest()...)...)
		v.Rule, v.Facts = rule.rule(), facts.facts()
		return v, err
	})
	if err != nil {
		return nil, err
	}
	return out, poiDetails(ctx, tx, out, nil, families)
}

// Poi reads the place of interest whose key is key of the families, with
// its town (places.PoiPick): the town it maps, trimmed, or else its
// nearest Gemeinde (postcodeTown, of the families too); places.ErrNotFound
// when none of theirs is open with that key.
func (s *Store) Poi(ctx context.Context, key int64, families []string) (places.PoiPick, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (places.PoiPick, error) {
		var v places.PoiPick
		found, err := poisByKey(ctx, tx, []int64{key}, families)
		if err != nil {
			return v, err
		}
		if len(found) == 0 {
			return v, places.ErrNotFound
		}
		v.Poi = found[0]
		if v.Place != nil && strings.TrimSpace(*v.Place) != "" {
			t := strings.TrimSpace(*v.Place)
			v.Town = &t
			return v, nil
		}
		rows, _ := run(ctx, tx, postcodeTown, v.Location.Lon, v.Location.Lat, families)
		var name string
		_, err = pgx.ForEachRow(rows, []any{&name}, func() error {
			town := name
			v.Town, v.TownFamily = &town, places.KreisFamily
			return nil
		})
		return v, err
	})
}
