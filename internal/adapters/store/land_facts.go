package store

import (
	"context"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/ampel"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
)

// landTowns are the Gemeinden of the Land $1 (its two-digit key) the
// platform's Land page lists: the $2 largest open, keyed BKG Gemeinden with
// a point, by population (none last), then name and key, and the Gemeinden
// of the official keys $3 (its capitals) wherever they rank; each with its
// id, key, name, population, place slug (null when none is stored) and
// whether it is one of the largest. The largest first.
var landTowns = named("api_land_towns", `
select g.id::text, g.admin_code, g.name, g.population, (select s.slug from place_slugs s where s.ags = g.admin_code), g.rn <= (select $2::int4)
from (
  select g.id, g.admin_code, g.name, g.population,
         row_number() over (order by g.population desc nulls last, g.name, g.admin_code) rn
  from gazetteer_places g
  where `+keyedGemeinde+` and g.geom is not null
    and g.admin_code between (select $1::text) || '000000' and (select $1::text) || '999999') g
where g.rn <= (select $2::int4) or g.admin_code = any((select $3::text[])::text[])
order by g.rn`, "text", "int4", "text[]")

// landExtent is the box of the Land $1's (its two-digit key) open, keyed
// BKG Gemeinden with a point, as the platform's Land page frames its map:
// the least and greatest latitude and longitude of their centres; no row
// when the gazetteer holds none of the Land.
var landExtent = named("api_land_extent", `
select min(st_y(g.geom::geometry)), min(st_x(g.geom::geometry)), max(st_y(g.geom::geometry)), max(st_x(g.geom::geometry))
from gazetteer_places g
where `+keyedGemeinde+` and g.geom is not null
  and g.admin_code between (select $1::text) || '000000' and (select $1::text) || '999999'
having count(*) > 0`, "text")

// landTownSituations are, for each Gemeinde of the official keys $4, the
// motorway operator's situations of the families $1 in force at $2 in the
// Land $3 whose nearest open, keyed BKG Gemeinde within $5 metres is it,
// as the platform's Land page places them: by kind (closures, jams,
// warnings that are no jam, roadworks) as api_state_motorways counts a
// Land's, and the longest delay of its jams (null when none states one). A
// Gemeinde with none is absent.
var landTownSituations = opaqueNamed("api_land_town_situations", `select w.admin_code,
       count(*) filter (where e.event_kind = 'closure')::int,
       count(*) filter (where e.event_kind = 'jam')::int,
       count(*) filter (where e.event_kind = 'hazard')::int,
       count(*) filter (where e.event_kind = 'roadworks')::int,
       max(e.delay_s) filter (where e.event_kind = 'jam')::int
from `+autobahnEventsOf("$3", "$2::timestamptz")+` e
cross join lateral (
  select g.admin_code from gazetteer_places g
  where `+keyedGemeinde+` and g.geom is not null and st_dwithin(g.geom, e.location::geography, $5::float8)
  order by g.geom <-> e.location::geography
  limit 1) w
where e.withdrawn_at is null and e.source_ref = any($1) and `+eventPermitted+`
  and e.road_class = 'motorway' and e.road_ref is not null and e.location is not null
  and e.state_code = $3
  and e.valid_from <= $2 and (e.valid_to is null or e.valid_to > $2) and e.in_force
  and e.event_kind = any(array['closure', 'jam', 'hazard', 'roadworks'])
  and w.admin_code = any($4::text[])
group by 1`, "text[]", "timestamptz", "text", "text[]", "float8")

// LandTowns reads the Land land's largest towns (places.LandTownsShown) and
// its capitals' Gemeinden (official keys capitals) and the box of its
// Gemeinde centres; with the motorway
// operator's family among fams, each town's situations at now, placed at
// their nearest Gemeinde within reach metres, and that family's newest
// confirmation.
func (s *Store) LandTowns(ctx context.Context, land string, capitals, fams []string, reach float64, now time.Time) (places.LandTownsRead, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (places.LandTownsRead, error) {
		out := places.LandTownsRead{Towns: []places.LandTown{}, Capitals: map[string]places.LandCapital{}}
		res, _ := run(ctx, tx, landTowns, land, places.LandTownsShown, capitals)
		var (
			t       places.LandTown
			largest bool
		)
		if _, err := pgx.ForEachRow(res, []any{&t.ID, &t.AGS, &t.Name, &t.Population, &t.Slug, &largest}, func() error {
			out.Capitals[t.AGS] = places.LandCapital{Capital: places.Capital{AGS: t.AGS}, ID: t.ID, Slug: t.Slug}
			if largest {
				out.Towns = append(out.Towns, t)
			}
			t = places.LandTown{}
			return nil
		}); err != nil {
			return places.LandTownsRead{}, err
		}
		var e places.LandExtent
		res, _ = run(ctx, tx, landExtent, land)
		n, err := pgx.ForEachRow(res, []any{&e.Lat0, &e.Lon0, &e.Lat1, &e.Lon1}, func() error { return nil })
		if err != nil {
			return places.LandTownsRead{}, err
		}
		if n.RowsAffected() > 0 {
			out.Extent = &e
		}
		if !slices.Contains(fams, autobahnFamily) || len(out.Towns) == 0 {
			return out, nil
		}
		confirmations := map[string]ampel.Confirmation{}
		res, _ = run(ctx, tx, sourcesSelect, []string{autobahnFamily})
		if _, err := sourcesOf(res, confirmations); err != nil {
			return places.LandTownsRead{}, err
		}
		if c, ok := confirmations[autobahnFamily]; ok {
			out.Operator = &c
		}
		ags := make([]string, len(out.Towns))
		at := make(map[string]int, len(out.Towns))
		for i := range out.Towns {
			ags[i], at[out.Towns[i].AGS] = out.Towns[i].AGS, i
			out.Towns[i].Counts = &places.TownCounts{}
		}
		res, _ = run(ctx, tx, landTownSituations, []string{autobahnFamily}, now, land, ags, reach)
		var (
			code string
			c    places.TownCounts
		)
		_, err = pgx.ForEachRow(res, []any{&code, &c.Closures, &c.Jams, &c.Warnings, &c.Roadworks, &c.WorstJamDelayS}, func() error {
			v := c
			out.Towns[at[code]].Counts = &v
			c = places.TownCounts{}
			return nil
		})
		return out, err
	})
}
