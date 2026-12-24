package features_test

import (
	"context"
	"errors"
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
		s := features.New(features.Repositories{Register: f.fake, Charging: f.fake, Parking: f, Places: f.fake}, features.Settings{Language: "en"}, func() time.Time { return now })
		return s.Parking(context.Background(), k, parking.Query{Road: "A7", FreeMin: 5})
	}
	gated := []parking.Site{{ID: "t", Family: "p2"}}
	f := &offerFake{held: gated}
	a, err := ask(f)
	if err != nil || len(a.Items) != 0 || len(a.Terms) != 1 || len(f.asks) < 2 || f.asks[1].FreeMin != 0 || f.asks[1].Road != "A7" {
		t.Errorf("a site behind the terms: items %+v, terms %+v, asked %+v, %v", a.Items, a.Terms, f.asks, err)
	}
	if a, err = ask(&offerFake{}); err != nil || a.Terms != nil {
		t.Errorf("no such site: terms %+v, %v", a.Terms, err)
	}
	if _, err = ask(&offerFake{held: gated, err: errStore}); !errors.Is(err, errStore) {
		t.Errorf("the second read failed: %v", err)
	}
}
