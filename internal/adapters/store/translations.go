package store

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
)

// translationRead is one answer's read of the translation cache: the cached
// translations of the sentences $3 in the language $1 under the model $2,
// by the cache's primary key, as the platform's place render reads them.
var translationRead = named("api_translation_read", `
select c.key, c.text
  from translation_cache c
 where c.lang = $1::text and c.model = $2::text and c.key = any((select $3::text[])::text[])`,
	"text", "text", "text[]")

// Translations reads the cached translations of keys in lang under model.
func (s *Store) Translations(ctx context.Context, lang, model string, keys []string) (map[string]string, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (map[string]string, error) {
		rows, _ := run(ctx, tx, translationRead, lang, model, keys)
		out := map[string]string{}
		var key, text string
		_, err := pgx.ForEachRow(rows, []any{&key, &text}, func() error {
			out[key] = text
			return nil
		})
		return out, err
	})
}

// streetNearEach is the nearest street of each of several road-message
// points, as the platform's road card reads it (STREET_NEAR_EACH_SQL): $1
// keys, $2 longitudes, $3 latitudes, $4 the most metres a street may lie
// from its point, each read through a sub-select so a custom plan sees no
// more of them than the generic one and the plan cache settles generic.
// The open OpenStreetMap addresses, spelled as the platform's
// live view over the base table (closed_at is null), whose partial index
// (osm_addresses_geom_gist) serves the nearest-neighbour order. A point with
// no street in reach has no row. ODbL: the statement reads the addresses
// and nothing else; the street only decides which words of a message's
// own text are masked, and is never part of an answer.
var streetNearEach = named("api_street_near_each", `
select q.key, a.street
  from unnest((select $1::text[]), (select $2::float8[]), (select $3::float8[])) as q(key, lon, lat)
  cross join lateral (
    select a.street
      from osm_addresses a
     where a.closed_at is null
       and a.street is not null
       and st_dwithin(a.geom, st_point(q.lon, q.lat)::geography, (select $4::float8))
     order by a.geom <-> st_point(q.lon, q.lat)::geography
     limit 1
  ) a`,
	"text[]", "float8[]", "float8[]", "float8")

// StreetsNear reads the nearest street within maxM metres of each point,
// by its key; a point with none in reach is absent.
func (s *Store) StreetsNear(ctx context.Context, keys []string, at []geo.Point, maxM float64) (map[string]string, error) {
	lons, lats := make([]float64, len(at)), make([]float64, len(at))
	for i, p := range at {
		lons[i], lats[i] = p.Lon, p.Lat
	}
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (map[string]string, error) {
		rows, _ := run(ctx, tx, streetNearEach, keys, lons, lats, maxM)
		out := map[string]string{}
		var key, street string
		_, err := pgx.ForEachRow(rows, []any{&key, &street}, func() error {
			out[key] = street
			return nil
		})
		return out, err
	})
}
