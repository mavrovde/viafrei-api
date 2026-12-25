package store

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/places"
)

// postcodeCentre reads the one postcode $2 (five digits) from the open
// addresses of the families $1 (ruledFamilies) that carry it: how many
// carry it, their centre and the town most of them name (addr:city), as
// the platform's POSTCODE_CENTRE_SQL reads a typed postcode. One relation
// (OpenStreetMap's), as ODbL asks.
//
// data-steward ruling 2026-12-04 (#364): Produced Work, whole postcode only;
// a prefix or paged list is a Derivative Database (ODbL § 4.4 (b)). So no
// statement here reads more than the one postcode asked, and none lists
// postcodes.
var postcodeCentre = named("api_postcode_centre", `
with fam as (`+ruledFamilies("(select $1::text[])")+`)
select count(*)::int, avg(st_y(a.geom::geometry)), avg(st_x(a.geom::geometry)), mode() within group (order by a.place)
from osm_addresses a, fam
where a.closed_at is null and a.postcode = (select $2::text) and `+ofFamilies("osm_addresses", "a", "(select f from fam)::text[]")+``, "text[]", "text")

// postcodeTown reads the name of the nearest open Gemeinde of
// places.KreisFamily (an eight-digit key) within places.PostcodeTownReachM
// of the point ($1 longitude, $2 latitude), of the families $3
// (ruledFamilies): the town of a postcode none of whose addresses names
// one, as the platform names it (its postcodeCentre's townsOf). A statement
// of its own, handed the centre as two numbers, never joined to the
// addresses (ODbL: one relation of OpenStreetMap's per statement); read per
// request, never kept.
var postcodeTown = named("api_postcode_town", `
with fam as (`+ruledFamilies("(select $3::text[])")+`)
select g.name from gazetteer_places g, fam
where g.closed_at is null and g.source_id = '`+places.KreisFamily+`' and g.kind = 'city' and g.admin_code ~ '^[0-9]{8}$'
  and g.geom is not null and g.source_id = any(fam.f)
  and st_dwithin(g.geom, st_setsrid(st_makepoint((select $1::float8), (select $2::float8)), 4326)::geography, `+fmt.Sprint(places.PostcodeTownReachM)+`, false)
order by g.geom <-> st_setsrid(st_makepoint((select $1::float8), (select $2::float8)), 4326)::geography
limit 1`, "float8", "float8", "text[]")

// Postcode reads the one postcode q names of the families (features.Places,
// kind postcode): nil when no open address of theirs carries it. A town no
// address of it names is its nearest Gemeinde's (postcodeTown).
func (s *Store) Postcode(ctx context.Context, q places.PostcodeQuery, families []string) (*places.Postcode, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (*places.Postcode, error) {
		var (
			n        int
			lat, lon *float64
			town     *string
		)
		// A failed query surfaces through ForEachRow (pgx returns it from
		// rows.Err as well).
		rows, _ := run(ctx, tx, postcodeCentre, families, q.Code)
		if _, err := pgx.ForEachRow(rows, []any{&n, &lat, &lon, &town}, func() error { return nil }); err != nil {
			return nil, err
		}
		if n == 0 {
			return nil, nil
		}
		p := places.Postcode{Code: q.Code, Family: places.PostcodeFamily}
		p.Location.Lat, p.Location.Lon = *lat, *lon
		// The town most addresses name, trimmed; a blank one names none.
		if town != nil && strings.TrimSpace(*town) != "" {
			t := strings.TrimSpace(*town)
			p.Town = &t
			return &p, nil
		}
		return &p, townOf(ctx, tx, &p, families)
	})
}

// townOf names the town of p, none of whose addresses names one, by its
// nearest Gemeinde (postcodeTown); none within reach leaves it nil.
func townOf(ctx context.Context, tx pgx.Tx, p *places.Postcode, families []string) error {
	rows, _ := run(ctx, tx, postcodeTown, p.Location.Lon, p.Location.Lat, families)
	var name string
	_, err := pgx.ForEachRow(rows, []any{&name}, func() error {
		town := name
		p.Town, p.TownFamily = &town, places.KreisFamily
		return nil
	})
	return err
}
