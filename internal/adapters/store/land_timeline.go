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

// landJamPlaceChunk is the most jams one placement read asks: the
// platform's measured bound (240 cold jams in one read took 1.96 s on prod,
// so it places 60 at a time), each chunk kept as soon as it is read.
const landJamPlaceChunk = 60

// jamKey names a jam of the ledger: its road, headline and second line.
type jamKey struct{ road, title, subtitle string }

// jamPlaces keeps the Land of each jam placed on a Berlin day: a jam's
// place does not move, so each read places only the jams it has not.
type jamPlaces struct {
	mu     sync.Mutex
	day    time.Time
	placed map[jamKey]string
	// placing is held by the one read that places jams: a request that
	// finds it held waits, holding no connection, and then places only
	// what that read left (the platform's one held flight).
	placing chan struct{}
}

// place waits, until ctx ends, to be the one read that places jams; done
// lets the next in.
func (p *jamPlaces) place(ctx context.Context) (done func(), err error) {
	p.mu.Lock()
	if p.placing == nil {
		p.placing = make(chan struct{}, 1)
	}
	c := p.placing
	p.mu.Unlock()
	select {
	case c <- struct{}{}:
		return func() { <-c }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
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
// placed in none has no Land, and is not asked again that day. The jams no
// read has placed yet are placed by one read at a time, outside the
// ledger's read, each chunk kept as it is read, so a read that runs out of
// its time leaves what it placed to the next.
func (s *Store) LandJamHours(ctx context.Context, until time.Time, reach float64) (roads.LandJamHours, error) {
	day, _ := roads.TimelineBounds(until)
	type ledger struct {
		out  roads.LandJamHours
		last map[jamKey]time.Time
	}
	l, err := ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (ledger, error) {
		out, last, err := readJamHours(ctx, tx, day, until)
		return ledger{out, last}, err
	})
	if err != nil {
		return roads.LandJamHours{}, err
	}
	placed, err := s.placedJams(ctx, day, l.last, reach)
	if err != nil {
		return roads.LandJamHours{}, err
	}
	for i := range l.out.Jams {
		j := &l.out.Jams[i]
		j.Land = placed[jamKey{j.Road, j.Title, j.Subtitle}]
	}
	return l.out, nil
}

// unplaced are the jams of last placed lacks.
func unplaced(last map[jamKey]time.Time, placed map[jamKey]string) []jamKey {
	var out []jamKey
	for k := range last {
		if _, ok := placed[k]; !ok {
			out = append(out, k)
		}
	}
	return out
}

// placedJams is the place of every jam of last: those held for day, and the
// rest placed now. It waits its turn even when all are held: the turn costs
// no statement, and a read placing jams this one lacks is worth waiting for.
func (s *Store) placedJams(ctx context.Context, day time.Time, last map[jamKey]time.Time, reach float64) (map[jamKey]string, error) {
	done, err := s.jamPlaces.place(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	placed := s.jamPlaces.known(day)
	todo := unplaced(last, placed)
	if len(todo) == 0 {
		return placed, nil
	}
	_, err = ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (struct{}, error) {
		return struct{}{}, placeJams(ctx, tx, todo, last, reach, func(fresh map[jamKey]string) {
			s.jamPlaces.keep(day, fresh)
			maps.Copy(placed, fresh)
		})
	})
	return placed, err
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
// in, a chunk at a time, handing each chunk's places to kept as it is read;
// a jam placed in no Land is "". The read takes the operator's rows of
// every confidentiality, as the platform's Land page does: what leaves it
// is a Land's code, and the ledger's headlines already hold those rows.
func placeJams(ctx context.Context, tx pgx.Tx, ask []jamKey, last map[jamKey]time.Time, reach float64, kept func(map[jamKey]string)) error {
	for i := 0; i < len(ask); i += landJamPlaceChunk {
		part := ask[i:min(i+landJamPlaceChunk, len(ask))]
		fresh := make(map[jamKey]string, len(part))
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
			return err
		}
		kept(fresh)
	}
	return nil
}
