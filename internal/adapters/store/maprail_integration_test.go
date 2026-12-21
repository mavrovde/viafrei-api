//go:build integration

package store_test

import (
	"context"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
)

// platformMapStations is the platform's live map station read
// (LIVE_MAP_STATIONS_SQL), verbatim but for its position, which the delay
// layer does not read: $1 the highest category drawn.
const platformMapStations = `
  select s.slug, s.name, s.ifopt
    from station_index_live s
   where s.category between 1 and $1::int
     and s.geom is not null
   order by s.category, s.name, s.slug`

// platformMapDelays is the platform's count of its map stations' next hour
// (STATION_TOP_DISRUPTION_SQL), verbatim: $1 the instant, $2 the stations'
// DHIDs, $3 the live estimated-timetable sources.
//
//nolint:misspell // materialized is the SQL keyword
const platformMapDelays = `
  with refs as materialized (
    select u.ref, u.ref as station_dhid from unnest($2::text[]) as u(ref)
    union
    select p.eva, p.station_dhid from delfi_siri_et_stop_pairs p where p.station_dhid = any($2::text[])
  ), calls as (
    select distinct on (r.station_dhid, c.source_feed, c.journey_ref, c.aimed_dep)
           r.station_dhid, date_trunc('minute', c.aimed_dep) as aimed_min, c.source_feed,
           coalesce(nullif(lower(replace(c.line, ' ', '')), ''), c.journey_ref) as line_key,
           (c.cancelled or c.journey_cancelled) as cancelled, coalesce(c.delay_s, 0) >= 300 as late
      from refs r
      cross join lateral (
        select x.aimed_dep, x.journey_ref, x.line, x.cancelled, x.journey_cancelled, x.delay_s, x.source_feed, x.observed_at
          from delfi_siri_et_calls_latest x
         where x.stop_ref = r.ref
           and coalesce(x.expected_dep, x.aimed_dep) >= $1::timestamptz - interval '30 minutes'
           and coalesce(x.expected_dep, x.aimed_dep) < $1::timestamptz + interval '3 hours'
           and x.aimed_dep between $1::timestamptz and $1::timestamptz + interval '60 minutes'
           and x.source_feed = any($3::text[])
           and x.observed_at > $1::timestamptz - interval '8 hours'
           and x.observed_at <= $1::timestamptz
           and not x.recorded
         limit 500
      ) c
     order by r.station_dhid, c.source_feed, c.journey_ref, c.aimed_dep, c.observed_at desc
  ), per_feed as (
    select station_dhid, aimed_min, line_key, source_feed, count(*) as n,
           count(*) filter (where cancelled) as cancelled,
           count(*) filter (where late and not cancelled) as late
      from calls
     group by station_dhid, aimed_min, line_key, source_feed
  ), per_departure as (
    select station_dhid, max(n) as n, max(cancelled) as cancelled, greatest(max(cancelled + late) - max(cancelled), 0) as late
      from per_feed
     group by station_dhid, aimed_min, line_key
  )
  select station_dhid, sum(n)::int as departures, sum(cancelled)::int as cancelled, sum(late)::int as late
    from per_departure
   group by station_dhid
  having sum(cancelled) + sum(late) > 0`

// mapDelaySeed makes the live calls' station (plantLiveCalls: one cancelled
// and two on-time estimated-timetable calls of its next hour) a hub the map
// draws, and adds to its next hour a late call at its DHID, a late call
// and a second observation of the cancelled one under its EVA number (a
// stop pair names it), a call past the hour and one already recorded; a
// second hub with a quiet hour, and a third whose register row has no
// IFOPT.
var mapDelaySeed = append(slices.Clone(liveCalls),
	`update public.db_stations set category = 1, geom = 'SRID=4326;POINT(11 49)' where ifopt = 'de:09999:1'`,
	`insert into public.delfi_siri_et_stop_pairs (eva, dhid, station_dhid, matches, first_seen_at, confirmed_at)
	 values ('8099999', 'de:09999:1:1', 'de:09999:1', 3, now(), now())`,
	`insert into public.delfi_siri_et_calls_latest (stop_ref, service_day, journey_ref, visit, source_feed, observed_at, line, aimed_dep, expected_dep, delay_s, recorded, cancelled, journey_cancelled)
	 select v.ref, current_date, v.journey, 1, 'delfi_siri_et_zz', now() - v.age, v.line, date_trunc('minute', now()) + v.at, date_trunc('minute', now()) + v.at + make_interval(secs => v.delay), v.delay, v.recorded, v.cancelled, false
	 from (values ('de:09999:1', 'mapd-late', 'S 1', interval '30 minutes', 600, false, false, interval '1 minute'),
	              ('8099999', 'mapd-eva', 'RE 4', interval '40 minutes', 400, false, false, interval '1 minute'),
	              ('de:09999:1', 'mapd-later', 'S 1', interval '90 minutes', 900, false, false, interval '1 minute'),
	              ('de:09999:1', 'mapd-recorded', 'S 1', interval '35 minutes', 900, true, false, interval '1 minute')) v(ref, journey, line, at, delay, recorded, cancelled, age)`,
	// The cancelled call's second observation, under its EVA number, is the
	// same departure: its aimed time is the planted call's own, never
	// computed again from now(), as each seed statement is a transaction of
	// its own and a minute may turn between them (the departure would then
	// count twice: 2026-12-21 15:19 UTC).
	`insert into public.delfi_siri_et_calls_latest (stop_ref, service_day, journey_ref, visit, source_feed, observed_at, line, aimed_dep, expected_dep, delay_s, recorded, cancelled, journey_cancelled)
	 select '8099999', current_date, x.journey_ref, 1, 'delfi_siri_et_zz', now(), 'RE 9', x.aimed_dep, x.aimed_dep, 0, false, true, false
	 from public.delfi_siri_et_calls_latest x where x.stop_ref = 'de:09999:1' and x.cancelled`,
	`insert into public.db_stations (station_no, name, category, source_id, geom, ifopt, closed_at, content_hash, first_seen_at, last_seen_at, updated_at)
	 values ('990201', 'Mapd Quiet Hbf', 2, 'db_stada', 'SRID=4326;POINT(10 50)', 'de:09998:1', null, 'h', now(), now(), now()),
	        ('990202', 'Mapd Nameless', 3, 'db_stada', 'SRID=4326;POINT(10 51)', null, null, 'h', now(), now(), now())`,
	`insert into public.station_slugs (slug, station_no, name, assigned_at) values ('mapd-quiet', '990201', 'x', now()), ('mapd-nameless', '990202', 'x', now())`,
)

// The rail delay layer's stations are the platform's map stations, in its
// order, and each one's counts of its next hour are what the platform's
// statement counts on the same rows, whatever the chunk: the stations and
// the counts read by the platform's own statements beside the API's.
func TestTheRailDelaysAreThePlatformsCounts(t *testing.T) {
	railDelaysAreThePlatformsCounts(t, mapDelaySeed)
}

// The same counts when the minute turned between the planted calls and the
// rest of the seed: the planted calls read a minute earlier, as when their
// statement ran at hh:mm:59 and the next at hh:mm+1:00. The cancelled call's
// two observations stay one departure.
func TestTheRailDelaysCountOnceAcrossAMinuteTurningInTheSeed(t *testing.T) {
	seed := append(slices.Clone(liveCalls),
		`update public.delfi_siri_et_calls_latest set aimed_dep = aimed_dep - interval '1 minute', expected_dep = expected_dep - interval '1 minute'`)
	railDelaysAreThePlatformsCounts(t, append(seed, mapDelaySeed[len(liveCalls):]...))
}

func railDelaysAreThePlatformsCounts(t *testing.T, seed []string) {
	t.Helper()
	st, cp := private(t, seed...)
	var fams, live []string
	terms, rerr := st.Register(bounded(t))
	if rerr != nil {
		t.Fatal(rerr)
	}
	for _, x := range terms {
		fams = append(fams, x.Family)
	}
	ownerOf(t, cp, `select coalesce(array_agg(k.feed_key order by k.feed_key), '{}') from feed_checks k
	  where k.feed_key like 'delfi_siri_et%' and k.checked_at is not null
	    and (k.paused or k.checked_at >= now() - 3 * make_interval(secs => coalesce(nullif(k.cadence_s, 0), 600)))`, &live)
	if !slices.Contains(fams, "delfi_siri_et_zz") || !slices.Contains(fams, transit.MapDelayFamily) || !slices.Contains(live, "delfi_siri_et_zz") {
		t.Fatalf("families %v, live sources %v", fams, live)
	}
	ctx := access.WithAudience(bounded(t), access.AudienceOwn)
	o, err := pgx.Connect(ctx, cp.OwnerURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = o.Close(context.WithoutCancel(ctx)) }()
	type station struct {
		slug, name string
		ifopt      *string
	}
	rows, _ := o.Query(ctx, platformMapStations, transit.MapStationCategoryMax)
	stations, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (station, error) {
		var s station
		return s, r.Scan(&s.slug, &s.name, &s.ifopt)
	})
	if err != nil {
		t.Fatal(err)
	}
	var dhids []string
	for _, s := range stations {
		if s.ifopt != nil {
			dhids = append(dhids, *s.ifopt)
		}
	}
	slices.Sort(dhids)
	dhids = slices.Compact(dhids)
	rows, _ = o.Query(ctx, platformMapDelays, "now", dhids, live)
	counts := map[string]transit.MapDelayCounts{}
	var id string
	var c transit.MapDelayCounts
	if _, err := pgx.ForEachRow(rows, []any{&id, &c.Departures, &c.Cancelled, &c.Late}, func() error { counts[id] = c; return nil }); err != nil {
		t.Fatal(err)
	}
	// The planted hub: five departures of its hour (the cancelled one
	// counted once over its two refs, the later and the recorded call
	// left out), one cancelled, two late.
	if got := counts["de:09999:1"]; got != (transit.MapDelayCounts{Departures: 5, Cancelled: 1, Late: 2}) {
		t.Fatalf("the platform counts %+v (%v)", got, counts)
	}
	want := make([]transit.MapDelayStation, len(stations))
	for i, s := range stations {
		want[i] = transit.MapDelayStation{Slug: s.slug, Name: s.name}
		if s.ifopt != nil {
			if c, ok := counts[*s.ifopt]; ok {
				want[i].Counts, want[i].Families = c, []string{"delfi_siri_et_zz"}
			}
		}
	}
	for _, chunk := range []int{1, 2, 500} {
		board, err := st.MapRailDelays(ctx, fams, chunk)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.EqualFunc(board.Stations, want, func(a, b transit.MapDelayStation) bool {
			return a.Slug == b.Slug && a.Name == b.Name && a.Counts == b.Counts && slices.Equal(a.Families, b.Families)
		}) {
			t.Errorf("chunk %d: %+v\nthe platform's %+v", chunk, board.Stations, want)
		}
	}
	i := slices.IndexFunc(want, func(s transit.MapDelayStation) bool { return s.Name == "Testbahnhof Live" })
	if i < 0 || !slices.ContainsFunc(want, func(s transit.MapDelayStation) bool { return s.Slug == "mapd-quiet" }) ||
		!slices.ContainsFunc(want, func(s transit.MapDelayStation) bool { return s.Slug == "mapd-nameless" }) {
		t.Fatalf("the planted stations are not drawn: %+v", want)
	}
	// Without the realtime family nothing is counted; without the register
	// no station is read.
	board, err := st.MapRailDelays(ctx, slices.DeleteFunc(slices.Clone(fams), func(f string) bool { return f == "delfi_siri_et_zz" }), 500)
	if err != nil || len(board.Stations) != len(want) || board.Stations[i].Counts != (transit.MapDelayCounts{}) || board.Stations[i].Families != nil {
		t.Errorf("without the realtime family: %+v %v", board.Stations, err)
	}
	if board, err = st.MapRailDelays(ctx, []string{"delfi_siri_et_zz"}, 500); err != nil || len(board.Stations) != 0 {
		t.Errorf("without the register: %+v %v", board.Stations, err)
	}
}

func TestTheRailDelaysFailOnEachStatement(t *testing.T) {
	_, pdb := private(t, mapDelaySeed...)
	fst, f := faultyOn(t, pdb.ReaderURL)
	failEach(t, fst, f, "MapRailDelays", func(ctx context.Context, s *store.Store) error {
		_, err := s.MapRailDelays(ctx, []string{transit.MapDelayFamily, "delfi_siri_et_zz"}, 500)
		return err
	})
}
