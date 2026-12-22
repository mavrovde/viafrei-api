//go:build integration

package store_test

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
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
select pt.lat, pt.lon, v.fs, v.occ, a.r, a.k, a.l, t.t, v.w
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
	st := seeded(t)
	listed := families(t, st, "parking")
	var (
		at  geo.Point
		now time.Time
	)
	owner(t, `select st_y(f.geom::geometry), st_x(f.geom::geometry), min(o.observed_at)
from public.parking_facilities f join public.parking_occupancy o on o.facility_id = f.id
where f.geom is not null and f.closed_at is null and f.deleted_at is null group by f.id having count(*) >= 2 order by f.id limit 1`, &at.Lat, &at.Lon, &now)
	qs := []parking.Query{{At: at, RadiusM: everywhere, Limit: 40}, {At: at, RadiusM: everywhere, Limit: 6, Kind: "truck"},
		{At: at, RadiusM: 1, Limit: 1}, {At: at, RadiusM: everywhere, Limit: 1, Kind: "rest_area"}}
	got, err := st.ParkingCircles(bounded(t), qs, listed, listed, now)
	if err != nil || len(got) != len(qs) || len(got[0].Sites) < 2 || !got[3].More || got[0].Next == nil {
		t.Fatalf("%+v, %v", got, err)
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
