package features

import (
	"context"
	"slices"
	"sync/atomic"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/parking"
)

// parkingTogether are the parking lists one request asks around one position
// (a page's cards): the first list asked reads them all, and each other one
// is answered from that read.
type parkingTogether struct {
	asks []parking.Query
	// turn lets one read run at a time; a list that cannot have it waits
	// until it can or its request ends.
	turn chan struct{}
	// reports and withheld are the families the last read was made of (it
	// lists the sites of the first but the second); near is each ask's
	// list, or err why there is none.
	reports, withheld []string
	near              []parking.Near
	err               error
	// failures counts the failed reads: a list that waited through one of
	// its own families answers its error.
	failures atomic.Int64
}

type parkingTogetherKey struct{}

// WithParkingTogether marks ctx as a request that asks the parking lists asks
// (Service.Parking), all around one position and none along a road or
// filtered by free spaces or amenities: they are read together, at the first
// one's instant. A list not among them is read on its own.
func WithParkingTogether(ctx context.Context, asks ...parking.Query) context.Context {
	return context.WithValue(ctx, parkingTogetherKey{}, &parkingTogether{asks: asks, turn: make(chan struct{}, 1)})
}

// sameCircle tells whether a and b list the same sites of one circle.
func sameCircle(a, b parking.Query) bool {
	return a.Circle() && b.Circle() && a.At == b.At && a.RadiusM == b.RadiusM && a.Limit == b.Limit &&
		parking.FilterKind(a.Kind) == parking.FilterKind(b.Kind)
}

// parkingList is the parking list q as it is read: of the sites of the
// families listed with the reports of the families reports, q as the caller asked it and fq as it is read
// (twins fetched, the pending families withheld).
func (s *Service) parkingList(ctx context.Context, q, fq parking.Query, listed, reports []string, now time.Time) (parking.Near, error) {
	if t, _ := ctx.Value(parkingTogetherKey{}).(*parkingTogether); t != nil {
		if i := slices.IndexFunc(t.asks, func(a parking.Query) bool { return sameCircle(a, q) }); i >= 0 && fq.Circle() {
			return s.together(ctx, t, i, fq, listed, reports, now)
		}
	}
	sites, more, next, err := s.repos.Parking.ParkingNear(ctx, fq, listed, reports, now)
	return parking.Near{Sites: sites, More: more, Next: next}, err
}

// together is the list of t's ask i, read as fq, from the one read of every
// ask, which the first list asked makes. A failed read is the answer of the
// lists that wait for it, so they do not try it one after another, and it is
// not kept: a list asked after it reads again.
func (s *Service) together(ctx context.Context, t *parkingTogether, i int, fq parking.Query, listed, reports []string, now time.Time) (parking.Near, error) {
	failures := t.failures.Load()
	select {
	case t.turn <- struct{}{}:
	case <-ctx.Done():
		return parking.Near{}, ctx.Err()
	}
	defer func() { <-t.turn }()
	same := slices.Equal(t.reports, reports) && slices.Equal(t.withheld, fq.Withheld)
	if same && t.err != nil && t.failures.Load() != failures {
		return parking.Near{}, t.err
	}
	if t.near == nil || !same {
		asks := make([]parking.Query, len(t.asks))
		for j, a := range t.asks {
			a.Limit, a.Withheld = a.Limit*parking.TwinFetch, fq.Withheld
			asks[j] = a
		}
		t.reports, t.withheld = reports, fq.Withheld
		if t.near, t.err = s.repos.Parking.ParkingCircles(ctx, asks, listed, reports, now); t.err != nil {
			t.near = nil
			t.failures.Add(1)
			return parking.Near{}, t.err
		}
	}
	// The caller changes the sites it is given (a withheld report is taken
	// off), so each list is its caller's own.
	n := t.near[i]
	n.Sites = slices.Clone(n.Sites)
	return n, nil
}

// parkingFamiliesOf are the families of sites, one a site.
func parkingFamiliesOf(sites []parking.Site) []string {
	out := make([]string, len(sites))
	for i, site := range sites {
		out[i] = site.Family
	}
	return out
}
