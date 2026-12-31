//go:build integration

package store_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// cityAt is a point in the North Sea no fixture row is near; 0.001 degrees
// of latitude are 111 m.
var cityAt = geo.Point{Lat: 54.5, Lon: 4.5}

// cityTrafficSeed: of the source that lists only what is not flowing, measured
// five minutes ago, segments a (heavy, 111 m off), b (congested, 222 m),
// c (listed without a level), d (in an older listing, so flowing or not
// measured now), e (heavy, 5 km off); of the source that lists every
// segment, measured two days ago, f. And the counting sites: a cross-section
// of the whole and two directions with fresh counts, the southern one's
// heavy count of an older interval; one of a single site whose count is an
// hour old; one with monthly profiles of two months; a closed one.
var cityTrafficSeed = []string{
	// a count's feed is a registered one (viafrei-database 0459)
	`insert into public.feed_catalog (feed_key, provider, display_name, licence_id)
	 select f, 'test', f, f from unnest(array['hh_verkehrszaehlung', 'berlin_verkehrsdetektion']) f on conflict (feed_key) do nothing`,
	`insert into public.city_traffic_segments (id, segment_key, road_class, geom, first_seen_at, last_seen_at, source_feed, source_publisher)
	 select v.id, v.k, v.class, st_setsrid(st_makeline(st_makepoint(4.49, 54.5 + v.d), st_makepoint(4.51, 54.5 + v.d)), 4326)::geography, now() - interval '9 days', now(), v.feed, 'p'
	   from (values (9001, 'a', 'Hauptverkehrsstraße', 0.001, 'hh_verkehrslage'), (9002, 'b', null, 0.002, 'hh_verkehrslage'), (9003, 'c', null, 0.003, 'hh_verkehrslage'),
	                (9004, 'd', null, 0.0005, 'hh_verkehrslage'), (9005, 'e', null, 0.045, 'hh_verkehrslage'), (9006, 'f', null, 0.001, 'bonn_verkehrslage')) v(id, k, class, d, feed)`,
	`insert into public.city_traffic_pulls (feed_key, observed_at, measured_at, segments, listing)
	 values ('hh_verkehrslage', date_trunc('minute', now()), date_trunc('minute', now()) - interval '5 minutes', 5, 'not_free'),
	        ('bonn_verkehrslage', date_trunc('minute', now()), now() - interval '2 days', 1, 'all')
	 on conflict (feed_key) do update set observed_at = excluded.observed_at, measured_at = excluded.measured_at, segments = excluded.segments, listing = excluded.listing`,
	`insert into public.city_traffic_state (segment_id, status, level, speed_kmh, status_since, last_seen_at, source_feed, source_publisher, extras)
	 select v.id, v.status, v.level, v.speed, now() - interval '20 minutes', date_trunc('minute', now()) - v.age, v.feed, 'p', case v.id when 9002 then '{"street": "Aachener Straße"}'::jsonb end
	   from (values (9001, 'dicht', 'heavy', null::int, interval '0', 'hh_verkehrslage'), (9002, 'zäh', 'congested', 12, interval '0', 'hh_verkehrslage'),
	                (9003, 'keine Angabe', null, null, interval '0', 'hh_verkehrslage'), (9004, 'dicht', 'heavy', null, interval '5 minutes', 'hh_verkehrslage'),
	                (9005, 'dicht', 'heavy', null, interval '0', 'hh_verkehrslage'), (9006, 'Stau', 'congested', null, interval '0', 'bonn_verkehrslage')) v(id, status, level, speed, age, feed)`,
	`insert into public.traffic_count_sites (id, source_feed, site_key, location_key, section_key, scope, name, direction, geom, vehicles_stream, extras, first_seen_at, last_seen_at, closed_at, source_publisher)
	 select v.id, v.feed, v.id::text, v.sec, v.sec, v.scope, 'Stelle ' || v.id, v.dir, st_setsrid(st_makepoint(4.5, 54.5 + v.d), 4326)::geography, 's' || v.id, v.extras::jsonb, now(), now(), v.closed, 'p'
	   from (values (9101, 'hh_verkehrszaehlstellen', 'x1', 'both', null, 0.0020, '{}', null::timestamptz), (9102, 'hh_verkehrszaehlstellen', 'x1', 'one', 'Nord nach Süd', 0.0019, '{}', null),
	                (9103, 'hh_verkehrszaehlstellen', 'x1', 'one', 'Süd nach Nord', 0.0120, '{}', null), (9104, 'hh_verkehrszaehlstellen', 'x2', 'both', null, 0.0010, '{}', null),
	                (9105, 'berlin_verkehrsdetektion', 'x3', 'one', 'West', 0.0050, '{"street": "Grunerstraße", "towards": "Leipziger Straße"}', null),
	                (9106, 'berlin_verkehrsdetektion', 'x4', 'one', 'West', 0.0001, '{}', now())) v(id, feed, sec, scope, dir, d, extras, closed)`,
	`insert into public.traffic_count_latest (site_id, measure, interval_start, interval_end, vehicles, result_time, observed_at, source_feed, source_publisher)
	 select v.id, v.m, i.s - v.age, i.s - v.age + interval '15 minutes', v.n, now(), now(), 'hh_verkehrszaehlung', 'p'
	   from (select date_bin('15 minutes', now(), '2000-01-01Z') - interval '15 minutes' as s) i
	  cross join (values (9101, 'vehicles', 64, interval '0'), (9101, 'heavy', 5, interval '0'), (9102, 'vehicles', 29, interval '0'), (9102, 'heavy', 3, interval '15 minutes'),
	                     (9103, 'vehicles', 35, interval '0'), (9104, 'vehicles', 9, interval '60 minutes')) v(id, m, n, age)`,
	`insert into public.traffic_count_profiles (site_id, month, day_kind, hour, vehicles, days, source_feed, source_publisher)
	 values (9105, '2025-06-01', 'workday', 7, 704, 17, 'berlin_verkehrsdetektion', 'p'), (9105, '2025-05-01', 'workday', 7, 1, 17, 'berlin_verkehrsdetektion', 'p'),
	        (9105, '2025-06-01', 'saturday', 7, 300, 4, 'berlin_verkehrsdetektion', 'p'), (9106, '2025-06-01', 'workday', 7, 5, 17, 'berlin_verkehrsdetektion', 'p')`,
	// The count of a day ago observed twice, the newer one a correction; one
	// of an hour's length at the same start, and a heavy one, are other
	// figures.
	`insert into public.traffic_count_ticks (observed_at, site_id, measure, interval_start, interval_end, vehicles, result_time, source_feed)
	 select now() - v.seen, v.id, v.m, i.s, i.s + v.len, v.n, now(), 'hh_verkehrszaehlung'
	   from (select date_bin('15 minutes', now(), '2000-01-01Z') - interval '1 day 15 minutes' as s) i
	  cross join (values (9101, 'vehicles', 90, interval '15 minutes', interval '2 minutes'), (9101, 'vehicles', 94, interval '15 minutes', interval '1 minute'),
	                     (9101, 'heavy', 7, interval '15 minutes', interval '1 minute'), (9102, 'vehicles', 46, interval '15 minutes', interval '1 minute'),
	                     (9103, 'vehicles', 400, interval '1 hour', interval '1 minute')) v(id, m, n, len, seen)`,
}

var cityTrafficFamilies = []string{"berlin_verkehrsdetektion", "bonn_verkehrslage", "hh_verkehrslage", "hh_verkehrszaehlstellen", "hh_verkehrszaehlung"}

func cityQuery(now time.Time) roads.CityTrafficQuery {
	return roads.CityTrafficQuery{At: cityAt, RadiusM: 2000, Limit: 5, Now: now, Set: roads.CityTrafficSettings{StateMaxAge: 30 * time.Minute, FutureSlack: 10 * time.Minute,
		CountRadiusM: 1000, Sections: 5, CountMaxAge: 45 * time.Minute, HistoryDays: 28, MinDays: 5, ProfileMonths: 24}}
}

func TestCityStatesAreTheNewestListingNearThePosition(t *testing.T) {
	req.Covers(t, "FR-ROAD-002")
	st, cp := private(t, cityTrafficSeed...)
	now := time.Now()
	q := cityQuery(now)
	got, err := st.CityStates(bounded(t), q, cityTrafficFamilies)
	if err != nil || len(got) != 1 {
		t.Fatalf("%+v %v", got, err)
	}
	s := got[0]
	// d stands in an older listing, e lies too far; the other source
	// measured two days ago.
	if s.Family != "hh_verkehrslage" || s.ListsAll || s.NotFlowing != 2 || now.Sub(s.MeasuredAt) < 5*time.Minute || now.Sub(s.MeasuredAt) > 7*time.Minute || s.MeasuredAt.Location() != time.UTC {
		t.Errorf("state %+v", s)
	}
	levels := map[string]string{}
	for _, l := range s.Levels {
		levels[l.Word] = l.Level
	}
	if len(s.Levels) != 3 || levels["dicht"] != roads.LevelHeavy || levels["zäh"] != roads.LevelCongested || levels["keine Angabe"] != roads.LevelUnknown {
		t.Errorf("levels %+v", s.Levels)
	}
	if len(s.Items) != 2 || s.Items[0].ID != 9001 || s.Items[0].SpeedKmh != nil || *s.Items[0].RoadClass != "Hauptverkehrsstraße" || s.Items[0].DistanceM < 100 || s.Items[0].DistanceM > 120 ||
		s.Items[0].Since == nil || s.Items[1].ID != 9002 || *s.Items[1].SpeedKmh != 12 || s.Items[1].At.Lat < 54.5019 || s.Items[1].At.Lat > 54.5021 {
		t.Errorf("segments %+v", s.Items)
	}
	// The street is the one the source names, and none where it names none.
	if s.Items[0].Street != nil || s.Items[1].Street == nil || *s.Items[1].Street != "Aachener Straße" {
		t.Errorf("streets %v %v", s.Items[0].Street, s.Items[1].Street)
	}
	// The limit bounds the segments, not the counts.
	q.Limit = 1
	if got, err = st.CityStates(bounded(t), q, cityTrafficFamilies); err != nil || len(got[0].Items) != 1 || got[0].NotFlowing != 2 {
		t.Errorf("limit %+v %v", got, err)
	}
	// Nothing listed within the radius is an answer: the source measures here.
	q.RadiusM = 60
	if got, err = st.CityStates(bounded(t), q, cityTrafficFamilies); err != nil || len(got) != 1 || len(got[0].Items) != 0 || len(got[0].Levels) != 0 || got[0].NotFlowing != 0 {
		t.Errorf("none listed %+v %v", got, err)
	}
	// Where nothing is measured, and later than the state's age, there is none.
	q.RadiusM = 30
	if got, err = st.CityStates(bounded(t), q, cityTrafficFamilies); err != nil || len(got) != 0 {
		t.Errorf("no segment %+v %v", got, err)
	}
	q = cityQuery(now.Add(40 * time.Minute))
	if got, err = st.CityStates(bounded(t), q, cityTrafficFamilies); err != nil || len(got) != 0 {
		t.Errorf("stale %+v %v", got, err)
	}
	// Both measured lately: one answer per source; a stamp too far ahead is
	// a misread clock.
	q = cityQuery(now)
	q.Set.StateMaxAge = 72 * time.Hour
	if got, err = st.CityStates(bounded(t), q, cityTrafficFamilies); err != nil || len(got) != 2 || got[0].Family != "bonn_verkehrslage" || !got[0].ListsAll || len(got[0].Items) != 1 || len(got[1].Items) != 2 {
		t.Errorf("both %+v %v", got, err)
	}
	if got, err = st.CityStates(bounded(t), cityQuery(now.Add(-time.Hour)), cityTrafficFamilies); err != nil || len(got) != 0 {
		t.Errorf("ahead %+v %v", got, err)
	}
	// Only a family the key may read.
	if got, err = st.CityStates(bounded(t), cityQuery(now), []string{"bonn_verkehrslage"}); err != nil || len(got) != 0 {
		t.Errorf("another family %+v %v", got, err)
	}
	fst, f := faultyOn(t, cp.ReaderURL)
	failEnds(t, fst, f, "CityStates", func(ctx context.Context, s *store.Store) error {
		_, err := s.CityStates(ctx, cityQuery(now), cityTrafficFamilies)
		return err
	})
}

func TestCityCountsAreTheNearestSectionsWithEveryDirection(t *testing.T) {
	req.Covers(t, "FR-ROAD-002")
	st, cp := private(t, cityTrafficSeed...)
	now := time.Now()
	q := cityQuery(now)
	got, err := st.CitySites(bounded(t), q, "workday", 7, cityTrafficFamilies)
	if err != nil {
		t.Fatal(err)
	}
	ids := func(r roads.CountsRead) []int64 {
		var out []int64
		for _, s := range r.Sites {
			out = append(out, s.ID)
		}
		return out
	}
	// x2's count is an hour old and it has no profile, x4 is closed; x1's
	// northern site lies past the radius and is read with its section.
	if !slices.Equal(ids(got), []int64{9101, 9102, 9103, 9105}) || got.Sections != 2 {
		t.Fatalf("sites %v of %d sections", ids(got), got.Sections)
	}
	whole, south, profiled := got.Sites[0], got.Sites[1], got.Sites[3]
	if !whole.Whole || whole.Section != "x1" || whole.Count == nil || whole.Count.Vehicles != 64 || *whole.Count.Heavy != 5 || whole.Count.Family != "hh_verkehrszaehlung" ||
		whole.Count.End.Sub(whole.Count.Start) != 15*time.Minute || whole.Count.Start.Location() != time.UTC || whole.ProfileMonth != nil || whole.Direction != nil {
		t.Errorf("whole %+v", whole)
	}
	// the heavy count of another interval is not this one's
	if south.Whole || *south.Direction != "Nord nach Süd" || south.Count.Vehicles != 29 || south.Count.Heavy != nil {
		t.Errorf("south %+v", south)
	}
	if profiled.Count != nil || profiled.ProfileMonth == nil || profiled.ProfileMonth.Format("2006-01") != "2025-06" || profiled.Profile == nil || *profiled.Profile != (roads.SiteProfile{Family: "berlin_verkehrsdetektion", Vehicles: 704, Days: 17}) ||
		*profiled.Street != "Grunerstraße" || *profiled.Towards != "Leipziger Straße" {
		t.Errorf("profiled %+v", profiled)
	}
	if got, err = st.CitySites(bounded(t), q, "saturday", 8, cityTrafficFamilies); err != nil || got.Sites[3].Profile != nil || got.Sites[3].ProfileMonth == nil {
		t.Errorf("no value for the hour %+v %v", got, err)
	}
	q.Set.Sections = 1
	if got, err = st.CitySites(bounded(t), q, "workday", 7, cityTrafficFamilies); err != nil || !slices.Equal(ids(got), []int64{9101, 9102, 9103}) || got.Sections != 2 {
		t.Errorf("one section %v %v", ids(got), err)
	}
	// without the counts' family no site of it is counted now
	if got, err = st.CitySites(bounded(t), cityQuery(now), "workday", 7, []string{"hh_verkehrszaehlstellen"}); err != nil || len(got.Sites) != 0 {
		t.Errorf("without the counts %v %v", ids(got), err)
	}
	fst, f := faultyOn(t, cp.ReaderURL)
	failEnds(t, fst, f, "CityCounts", func(ctx context.Context, s *store.Store) error {
		_, err := s.CitySites(ctx, cityQuery(now), "workday", 7, cityTrafficFamilies)
		return err
	})
}

func TestCityCountsPastAreTheNewestReadingOfTheSameInterval(t *testing.T) {
	req.Covers(t, "FR-ROAD-002")
	st, cp := private(t, cityTrafficSeed...)
	var start time.Time
	ownerOf(t, cp, `select min(interval_start) from public.traffic_count_ticks where site_id = 9101`, &start)
	sites, starts := []int64{9101, 9102, 9103}, []time.Time{start, start.AddDate(0, 0, -1)}
	got, err := st.CityCountsPast(bounded(t), sites, starts, 15*time.Minute, cityTrafficFamilies)
	if err != nil || len(got) != 2 || got[0] != (roads.CountPast{Family: "hh_verkehrszaehlung", Site: 9101, Start: start.UTC(), Vehicles: 94}) || got[1].Site != 9102 || got[1].Vehicles != 46 {
		t.Fatalf("%+v %v", got, err)
	}
	if got, err = st.CityCountsPast(bounded(t), sites, starts, time.Hour, cityTrafficFamilies); err != nil || len(got) != 1 || got[0].Vehicles != 400 {
		t.Errorf("an hour's %+v %v", got, err)
	}
	if got, err = st.CityCountsPast(bounded(t), sites, starts, 15*time.Minute, []string{"hh_verkehrszaehlstellen"}); err != nil || len(got) != 0 {
		t.Errorf("another family %+v %v", got, err)
	}
	fst, f := faultyOn(t, cp.ReaderURL)
	failEach(t, fst, f, "CityCounts, its three reads", func(ctx context.Context, s *store.Store) error {
		_, err := s.CityCounts(ctx, cityQuery(time.Now()), func(string, time.Time) string { return "workday" }, cityTrafficFamilies)
		return err
	})
	failEnds(t, fst, f, "CityCountsPast", func(ctx context.Context, s *store.Store) error {
		_, err := s.CityCountsPast(ctx, sites, starts, 15*time.Minute, cityTrafficFamilies)
		return err
	})
}

// TestOutsideTheCoveredAreasNothingIsRead: with the covered areas read, a
// position with a measured street or a counting site near it is answered as
// before, one without is answered as storage answers it, and a city planted
// afterwards is answered once the areas are read again.
func TestOutsideTheCoveredAreasNothingIsRead(t *testing.T) {
	req.Covers(t, "FR-ROAD-002")
	st, cp := private(t, cityTrafficSeed...)
	st.WithCoveredSnapshot(time.Minute, time.Hour)
	workday := func(string, time.Time) string { return "workday" }
	near, away := cityQuery(time.Now()), cityQuery(time.Now())
	away.At = geo.Point{Lat: 51, Lon: 4.5}
	ask := func(what string, states, sites int, awayStates int) {
		t.Helper()
		got, err := st.CityStates(bounded(t), near, cityTrafficFamilies)
		counts, err2 := st.CityCounts(bounded(t), near, workday, cityTrafficFamilies)
		if err != nil || err2 != nil || len(got) != states || len(counts.Sites) != sites || len(counts.Past) == 0 {
			t.Errorf("%s: %d states, %d sites, %d past, %v %v", what, len(got), len(counts.Sites), len(counts.Past), err, err2)
		}
		got, err = st.CityStates(bounded(t), away, cityTrafficFamilies)
		counts, err2 = st.CityCounts(bounded(t), away, workday, cityTrafficFamilies)
		if err != nil || err2 != nil || len(got) != awayStates || len(counts.Sites) != 0 || counts.Sections != 0 {
			t.Errorf("%s, away: %d states, %+v, %v %v", what, len(got), counts, err, err2)
		}
	}
	ask("before the areas are read", 1, 4, 0)
	if err := st.ReadCovered(bounded(t)); err != nil {
		t.Fatal(err)
	}
	ask("with the areas", 1, 4, 0)
	ownerExec(t, cp, `update public.city_traffic_segments set geom = st_setsrid(st_makeline(st_makepoint(4.49, 51), st_makepoint(4.51, 51)), 4326)::geography where id = 9005`)
	ask("a new city, the areas not read again", 1, 4, 0)
	if err := st.ReadCovered(bounded(t)); err != nil {
		t.Fatal(err)
	}
	ask("a new city", 1, 4, 1)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { st.KeepCovered(ctx); close(done) }()
	cancel()
	<-done
	fst, f := faultyOn(t, cp.ReaderURL)
	failEnds(t, fst, f, "ReadCovered", func(ctx context.Context, s *store.Store) error { return s.ReadCovered(ctx) })
	failEnds(t, fst, f, "CityCounts", func(ctx context.Context, s *store.Store) error {
		_, err := s.WithCoveredSnapshot(0, 0).CityCounts(ctx, near, workday, cityTrafficFamilies)
		return err
	})
}
