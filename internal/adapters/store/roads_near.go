package store

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// municipalityNearEach is the Gemeinde of each of the points ($2 longitudes, $3
// latitudes) with the towns $1 of their nearest addresses, as a position's
// description chooses it (gemeindeRule), with its district's name, its page's
// slug and how far its centre lies. A point with none in reach has no row. The
// districts are read once for all points.
//
//nolint:misspell // materialized is the SQL keyword
var municipalityNearEach = named("api_municipality_near_each", `
with district as materialized (
  select d.admin_code, d.name
  from gazetteer_places d
  where d.closed_at is null and d.source_id = 'bkg_gvisys' and d.kind = 'district')
select q.n, n.pref = 1, n.id, n.admin_code, n.name, (select s.slug from place_slugs s where s.ags = n.admin_code),
       (select d.name from district d where d.admin_code = left(n.admin_code, 5) limit 1), round(st_distance(n.geom, q.g))::int
from (select v.n, v.town, st_setsrid(st_makepoint(v.lon, v.lat), 4326)::geography g
        from unnest((select $1::text[]), (select $2::float8[]), (select $3::float8[])) with ordinality v(town, lon, lat, n) offset 0) q
cross join lateral (
  `+gemeindeRule(", g.id::text id, g.geom", "q.town", "gazetteer_places g", "q.g", "q.g")+`) n
where n.source_id = any((select $6::text[])::text[])`, "text[]", "float8[]", "float8[]", "float8", "float8", "text[]")

// MunicipalitiesNear reads the municipality of each point, by the point, by the
// rule of a position's description: the town of its nearest address, else the
// nearest centre within maxM metres (features.Roads). Each point's is held
// (askHeldEach, WithPointReads): the pages of every place around a message ask
// for its point, and the addresses and the register change once a day at most.
func (s *Store) MunicipalitiesNear(ctx context.Context, at []geo.Point, maxM float64, families []string) (map[geo.Point]roads.NearMunicipality, error) {
	ask := placeAsk{name: municipalityNearEach.Name, asked: []any{maxM, families}, families: families, now: s.nowFn()}
	asks := askHeldEach[geo.Point, roads.NearMunicipality](ctx, s, s.pointsKept, ask, at, nil)
	// What this request reads itself comes first; only then does it wait for
	// what others read, so that no two wait for each other. What they did not
	// answer it reads in the second round.
	for range 2 {
		if err := s.readMunicipalities(ctx, asks, at, maxM, families); err != nil {
			return nil, err
		}
		for _, h := range asks {
			if err := h.wait(ctx, s); err != nil {
				return nil, err
			}
		}
	}
	out := map[geo.Point]roads.NearMunicipality{}
	for i, p := range at {
		for _, m := range asks[i].got() {
			out[p] = m
		}
	}
	return out, nil
}

// readMunicipalities reads the municipality of each point of at whose ask is
// left to read, in one snapshot, nothing when none is.
func (s *Store) readMunicipalities(ctx context.Context, asks []*heldAsk[roads.NearMunicipality], at []geo.Point, maxM float64, families []string) error {
	var (
		mine []*heldAsk[roads.NearMunicipality]
		left []geo.Point
	)
	for i, h := range asks {
		if h.toRead() {
			mine, left = append(mine, h), append(left, at[i])
		}
	}
	if len(mine) == 0 {
		return nil
	}
	end := func() {
		for _, h := range mine {
			h.end()
		}
	}
	got, err := inFlights(ctx, s, end, func(ctx context.Context, tx pgx.Tx) ([][]roads.NearMunicipality, error) {
		near, err := municipalitiesAt(ctx, tx, left, maxM, families)
		if err != nil {
			return nil, err
		}
		for i, h := range mine {
			_, _ = h.read(func() ([]roads.NearMunicipality, error) { return near[i], nil })
		}
		return near, nil
	})
	if err != nil {
		return err
	}
	for i, h := range mine {
		h.take(got[i])
	}
	return nil
}

// municipalitiesAt reads the municipality of each of the points at, none where
// none is in reach.
func municipalitiesAt(ctx context.Context, tx pgx.Tx, at []geo.Point, maxM float64, families []string) ([][]roads.NearMunicipality, error) {
	lons, lats := lonsLats(at)
	towns, by := make([]*string, len(at)), make([]string, len(at))
	var (
		n      int
		town   *string
		family string
	)
	rows, _ := run(ctx, tx, townNearEach, lons, lats, places.AddressReachM, families)
	if _, err := pgx.ForEachRow(rows, []any{&n, &town, &family}, func() error {
		towns[n-1], by[n-1] = places.GemeindeFold(town), family
		return nil
	}); err != nil {
		return nil, err
	}
	rows, _ = run(ctx, tx, municipalityNearEach, towns, lons, lats, float64(places.GemeindeByNameM), maxM, families)
	out := make([][]roads.NearMunicipality, len(at))
	var m roads.NearMunicipality
	_, err := pgx.ForEachRow(rows, []any{&n, &m.Inside, &m.ID, &m.AGS, &m.Name, &m.Slug, &m.District, &m.DistanceM}, func() error {
		if m.AddressFamily = ""; m.Inside {
			m.AddressFamily = by[n-1]
		}
		out[n-1] = []roads.NearMunicipality{m}
		m = roads.NearMunicipality{} // the next row scans into pointers of its own
		return nil
	})
	return out, err
}
