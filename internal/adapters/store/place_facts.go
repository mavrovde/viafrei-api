package store

import (
	"context"
	"encoding/json"
	"iter"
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

// detailsOfPlaces reads placeFacts by the places' keys and nearStreets of the
// points, sent together; no key and no point read nothing. It is the last of
// every read that asks it.
func detailsOfPlaces(ctx context.Context, tx pgx.Tx, keys []int64, at []geo.Point, families []string) (out parking.Details, err error) {
	var calls []call
	var reads []func(pgx.Rows) error
	if len(keys) > 0 {
		calls = append(calls, call{placeFacts, []any{keys}})
		reads = append(reads, func(rows pgx.Rows) (err error) {
			out.Stated, err = factsOf(rows, len(keys))
			return err
		})
	}
	if out.Streets = make([]*string, len(at)); len(at) > 0 {
		lons, lats := lonsLats(at)
		calls = append(calls, call{nearStreets, []any{lons, lats, families}})
		reads = append(reads, func(rows pgx.Rows) error { return streetsOf(rows, out.Streets) })
	}
	return out, runAll(ctx, tx, calls, true, func(i int, rows pgx.Rows) error { return reads[i](rows) })
}

// factsOf collects the rows of placeFacts for n places, by their keys.
func factsOf(rows pgx.Rows, n int) (map[int64]parking.OfPlace, error) {
	out := make(map[int64]parking.OfPlace, n)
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
// what says where a place without a name is. A read of its own, handed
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

// placeWhere is what says where a place of a list is: its name and its own
// street, its point, and where the street nearest it goes.
type placeWhere struct {
	name, street *string
	at           geo.Point
	near         **string
}

// streetsOfUnnamed sets the street nearest each place of a list that has
// neither a name nor a street of its own, by a read of its own after the
// list's; it reads nothing where none is so.
func (s *Store) streetsOfUnnamed(ctx context.Context, families []string, list iter.Seq[placeWhere]) error {
	var (
		at     []geo.Point
		wanted []**string
	)
	for p := range list {
		if parking.Unnamed(p.name) && parking.Unnamed(p.street) {
			at, wanted = append(at, p.at), append(wanted, p.near)
		}
	}
	if len(at) == 0 {
		return nil
	}
	streets, err := s.NearStreets(ctx, at, families)
	if err != nil {
		return err
	}
	for i, near := range wanted {
		*near = streets[i]
	}
	return nil
}

// streetsOf collects the rows of nearStreets into out: the street of each
// point, nil for none.
func streetsOf(rows pgx.Rows, out []*string) error {
	var (
		ord    int
		street string
	)
	_, err := pgx.ForEachRow(rows, []any{&ord, &street}, func() error {
		name := street
		out[ord-1] = &name
		return nil
	})
	return err
}

// NearStreets reads the street nearest each point (features.ParkingReader).
func (s *Store) NearStreets(ctx context.Context, at []geo.Point, families []string) ([]*string, error) {
	d, err := s.CarParkDetails(ctx, nil, at, families)
	return d.Streets, err
}

// CarParkDetails reads, for a page of a list, what the car parks with the keys
// state of themselves and the street nearest each point. The streets are held:
// they change with the addresses alone (askHeld).
func (s *Store) CarParkDetails(ctx context.Context, keys []int64, at []geo.Point, families []string) (out parking.Details, err error) {
	read := func(at []geo.Point) (parking.Details, error) {
		return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (parking.Details, error) {
			return detailsOfPlaces(ctx, tx, keys, at, families)
		})
	}
	if len(at) == 0 {
		return read(nil)
	}
	lons, lats := lonsLats(at)
	h := askHeld[*string](ctx, s, placeAsk{name: nearStreets.Name, asked: []any{lons, lats, families}, families: families, now: s.nowFn()}, nil)
	var told bool // whether the read of the streets told the facts, too
	streets, err := heldOf(ctx, s, h, func() ([]*string, error) {
		out, err = read(at)
		told = err == nil
		return out.Streets, err
	})
	if err != nil {
		return parking.Details{}, err
	}
	if !told && len(keys) > 0 {
		if out, err = read(nil); err != nil {
			return parking.Details{}, err
		}
	}
	out.Streets = streets
	return out, nil
}

// siteStated is what the charging site k of chargingPlacesNear states of itself
// (chargingStated), as one value; null for a site that states nothing.
var siteStated = `(select json_strip_nulls(json_build_object('hours', w.opening_hours, 'phone', w.phone, 'wheelchair', w.wheelchair, 'payment', w.payment, 'kind', w.facts))
          from charging_sites w
         where w.source_feed = k.source_feed and w.site_id = k.site_id and num_nonnulls(` + chargingStated("w") + `) > 0) as stated`

// siteFacts is siteStated as it is scanned.
type siteFacts struct {
	Hours      *string         `json:"hours"`
	Phone      *string         `json:"phone"`
	Wheelchair *string         `json:"wheelchair"`
	Payment    json.RawMessage `json:"payment"`
	Kind       json.RawMessage `json:"kind"`
}

func (f *siteFacts) facts() placefacts.Facts {
	if f == nil {
		return placefacts.Facts{}
	}
	return placefacts.Columns{OpeningHours: f.Hours, Phone: f.Phone, Wheelchair: f.Wheelchair, Payment: f.Payment, Kind: f.Kind}.Read("", nil)
}
