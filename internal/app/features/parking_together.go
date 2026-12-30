package features

import (
	"cmp"
	"context"
	"slices"
	"sync/atomic"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/parking"
)

// parkingTogether are the parking lists one request asks around one position
// (a page's cards): the first list asked reads them all, and each other one
// is answered from that read. What each list's terms are offered for
// (Service.parkingOffered) is read so too, a read of its own.
type parkingTogether struct {
	asks []parking.Query
	// turn lets one read run at a time; a list that cannot have it waits
	// until it can or its request ends.
	turn  chan struct{}
	reads []*circlesRead
	// failures counts the failed reads: a list that waited through one of
	// its own answers its error.
	failures atomic.Int64
}

// circlesRead is a read of every ask: near is each ask's list, or err why
// there is none.
type circlesRead struct {
	// The families whose sites and whose reports it was made of, those of
	// them withheld, and its limit where it is not each list's own.
	listed, reports, withheld []string
	limit                     int
	near                      []parking.Near
	err                       error
}

// readOf is t's read as r asks for it, r itself when there is none yet.
func (t *parkingTogether) readOf(r *circlesRead) *circlesRead {
	for _, h := range t.reads {
		if slices.Equal(h.listed, r.listed) && slices.Equal(h.reports, r.reports) && slices.Equal(h.withheld, r.withheld) && h.limit == r.limit {
			return h
		}
	}
	t.reads = append(t.reads, r)
	return r
}

type parkingTogetherKey struct{}

// WithParkingTogether marks ctx as a request that asks the parking lists asks
// (Service.Parking), all around one position and none along a road or
// filtered by free spaces or amenities: they are read together, at the first
// one's instant. A list not among them is read on its own.
func WithParkingTogether(ctx context.Context, asks ...parking.Query) context.Context {
	return context.WithValue(ctx, parkingTogetherKey{}, &parkingTogether{asks: asks, turn: make(chan struct{}, 1)})
}

// sameCircle tells whether a and b list the same sites of one circle. Where the
// page of OpenStreetMap's car parks begins (CarParksFrom) is no part of it: that
// list is a read of its own (ParkingAround), never one of these.
func sameCircle(a, b parking.Query) bool {
	return a.Circle() && b.Circle() && a.At == b.At && a.RadiusM == b.RadiusM && a.Limit == b.Limit &&
		parking.FilterKind(a.Kind) == parking.FilterKind(b.Kind)
}

// parkingList is the parking list q as it is read: of the sites of the
// families listed with the reports of the families reports, q as the caller
// asked it and fq as it is read (twins fetched, the pending families
// withheld).
func (s *Service) parkingList(ctx context.Context, q, fq parking.Query, listed, reports []string, now time.Time) (parking.Near, error) {
	return s.parkingRead(ctx, q, fq, circlesRead{listed: listed, reports: reports, withheld: fq.Withheld}, now)
}

// parkingWhole is the parking list q read for the terms it offers
// (parkingOffered): fq, the sites of the families listed alone, up to a limit
// that is no list's own.
func (s *Service) parkingWhole(ctx context.Context, q, fq parking.Query, listed, reports []string, now time.Time) (parking.Near, error) {
	return s.parkingRead(ctx, q, fq, circlesRead{listed: listed, reports: reports, withheld: fq.Withheld, limit: fq.Limit}, now)
}

// parkingRead reads fq as r says, with the request's other lists when q is
// one of them.
func (s *Service) parkingRead(ctx context.Context, q, fq parking.Query, r circlesRead, now time.Time) (parking.Near, error) {
	if t, _ := ctx.Value(parkingTogetherKey{}).(*parkingTogether); t != nil {
		if i := slices.IndexFunc(t.asks, func(a parking.Query) bool { return sameCircle(a, q) }); i >= 0 && fq.Circle() {
			return s.together(ctx, t, i, &r, now)
		}
	}
	sites, more, next, err := s.repos.Parking.ParkingNear(ctx, fq, r.listed, r.reports, now)
	return parking.Near{Sites: sites, More: more, Next: next}, err
}

// together is the list of t's ask i from the one read of every ask as r asks
// for it, which the first list asked makes. A failed read is the answer of the
// lists that wait for it, so they do not try it one after another, and it is
// not kept: a list asked after it reads again.
func (s *Service) together(ctx context.Context, t *parkingTogether, i int, r *circlesRead, now time.Time) (parking.Near, error) {
	failures := t.failures.Load()
	select {
	case t.turn <- struct{}{}:
	case <-ctx.Done():
		return parking.Near{}, ctx.Err()
	}
	defer func() { <-t.turn }()
	r = t.readOf(r)
	if r.err != nil && t.failures.Load() != failures {
		return parking.Near{}, r.err
	}
	if r.near == nil {
		asks := make([]parking.Query, len(t.asks))
		for j, a := range t.asks {
			a.Limit, a.Withheld = cmp.Or(r.limit, a.Limit*parking.TwinFetch), r.withheld
			asks[j] = a
		}
		if r.near, r.err = s.repos.Parking.ParkingCircles(ctx, asks, r.listed, r.reports, now); r.err != nil {
			r.near = nil
			t.failures.Add(1)
			return parking.Near{}, r.err
		}
	}
	// The caller changes the sites it is given (a withheld report is taken
	// off), so each list is its caller's own.
	n := r.near[i]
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
