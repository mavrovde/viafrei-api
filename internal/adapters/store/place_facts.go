package store

import (
	"context"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
	"github.com/mavrovde/viafrei-api/internal/domain/placefacts"
)

// sharedFacts are the columns every table of places has for what a place
// states of itself, of the row p, but for its opening hours: some tables hold
// those in a column of their own.
func sharedFacts(p string) string {
	return strings.ReplaceAll(`p.phone, p.website, p.wheelchair, p.fee, p.price_text, p.payment, p.facts, p.facts_stated_on`, "p.", p+".")
}

// osmFacts are the facts of OpenStreetMap's place p (factsRow).
func osmFacts(p string) string {
	return p + `.opening_hours, ` + p + `.land, ` + sharedFacts(p)
}

// factsRow is what osmFacts' columns scan into.
type factsRow struct {
	placefacts.Columns
	land *string
}

func (r *factsRow) dest() []any {
	return append([]any{&r.OpeningHours, &r.land}, sharedDest(&r.Columns)...)
}

// sharedDest is what sharedFacts' columns scan into.
func sharedDest(c *placefacts.Columns) []any {
	return []any{&c.Phone, &c.Website, &c.Wheelchair, &c.Fee, &c.PriceText, &c.Payment, &c.Kind, &c.StatedOn}
}

func (r *factsRow) facts() placefacts.Facts { return r.Read(placefacts.LandOf(r.land), nil) }

// osmKerb is whether OpenStreetMap's car park o is spaces along a street
// without a name.
var osmKerb = func() string {
	kinds := make([]string, len(parking.KerbKinds))
	for i, k := range parking.KerbKinds {
		kinds[i] = sqlText(k)
	}
	return `(o.name is null and coalesce(o.facts->>'parking' in (` + strings.Join(kinds, ", ") + `), false))`
}()

// placeFacts reads what OpenStreetMap's places with the keys $1 state of
// themselves, and a car park's rule: one read by key for the places an answer
// lists, whatever statement found them. The keys are those of places the
// caller may read.
var placeFacts = named("api_place_facts", `select p.id, `+osmFacts("p")+`,
       `+osmRuleOf+`
from osm_pois p
where p.id = any($1::bigint[])`, "bigint[]")

// factsOfPlaces reads placeFacts by the places' keys; no key reads nothing.
func factsOfPlaces(ctx context.Context, tx pgx.Tx, keys []int64) (map[int64]parking.OfPlace, error) {
	if len(keys) == 0 {
		return nil, nil
	}
	rows, _ := run(ctx, tx, placeFacts, keys)
	out := make(map[int64]parking.OfPlace, len(keys))
	_, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (struct{}, error) {
		var (
			key   int64
			facts factsRow
			rule  osmRule
		)
		err := r.Scan(append(append([]any{&key}, facts.dest()...), &rule.access, &rule.names, &rule.closed)...)
		out[key] = parking.OfPlace{Facts: facts.facts(), Rule: rule.rule()}
		return struct{}{}, err
	})
	return out, err
}

// nearStreets reads, for each point ($1 longitudes, $2 latitudes), the street
// of the nearest open address of the families $3 within parking.NearStreetM:
// what says where a car park without a name is. A read of its own, handed
// points as numbers, never joined to the places (ODbL: two OSM tables).
var nearStreets = named("api_near_streets", `
select u.ord::int, a.street
from unnest((select $1::float8[]), (select $2::float8[])) with ordinality u(lon, lat, ord)
cross join lateral (
  select a.street from osm_addresses a
  where a.closed_at is null and a.geom is not null and a.street is not null
    and `+ofFamilies("osm_addresses", "a", "(select $3::text[])::text[]")+`
    and st_dwithin(a.geom, st_setsrid(st_makepoint(u.lon, u.lat), 4326)::geography, `+strconv.Itoa(parking.NearStreetM)+`)
  order by a.geom <-> st_setsrid(st_makepoint(u.lon, u.lat), 4326)::geography
  limit 1) a`, "float8[]", "float8[]", "text[]")

// streetsNear reads nearStreets: the street of each point, nil for none.
func streetsNear(ctx context.Context, tx pgx.Tx, at []geo.Point, families []string) ([]*string, error) {
	out := make([]*string, len(at))
	if len(at) == 0 {
		return out, nil
	}
	lons, lats := lonsLats(at)
	rows, _ := run(ctx, tx, nearStreets, lons, lats, families)
	var (
		ord    int
		street string
	)
	_, err := pgx.ForEachRow(rows, []any{&ord, &street}, func() error {
		name := street
		out[ord-1] = &name
		return nil
	})
	return out, err
}

// NearStreets reads the street nearest each point (features.ParkingReader).
func (s *Store) NearStreets(ctx context.Context, at []geo.Point, families []string) ([]*string, error) {
	lons, lats := lonsLats(at)
	h := askHeld[*string](ctx, s, placeAsk{name: nearStreets.Name, asked: []any{lons, lats, families}, families: families, now: s.nowFn()}, nil)
	return heldOf(ctx, s, h, func() ([]*string, error) {
		return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]*string, error) {
			return streetsNear(ctx, tx, at, families)
		})
	})
}

// CarParkDetails reads, for a page of a list, what the car parks with the keys
// state of themselves and the street nearest each point.
func (s *Store) CarParkDetails(ctx context.Context, keys []int64, at []geo.Point, families []string) (parking.Details, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (out parking.Details, err error) {
		if out.Stated, err = factsOfPlaces(ctx, tx, keys); err == nil {
			out.Streets, err = streetsNear(ctx, tx, at, families)
		}
		return out, err
	})
}

// chargingFacts reads what the charging sites of the sources $1 with the keys $2
// state of themselves. The table has no column for a web page, a fee or the date
// of the statement.
var chargingFacts = named("api_charging_site_facts", `select s.source_feed, s.site_id, s.opening_hours, s.phone, s.wheelchair, s.payment, s.facts
from unnest($1::text[], $2::text[]) k(source, id)
join charging_sites s on s.source_feed = k.source and s.site_id = k.id
where num_nonnulls(s.opening_hours, s.phone, s.wheelchair, s.payment, s.facts) > 0`, "text[]", "text[]")

// chargingFactsOf reads chargingFacts by the sites' ids (source:key); a site that
// states nothing is left out.
func chargingFactsOf(ctx context.Context, tx pgx.Tx, ids []string) (map[string]placefacts.Facts, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	sources, keys := make([]string, len(ids)), make([]string, len(ids))
	for i, id := range ids {
		sources[i], keys[i], _ = strings.Cut(id, ":")
	}
	rows, _ := run(ctx, tx, chargingFacts, sources, keys)
	out := map[string]placefacts.Facts{}
	var (
		source, key string
		c           placefacts.Columns
	)
	_, err := pgx.ForEachRow(rows, []any{&source, &key, &c.OpeningHours, &c.Phone, &c.Wheelchair, &c.Payment, &c.Kind}, func() error {
		out[source+":"+key] = c.Read("", nil)
		return nil
	})
	return out, err
}

// ChargingFacts reads what charging sites state of themselves
// (features.ChargingPlaces).
func (s *Store) ChargingFacts(ctx context.Context, ids []string) (map[string]placefacts.Facts, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (map[string]placefacts.Facts, error) {
		return chargingFactsOf(ctx, tx, ids)
	})
}
