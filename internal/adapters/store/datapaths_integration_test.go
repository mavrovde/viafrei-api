//go:build integration

package store_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
	"github.com/mavrovde/viafrei-api/internal/domain/weather"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
	"github.com/mavrovde/viafrei-api/internal/testkit/pgtest"
)

// fixtureRow reads one row the fixtures hold into dest; false when they hold none.
func fixtureRow(t *testing.T, sql string, dest ...any) bool {
	t.Helper()
	ctx := bounded(t)
	conn, err := db.Owner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	err = conn.QueryRow(ctx, sql).Scan(dest...)
	if errors.Is(err, pgx.ErrNoRows) {
		return false
	}
	if err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return true
}

func every(t *testing.T) []string {
	t.Helper()
	reg, err := seeded(t).Register(bounded(t))
	if err != nil {
		t.Fatal(err)
	}
	out := make([]string, len(reg))
	for i, r := range reg {
		out[i] = r.Family
	}
	return out
}

// At an address the location names it, near enough that the position is
// not abroad.
func TestLocationAtAnAddress(t *testing.T) {
	var at geo.Point
	if !fixtureRow(t, `select st_y(a.location), st_x(a.location) from contract.address a
		where a.location is not null order by a.address_id limit 1`, &at.Lat, &at.Lon) {
		t.Fatal("the fixtures hold no address")
	}
	l, err := seeded(t).Location(bounded(t), places.LocationQuery{At: at}, every(t))
	if err != nil || l.Address == nil || *l.Address.DistanceM != 0 || l.MayLieAbroad {
		t.Fatalf("%+v %v", l, err)
	}
}

// Under a district with a region code, the Land is the one that code
// begins: a district planted on a municipality's point and key.
func TestLocationUnderADistrictReadsItsLand(t *testing.T) {
	st, cp := private(t, plantCopy("contract.place", "admin_code",
		`w.id::text in (select place_id from contract.place where place_kind = 'municipality' and region_code is not null)`,
		`jsonb_build_object('kind', 'district', 'external_id', w.external_id || '-district', 'closed_at', null)`))
	var at geo.Point
	ownerOf(t, cp, `select st_y(location), st_x(location) from contract.place
		where place_kind = 'district' and region_code is not null limit 1`, &at.Lat, &at.Lon)
	l, err := st.Location(bounded(t), places.LocationQuery{At: at}, every(t))
	if err != nil || l.District == nil || l.District.RegionCode == nil || l.State == nil {
		t.Fatalf("%+v %v", l, err)
	}
}

// ownerOf reads one row of the copy cp as its owner into dest.
func ownerOf(t *testing.T, cp *pgtest.DB, sql string, dest ...any) {
	t.Helper()
	conn, err := cp.Owner(bounded(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.Background()) }()
	if err := conn.QueryRow(bounded(t), sql).Scan(dest...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

// plantCopy copies the first row, by id, of the platform's table under
// the contract view that has column, among those where holds, as one more
// row with the jsonb overrides: the table is read off the view, as it is
// the platform's to name.
func plantCopy(view, column, where, overrides string) string {
	insert := "insert into %1$s overriding system value select (jsonb_populate_record(null::%1$s, to_jsonb(w)" +
		" || jsonb_build_object('id', (select max(id) from %1$s) + 1) || " + overrides + ")).* from %1$s w where " +
		where + " order by w.id limit 1"
	return `do $plant$ declare t text; begin
		select d.refobjid::regclass::text into strict t from pg_rewrite r
		  join pg_depend d on d.classid = 'pg_rewrite'::regclass and d.objid = r.oid
		    and d.refclassid = 'pg_class'::regclass and d.refobjid <> r.ev_class
		  join pg_attribute a on a.attrelid = d.refobjid and a.attname = '` + column + `'
		 where r.ev_class = '` + view + `'::regclass group by d.refobjid;
		execute format('` + strings.ReplaceAll(insert, "'", "''") + `', t);
	end $plant$`
}

// plantWarning copies the first placed warning as one more, version n,
// of level, in force since an hour.
func plantWarning(n, level int) string {
	return plantCopy("contract.weather_warning", "warncell_id", "w.area is not null", fmt.Sprintf(`jsonb_build_object(
		'version', w.version + 1000 + %d, 'level', %d, 'valid_from', now() - interval '1 hour', 'valid_to', null,
		'closed_at', null, 'closed_reason', null, 'deleted_at', null)`, n, level))
}

// At a point more warnings answer than the limit: the page says so. A
// level-0 advance notice is listed (the table holds no level outside 0 to
// 4; levelOf refuses one, TestLevelOf).
func TestWarningsAtMoreThanTheLimitAndABadLevel(t *testing.T) {
	var fams []string
	owner(t, `select array_agg(source_ref order by source_ref) from contract.source`, &fams)
	const where = `select st_y(st_pointonsurface(area)), st_x(st_pointonsurface(area)) from contract.weather_warning
		where area is not null and valid_to is null and valid_from > now() - interval '2 hours' limit 1`
	// Each case on a private copy of its own: a subtest each, as a copy is
	// most of a case's time.
	t.Run("more than the limit", func(t *testing.T) {
		st, cp := private(t, plantWarning(1, 2), plantWarning(2, 3))
		var at geo.Point
		ownerOf(t, cp, where, &at.Lat, &at.Lon)
		got, err := st.WarningsAt(bounded(t), weather.Query{LookAhead: lookAhead, At: at, MinLevel: 1, Limit: 1}, fams, time.Now())
		if err != nil || len(got.Warnings) != 1 || !got.HasMore {
			t.Fatalf("%+v %v", got, err)
		}
	})
	// A level-0 advance notice is listed at floor 0, as the platform lists
	// it, and lights no lamp.
	t.Run("a level-0 notice", func(t *testing.T) {
		st, cp := private(t, plantWarning(1, 0))
		var at geo.Point
		ownerOf(t, cp, where, &at.Lat, &at.Lon)
		if sc, err := st.WarningsAt(bounded(t), weather.Query{LookAhead: lookAhead, At: at, MinLevel: 0, Limit: 5}, fams, time.Now()); err != nil ||
			len(sc.Warnings) != 1 || sc.Warnings[0].Level != 0 || weather.LampOf(sc.Levels, false, false) != weather.LampGreen {
			t.Fatalf("a level-0 notice in force: %+v %v", sc, err)
		}
	})
}

// At a junction the junctions read lists it, at most the limit.
func TestJunctionsAtAJunction(t *testing.T) {
	var at geo.Point
	if !fixtureRow(t, `select st_y(location), st_x(location) from contract.junction
		where name is not null and location is not null order by junction_id limit 1`, &at.Lat, &at.Lon) {
		dbAsk(t, "contract.junction holds no named junction: no junction is near anything")
	}
	js, err := seeded(t).Junctions(bounded(t), places.NearbyQuery{At: at, RadiusM: 1000, Limit: 1}, every(t))
	if err != nil || len(js.Rows) != 1 {
		t.Fatalf("%+v %v", js, err)
	}
}

// A station's board lists a call it departs in the window; an unknown
// station is not found.
func TestDeparturesAndAnUnknownStation(t *testing.T) {
	st, fams := seeded(t), every(t)
	if _, err := st.Station(bounded(t), "no-such-station", fams); !errors.Is(err, transit.ErrNotFound) {
		t.Fatalf("an unknown station: %v", err)
	}
	station, at := boardingCall(t, "")
	ds, err := st.Departures(bounded(t), transit.DepartureQuery{StationID: station, From: at, Window: time.Minute, Limit: 5}, fams)
	if err != nil || len(ds) == 0 {
		t.Fatalf("%+v %v", ds, err)
	}
	// The station's family is the station, then its stop points; a call's
	// stop point is one of them.
	var points []string
	owner(t, fmt.Sprintf(`select coalesce(array_agg(stop_point_id order by stop_point_id), '{}') from contract.stop_point where stop_place_id = %s`, quoted([]string{station})), &points)
	sp, err := st.Station(bounded(t), station, fams)
	if err != nil || !slices.Equal(sp.StopIDs, transit.FamilyOf(station, points)) || !slices.Contains(sp.StopIDs, ds[0].StopPointID) {
		t.Errorf("%s: the family %v of %v (call at %s): %v", station, sp.StopIDs, points, ds[0].StopPointID, err)
	}
	// Each delay is its seconds in the platform's minutes.
	for _, d := range ds {
		var s *int
		owner(t, fmt.Sprintf(`select d.delay_s from contract.departure d where d.journey_id = %s and d.stop_point_id = %s and d.call_order = %d`, quoted([]string{d.JourneyID}), quoted([]string{d.StopPointID}), d.CallOrder), &s)
		if w := transit.DelayMinOf(s); (w == nil) != (d.DelayMin == nil) || w != nil && *w != *d.DelayMin {
			t.Errorf("%s: %v min from %v s", d.JourneyID, d.DelayMin, s)
		}
	}
	// The stops around it list it with the departures its board lists, read
	// in one statement (the stop families are derived after a timetable's
	// load); far from any stop, none.
	pst, _ := private(t, `refresh materialized view public.transit_stop_modes`) //nolint:misspell // the SQL keyword
	bs, err := pst.StopBoards(bounded(t), transit.StopBoardsQuery{At: sp.Location, RadiusM: 5000, Limit: 20, PerStop: 15, From: at, Window: time.Minute}, fams)
	want := transit.Board(ds, transit.DepartureQuery{From: at, Window: time.Minute, Limit: 15})
	i := slices.IndexFunc(bs, func(b transit.StopBoard) bool { return b.Stop.Root == station })
	if err != nil || i < 0 || len(bs[i].Board.Rows) == 0 || len(bs[i].Board.Rows) > len(want.Rows) || bs[i].Board.Rows[0].JourneyID != want.Rows[0].JourneyID {
		t.Errorf("%s around: %+v (its board %+v): %v", station, bs, want.Rows, err)
	}
	// Its lines and stop ids are the stop index's, each line of its board
	// with the mode of a departure of it.
	if i >= 0 {
		b := bs[i]
		if len(b.Stop.StopIDs) == 0 || len(b.Lines) == 0 || len(b.Lines) != len(b.Stop.Lines) {
			t.Errorf("%s lines %+v ids %v", station, b.Lines, b.Stop.StopIDs)
		}
		for _, d := range b.Board.Rows {
			if j := slices.IndexFunc(b.Lines, func(l transit.StopLine) bool { return d.Line != nil && l.Line == *d.Line }); d.Line != nil && d.Mode != transit.Other && (j < 0 || b.Lines[j].Mode == "") {
				t.Errorf("%s line %v not listed with a mode: %+v", station, *d.Line, b.Lines)
			}
		}
	}
	if bs, err := pst.StopBoards(bounded(t), transit.StopBoardsQuery{At: geo.Point{Lat: 54.9, Lon: 5}, RadiusM: 5000, Limit: 8, PerStop: 4, From: at, Window: time.Hour}, fams); err != nil || len(bs) != 0 {
		t.Errorf("none: %+v %v", bs, err)
	}
}

// A hydrogen read for a lorry or a car asks for that vehicle's refill codes.
func TestHydrogenForALorry(t *testing.T) {
	ctx := store.WithTest(context.Background(), t)
	for _, v := range []string{"truck", "car"} {
		if _, err := seeded(t).HydrogenNear(ctx, energy.HydrogenQuery{At: geo.Point{Lat: 51, Lon: 10}, RadiusM: 50000, Vehicle: v, Limit: 5}, every(t)); err != nil {
			t.Fatal(v, err)
		}
	}
}

// private is a store on a copy of the package's database of its own, which
// the test may add rows to (as owner) without another test seeing them.
func private(t *testing.T, rows ...string) (*store.Store, *pgtest.DB) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), pgtest.SetupBound)
	defer cancel()
	seed, err := seedRows()
	if err != nil {
		t.Fatal(err)
	}
	cp, err := pgtest.Seeded(ctx, seed)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cp.Stop)
	conn, err := cp.Owner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	for _, r := range rows {
		if _, err := conn.Exec(ctx, r); err != nil {
			t.Fatalf("%s: %v", r, err)
		}
	}
	// The families' holdings counted over the planted rows, as a loader
	// counts them after it writes (viafrei-database 0363).
	if len(rows) > 0 {
		if _, err := conn.Exec(ctx, `select control.family_holdings_refresh(null)`); err != nil {
			t.Fatal(err)
		}
	}
	cfg, err := config.Load(config.Options{Environ: []string{"VFAPI_DB_URL=" + cp.ReaderURL, gatherNone}, RequireSecrets: true})
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	return st, cp
}

// A Land's coverage names its own families, those current only, and the
// families it carries.
func TestStateCoverageReadsEveryRole(t *testing.T) {
	st, _ := private(t, `insert into vf_seed.message_coverage (state_code, source_ref, coverage_role, current_only)
		select '09', s.source_ref, case when s.n = 1 then 'own' else 'carried' end, s.n = 1
		from (select source_ref, row_number() over (order by source_ref) n from contract.source
		      where source_ref not in (select source_ref from contract.message_coverage where state_code = '09')) s
		where s.n <= 2`)
	var fams []string
	owner(t, `select array_agg(source_ref order by source_ref) from contract.source`, &fams)
	p, err := st.SituationsNear(bounded(t), roads.AreaQuery{State: "09", Limit: 5}, roads.Families{Roads: fams}, time.Now())
	if err != nil || len(p.Coverage["09"].CurrentOnly) == 0 || len(p.Coverage["09"].Carried) == 0 {
		t.Fatalf("%+v %v", p.Coverage, err)
	}
}

// An alert placed on a station's stops counts against that station.
func TestAffectedStationsCountAnAlertOnTheirStops(t *testing.T) {
	st, cp := private(t, `insert into vf_seed.service_alert (alert_id, header, source_ref, recorded_at, changed_at, active_periods, placed_by, stop_ids)
		select a.alert_id || '-stop', a.header, a.source_ref, now(), now(), '[]', 'stop',
		       array[(select stop_place_id from contract.stop_place where withdrawn_at is null order by stop_place_id limit 1)]
		from contract.service_alert a order by a.alert_id limit 1`)
	var fams []string
	owner(t, `select array_agg(distinct source_ref order by source_ref) from contract.source`, &fams)
	// The alert is live while its source was checked within three cadences.
	conn, err := cp.Owner(bounded(t))
	if err != nil {
		t.Fatal(err)
	}
	var at time.Time
	err = conn.QueryRow(bounded(t), `select checked_at from contract.service_alert where alert_id like '%-stop'`).Scan(&at)
	_ = conn.Close(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got, err := stationsOf(st.AffectedStations(access.WithAudience(bounded(t), access.AudienceOwn), fams, at, 500, ""))
	if err != nil {
		t.Fatal(err)
	}
	alerted := false
	for _, a := range got {
		alerted = alerted || a.Alerts > 0
	}
	if !alerted {
		t.Fatalf("no station counts the alert: %+v", got)
	}
}

// A rule topic whose title, or a rule whose review date, the platform's
// schema holds but a copy has lost, fails the read rather than answering a
// topic with a blank title or a rule reviewed on no date.
func TestTopicRefusesARuleWithNoReviewDateOrNoTitle(t *testing.T) {
	var code, topics, facts string
	owner(t, `select topic_code from contract.rule_statement order by topic_code limit 1`, &code)
	owner(t, baseOf("contract.rule_topic", "title_de"), &topics)
	owner(t, baseOf("contract.rule_statement", "reviewed_on"), &facts)
	for col, plant := range map[string]string{
		"title":    `alter table ` + topics + ` alter column title_de drop not null; update ` + topics + ` set title_de = null where topic_code = '` + code + `'`,
		"reviewed": `alter table ` + facts + ` alter column reviewed_on drop not null; update ` + facts + ` set reviewed_on = null where topic_code = '` + code + `'`,
	} {
		st, _ := private(t, plant)
		if _, err := st.Topic(bounded(t), code, "de"); err == nil {
			t.Errorf("a topic with no %s was read", col)
		}
	}
}

// baseOf is the query of the table under the contract view that holds
// column, found from the view's own dependencies, so a test plants a fault
// in the platform's schema without naming one of its tables.
func baseOf(view, column string) string {
	return `select format('%I.%I', n.nspname, c.relname) from pg_rewrite r
		join pg_depend d on d.objid = r.oid and d.classid = 'pg_rewrite'::regclass
		join pg_class c on c.oid = d.refobjid and c.relkind in ('r', 'p')
		join pg_namespace n on n.oid = c.relnamespace
		join pg_attribute a on a.attrelid = c.oid and a.attname = '` + column + `'
		where r.ev_class = '` + view + `'::regclass limit 1`
}

// A station page's record is DB's register row with its newest slug, named
// by register number, EVA number or stop place id; its alerts are the
// alerts in force naming its stops, or its lines in its Kreis.
func TestStationRecordAndAlerts(t *testing.T) {
	st, _ := private(t,
		`insert into public.db_stations (station_no, name, eva_no, eva_nos, ifopt, category, federal_state, municipality_code, street, zipcode, city,
		   geom, stepless_access, has_wifi, has_parking, content_hash, first_seen_at, last_seen_at, updated_at, service_phone, mobility_service, mobility_staff, db_information, local_service_staff)
		 values ('99001', 'Teststadt Hbf', '8099001', '{8099001,8099002}', 'de:99999:1', 2, 'Hamburg', '02000000', 'Am Bahnhof 1', '20099', 'Teststadt',
		   'SRID=4326;POINT(10 53.5)', 'yes', true, false, 'h', now(), now(), now(), '040/5550100', 'Nur nach Voranmeldung',
		   '{"hours": {"monday1": ["06:00", "22:00"]}, "staffOnSite": true}', '{"monday": ["07:00", "21:00"]}', '{"monday": ["08:00", "20:00"]}')`,
		`insert into public.station_slugs (slug, station_no, name, assigned_at) values ('teststadt-alt', '99001', 'x', now() - interval '1 day'), ('teststadt-hbf', '99001', 'x', now())`,
		`insert into public.delfi_service_alerts (source_id, source_feed, alert_id, header, line_names, stop_ids, kreise, dedupe_key, content_hash, active_periods, last_seen_at)
		 values ('delfi_rt_sa', 'delfi_rt_sa', 'a1', 'Bauarbeiten', '{RE1}', '{de:99999:1}', '{02000}', 'k1', 'h', '[]', now()),
		        ('delfi_siri_sx', 'delfi_siri_sx', 'b1', 'Twin', '{RE1}', '{}', '{02000}', 'k1', 'h', '[{"start":"2000-01-01T00:00:00Z"}]', now()),
		        ('delfi_siri_sx', 'delfi_siri_sx', 'b2', 'Stale', '{RE1}', '{de:99999:1}', '{02000}', 'k2', 'h', '[]', now() - interval '2 days'),
		        ('delfi_rt_sa', 'delfi_rt_sa', 'a2', 'Over', '{RE1}', '{de:99999:1}', '{02000}', 'k3', 'h', '[{"end":"2000-01-01T00:00:00Z"}]', now())`,
		// Alerts the platform's live alerts view drops, a closed one and a
		// confidential one, so a read that loses its filter lists them and
		// the alerts and the parity replay turn red.
		`insert into public.delfi_service_alerts (source_id, source_feed, alert_id, header, line_names, stop_ids, kreise, dedupe_key, content_hash, active_periods, last_seen_at, closed_at, confidentiality)
		 values ('delfi_rt_sa', 'delfi_rt_sa', 'c1', 'Closed', '{RE1}', '{de:99999:1}', '{02000}', 'k4', 'h', '[]', now(), now() - interval '1 hour', null),
		        ('delfi_rt_sa', 'delfi_rt_sa', 'c2', 'Restricted', '{RE1}', '{de:99999:1}', '{02000}', 'k5', 'h', '[]', now(), null, 'restricted')`)
	fams := append(every(t), "delfi_rt_sa", "delfi_siri_sx")
	for _, id := range []string{"99001", "8099002", "1:de:99999:1"} {
		r, err := st.StationRecord(bounded(t), id, fams)
		if err != nil || r.StationNo != "99001" || *r.Slug != "teststadt-hbf" || *r.Category != 2 || r.At == nil || !slices.Equal(r.Flags, []string{"wifi"}) || !slices.Equal(r.Lacks, []string{"parking"}) ||
			r.Family != "db_stada" || *r.Land != "Hamburg" {
			t.Fatalf("%s: %+v %v", id, r, err)
		}
		// each table of hours is its own service's
		var staff []string
		for _, v := range r.Service.Staff {
			staff = append(staff, v.Service+" "+v.Hours.Times[0].Start)
		}
		if want := []string{"information_desk 07:00", "local_service 08:00", "mobility_service 06:00"}; !slices.Equal(staff, want) ||
			*r.Service.Phone != "040/5550100" || *r.Service.Mobility != "Nur nach Voranmeldung" {
			t.Fatalf("%s: %q %+v", id, staff, r.Service)
		}
	}
	if _, err := st.StationRecord(bounded(t), "99001", []string{"x"}); !errors.Is(err, transit.ErrNotFound) {
		t.Errorf("another family: %v", err)
	}
	// An open station has no closing time.
	if _, at, err := st.ClosedStation(bounded(t), "99001", fams); err != nil || at != nil {
		t.Errorf("an open station closed at %v, %v", at, err)
	}
	// A page slug names its station, the one it had before a rename too; a
	// slug no station has had names none, of any case or shape.
	for slug, want := range map[string]string{"teststadt-hbf": "99001", "teststadt-alt": "99001", "teststadt": "", "Teststadt-hbf": "", "99001": ""} {
		no, err := st.StationOfSlug(bounded(t), slug)
		if (want == "" && !errors.Is(err, transit.ErrNotFound)) || (want != "" && err != nil) || no != want {
			t.Errorf("%q names %q, %v; want %q", slug, no, err, want)
		}
	}
	// A stop place's slug is its register station's current one, read
	// under the register's family alone; a stop place the register holds no
	// station of has none.
	slugs, err := st.StationSlugs(bounded(t), []transit.SlugAsk{{ID: "1:de:99999:1"}, {ID: "1:de:99999:2"}}, fams)
	if err != nil || len(slugs) != 1 || slugs[0] != (transit.StationSlug{ID: "1:de:99999:1", Slug: "teststadt-hbf", Family: "db_stada", Name: "Teststadt Hbf"}) {
		t.Errorf("slugs: %+v %v", slugs, err)
	}
	if slugs, err = st.StationSlugs(bounded(t), []transit.SlugAsk{{ID: "1:de:99999:1"}}, []string{"delfi_rt_sa"}); err != nil || len(slugs) != 0 {
		t.Errorf("another family's slugs: %+v %v", slugs, err)
	}
	// Today's second rule: a stop the register holds no station of takes
	// the slug of the nearest open register station within 400 m whose name
	// names the same station; a near stop of another name, a stop of the
	// name beyond 400 m and a stop with no position take none.
	at := func(lat float64) *geo.Point { return &geo.Point{Lat: lat, Lon: 10} }
	asks := []transit.SlugAsk{
		{ID: "1:de:99999:7", Name: "Teststadt Hauptbahnhof", At: at(53.5009)}, // ~100 m
		{ID: "1:de:99999:8", Name: "Teststadt Bremer Platz", At: at(53.5009)}, // ~100 m, another name
		{ID: "1:de:99999:9", Name: "Teststadt Hbf", At: at(53.505)},           // ~560 m
		{ID: "1:de:99999:10", Name: "Teststadt Hbf"},                          // no position
		{ID: "1:de:99999:1", Name: "Teststadt Bremer Platz", At: at(53.5009)}, // the first rule's
	}
	slugs, err = st.StationSlugs(bounded(t), asks, fams)
	want := []transit.StationSlug{{ID: "1:de:99999:1", Slug: "teststadt-hbf", Family: "db_stada", Name: "Teststadt Hbf"}, {ID: "1:de:99999:7", Slug: "teststadt-hbf", Family: "db_stada", Name: "Teststadt Hbf"}}
	slices.SortFunc(slugs, func(a, b transit.StationSlug) int { return strings.Compare(a.ID, b.ID) })
	if err != nil || !slices.Equal(slugs, want) {
		t.Errorf("near named: %+v %v", slugs, err)
	}
	if slugs, err = st.StationSlugs(bounded(t), asks[:1], []string{"delfi_rt_sa"}); err != nil || len(slugs) != 0 {
		t.Errorf("another family's near slugs: %+v %v", slugs, err)
	}
	told := []transit.KreisLine{{Kreis: "02000", Line: "RE1"}}
	rows, err := st.StationAlerts(bounded(t), transit.StationAlertsQuery{Now: time.Now(), IDs: []string{"de:99999:1"}, Lines: []string{"RE1"}, Kreis: []string{"02000"}, Limit: 12, Told: told}, fams)
	if err != nil || len(rows) != 2 || rows[0].ID != "delfi_rt_sa:a1" || rows[1].MessageKey != "delfi_rt_sa:a1" ||
		!slices.Equal(rows[0].CarriedBy, []string{"delfi_rt_sa", "delfi_siri_sx"}) || rows[0].Messages != 1 || rows[1].Messages != 1 {
		t.Errorf("%+v %v", rows, err)
	}
	// The limit keeps rows, not the count: two rows of one message read
	// one, counting the message.
	rows, err = st.StationAlerts(bounded(t), transit.StationAlertsQuery{Now: time.Now(), IDs: []string{"de:99999:1"}, Lines: []string{"RE1"}, Kreis: []string{"02000"}, Limit: 1, Told: told}, fams)
	if err != nil || len(rows) != 1 || rows[0].Messages != 1 || !slices.Equal(rows[0].Kreise, []string{"02000"}) {
		t.Errorf("limit 1: %+v %v", rows, err)
	}
	// Two stops whose line and Kreis cross: one has RE9 in 02000, the other
	// RE1 in 05315. The rows are read by the union (RE1 placed in 02000),
	// but no stop is told the message, so none is counted.
	cross := transit.StationAlertsQuery{Now: time.Now(), IDs: []string{"de:02000:7", "de:05315:1"}, Lines: []string{"RE1", "RE9"}, Kreis: []string{"02000", "05315"}, Limit: 12,
		Told: []transit.KreisLine{{Kreis: "02000", Line: "RE9"}, {Kreis: "05315", Line: "RE1"}}}
	if rows, err = st.StationAlerts(bounded(t), cross, fams); err != nil || len(rows) != 2 || rows[0].Messages != 0 || rows[1].Messages != 0 {
		t.Errorf("crossing: %+v %v", rows, err)
	}
	// Told by its line within its Kreis alone (no stop id named): counted.
	cross.Told = told
	if rows, err = st.StationAlerts(bounded(t), cross, fams); err != nil || len(rows) != 2 || rows[0].Messages != 1 {
		t.Errorf("by line: %+v %v", rows, err)
	}
}

// boardingCall is the fixture's first boarding call with a later stop (of
// the route types where adds a predicate on d.route_type): its station and
// planned time.
func boardingCall(t *testing.T, where string) (station string, at time.Time) {
	t.Helper()
	if !fixtureRow(t, `select d.stop_place_id, d.planned_departure_at from contract.departure d
		where d.boarding and exists (select 1 from contract.scheduled_call nx join contract.stop_point np on np.stop_point_id = nx.stop_point_id
		  where nx.journey_id = d.journey_id and nx.call_order > d.call_order and np.stop_place_id <> d.stop_place_id)
		`+where+`
		order by d.planned_departure_at, d.journey_id limit 1`, &station, &at) {
		dbAsk(t, "contract.departure holds no boarding call with a later stop: no board lists a call")
	}
	return station, at
}

// A station's arrivals board lists the calls arriving in the window of trips
// that called elsewhere before, each at its planned arrival and naming the
// trip's first stop; a trip that starts at the station is no arrival.
func TestArrivalsAreTheTripsArrivingFromElsewhere(t *testing.T) {
	st, fams := seeded(t), every(t)
	var (
		station string
		at      time.Time
	)
	if !fixtureRow(t, `select d.stop_place_id, d.planned_arrival_at from contract.departure d
		where d.planned_arrival_at is not null and exists (select 1 from contract.scheduled_call pv join contract.stop_point pp on pp.stop_point_id = pv.stop_point_id
		  where pv.journey_id = d.journey_id and pv.call_order < d.call_order and pp.stop_place_id <> d.stop_place_id)
		order by d.planned_arrival_at, d.journey_id limit 1`, &station, &at) {
		dbAsk(t, "contract.departure holds no arriving call with an earlier stop: no arrivals board lists a call")
	}
	q := transit.DepartureQuery{StationID: station, From: at, Window: time.Minute, Limit: 5, Arrivals: true}
	as, err := st.Departures(bounded(t), q, fams)
	if err != nil || len(as) == 0 {
		t.Fatalf("%s at %s: %+v %v", station, at, as, err)
	}
	for _, a := range as {
		var (
			arrival time.Time
			first   *string
			order   int
		)
		owner(t, fmt.Sprintf(`select d.planned_arrival_at,
		    (select nullif(btrim(p.name), '') from contract.scheduled_call c join contract.stop_point p on p.stop_point_id = c.stop_point_id
		      where c.journey_id = d.journey_id order by c.call_order limit 1),
		    (select min(c.call_order) from contract.scheduled_call c where c.journey_id = d.journey_id)
		  from contract.departure d where d.journey_id = %s and d.stop_point_id = %s and d.call_order = %d`,
			quoted([]string{a.JourneyID}), quoted([]string{a.StopPointID}), a.CallOrder), &arrival, &first, &order)
		if !a.PlannedAt.Equal(arrival) || a.PlannedAt.Before(at) || !a.PlannedAt.Before(at.Add(time.Minute)) ||
			a.Origin == nil || first == nil || *a.Origin != *first || a.CallOrder == order {
			t.Errorf("%s/%d: arrives %s (planned %s), origin %v (first stop %v)", a.JourneyID, a.CallOrder, a.PlannedAt, arrival, deref(a.Origin), deref(first))
		}
	}
	// the departures board of the same window reads no origin
	ds, err := st.Departures(bounded(t), transit.DepartureQuery{StationID: station, From: at, Window: time.Minute, Limit: 5}, fams)
	for _, d := range ds {
		if d.Origin != nil {
			t.Errorf("departure %s names an origin: %v", d.JourneyID, err)
		}
	}
}

// TestArrivalsKeepOutWhatNoPassengerArrivesBy: the arrivals board's three
// rules, each planted on one arriving call the fixtures hold, one plant at
// a time in one copy, so each fails this test when its rule is removed: a
// call whose drop off is refused is no arrival; a trip that called nowhere
// else before (it starts here) is no arrival; an estimated-timetable
// figure, which states a call's departure, never makes an arrival live,
// though the departures board of the same call takes it.
//
// The boards are read for the call's station, as the API reads them: a
// platform's id is no station (the board answers it not found before it
// reads a call), so a board read for one is outside what the parity
// compares, and the frozen board, which reads a station's calls, has none.
func TestArrivalsKeepOutWhatNoPassengerArrivesBy(t *testing.T) {
	var (
		journey, point, place, line string
		order                       int
		arr, dep                    time.Time
	)
	if !fixtureRow(t, `select d.journey_id, d.stop_point_id, d.stop_place_id, d.call_order, d.line_name, d.planned_arrival_at, d.planned_departure_at
		from public.stop_times s, contract.departure d
		where d.stop_point_id like '1:%' and d.planned_arrival_at is not null and d.planned_departure_at is not null and d.line_name is not null
		  and s.gtfs_feed_key = 1 and d.journey_id like '1:' || s.trip_id || ':%' and s.stop_sequence = d.call_order and s.deleted_at is null
		  and exists (select 1 from contract.scheduled_call pv join contract.stop_point pp on pp.stop_point_id = pv.stop_point_id
		              where pv.journey_id = d.journey_id and pv.call_order < d.call_order and pp.stop_place_id <> d.stop_place_id)
		  and exists (select 1 from contract.scheduled_call nx join contract.stop_point np on np.stop_point_id = nx.stop_point_id
		              where nx.journey_id = d.journey_id and nx.call_order > d.call_order and np.stop_place_id <> d.stop_place_id)
		order by d.planned_arrival_at, d.journey_id limit 1`, &journey, &point, &place, &order, &line, &arr, &dep) {
		dbAsk(t, "the fixtures hold no call arriving from elsewhere and going on: no arrival to plant on")
	}
	trip := strings.TrimPrefix(journey[:strings.LastIndex(journey, ":")], "1:")
	stop := strings.TrimPrefix(point, "1:")
	call := fmt.Sprintf("gtfs_feed_key = 1 and trip_id = %s and stop_sequence", quoted([]string{trip}))
	fams := every(t)
	board := func(st *store.Store, arrivals bool, at time.Time) (transit.Departure, bool) {
		t.Helper()
		rows, err := st.Departures(bounded(t), transit.DepartureQuery{StationID: place, From: at, Window: time.Minute, Limit: 15, Arrivals: arrivals}, fams)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range rows {
			if r.JourneyID == journey && r.CallOrder == order {
				return r, true
			}
		}
		return transit.Departure{}, false
	}
	// One copy holds the three plants, one after the other: the figure
	// first, which keeps the call an arrival (so it is one before the other
	// plants); then the refused drop off, undone before the trip is made to
	// start here, so each of the two is alone when its board is read.
	figured, cp := private(t,
		`update control.feed_state set last_success_at = now() where ledger = 'feed' and key = 'delfi_sa_alpha'`,
		fmt.Sprintf(`insert into public.delfi_siri_et_calls_latest (stop_ref, service_day, journey_ref, visit, source_feed, observed_at, line, aimed_dep, delay_s, recorded, cancelled, journey_cancelled)
		 values (%s, %s, 'planted', 1, 'delfi_sa_alpha', now(), %s, '%s', 600, false, false, false)`,
			quoted([]string{stop}), quoted([]string{dep.Format(time.DateOnly)}), quoted([]string{line}), dep.Format(time.RFC3339)))
	if d, ok := board(figured, false, dep); !ok || !d.Live || d.DelayMin == nil || *d.DelayMin != 10 {
		t.Fatalf("the planted figure is not the departure's: %+v %v", d, ok)
	}
	if a, ok := board(figured, true, arr); !ok || a.Live || a.DelayMin != nil {
		t.Fatalf("%s/%d is no arrival at %s, or the estimated-timetable figure makes it live: %+v %v", journey, order, arr, a, ok)
	}
	ctx := bounded(t)
	conn, err := cp.Owner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	plant := func(sql string) {
		t.Helper()
		if _, err := conn.Exec(ctx, sql); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	plant(fmt.Sprintf(`create temporary table drop_off as select drop_off_type from public.stop_times where %s = %d`, call, order))
	plant(fmt.Sprintf(`update public.stop_times set drop_off_type = 1 where %s = %d`, call, order))
	if _, ok := board(figured, true, arr); ok {
		t.Error("a call whose drop off is refused is an arrival")
	}
	plant(fmt.Sprintf(`update public.stop_times set drop_off_type = (select drop_off_type from drop_off) where %s = %d`, call, order))
	if _, ok := board(figured, true, arr); !ok {
		t.Fatal("the restored call is no arrival")
	}
	plant(fmt.Sprintf(`update public.stop_times set deleted_at = now() where %s < %d`, call, order))
	if _, ok := board(figured, true, arr); ok {
		t.Error("a trip that starts at the station is an arrival")
	}
}

// TestStopBoardsMatchTheEstimatedTimetableByEveryRef: a stop board takes a
// call's estimated-timetable figure through each of the four refs its stop
// point is known by in that timetable (#338: the refs are read once per stop
// point, beside the stop): the stop point's own id, its parent's, an EVA
// number of the parent's station, and a bridged pair (an EVA number paired
// with the stop, taken only for a call bound where the trip is). One figure
// is planted at a time, each with its own delay, so a board that drops any
// ref kind, or every one, fails here. Read under the parity hook, the frozen
// board compares the same rows.
func TestStopBoardsMatchTheEstimatedTimetableByEveryRef(t *testing.T) {
	var (
		stop, line, parent, headsign, trip string
		order                              int
		dep, day                           time.Time
		at                                 geo.Point
	)
	if !fixtureRow(t, `select st.stop_id, st.stop_sequence, coalesce(nullif(btrim(r.short_name), ''), btrim(r.long_name)),
		       ((d.service_date + time '12:00') at time zone 'Europe/Berlin') - interval '12 hours' + st.departure,
		       sp.parent_id, btrim(t.headsign), st_y(sp.geom::geometry), st_x(sp.geom::geometry), t.id, d.service_date
		  from public.stop_times st
		  join public.stops sp on sp.gtfs_feed_key = st.gtfs_feed_key and sp.id = st.stop_id and sp.deleted_at is null and sp.parent_id is not null and sp.parent_id <> sp.id
		  join public.trips t on t.gtfs_feed_key = st.gtfs_feed_key and t.id = st.trip_id and t.deleted_at is null and nullif(btrim(t.headsign), '') is not null
		  join public.routes r on r.gtfs_feed_key = t.gtfs_feed_key and r.id = t.route_id and r.deleted_at is null and nullif(btrim(r.short_name), '') is not null
		  join public.gtfs_service_dates d on d.gtfs_feed_key = t.gtfs_feed_key and d.service_id = t.service_id
		 where st.gtfs_feed_key = 1 and st.departure is not null and st.deleted_at is null and coalesce(st.pickup_type, 0) <> 1
		   and exists (select 1 from public.stop_times nx join public.stops np on np.gtfs_feed_key = nx.gtfs_feed_key and np.id = nx.stop_id
		               where nx.gtfs_feed_key = st.gtfs_feed_key and nx.trip_id = st.trip_id and nx.stop_sequence > st.stop_sequence and nx.deleted_at is null
		                 and coalesce(np.parent_id, np.id) <> sp.parent_id)
		 order by 4, t.id limit 1`, &stop, &order, &line, &dep, &parent, &headsign, &at.Lat, &at.Lon, &trip, &day) {
		dbAsk(t, "the fixtures hold no boarding call at a stop point with a parent, on a trip with a headsign and a later stop: no figure to plant")
	}
	journey := "1:" + trip + ":" + day.Format("20060102")
	fams := every(t)
	st, cp := private(t,
		`refresh materialized view public.transit_stop_modes`, //nolint:misspell // the SQL keyword
		`update control.feed_state set last_success_at = now() where ledger = 'feed' and key = 'delfi_sa_alpha'`)
	ctx := bounded(t)
	conn, err := cp.Owner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	plant := func(sql string) {
		t.Helper()
		if _, err := conn.Exec(ctx, sql); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	call := func() (transit.Departure, bool) {
		t.Helper()
		bs, err := st.StopBoards(bounded(t), transit.StopBoardsQuery{At: at, RadiusM: 300, Limit: 4, PerStop: 15, From: dep, Window: time.Minute}, fams)
		if err != nil {
			t.Fatal(err)
		}
		for _, b := range bs {
			if j := slices.IndexFunc(b.Board.Rows, func(d transit.Departure) bool { return d.JourneyID == journey && d.CallOrder == order }); j >= 0 {
				return b.Board.Rows[j], true
			}
		}
		return transit.Departure{}, false
	}
	const eva, bridged = "9099001", "9099002"
	for _, k := range []struct {
		kind, ref, destination string
		minutes                int
		support, undo          string
	}{
		{kind: "own id", ref: stop, minutes: 17},
		{kind: "parent", ref: parent, minutes: 23},
		{kind: "station EVA", ref: eva, minutes: 29,
			support: fmt.Sprintf(`insert into public.db_stations (station_no, name, content_hash, first_seen_at, last_seen_at, updated_at, ifopt, source_id, eva_no, eva_nos)
			 values ('999099001', 'Planted', 'test', now(), now(), now(), %s, 'db_stada', '%s', '{%s}')`, quoted([]string{parent}), eva, eva),
			undo: `delete from public.db_stations where station_no = '999099001'`},
		{kind: "bridged pair", ref: bridged, destination: headsign, minutes: 31,
			support: fmt.Sprintf(`insert into public.delfi_siri_et_stop_pairs (dhid, station_dhid, eva, matches, first_seen_at, confirmed_at) values (%s, %s, '%s', 1, now(), now())`, quoted([]string{stop}), quoted([]string{parent}), bridged),
			undo:    fmt.Sprintf(`delete from public.delfi_siri_et_stop_pairs where eva = '%s'`, bridged)},
	} {
		if k.support != "" {
			plant(k.support)
		}
		plant(fmt.Sprintf(`insert into public.delfi_siri_et_calls_latest (stop_ref, service_day, journey_ref, visit, source_feed, observed_at, line, aimed_dep, delay_s, recorded, cancelled, journey_cancelled, destination)
			values (%s, %s, 'planted', 1, 'delfi_sa_alpha', now(), %s, '%s', %d, false, false, false, %s)`,
			quoted([]string{k.ref}), quoted([]string{dep.Format(time.DateOnly)}), quoted([]string{line}), dep.Format(time.RFC3339), k.minutes*60, nullable(k.destination)))
		if d, ok := call(); !ok || !d.Live || d.DelayMin == nil || *d.DelayMin != k.minutes {
			t.Errorf("%s: the figure planted at %s is not the call's: %+v %v", k.kind, k.ref, d, ok)
		}
		// A key that may not read the figure's source has no such call, asked
		// by the first calls or, naming every mode, by all of them.
		untold := slices.DeleteFunc(slices.Clone(fams), func(f string) bool { return f == "delfi_sa_alpha" })
		q := transit.StopBoardsQuery{At: at, RadiusM: 300, Limit: 4, PerStop: 15, From: dep, Window: time.Minute}
		first, err := st.StopBoards(bounded(t), q, untold)
		if err != nil {
			t.Fatal(err)
		}
		q.Modes = transit.Modes
		all, err := st.StopBoards(bounded(t), q, untold)
		if err != nil || store.JSONOf(first) != store.JSONOf(all) || strings.Contains(store.JSONOf(first), journey) {
			t.Errorf("%s: without the figure's source the boards are\n%s\nwant\n%s (%v)", k.kind, store.JSONOf(first), store.JSONOf(all), err)
		}
		plant(`delete from public.delfi_siri_et_calls_latest where journey_ref = 'planted'`)
		if k.undo != "" {
			plant(k.undo)
		}
	}
}

// nullable is s quoted, or null when it is empty.
func nullable(s string) string {
	if s == "" {
		return "null"
	}
	return quoted([]string{s})
}

// The first departures of the stops around a point (api_stop_boards_next)
// make the boards every departure of the window makes: a question that names
// every mode reads those (api_stop_boards_calls), and so does one whose
// sources may not all be told.
func TestTheFirstDeparturesAreTheWholeBoards(t *testing.T) {
	st, cp := private(t, `refresh materialized view public.transit_stop_modes`) //nolint:misspell // the SQL keyword
	ctx := bounded(t)
	conn, err := cp.Owner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	var from time.Time
	var at geo.Point
	// The stop with the most calls in an hour of the timetable.
	if err := conn.QueryRow(ctx, `select date_trunc('hour', ((d.service_date + time '12:00') at time zone 'Europe/Berlin') - interval '12 hours' + st.departure) h,
		       min(st_y(sp.geom::geometry)), min(st_x(sp.geom::geometry))
		  from public.stop_times st
		  join public.stops sp on sp.gtfs_feed_key = st.gtfs_feed_key and sp.id = st.stop_id and sp.deleted_at is null and sp.geom is not null
		  join public.trips t on t.gtfs_feed_key = st.gtfs_feed_key and t.id = st.trip_id and t.deleted_at is null
		  join public.gtfs_service_dates d on d.gtfs_feed_key = t.gtfs_feed_key and d.service_id = t.service_id
		 where st.departure is not null and st.deleted_at is null and coalesce(st.pickup_type, 0) <> 1
		 group by 1, st.gtfs_feed_key, st.stop_id order by count(*) desc, 1, 2 limit 1`).Scan(&from, &at.Lat, &at.Lon); err != nil {
		t.Fatal(err)
	}
	fams := every(t)
	some := slices.DeleteFunc(slices.Clone(fams), func(f string) bool { return f != transit.TimetableFamily && f != "db_stada" })
	departures := 0
	for name, families := range map[string][]string{"every source": fams, "the timetable alone": some} {
		t.Run(name, func(t *testing.T) {
			for _, perStop := range []int{1, 4, 15} {
				q := transit.StopBoardsQuery{At: at, RadiusM: 5000, Limit: 20, PerStop: perStop, From: from, Window: 6 * time.Hour}
				got, err := st.StopBoards(bounded(t), q, families)
				if err != nil {
					t.Fatal(err)
				}
				q.Modes = transit.Modes
				want, err := st.StopBoards(bounded(t), q, families)
				if err != nil || len(got) != len(want) || len(got) == 0 {
					t.Fatalf("%s: %d boards, want %d (%v)", name, len(got), len(want), err)
				}
				for i := range want {
					departures += len(want[i].Board.Rows)
					if store.JSONOf(got[i].Board.Rows) != store.JSONOf(want[i].Board.Rows) || store.JSONOf(got[i].Lines) != store.JSONOf(want[i].Lines) {
						t.Errorf("%s, %d a stop, %s:\n%s\n%s\nwant\n%s\n%s", name, perStop, want[i].Stop.Name, store.JSONOf(got[i].Board.Rows), store.JSONOf(got[i].Lines),
							store.JSONOf(want[i].Board.Rows), store.JSONOf(want[i].Lines))
					}
				}
			}
		})
	}
	if departures < 15 {
		t.Errorf("only %d departures compared", departures)
	}
	// Which statement read them: the one of the first departures, unless the
	// question or the key's sources rule it out.
	for _, c := range []struct {
		q    transit.StopBoardsQuery
		want string
	}{
		{transit.StopBoardsQuery{}, "api_stop_boards_next"},
		{transit.StopBoardsQuery{Modes: transit.Modes}, "api_stop_boards_calls"},
		{transit.StopBoardsQuery{NoTripUpdates: true}, "api_stop_boards_calls"},
	} {
		c.q.At, c.q.RadiusM, c.q.Limit, c.q.PerStop, c.q.From, c.q.Window = at, 5000, 20, 4, from, 6*time.Hour
		t.Run(fmt.Sprintf("the statement of modes %v, no Trip Updates %v", len(c.q.Modes) > 0, c.q.NoTripUpdates), func(t *testing.T) {
			var ran sync.Map
			stop := store.TellRuns(func(name string) { ran.Store(name, true) })
			_, err := st.StopBoards(bounded(t), c.q, fams)
			stop()
			for _, name := range []string{"api_stop_boards_next", "api_stop_boards_calls"} {
				if _, did := ran.Load(name); err != nil || did != (name == c.want) {
					t.Errorf("modes %v, no Trip Updates %v: %s ran %v, want %s alone (%v)", c.q.Modes, c.q.NoTripUpdates, name, did, c.want, err)
				}
			}
		})
	}
}
