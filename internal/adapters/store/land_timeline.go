package store

import (
	"context"
	"maps"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// landJamHours reads the hours of the road operator's hourly jam ledger
// from $1 to $2: a row with no road for every hour any road was swept, and
// a row for every jam it listed then, by its road, headline and second
// line, as the platform's Land page reads its day.
var landJamHours = named("api_land_jam_hours", `
select x.hour_start, null::text, null::text, null::text
from autobahn_jam_hours x
where x.hour_start >= (select $1::timestamptz) and x.hour_start <= (select $2::timestamptz)
group by x.hour_start
union all
select h.hour_start, h.road, s.title, s.subtitle
from autobahn_jam_hours h
cross join lateral unnest(h.jam_titles, h.jam_subtitles) as s(title, subtitle)
where h.hour_start >= (select $1::timestamptz) and h.hour_start <= (select $2::timestamptz)
order by 1, 2 nulls first, 3, 4`, "timestamptz", "timestamptz")

// landJamPlaces places each jam ($1 roads, $2 headlines, $3 second lines,
// ” for none, $4 the last hour the ledger listed it) in its Land, as the
// platform's Land page does: the Land of the open, keyed BKG Gemeinde whose
// centre is nearest, within $5 metres, to the point of the newest stored
// row of that jam in that hour. A jam with no such row, or no Gemeinde
// near, is absent; i is its 1-based position.
//
//nolint:misspell // materialized is the SQL keyword
var landJamPlaces = named("api_land_jam_places", `
with q as materialized (
  select q.i, q.road, q.title, nullif(q.subtitle, '') subtitle, q.last_h
  from unnest((select $1::text[]), (select $2::text[]), (select $3::text[]), (select $4::timestamptz[])) with ordinality as q(road, title, subtitle, last_h, i)
)
select q.i::int, l.land
from q
cross join lateral (
  select e.geom
  from autobahn_events e
  where e.road = q.road
    and e.observed_at >= q.last_h and e.observed_at < q.last_h + interval '1 hour'
    and e.title = q.title and e.subtitle is not distinct from q.subtitle
    and e.abnormal_traffic_type is not null and e.geom is not null
  order by e.observed_at desc
  limit 1) e
cross join lateral (
  select left(g.admin_code, 2) land
  from gazetteer_places g
  where `+keyedGemeinde+` and g.geom is not null and st_dwithin(g.geom, e.geom, (select $5::float8))
  order by g.geom <-> e.geom
  limit 1) l`, "text[]", "text[]", "text[]", "timestamptz[]", "float8")

// landJamPlaceChunk is the most jams one placement read asks.
const landJamPlaceChunk = 200

// jamKey names a jam of the ledger: its road, headline and second line.
type jamKey struct{ road, title, subtitle string }

// jamPlaces keeps the Land of each jam placed on a Berlin day: a jam's
// place does not move, so each read places only the jams it has not.
type jamPlaces struct {
	mu     sync.Mutex
	day    time.Time
	placed map[jamKey]string
}

// known is a copy of the places held for day; those of another day are
// dropped.
func (p *jamPlaces) known(day time.Time) map[jamKey]string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.day.Equal(day) || p.placed == nil {
		p.day, p.placed = day, map[jamKey]string{}
	}
	return maps.Clone(p.placed)
}

// keep holds the places of day read now; a read of a day past is dropped.
func (p *jamPlaces) keep(day time.Time, placed map[jamKey]string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.day.Equal(day) {
		maps.Copy(p.placed, placed)
	}
}

// LandJamHours reads today's hours of the hourly jam ledger to until, each
// jam placed in its Land (within reach metres of a Gemeinde centre); a jam
// placed in none has no Land, and is not asked again that day.
func (s *Store) LandJamHours(ctx context.Context, until time.Time, reach float64) (roads.LandJamHours, error) {
	day, _ := roads.TimelineBounds(until)
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (roads.LandJamHours, error) {
		out, last, err := readJamHours(ctx, tx, day, until)
		if err != nil {
			return roads.LandJamHours{}, err
		}
		placed := s.jamPlaces.known(day)
		var ask []jamKey
		for k := range last {
			if _, ok := placed[k]; !ok {
				ask = append(ask, k)
			}
		}
		fresh, err := placeJams(ctx, tx, ask, last, reach)
		if err != nil {
			return roads.LandJamHours{}, err
		}
		s.jamPlaces.keep(day, fresh)
		maps.Copy(placed, fresh)
		for i := range out.Jams {
			j := &out.Jams[i]
			j.Land = placed[jamKey{j.Road, j.Title, j.Subtitle}]
		}
		return out, nil
	})
}

// readJamHours reads the ledger's hours from day to until, and the last
// hour each jam was listed in.
func readJamHours(ctx context.Context, tx pgx.Tx, day, until time.Time) (roads.LandJamHours, map[jamKey]time.Time, error) {
	out := roads.LandJamHours{Swept: []time.Time{}, Jams: []roads.LandJam{}}
	last := map[jamKey]time.Time{}
	res, _ := run(ctx, tx, landJamHours, day, until)
	var (
		at                    time.Time
		road, title, subtitle *string
	)
	_, err := pgx.ForEachRow(res, []any{&at, &road, &title, &subtitle}, func() error {
		at = at.UTC()
		if road == nil || title == nil {
			out.Swept = append(out.Swept, at)
			return nil
		}
		j := roads.LandJam{Start: at, Road: *road, Title: *title}
		if subtitle != nil {
			j.Subtitle = *subtitle
		}
		out.Jams = append(out.Jams, j)
		k := jamKey{j.Road, j.Title, j.Subtitle}
		if at.After(last[k]) {
			last[k] = at
		}
		return nil
	})
	return out, last, err
}

// placeJams places the jams ask, each read at the last hour it was listed
// in; a jam placed in no Land is "".
func placeJams(ctx context.Context, tx pgx.Tx, ask []jamKey, last map[jamKey]time.Time, reach float64) (map[jamKey]string, error) {
	fresh := make(map[jamKey]string, len(ask))
	for i := 0; i < len(ask); i += landJamPlaceChunk {
		part := ask[i:min(i+landJamPlaceChunk, len(ask))]
		rs, ts, ss, hs := make([]string, len(part)), make([]string, len(part)), make([]string, len(part)), make([]time.Time, len(part))
		for j, k := range part {
			rs[j], ts[j], ss[j], hs[j] = k.road, k.title, k.subtitle, last[k]
			fresh[k] = ""
		}
		res, _ := run(ctx, tx, landJamPlaces, rs, ts, ss, hs, reach)
		var (
			n    int
			land string
		)
		if _, err := pgx.ForEachRow(res, []any{&n, &land}, func() error {
			fresh[part[n-1]] = land
			return nil
		}); err != nil {
			return nil, err
		}
	}
	return fresh, nil
}
