package features_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

func (f *fake) ParkingSitePoints(context.Context, []string) ([]geo.Point, bool, error) {
	return nil, false, nil
}

// pointsFake is limited, and knows where the gated sites lie.
type pointsFake struct {
	limited
	at    []geo.Point
	known bool
	err   error
	reads *int
}

func (f pointsFake) ParkingCircles(ctx context.Context, qs []parking.Query, listed, reports []string, at time.Time) ([]parking.Near, error) {
	*f.reads++
	return f.limited.ParkingCircles(ctx, qs, listed, reports, at)
}

func (f pointsFake) ParkingNear(ctx context.Context, q parking.Query, listed, reports []string, at time.Time) ([]parking.Site, bool, *time.Time, error) {
	*f.reads++
	return f.limited.ParkingNear(ctx, q, listed, reports, at)
}

func (f pointsFake) ParkingSitePoints(context.Context, []string) ([]geo.Point, bool, error) {
	return f.at, f.known, f.err
}

// The sites behind terms are read for their offer only where one may lie in the
// circle; where none does, the answer is the same without that read.
func TestTheOfferIsReadOnlyWhereASiteBehindTermsMayLie(t *testing.T) {
	req.Covers(t, "FR-PARK-003", "SEC-030", "NFR-PERF-001")
	north := func(m float64) geo.Point { return geo.Point{Lat: cardAt.Lat + m/111_195, Lon: cardAt.Lon} }
	gated, open := parking.Site{ID: "g", Family: "p2"}, parking.Site{ID: "open", Family: "p1"}
	for name, c := range map[string]struct {
		held         []parking.Site
		at           []geo.Point
		unknown      bool
		road         string
		err          error
		reads, terms int
	}{
		"none in the country":           {held: []parking.Site{open}, reads: 1},
		"all far away":                  {held: []parking.Site{open}, at: []geo.Point{north(5300), north(90_000)}, reads: 1},
		"one past the edge, not by far": {held: []parking.Site{open}, at: []geo.Point{north(5100)}, reads: 2},
		"one in the circle":             {held: []parking.Site{open, gated}, at: []geo.Point{north(90_000), north(4000)}, reads: 2, terms: 1},
		"not known":                     {held: []parking.Site{open, gated}, unknown: true, reads: 2, terms: 1},
		"a road's list":                 {held: []parking.Site{open, gated}, road: "A7", reads: 2, terms: 1},
		"the places cannot be read":     {held: []parking.Site{open}, err: errStore, reads: 1},
	} {
		t.Run(name, func(t *testing.T) {
			f, reads := &fake{}, 0
			p := pointsFake{limited: limited{f, c.held}, at: c.at, known: !c.unknown, err: c.err, reads: &reads}
			s := features.New(features.Repositories{Register: f, Parking: p, Places: f}, features.Settings{Language: "en", CoverageScan: 20}, func() time.Time { return now })
			q := parking.Query{At: cardAt, RadiusM: 5000, Limit: 5, Road: c.road}
			a, err := s.Parking(context.Background(), ownKey("commercial", allScopes, everything...), q)
			if !errors.Is(err, c.err) || reads != c.reads || len(a.Terms) != c.terms || err == nil && len(a.Items) != 1 {
				t.Errorf("%d reads, %+v, terms %+v, %v", reads, a.Items, a.Terms, err)
			}
		})
	}
}
