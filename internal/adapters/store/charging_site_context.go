package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
)

// chargingSiteTowns are the town candidates of a charging site's page, as
// the platform's page reads them (nearestGemeinden with FUEL_TOWN_MAX_M and
// TOWN_CANDIDATES): the open, keyed Gemeinden of the BKG gazetteer (when $3
// holds its family) within $4 metres of ($1 lon, $2 lat), nearest first,
// the $5 nearest, each with its place page slug and distance.
var chargingSiteTowns = named("api_charging_site_towns", `
select g.admin_code, g.name, s.slug, st_distance(g.geom, st_setsrid(st_makepoint((select $1::float8), (select $2::float8)), 4326)::geography)
from gazetteer_places g
left join place_slugs s on s.ags = g.admin_code
where `+keyedGemeinde+` and g.geom is not null
  and 'bkg_gvisys' = any((select $3::text[])::text[])
  and st_dwithin(g.geom, st_setsrid(st_makepoint((select $1::float8), (select $2::float8)), 4326)::geography, (select $4::float8))
order by g.geom <-> st_setsrid(st_makepoint((select $1::float8), (select $2::float8)), 4326)::geography
limit $5::integer`, "float8", "float8", "text[]", "float8", "integer")

// chargingSiteExit is the nearest named motorway junction of a charging
// site's page, as the platform's ENERGY_EXIT_SQL over its motorway points
// (the location code list's motorway points, inlined: api_reader reads no
// view): of the list (when $3 holds bast_lcl), within $4 metres of ($1 lon,
// $2 lat), ties broken by road, number, name and location code. The column
// is read as stored, so the distance test and the order walk
// tmc_locations_motorway_points_gist.
var chargingSiteExit = named("api_charging_site_exit", `
select t.road_number, t.junction_no, t.name, round(st_distance(t.geom, st_setsrid(st_makepoint((select $1::float8), (select $2::float8)), 4326)::geography))::int
from tmc_locations t
where t.cid = 58 and t.tabcd = 1 and t.road_number ~ '^A[1-9][0-9]{0,2}$' and t.geom is not null
  and t.tcd = 1 and t.name is not null
  and 'bast_lcl' = any((select $3::text[])::text[])
  and st_dwithin(t.geom, st_setsrid(st_makepoint((select $1::float8), (select $2::float8)), 4326)::geography, (select $4::float8))
order by t.geom <-> st_setsrid(st_makepoint((select $1::float8), (select $2::float8)), 4326)::geography, t.road_number, t.junction_no, t.name, t.lcd
limit 1`, "float8", "float8", "text[]", "float8")

// ChargingSiteContext reads what a charging site's page names beside it at
// at: the town candidates of the gazetteer families towns and the nearest
// junction of the families exits (chargingSiteTowns, chargingSiteExit).
func (s *Store) ChargingSiteContext(ctx context.Context, at geo.Point, towns, exits []string) ([]energy.TownCandidate, *energy.SiteExit, error) {
	type read struct {
		towns []energy.TownCandidate
		exit  *energy.SiteExit
	}
	v, err := ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (read, error) {
		var out read
		rows, _ := run(ctx, tx, chargingSiteTowns, at.Lon, at.Lat, towns, float64(energy.SiteTownMaxM), energy.SiteTownCandidates)
		var err error
		if out.towns, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (energy.TownCandidate, error) {
			var c energy.TownCandidate
			return c, r.Scan(&c.AGS, &c.Name, &c.Slug, &c.DistanceM)
		}); err != nil {
			return out, err
		}
		var e energy.SiteExit
		switch err := runRow(ctx, tx, chargingSiteExit, at.Lon, at.Lat, exits, float64(energy.SiteExitMaxM)).Scan(&e.Road, &e.JunctionNo, &e.Name, &e.DistanceM); {
		case errors.Is(err, pgx.ErrNoRows):
		case err != nil:
			return out, err
		default:
			out.exit = &e
		}
		return out, nil
	})
	return v.towns, v.exit, err
}
