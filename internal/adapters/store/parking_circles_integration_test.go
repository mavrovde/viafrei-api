//go:build integration

package store_test

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// circlesFrom are the families and places the circles' cases read.
const circlesFrom = `with fam as (select array_agg(distinct f) f from (select source_feed f from public.parking_facilities union select source_feed from public.parking_facilities_bysa
       union select source_feed from public.parking_facilities_odbl union select source_feed from public.parking_facilities_sid) x),
occ as (select array_agg(distinct f) f from (select source_feed f from public.parking_occupancy union select source_feed from public.parking_occupancy_odbl
       union select source_feed from public.parking_occupancy_sid) x),
pt as (select st_y(st_pointonsurface(geom::geometry)) lat, st_x(st_pointonsurface(geom::geometry)) lon from public.parking_facilities where geom is not null
       union all values (52.52::float8, 13.405::float8), (47.0, 6.0))
`

func init() {
	namedCases["api_parking_circles"] = casesOf(circlesFrom + `, t as (select now() t union select max(observed_at) - interval '1 second' from public.parking_occupancy union select min(observed_at) from public.parking_occupancy)
select pt.lat, pt.lon, v.fs, v.occ, a.r, a.k, a.l, t.t, v.w, '{}'::text[], '{}'::bigint[], '{}'::bigint[]
from pt, t, fam, occ,
  lateral (values (fam.f, occ.f, '{}'::text[]), (fam.f, occ.f, occ.f), ('{}'::text[], '{}'::text[], '{}'::text[])) v(fs, occ, w),
  lateral (values ('{5000,15000,15000}'::float8[], '{"",truck,""}'::text[], '{41,7,7}'::int[]), ('{50000,50000}', '{car_park,truck}', '{2,21}'), ('{50000}', '{""}', '{1}')) a(r, k, l)`)
	namedCases["api_parking_near_families"] = casesOf(circlesFrom + `
select pt.lat, pt.lon, v.fs, a.r, a.k, a.l
from pt, fam, lateral (values (fam.f), ('{}'::text[])) v(fs),
  (values (5000::float8, ''::text, 200::bigint), (50000, 'truck', 200), (50000, '', 2)) a(r, k, l)`)
}

// The lists of several circles around one position are each the list its
// circle alone answers: sites, the cut, the reports and the next one.
func TestTheParkingCirclesAreEachTheirOwnList(t *testing.T) {
	req.Covers(t, "FR-PLACE-009")
	// Beside the seed's site 1 a truck site 1 km off, a rest area 3 km off
	// and a car park 20 km off, the first two with a report before now and
	// one after it.
	site := func(id int, kind string, dLat float64) string {
		return fmt.Sprintf(`select %d, p.source_feed, 'circle-%d', '%s', 'Circle %d', st_translate(p.geom::geometry, 0, %g), p.attribution_id, now(), now()
	 from public.parking_facilities p where p.id = 1`, id, id, kind, id, dLat)
	}
	st, db := private(t,
		`insert into public.parking_facilities (id, source_feed, external_id, kind, name, geom, attribution_id, first_seen_at, updated_at)
	 overriding system value `+strings.Join([]string{site(970001, "truck", 0.009), site(970002, "rest_area", 0.027), site(970003, "car_park", 0.18)}, "\n union all "),
		`insert into public.parking_occupancy (facility_id, source_feed, observed_at, raw, spaces_free, spaces_total)
	 select f.id, o.source_feed, o.observed_at + v.d, '{}', v.n, 40
	 from (select source_feed, min(observed_at) observed_at from public.parking_occupancy where facility_id = 1 group by 1 order by 2 limit 1) o,
	   (values (970001), (970002)) f(id), (values (interval '-1 minute', 7), (interval '1 minute', 9)) v(d, n)`)
	listed := families(t, st, "parking")
	var (
		at  geo.Point
		now time.Time
	)
	conn, err := db.Owner(bounded(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.Background()) }()
	if err := conn.QueryRow(bounded(t), `select st_y(f.geom::geometry), st_x(f.geom::geometry), min(o.observed_at)
from public.parking_facilities f join public.parking_occupancy o on o.facility_id = f.id where f.id = 1 group by f.id`).Scan(&at.Lat, &at.Lon, &now); err != nil {
		t.Fatal(err)
	}
	qs := []parking.Query{{At: at, RadiusM: everywhere, Limit: 40}, {At: at, RadiusM: 5000, Limit: 6, Kind: "truck"},
		{At: at, RadiusM: 1, Limit: 1}, {At: at, RadiusM: 5000, Limit: 1, Kind: "rest_area"}}
	got, err := st.ParkingCircles(bounded(t), qs, listed, listed, now)
	if err != nil || len(got) != len(qs) {
		t.Fatalf("%+v, %v", got, err)
	}
	for i, want := range [][]string{{"p:1", "p:970001", "p:970002", "p:970003"}, {"p:970001"}, {"p:1"}, {"p:1"}} {
		ids := make([]string, len(got[i].Sites))
		for j, s := range got[i].Sites {
			ids[j] = s.ID
		}
		if !slices.Equal(ids, want) || got[i].More != (i == 3) || got[i].Next == nil {
			t.Fatalf("circle %d lists %v (more %t, next %v), want %v", i, ids, got[i].More, got[i].Next, want)
		}
	}
	if o := got[1].Sites[0].Occupancy; o == nil || o.Free == nil || *o.Free != 7 {
		t.Errorf("the truck site's report %+v, want the one before the instant", o)
	}
	for i, q := range qs {
		sites, more, next, err := st.ParkingNear(bounded(t), q, listed, listed, now)
		if want := (parking.Near{Sites: sites, More: more, Next: next}); err != nil || !reflect.DeepEqual(got[i], want) {
			t.Errorf("circle %d: %+v, alone %+v, %v", i, got[i], want, err)
		}
		var fams []string
		for _, s := range sites {
			fams = append(fams, s.Family)
		}
		read, err := st.ParkingFamilies(bounded(t), q, listed)
		if err != nil || len(read) != len(fams) || (len(fams) > 0 && !reflect.DeepEqual(read, fams)) {
			t.Errorf("circle %d: families %v, want %v, %v", i, read, fams, err)
		}
	}
}

// A read of lists that are no circles around one position is refused, one of
// none is empty, and a fault of storage is the caller's.
func TestTheParkingCirclesRefuseWhatTheyCannotRead(t *testing.T) {
	st := seeded(t)
	at := geo.Point{Lat: 52, Lon: 13}
	for name, qs := range map[string][]parking.Query{
		"two positions": {{At: at, Limit: 1}, {At: geo.Point{Lat: 53, Lon: 13}, Limit: 1}},
		"a road":        {{Road: "A1", Limit: 1}},
		"a filter":      {{At: at, Limit: 1, FreeMin: 1}},
	} {
		if got, err := st.ParkingCircles(bounded(t), qs, nil, nil, time.Now()); err == nil || got != nil {
			t.Errorf("%s: %v, %v", name, got, err)
		}
	}
	if got, err := st.ParkingCircles(bounded(t), nil, nil, nil, time.Now()); err != nil || got != nil {
		t.Errorf("none: %v, %v", got, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := st.ParkingCircles(ctx, []parking.Query{{At: at, Limit: 1}}, nil, nil, time.Now()); err == nil {
		t.Error("ParkingCircles on an ended context succeeded")
	}
	if _, err := st.ParkingFamilies(ctx, parking.Query{At: at, Limit: 1}, nil); err == nil {
		t.Error("ParkingFamilies on an ended context succeeded")
	}
}

// The places of the sites of some sources are those of every site a list of the
// whole country gives of them, read once for the questions of every place, and
// not known to a store that holds nothing.
func TestThePlacesOfSitesAreThoseAListGives(t *testing.T) {
	req.Covers(t, "FR-PARK-003", "NFR-PERF-001")
	site := func(id int, dLat float64, closed string) string {
		return fmt.Sprintf(`select %d, p.source_feed, 'point-%d', 'truck', 'Point %d', st_translate(p.geom::geometry, 0, %g), p.attribution_id, now(), now(), %s
	 from public.parking_facilities p where p.id = 1`, id, id, id, dLat, closed)
	}
	st, db := private(t, `insert into public.parking_facilities (id, source_feed, external_id, kind, name, geom, attribution_id, first_seen_at, updated_at, closed_at)
	 overriding system value `+strings.Join([]string{site(970001, 0.009, "null::timestamptz"), site(970002, 0.18, "null"), site(970003, 0.3, "now()")}, "\n union all "))
	held := storeWith(t, db.ReaderURL).WithKeeper(time.Minute, 5*time.Minute, time.Hour, 8*time.Second, 2).
		WithPlaceReads(100, 1<<20, time.Hour).WithKeptRoom(1000, 16<<20, 50)
	vs, err := held.FreshnessVersions(bounded(t))
	if err != nil {
		t.Fatal(err)
	}
	conn, err := db.Owner(bounded(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.Background()) }()
	var from geo.Point
	if err := conn.QueryRow(bounded(t), `select st_y(geom::geometry), st_x(geom::geometry) from public.parking_facilities where id = 1`).Scan(&from.Lat, &from.Lon); err != nil {
		t.Fatal(err)
	}
	listed := families(t, st, "parking")
	sites, more, _, err := st.ParkingNear(bounded(t), parking.Query{At: from, RadiusM: everywhere, Limit: 1000}, listed, nil, time.Now())
	if err != nil || more || len(sites) < 3 {
		t.Fatalf("%d sites, more %t, %v", len(sites), more, err)
	}
	count := newStatementCounter(t, lapped(t), db, "api_parking_site_points")
	before := count.read()
	for range 2 {
		at, known, err := held.ParkingSitePoints(provenance.WithVersions(bounded(t), vs), listed)
		if err != nil || !known || len(at) < len(sites) {
			t.Fatalf("%d places of %d sites, known %t, %v", len(at), len(sites), known, err)
		}
		for _, s := range sites {
			if !slices.Contains(at, s.Location) {
				t.Errorf("no place of %s at %v", s.ID, s.Location)
			}
		}
	}
	if n := since(before, count.read())["api_parking_site_points"].calls; n != 1 {
		t.Errorf("read %d times, want once", n)
	}
	if at, known, err := held.ParkingSitePoints(bounded(t), []string{"nobody"}); err != nil || !known || len(at) != 0 {
		t.Errorf("of no source %v, known %t, %v", at, known, err)
	}
	if at, known, err := st.ParkingSitePoints(bounded(t), listed); err != nil || known || at != nil {
		t.Errorf("without held reads %v, known %t, %v", at, known, err)
	}
	fst, f := faultyOn(t, db.ReaderURL)
	fst.WithKeeper(time.Minute, 5*time.Minute, time.Hour, 8*time.Second, 2).WithPlaceReads(100, 1<<20, time.Hour)
	failEach(t, fst, f, "ParkingSitePoints", func(ctx context.Context, s *store.Store) error {
		_, known, err := s.ParkingSitePoints(ctx, listed)
		if err != nil && known {
			t.Error("known though the read failed")
		}
		return err
	})
}
