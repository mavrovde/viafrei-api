//go:build integration

package store_test

import (
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/parking"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// TestARoadsParkingScopeCountsWhatTheListKeeps: the scope of a road's
// parking list (#319) is the list over every page, for the same filters:
// its sites, those without a report of free spaces, and those of a family
// not gated; a report read from a family left out of the occupancy
// families is no report, so the count reveals nothing it holds back.
//
// The copy of the database with the reports planted is setup, made before the
// case, so the case's own time is that of its reads (TST-012).
func TestARoadsParkingScopeCountsWhatTheListKeeps(t *testing.T) {
	// Half the sites filed under a road report free spaces, a quarter a
	// state with no count, so the without-occupancy count has both.
	st, cp := private(t,
		`insert into public.parking_occupancy (facility_id, source_feed, observed_at, spaces_free, spaces_total, status, raw)
		 select id, source_feed, now() - interval '5 minutes', case when id % 4 = 0 then null else 7 end, 20, 'free', '{}'
		 from public.parking_facilities where road is not null and id % 2 = 0`)
	listed := families(t, st, "parking")
	var roads []string
	var withReport int
	owner(t, `select coalesce(array_agg(distinct road order by road), '{}') from public.parking_facilities where road is not null`, &roads)
	if len(roads) == 0 {
		t.Fatal("the fixture files no parking site under a road")
	}
	// A family whose reports the request may not see (its terms not
	// accepted): a site whose newest report is its counts as without one,
	// and a free-space filter keeps none of them.
	var withheld []string
	ownerOf(t, cp, `select coalesce(array_agg(distinct source_feed), '{}') from public.parking_occupancy where observed_at > now() - interval '1 hour'`, &withheld)
	t.Run("the scope is the list over every page, for every road and filter", func(t *testing.T) {
		req.Covers(t, "FR-PARK-002", "SEC-030")
		now := time.Now()
		withheldSeen := 0
		for _, road := range append(roads, "A0") {
			for _, q := range []parking.Query{
				{Road: road, Limit: 1},
				{Road: road, Limit: 1, Kind: "truck"},
				{Road: road, Limit: 1, FreeMin: 1},
			} {
				for _, occ := range [][]string{listed, nil} {
					for _, gated := range [][]string{{}, listed[:1]} {
						for _, w := range [][]string{nil, withheld} {
							q := q
							q.Withheld = w
							got, err := st.ParkingRoadScope(bounded(t), q, listed, occ, gated, now)
							if err != nil {
								t.Fatalf("%s %+v: %v", road, q, err)
							}
							all := q
							all.Limit = 10000
							sites, more, _, err := st.ParkingNear(bounded(t), all, listed, occ, now)
							if err != nil || more {
								t.Fatalf("%s: the whole list: %v, more %v", road, err, more)
							}
							want := parking.Scope{Sites: len(sites)}
							for _, s := range sites {
								if s.Occupancy != nil && slices.Contains(w, s.Occupancy.Family) {
									if q.FreeMin > 0 {
										t.Errorf("%s %+v: a free-space filter kept a withheld report: %+v", road, q, s)
									}
									withheldSeen++
									want.WithoutOccupancy++
								} else if s.Occupancy == nil || s.Occupancy.Free == nil {
									want.WithoutOccupancy++
								} else {
									withReport++
								}
								if !slices.Contains(gated, s.Family) {
									want.Ungated++
								}
							}
							if got != want {
								t.Errorf("%s %+v, occupancy %v, gated %v: scope %+v, the list over every page %+v", road, q, occ, gated, got, want)
							}
						}
					}
				}
			}
		}
		if withheldSeen == 0 {
			t.Error("no listed site carried a withheld report: the withheld count proves nothing")
		}
		if withReport == 0 {
			t.Error("no listed site carried a report of free spaces: the without-occupancy count proves nothing")
		}
	})
}
