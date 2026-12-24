package features_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// offerFake holds sites of the gated family, which a free-space filter
// leaves out while their reports are withheld, as the store does.
type offerFake struct {
	*fake
	held []parking.Site
	err  error
	asks []parking.Query
}

func (f *offerFake) ParkingNear(_ context.Context, q parking.Query, _, _ []string, _ time.Time) ([]parking.Site, bool, *time.Time, error) {
	f.asks = append(f.asks, q)
	if q.FreeMin > 0 && len(q.Withheld) > 0 {
		return nil, false, nil, nil
	}
	return f.held, false, nil, f.err
}

// TestAFreeSpaceFilterStillOffersTheTerms (#562): the filter keeps no site
// whose report is withheld, so the offer is judged without it; where no such
// site is, none is offered.
func TestAFreeSpaceFilterStillOffersTheTerms(t *testing.T) {
	req.Covers(t, "FR-PARK-003", "SEC-030")
	k := ownKey("commercial", allScopes, everything...)
	ask := func(f *offerFake) (features.Answer[parking.Site], error) {
		f.fake = &fake{}
		s := features.New(features.Repositories{Register: f.fake, Charging: f.fake, Parking: f, Places: f.fake}, features.Settings{Language: "en", CoverageScan: 20}, func() time.Time { return now })
		return s.Parking(context.Background(), k, parking.Query{Road: "A7", FreeMin: 5})
	}
	gated := []parking.Site{{ID: "t", Family: "p2"}}
	f := &offerFake{held: gated}
	a, err := ask(f)
	if err != nil || len(a.Items) != 0 || len(a.Terms) != 1 || len(f.asks) < 2 || f.asks[1].FreeMin != 0 || f.asks[1].Limit != 20 || f.asks[1].Road != "A7" {
		t.Errorf("a site behind the terms: items %+v, terms %+v, asked %+v, %v", a.Items, a.Terms, f.asks, err)
	}
	if a, err = ask(&offerFake{}); err != nil || a.Terms != nil {
		t.Errorf("no such site: terms %+v, %v", a.Terms, err)
	}
	if _, err = ask(&offerFake{held: gated, err: errStore}); !errors.Is(err, errStore) {
		t.Errorf("the second read failed: %v", err)
	}
}

// limited is a store of sites that keeps the families asked, the free-space
// filter, which leaves out a site whose report is withheld, and the limit, as
// the real one does.
type limited struct {
	*fake
	held []parking.Site
}

func (f limited) ParkingNear(_ context.Context, q parking.Query, listed, _ []string, _ time.Time) ([]parking.Site, bool, *time.Time, error) {
	out := slices.DeleteFunc(slices.Clone(f.held), func(v parking.Site) bool {
		return !slices.Contains(listed, v.Family) || q.FreeMin > 0 && (v.Occupancy == nil || slices.Contains(q.Withheld, v.Occupancy.Family))
	})
	if len(out) > q.Limit {
		return out[:q.Limit], true, nil, nil
	}
	return out, false, nil, nil
}

func (f limited) ParkingCircles(ctx context.Context, qs []parking.Query, listed, reports []string, at time.Time) ([]parking.Near, error) {
	out := make([]parking.Near, len(qs))
	for i, q := range qs {
		out[i].Sites, out[i].More, _, _ = f.ParkingNear(ctx, q, listed, reports, at)
	}
	return out, nil
}

// TestAFilteredListedSiteOffersTheTermsOfItsReport (#562): the free-space
// filter leaves out an open family's site whose newest report is withheld, and
// no site is of the gated family itself: the terms of that report are offered.
func TestAFilteredListedSiteOffersTheTermsOfItsReport(t *testing.T) {
	req.Covers(t, "FR-PARK-003", "SEC-030")
	for report, want := range map[string]int{"p2": 1, "p1": 0} {
		f := &fake{}
		held := []parking.Site{{ID: "s", Family: "p1", Occupancy: &parking.Occupancy{Family: report}}}
		s := features.New(features.Repositories{Register: f, Parking: limited{f, held}, Places: f}, features.Settings{Language: "en", CoverageScan: 20}, func() time.Time { return now })
		a, err := s.Parking(context.Background(), ownKey("commercial", allScopes, everything...), parking.Query{Road: "A7", FreeMin: 5, Limit: 1})
		if err != nil || len(a.Items) != 1-want || len(a.Terms) != want {
			t.Errorf("a report of %s: items %+v, terms %+v, %v", report, a.Items, a.Terms, err)
		}
	}
}

// TestSitesBehindTermsTakeNoPlaceOfAList (#562): whatever the limit, sites
// whose terms are not accepted neither push an open one off the page nor
// make it say that there is more, along a road, in a circle and in a circle
// read with others; the terms are offered beside it.
func TestSitesBehindTermsTakeNoPlaceOfAList(t *testing.T) {
	req.Covers(t, "FR-PARK-003", "SEC-030")
	gated := []parking.Site{{ID: "g1", Family: "p2"}, {ID: "g2", Family: "p2"}, {ID: "g3", Family: "p2"}}
	open := parking.Site{ID: "open", Family: "p1"}
	k := ownKey("commercial", allScopes, everything...)
	for name, q := range map[string]parking.Query{"road": {Road: "A7"}, "circle": {At: cardAt, RadiusM: 5000}, "circles": {At: cardAt, RadiusM: 5000}} {
		for limit := 1; limit <= 4; limit++ {
			q.Limit = limit
			ctx := context.Background()
			if name == "circles" {
				ctx = features.WithParkingTogether(ctx, q)
			}
			for _, c := range []struct {
				held []parking.Site
				want []string
			}{{append(slices.Clone(gated), open), []string{"open"}}, {gated, nil}} {
				f := &fake{}
				s := features.New(features.Repositories{Register: f, Parking: limited{f, c.held}, Places: f}, features.Settings{Language: "en", CoverageScan: 20}, func() time.Time { return now })
				a, err := s.Parking(ctx, k, q)
				if err != nil {
					t.Fatal(err)
				}
				var ids []string
				for _, v := range a.Items {
					ids = append(ids, v.ID)
				}
				if !slices.Equal(ids, c.want) || a.HasMore || len(a.Terms) != 1 {
					t.Errorf("%s, limit %d of %d sites: %v, more %v, terms %+v", name, limit, len(c.held), ids, a.HasMore, a.Terms)
				}
				if name == "circles" {
					ctx = features.WithParkingTogether(context.Background(), q)
				}
			}
		}
	}
}
