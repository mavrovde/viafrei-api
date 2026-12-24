//go:build integration

package store_test

import (
	"context"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
)

// tripUpdatesOwnTheirLicence makes the private database's register as the
// platform's: the Trip Updates source owns the register row of its licence
// ('delfi_rt_tu'), so the register publishes it as 'tripupdates' alone.
var tripUpdatesOwnTheirLicence = []string{
	`delete from public.feed_catalog where feed_key = 'delfi_rt_tu'`,
	`update public.feed_catalog set licence_id = 'delfi_rt_tu' where feed_key = 'tripupdates'`,
	`insert into public.source_register (source_id, attribution_text, source_url, licence_label, share_alike, share_alike_database,
	                                    use_classes, consumer_answers_only, no_redistribution, register_version)
	 values ('delfi_rt_tu', 'DELFI', 'https://example.org/delfi_rt_tu', 'CC BY-SA 4.0', true, false,
	         array['consumer', 'non_commercial', 'commercial'], false, false, current_date)
	 on conflict (source_id) do nothing`,
}

// As on the platform, the Trip Updates source owns the register row of its
// licence, so the register publishes their figures under the source's key, not
// the licence's id: a board reads a call's Trip Updates figure under that
// family, and every family a call carries is one the read was given (the
// licence gate's post-check refused every such board, 500, when the figure
// was stamped with the licence's id).
func TestABoardCarriesOnlyTheFamiliesItWasGiven(t *testing.T) {
	const station = "1:de:09999:77"
	st, cp := private(t, append([]string{
		`insert into vf_seed.departure (stop_place_id, stop_point_id, journey_id, call_order, line_name, transport_mode, planned_departure_at,
		   boarding, realtime_source, cancelled, delay_s, source_ref)
		 select '1:de:09999:77', '1:de:09999:77:1', '1:tu-board:' || to_char(now() at time zone 'Europe/Berlin', 'YYYYMMDD'), 1, 'RB 7', 'rail',
		        date_trunc('minute', now()) + interval '20 minutes', true, 'delfi_rt_tu', false, 300, 'delfi_static'`,
		// The trip calls at a stop after the station: the call departs.
		`insert into public.stops (gtfs_feed_key, id, name, geom, location_type)
		 values (1, 'next:de:09999:77:1', 'Weiter', vf_test.point(null), 0) on conflict do nothing`,
	}, tripUpdatesOwnTheirLicence...)...)
	conn, err := cp.Owner(bounded(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(bounded(t)) }()
	var at time.Time
	if err := conn.QueryRow(bounded(t), `select planned_departure_at from vf_seed.departure
		where stop_place_id = $1 and boarding and realtime_source = 'delfi_rt_tu'`, station).Scan(&at); err != nil {
		t.Fatalf("no call with a Trip Updates figure was planted: %v", err)
	}
	reg, err := st.Register(bounded(t))
	if err != nil {
		t.Fatal(err)
	}
	var fams []string
	for _, r := range reg {
		fams = append(fams, r.Family)
	}
	if slices.Contains(fams, "delfi_rt_tu") || !slices.Contains(fams, "tripupdates") {
		t.Fatalf("the register publishes the Trip Updates under the source's key: %v", fams)
	}
	ds, err := st.Departures(bounded(t), transit.DepartureQuery{StationID: station, From: at, Window: time.Minute, Limit: 5}, fams)
	if err != nil || len(ds) == 0 {
		t.Fatalf("%s: %+v %v", station, ds, err)
	}
	tu := false
	for _, d := range ds {
		for _, f := range d.Families {
			if !slices.Contains(fams, f) {
				t.Errorf("%s: a call carries %q, a family the read was not given", d.JourneyID, f)
			}
			tu = tu || f == "tripupdates"
		}
	}
	if !tu {
		t.Errorf("%s: no call credits the Trip Updates: %+v", station, ds)
	}
	// A key not given the Trip Updates gets no call that carries them.
	ds, err = st.Departures(bounded(t), transit.DepartureQuery{StationID: station, From: at, Window: time.Minute, Limit: 5},
		slices.DeleteFunc(slices.Clone(fams), func(f string) bool { return f == "tripupdates" }))
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range ds {
		if slices.Contains(d.Families, "tripupdates") {
			t.Errorf("%s: a call carries the Trip Updates the read was not given", d.JourneyID)
		}
	}
}

// TestTheLampsReferenceMovesWithWhatAJunctionsStateIsDerivedFrom: a
// junction's state is the Land of the nearest municipality within 20 km,
// so a moved junction, a municipality of another Land and a municipality
// closed each move the lamp's reference, and nothing else moves with it.
func TestTheLampsReferenceMovesWithWhatAJunctionsStateIsDerivedFrom(t *testing.T) {
	const junction = `(select t.ctid from public.tmc_locations t where t.cid = 58 and t.tabcd = 1 and t.tcd = 1
		and t.road_number ~ '^A[1-9][0-9]{0,2}$' and t.geom is not null and t.name is not null order by t.lcd limit 1)`
	const city = `(select g.id from public.gazetteer_places g where g.closed_at is null and g.source_id = 'bkg_gvisys'
		and g.kind = 'city' and g.admin_code ~ '^[0-9]{8}$' and g.geom is not null order by g.id limit 1)`
	st, cp := private(t)
	// The fingerprint read on every versions read: the location code list
	// and the gazetteer are not probed, and reach it within
	// db.reference_versions_ttl (TestTheReferenceFingerprintsAreReadWhenTheirRowsMove).
	st.WithRegisterSnapshot(0, 0).WithReferenceVersions(0)
	conn, err := cp.Owner(bounded(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(bounded(t)) }()
	var n int
	if err := conn.QueryRow(bounded(t), `select (select count(*) from public.tmc_locations t where t.ctid = `+junction+`) +
		(select count(*) from public.gazetteer_places g where g.id = `+city+`)`).Scan(&n); err != nil || n != 2 {
		dbAsk(t, "the seed holds no motorway junction or no BKG municipality: no junction's state is derived")
	}
	read := func() provenance.Versions {
		t.Helper()
		vs, err := st.FreshnessVersions(bounded(t))
		if err != nil || vs.LampReference == "" {
			t.Fatalf("%+v %v", vs, err)
		}
		return vs
	}
	seen := map[string]bool{read().LampReference: true}
	for _, change := range []string{
		`update public.tmc_locations set geom = st_project(geom, 500, 0) where ctid = ` + junction,
		`update public.gazetteer_places set admin_code = case when left(admin_code, 2) = '09' then '08' else '09' end || substr(admin_code, 3) where id = ` + city,
		`update public.gazetteer_places set geom = st_project(geom, 500, 0) where id = ` + city,
		`update public.gazetteer_places set closed_at = now() where id = ` + city,
	} {
		before := read()
		if _, err := conn.Exec(bounded(t), change); err != nil {
			t.Fatalf("%s: %v", change, err)
		}
		moved := read()
		if seen[moved.LampReference] {
			t.Errorf("%s did not move the lamp's reference", change)
		}
		seen[moved.LampReference] = true
		if moved.Register != before.Register || moved.RulesReference != before.RulesReference || !maps.Equal(moved.Families, before.Families) {
			t.Errorf("%s moved more than the lamp's reference", change)
		}
	}
}

// areaTripDelays are a Trip Updates source's rows for Kreis 09162: two
// trips observed in the last half hour (one late) and four in the half hour
// before (one late in the Kreis; the fourth is late only in Kreis 09184, so
// the Land counts two late), the Kreis's city, with the source owning its
// licence's row.
func areaTripDelays() []string {
	return append([]string{
		// A Trip Updates call seeded as the board test's: the seed then
		// holds the Trip Updates source the register publishes.
		`insert into vf_seed.departure (stop_place_id, stop_point_id, journey_id, call_order, line_name, transport_mode, planned_departure_at,
		   boarding, realtime_source, cancelled, delay_s, source_ref)
		 select '1:de:09999:78', '1:de:09999:78:1', '1:tu-area:' || to_char(now() at time zone 'Europe/Berlin', 'YYYYMMDD'), 1, 'RB 7', 'rail',
		        date_trunc('minute', now()) + interval '20 minutes', true, 'delfi_rt_tu', false, 300, 'delfi_static'`,
		`insert into public.transit_delays (observed_at, feed_ts, trip_id, stop_id, stop_sequence, delay_s, schedule_relationship, source)
		 select now() - interval '2 minutes', now() - interval '2 minutes', v.trip, 'de:09162:1', 1, v.delay, 'SCHEDULED', 'delfi_rt_tu'
		 from (values ('tu-area-1', 900), ('tu-area-2', 60)) v(trip, delay)`,
		// The half hour before: three trips, one late, the trend's count.
		`insert into public.transit_delays (observed_at, feed_ts, trip_id, stop_id, stop_sequence, delay_s, schedule_relationship, source)
		 select now() - interval '45 minutes', now() - interval '45 minutes', v.trip, 'de:09162:1', 1, v.delay, 'SCHEDULED', 'delfi_rt_tu'
		 from (values ('tu-prev-1', 400), ('tu-prev-2', 0), ('tu-prev-3', 120)) v(trip, delay)`,
		// A trip of the half hour before that is late only in another Kreis
		// of the Land (09184): the Kreis counts it observed, not late; the
		// Land counts it late.
		`insert into public.transit_delays (observed_at, feed_ts, trip_id, stop_id, stop_sequence, delay_s, schedule_relationship, source)
		 select now() - interval '45 minutes', now() - interval '45 minutes', 'tu-prev-4', v.stop, v.seq, v.delay, 'SCHEDULED', 'delfi_rt_tu'
		 from (values ('de:09162:1', 1, 30), ('de:09184:2', 2, 600)) v(stop, seq, delay)`,
		// The Kreis's city: a Kreis's punctuality row is named by it.
		`insert into public.gazetteer_places (kind, name, name_norm, source_id, external_id, admin_code, geom)
		 values ('city', 'Testmünchen', 'testmuenchen', 'bkg_gvisys', 'a-09162000', '09162000', vf_test.point(null))`,
	}, tripUpdatesOwnTheirLicence...)
}

// TestAnAreasPunctualityWindowFaultFailsTheRead: on a copy whose Land has
// trips in both windows, the region watch reads its punctuality and the
// window before, and a fault at each of its statements fails the read. The
// shared database holds no such trips of its own, so the shared fault test
// never reaches the window before.
func TestAnAreasPunctualityWindowFaultFailsTheRead(t *testing.T) {
	st, cp := private(t, append(areaTripDelays(), plantPunctualitySnapshot())...)
	reg, err := st.Register(bounded(t))
	if err != nil {
		t.Fatal(err)
	}
	var fams []string
	for _, r := range reg {
		fams = append(fams, r.Family)
	}
	q := transit.DisruptionQuery{Area: "09", Limit: 5, Now: time.Now()}
	if d, err := st.Disruptions(bounded(t), q, fams); err != nil || d.Punctuality == nil || d.Punctuality.Previous == nil {
		t.Fatalf("the Land's punctuality and its window before are read: %+v, %v", d.Punctuality, err)
	}
	// A Kreis reads its window before through its own twin (the Kreis
	// narrowing of the previous window): the trip late only in 09184 is
	// observed in 09162, not late.
	qk := transit.DisruptionQuery{Area: "09162", Limit: 5, Now: time.Now()}
	if d, err := st.Disruptions(bounded(t), qk, fams); err != nil || d.Punctuality == nil || d.Punctuality.Previous == nil ||
		d.Punctuality.Previous.TripsObserved != 4 || d.Punctuality.Previous.TripsLate != 1 {
		t.Fatalf("the Kreis's window before: %+v, %v; want 4 observed, 1 late", d.Punctuality, err)
	}
	fst, f := faultyOn(t, cp.ReaderURL)
	// The faults are a subtest of their own, held to TST-012's bound apart
	// from the copy's setup; the Kreis's read reaches both Kreis twins.
	t.Run("each statement", func(t *testing.T) {
		failEach(t, fst, f, "Disruptions", func(ctx context.Context, s *store.Store) error {
			_, err := s.Disruptions(ctx, q, fams)
			return err
		})
	})
	t.Run("each statement of a Kreis", func(t *testing.T) {
		failEach(t, fst, f, "Disruptions", func(ctx context.Context, s *store.Store) error {
			_, err := s.Disruptions(ctx, qk, fams)
			return err
		})
	})
}

// The trip delays of an area are read under the Trip Updates' family as the
// register publishes it, like a board's figures: a key given the published
// family is answered with them (they were stamped with the licence's id, a
// family no key holds where the source owns its licence's row, and never
// served). So is the area's punctuality (#222): stamped with the licence's
// id, no area was ever answered with it.
func TestAnAreasTripDelaysAreReadUnderThePublishedFamily(t *testing.T) {
	const area = "09162"
	st, _ := private(t, append(areaTripDelays(), plantPunctualitySnapshot())...)
	reg, err := st.Register(bounded(t))
	if err != nil {
		t.Fatal(err)
	}
	var fams []string
	for _, r := range reg {
		fams = append(fams, r.Family)
	}
	if slices.Contains(fams, "delfi_rt_tu") || !slices.Contains(fams, "tripupdates") {
		t.Fatalf("the register publishes the Trip Updates under the source's key: %v", fams)
	}
	d, err := st.Disruptions(bounded(t), transit.DisruptionQuery{Area: area, Limit: 5, Now: time.Now(), LateOverMin: 5}, fams)
	if err != nil {
		t.Fatal(err)
	}
	if d.Trips == nil || d.Trips.Observed != 2 || d.Trips.Late != 1 || d.Trips.Family != "tripupdates" {
		t.Errorf("trips %+v, want 2 observed, 1 late, of tripupdates", d.Trips)
	}
	// The punctuality of the area's Land: its row counts the planted trips
	// (and any another test planted in the Land within the half hour).
	d, err = st.Disruptions(bounded(t), transit.DisruptionQuery{Area: "09", Limit: 5, Now: time.Now()}, fams)
	if err != nil {
		t.Fatal(err)
	}
	if p := d.Punctuality; p == nil || p.AreaCode != "09" || p.TripsObserved < 2 || p.TripsLate < 1 || p.Family != "tripupdates" || !slices.Equal(d.PunctualityRead, []string{"tripupdates"}) {
		t.Errorf("punctuality %+v, read %v; want the Land's row, of tripupdates", p, d.PunctualityRead)
	}
	// The window before is counted alike, and only its own trips (#222).
	if p := d.Punctuality; p == nil || p.Previous == nil || p.Previous.TripsObserved != 4 || p.Previous.TripsLate != 2 {
		t.Errorf("previous window %+v; want 4 observed, 2 late", p)
	}
}

// As the platform's station search does (#526), a question naming a main
// station as "Hbf" finds the one the timetable writes "Hauptbahnhof", and
// the other way round, in the station and the place search alike.
func TestAMainStationIsFoundUnderEitherSpelling(t *testing.T) {
	st, _ := private(t,
		`insert into public.stops (gtfs_feed_key, id, name, geom, location_type)
		 values (1, 'de:09999:526', 'S+U Testhausen Hauptbahnhof', vf_test.point(null), 1) on conflict do nothing`)
	const fam = "delfi_static" // the source of the timetable the stop is planted in
	for _, asked := range []string{"Testhausen Hbf", "Hauptbahnhof Testhausen", "testhausen hauptbahnhof"} {
		ss, _, err := st.Stations(bounded(t), transit.Query{Text: asked, Limit: 5}, []string{fam})
		if err != nil || !slices.ContainsFunc(ss, func(s transit.Station) bool { return s.Name == "S+U Testhausen Hauptbahnhof" }) {
			t.Errorf("station search %q: %+v, %v", asked, ss, err)
		}
		ps, _, err := st.Places(bounded(t), places.Query{Text: asked, Limit: 5}, nil, []string{fam}, nil)
		if err != nil || !slices.ContainsFunc(ps, func(p places.Place) bool { return p.Name == "S+U Testhausen Hauptbahnhof" }) {
			t.Errorf("place search %q: %+v, %v", asked, ps, err)
		}
	}
}

// A platform DELFI files under a station's DHID, or under the DHID with a
// suffix, is that station in the place search, not a place of its own, as
// the station search collapses it (#192): one Marienplatz a town, not the
// station and two of its platforms 100 m apart.
func TestAPlaceSearchAnswersAStationOnceNotItsPlatforms(t *testing.T) {
	st, _ := private(t,
		`insert into public.stops (gtfs_feed_key, id, name, geom, location_type)
		 values (1, 'de:09998:192', 'Quendelplatz', vf_test.point(null), 1),
		        (1, 'de:09998:192:4:10', 'Quendelplatz', vf_test.point(null), 0),
		        (1, 'de:09998:192_G', 'Quendelplatz', vf_test.point(null), 0),
		        (1, 'de:09997:193', 'Quendelplatz', vf_test.point(null), 0) on conflict do nothing`)
	const fam = "delfi_static" // the source of the timetable the stops are planted in
	ps, more, err := st.Places(bounded(t), places.Query{Text: "Quendelplatz", Limit: 5}, nil, []string{fam}, nil)
	var ids []string
	for _, p := range ps {
		ids = append(ids, p.ID)
	}
	if err != nil || more || !slices.Equal(ids, []string{"1:de:09997:193", "1:de:09998:192"}) {
		t.Errorf("places: %v, more %v, %v", ids, more, err)
	}
}

// A station search by name answers the names that start with the text
// before those holding it as a part, and reads the part matches only while
// the starting ones leave the page short: on a short page the part matches
// follow the starting ones; with more starting names than the limit no
// part match is read, and the page says more answer.
func TestAStationSearchReadsPartMatchesOnlyForAShortPage(t *testing.T) {
	seeds := []string{}
	for i, name := range []string{"Zettelstadt Nord", "Zettelstadt Ost", "Zettelstadt Sued", "Zettelstadt West", "Alt-Zettelstadt", "Bad Zettelstadt"} {
		seeds = append(seeds, `insert into public.stops (gtfs_feed_key, id, name, geom, location_type)
		 values (1, 'de:09999:6`+string(rune('0'+i))+`', '`+name+`', vf_test.point(null), 1) on conflict do nothing`)
	}
	st, _ := private(t, seeds...)
	const fam = "delfi_static" // the source of the timetable the stops are planted in
	names := func(ss []transit.Station) []string {
		out := []string{}
		for _, s := range ss {
			out = append(out, s.Name)
		}
		return out
	}
	// Four starting names and both part matches fit a page of eight: the
	// part matches come after the starting ones.
	ss, more, err := st.Stations(bounded(t), transit.Query{Text: "Zettelstadt", Limit: 8}, []string{fam})
	want := []string{"Zettelstadt Nord", "Zettelstadt Ost", "Zettelstadt Sued", "Zettelstadt West", "Alt-Zettelstadt", "Bad Zettelstadt"}
	if err != nil || more || !slices.Equal(names(ss), want) {
		t.Errorf("short page: %v more %v, %v; want %v", names(ss), more, err, want)
	}
	// Exactly limit+1 starting names: none of the part matches, and more.
	ss, more, err = st.Stations(bounded(t), transit.Query{Text: "Zettelstadt", Limit: 3}, []string{fam})
	if err != nil || !more || !slices.Equal(names(ss), want[:3]) {
		t.Errorf("full page: %v more %v, %v; want %v and more", names(ss), more, err, want[:3])
	}
}
