package store

import (
	"context"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// atPoint is the position ($1 longitude, $2 latitude) as a geography.
const atPoint = `st_setsrid(st_makepoint((select $1::float8), (select $2::float8)), 4326)::geography`

// cityStatesNear reads the measured state of the city streets within $3 m
// of ($1, $2), of the families $5: one row per source with a segment in
// the radius whose newest pull was measured no longer than $7 s before the
// request's clock $6 and no further than $8 s after it, with the count of
// its listed segments by level and word, and beside it, one row each, its
// nearest $4 segments that are not flowing. A source that lists only the
// segments not flowing and lists none here has its row and no segment:
// that is its answer.
//
// The segments come first, by their position index, and each one's state
// by its key: the radius bounds the read, not how many segments the source
// lists in the whole city.
//
//nolint:misspell // materialized is the SQL keyword
var cityStatesNear = named("api_city_states_near", `
with near as materialized (
  select s.id, s.source_feed, s.road_class, s.geom, st_distance(s.geom, `+atPoint+`) as metres
    from city_traffic_segments s
   where st_dwithin(s.geom, `+atPoint+`, (select $3::float8))
     and s.source_feed = any((`+openFamilies("(select $5::text[])")+`)::text[])
),
fresh as materialized (
  select p.feed_key, p.listing, p.observed_at, p.measured_at
    from city_traffic_pulls p
   where p.measured_at >= (select $6::timestamptz) - make_interval(secs => (select $7::float8))
     and p.measured_at <= (select $6::timestamptz) + make_interval(secs => (select $8::float8))
     and p.feed_key in (select n.source_feed from near n)
),
said as materialized (
  select n.id, n.source_feed, n.road_class, n.geom, n.metres, t.status, t.level, t.speed_kmh, t.status_since, t.street
    from near n
    join fresh f on f.feed_key = n.source_feed
    cross join lateral (
      select x.status, x.level, x.speed_kmh, x.status_since, x.extras->>'street' as street
        from city_traffic_state x
       where x.segment_id = n.id and x.last_seen_at = f.observed_at and x.status is not null
      offset 0) t
)
select f.feed_key, f.listing = 'all', f.measured_at,
       coalesce((select jsonb_agg(jsonb_build_object('level', c.level, 'word', c.status, 'count', c.n) order by c.n desc, c.status)
                   from (select s.level, s.status, count(*) as n from said s where s.source_feed = f.feed_key group by s.level, s.status) c), '[]'::jsonb),
       (select count(*)::int from said s where s.source_feed = f.feed_key and s.level in ('heavy', 'congested', 'impossible')),
       x.id, x.level, x.status, x.speed_kmh::int, x.status_since, x.road_class, x.lat, x.lon, round(x.metres)::int, x.street
  from fresh f
  left join lateral (
    select s.id, s.level, s.status, s.speed_kmh, s.status_since, s.road_class, s.metres, s.street,
           st_y(st_closestpoint(s.geom::geometry, `+atPoint+`::geometry)) as lat, st_x(st_closestpoint(s.geom::geometry, `+atPoint+`::geometry)) as lon
      from said s
     where s.source_feed = f.feed_key and s.level in ('heavy', 'congested', 'impossible')
     order by s.metres, s.id
     limit (select $4::bigint)) x on true
 order by f.feed_key, x.metres, x.id`,
	"float8", "float8", "float8", "bigint", "text[]", "timestamptz", "float8", "float8")

// CityStates reads the measured states q asks for (features.CityTraffic);
// where no street is measured (mayHold) there is none, and nothing is read.
func (s *Store) CityStates(ctx context.Context, q roads.CityTrafficQuery, families []string) ([]roads.CityState, error) {
	if !s.mayHold(coveredStreets, q.At, float64(q.RadiusM)) {
		return nil, nil
	}
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]roads.CityState, error) {
		rows, _ := runLast(ctx, tx, cityStatesNear, q.At.Lon, q.At.Lat, float64(q.RadiusM), q.Limit, families, q.Now, q.Set.StateMaxAge.Seconds(), q.Set.FutureSlack.Seconds())
		var (
			out []roads.CityState
			st  roads.CityState
			// countedLevel is the counts' JSON, the rest one listed segment,
			// null where the source lists none.
			id           *int64
			level, word  *string
			speed, dist  *int
			since        *time.Time
			class        *string
			street       *string
			lat, lon     *float64
			countedLevel []struct {
				Level *string `json:"level"`
				Word  string  `json:"word"`
				Count int     `json:"count"`
			}
		)
		_, err := pgx.ForEachRow(rows, []any{&st.Family, &st.ListsAll, &st.MeasuredAt, &countedLevel, &st.NotFlowing, &id, &level, &word, &speed, &since, &class, &lat, &lon, &dist, &street}, func() error {
			if n := len(out); n == 0 || out[n-1].Family != st.Family {
				v := roads.CityState{Family: st.Family, ListsAll: st.ListsAll, MeasuredAt: st.MeasuredAt.UTC(), NotFlowing: st.NotFlowing}
				for _, c := range countedLevel {
					v.Levels = append(v.Levels, roads.CityLevelCount{Level: roads.CityLevelOf(c.Level), Word: c.Word, Count: c.Count})
				}
				out = append(out, v)
			}
			if id == nil {
				return nil
			}
			seg := roads.CitySegment{ID: *id, Level: roads.CityLevelOf(level), Word: *word, SpeedKmh: speed, RoadClass: class, Street: street, DistanceM: *dist}
			seg.At.Lat, seg.At.Lon = *lat, *lon
			if since != nil {
				at := since.UTC()
				seg.Since = &at
			}
			last := &out[len(out)-1]
			last.Items = append(last.Items, seg)
			return nil
		})
		return out, err
	})
}

// cityCountsNear reads the counting sites of the $4 cross-sections nearest
// to ($1, $2) that have a site within $3 m of it, of the families $5, and a
// fresh count or a monthly profile: every open site of such a
// cross-section, also one past the radius, because "every direction
// counted" is judged on the whole cross-section. A count is fresh while
// its interval ended no longer than $7 s before the request's clock $6 and
// no further than $8 s after it. The profile is the site's newest month,
// its value that of the kind of day $9 and the hour $10. The last column
// is how many cross-sections lie in reach.
//
//nolint:misspell // materialized is the SQL keyword
var cityCountsNear = named("api_city_counts_near", `
with fams as materialized (`+openFamilies("(select $5::text[])")+`),
near as materialized (
  select s.source_feed, s.section_key, min(st_distance(s.geom, `+atPoint+`)) as metres
    from traffic_count_sites s
   where s.closed_at is null and s.source_feed = any((select f.f from fams f)::text[])
     and st_dwithin(s.geom, `+atPoint+`, (select $3::float8))
   group by s.source_feed, s.section_key
),
sites as materialized (
  select n.metres as section_metres, s.id, s.source_feed, s.section_key, s.scope, s.name, s.direction, s.geom,
         s.extras->>'street' as street, s.extras->>'towards' as towards,
         v.source_feed as count_feed, v.interval_start, v.interval_end, v.vehicles, h.vehicles as heavy, m.month
    from near n
    join traffic_count_sites s on s.source_feed = n.source_feed and s.section_key = n.section_key and s.closed_at is null
    left join traffic_count_latest v
      on v.site_id = s.id and v.measure = 'vehicles' and v.vehicles is not null
     and v.source_feed = any((select f.f from fams f)::text[])
     and v.interval_end > (select $6::timestamptz) - make_interval(secs => (select $7::float8))
     and v.interval_end <= (select $6::timestamptz) + make_interval(secs => (select $8::float8))
    left join traffic_count_latest h
      on h.site_id = s.id and h.measure = 'heavy' and h.interval_start = v.interval_start and h.source_feed = v.source_feed
    left join lateral (
      select max(p.month) as month from traffic_count_profiles p
       where p.site_id = s.id and p.source_feed = any((select f.f from fams f)::text[])) m on true
),
ranked as materialized (
  select x.source_feed, x.section_key, row_number() over (order by x.section_metres, x.source_feed, x.section_key) as rank,
         (count(*) over ())::int as sections
    from (select distinct s.source_feed, s.section_key, s.section_metres
            from sites s where s.interval_end is not null or s.month is not null) x
)
select s.id, s.source_feed, s.section_key, s.scope = 'both', s.name, s.street, s.direction, s.towards,
       st_y(s.geom::geometry), st_x(s.geom::geometry), st_distance(s.geom, `+atPoint+`),
       s.count_feed, s.interval_start, s.interval_end, s.vehicles, s.heavy, s.month, p.source_feed, p.vehicles, p.days::int, r.sections
  from ranked r
  join sites s on s.source_feed = r.source_feed and s.section_key = r.section_key
  left join traffic_count_profiles p
    on p.site_id = s.id and p.month = s.month and p.day_kind = (select $9::text) and p.hour = (select $10::int)
   and p.source_feed = any((select f.f from fams f)::text[])
 where r.rank <= (select $4::bigint)
 order by r.rank, s.scope, s.direction nulls first, s.id`,
	"float8", "float8", "float8", "bigint", "text[]", "timestamptz", "float8", "float8", "text", "int")

// CityCounts reads the counting sites q asks for, the Land the position lies
// in, whose kind of day (kindOf) their profiles are read for, and the counts
// of the same intervals on earlier days (features.CityTraffic). It is one
// read, so it takes one permit; where no site counts (mayHold) nothing is
// read.
func (s *Store) CityCounts(ctx context.Context, q roads.CityTrafficQuery, kindOf func(land string, at time.Time) string, families []string) (roads.CountsRead, error) {
	if !s.mayHold(coveredSites, q.At, q.Set.CountRadiusM) {
		return roads.CountsRead{}, nil
	}
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (roads.CountsRead, error) {
		lands, err := landsIn(ctx, tx, []geo.Point{q.At})
		if err != nil {
			return roads.CountsRead{}, err
		}
		kind := func(at time.Time) string { return kindOf(lands[0], at) }
		out, err := citySites(ctx, tx, q, kind(q.Now), roads.BerlinHour(q.Now), families)
		if err != nil {
			return out, err
		}
		out.Land = lands[0]
		for _, a := range roads.PastAsks(roads.Sections(out.Sites), q.Set.HistoryDays, kind) {
			past, err := cityPast(ctx, tx, a, families)
			if err != nil {
				return out, err
			}
			out.Past = append(out.Past, past...)
		}
		return out, nil
	})
}

// citySites reads the counting sites q asks for, with the profiles' value
// for the kind of day and hour.
func citySites(ctx context.Context, tx pgx.Tx, q roads.CityTrafficQuery, dayKind string, hour int, families []string) (roads.CountsRead, error) {
	var out roads.CountsRead
	rows, _ := run(ctx, tx, cityCountsNear, q.At.Lon, q.At.Lat, q.Set.CountRadiusM, q.Set.Sections, families, q.Now,
		q.Set.CountMaxAge.Seconds(), q.Set.FutureSlack.Seconds(), dayKind, hour)
	var err error
	out.Sites, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (roads.CountSite, error) {
		var (
			v                  roads.CountSite
			feed, profileOf    *string
			start, end         *time.Time
			vehicles, heavy    *int
			profiled, profDays *int
		)
		err := r.Scan(&v.ID, &v.Family, &v.Section, &v.Whole, &v.Name, &v.Street, &v.Direction, &v.Towards, &v.At.Lat, &v.At.Lon, &v.DistanceM,
			&feed, &start, &end, &vehicles, &heavy, &v.ProfileMonth, &profileOf, &profiled, &profDays, &out.Sections)
		if feed != nil {
			v.Count = &roads.SiteCount{Family: *feed, Start: start.UTC(), End: end.UTC(), Vehicles: *vehicles, Heavy: heavy}
		}
		if profileOf != nil {
			v.Profile = &roads.SiteProfile{Family: *profileOf, Vehicles: *profiled, Days: *profDays}
		}
		return v, err
	})
	return out, err
}

// cityCountsPast reads the counts of the sites $1 whose interval began at
// one of the instants $2 and lasted $3 s, of the families $4 that are open
// (openFamilies), the newest observation of each, with its family. $5 is the earliest instant: the counts are
// partitioned by the day they were observed, never before their interval
// began, so the days before it are not read.
var cityCountsPast = named("api_city_counts_past", `
select distinct on (k.site_id, k.interval_start) k.site_id, k.interval_start, k.vehicles, k.source_feed
  from traffic_count_ticks k
 where k.site_id = any((select $1::bigint[])::bigint[])
   and k.measure = 'vehicles' and k.vehicles is not null
   and k.interval_start = any((select $2::timestamptz[])::timestamptz[])
   and k.observed_at >= (select $5::timestamptz)
   and extract(epoch from k.interval_end - k.interval_start) = (select $3::float8)
   and k.source_feed = any((`+openFamilies("(select $4::text[])")+`)::text[])
 order by k.site_id, k.interval_start, k.observed_at desc`,
	"bigint[]", "timestamptz[]", "float8", "text[]", "timestamptz")

// cityPast reads the counts a asks for.
func cityPast(ctx context.Context, tx pgx.Tx, a roads.PastAsk, families []string) ([]roads.CountPast, error) {
	rows, _ := run(ctx, tx, cityCountsPast, a.Sites, a.Starts, a.Length.Seconds(), families, slices.MinFunc(a.Starts, time.Time.Compare))
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (roads.CountPast, error) {
		var v roads.CountPast
		err := r.Scan(&v.Site, &v.Start, &v.Vehicles, &v.Family)
		v.Start = v.Start.UTC()
		return v, err
	})
}

// coveredCity reads the cells (coveredCell) that hold something: of a street
// every cell its box touches. The coach stops have a statement of their own
// (coveredCoach): a share-alike table is never read together with one of
// another licence.
var coveredCity = named("api_covered_city", `
select distinct 'streets'::text as what, y.y, x.x
  from (select geom::geometry as g from city_traffic_segments offset 0) s
  cross join generate_series(floor(st_ymin(s.g) / 0.05)::int, floor(st_ymax(s.g) / 0.05)::int) y(y)
  cross join generate_series(floor(st_xmin(s.g) / 0.05)::int, floor(st_xmax(s.g) / 0.05)::int) x(x)
union all
select distinct 'sites', floor(st_y(c.geom::geometry) / 0.05)::int, floor(st_x(c.geom::geometry) / 0.05)::int
  from traffic_count_sites c
 where c.closed_at is null`)
