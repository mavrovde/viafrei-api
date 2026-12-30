package features_test

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/answers"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
	"github.com/mavrovde/viafrei-api/internal/testkit/answerseed"
)

// coverageScan is parking.coverage_scan in these tests.
const coverageScan = 37

// circles is a store of parking lists that answers each ask by its circle.
type circles struct {
	*fake
	mu       sync.Mutex
	near     func(q parking.Query) parking.Near
	together [][]parking.Query
	listed   [][]string
	reports  [][]string
	alone    []parking.Query
	families []parking.Query
	// whole are the reads together of the sites whose terms are offered (up
	// to CoverageScan sites), by their families; wholeErr fails the next.
	whole    [][]string
	wholeErr error
	err      []error
	wait     time.Duration
}

func (c *circles) ParkingNear(_ context.Context, q parking.Query, listed, _ []string, _ time.Time) ([]parking.Site, bool, *time.Time, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.alone = append(c.alone, q)
	n := c.near(q)
	return askedOf(n.Sites, q, listed), n.More, n.Next, nil
}

func (c *circles) ParkingCircles(ctx context.Context, qs []parking.Query, listed, reports []string, _ time.Time) ([]parking.Near, error) {
	select {
	case <-time.After(c.wait):
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if qs[0].Limit == coverageScan {
		c.whole = append(c.whole, listed)
		if err := c.wholeErr; err != nil {
			c.wholeErr = nil
			return nil, err
		}
	} else {
		c.together, c.listed = append(c.together, qs), append(c.listed, listed)
		c.reports = append(c.reports, reports)
	}
	if len(c.err) > 0 {
		err := c.err[0]
		if c.err = c.err[1:]; err != nil {
			return nil, err
		}
	}
	out := make([]parking.Near, len(qs))
	for i, q := range qs {
		out[i] = c.near(q)
	}
	return out, nil
}

func (c *circles) ParkingFamilies(_ context.Context, q parking.Query, _ []string) ([]string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.families = append(c.families, q)
	return []string{"p1"}, nil
}

func (c *circles) service() *features.Service {
	return features.New(features.Repositories{Register: c.fake, Charging: c.fake, Parking: c, Places: c.fake},
		features.Settings{Language: "en", CoverageScan: coverageScan}, func() time.Time { return now })
}

var (
	cardAt   = geo.Point{Lat: 51, Lon: 7}
	cardAsks = []parking.Query{{At: cardAt, RadiusM: 5000, Limit: 2}, {At: cardAt, RadiusM: 15000, Limit: 3, Kind: "truck"},
		{At: cardAt, RadiusM: 15000, Limit: 3, Kind: "rest_area"}}
	parkKey = key("commercial", allScopes, everything...)
)

// byRadius lists one site named by its circle and kind.
func byRadius(q parking.Query) parking.Near {
	next := now.Add(time.Duration(q.RadiusM) * time.Second)
	return parking.Near{Sites: []parking.Site{{ID: parking.FilterKind(q.Kind) + time.Duration(q.RadiusM).String(), Family: "p1",
		Occupancy: &parking.Occupancy{Family: "p1", ObservedAt: now}}}, More: true, Next: &next}
}

// The parking lists of one request are one read, each answered as its own
// read answers it, and asked with the twins and the withheld families of a
// list's own read.
func TestTheParkingListsOfOneRequestAreOneRead(t *testing.T) {
	own := &circles{fake: &fake{}, near: byRadius}
	c := &circles{fake: &fake{}, near: byRadius}
	ctx := features.WithParkingTogether(context.Background(), cardAsks...)
	for _, q := range cardAsks {
		want, err := own.service().Parking(context.Background(), parkKey, q)
		if err != nil {
			t.Fatal(err)
		}
		got, err := c.service().Parking(ctx, parkKey, q)
		if err != nil || !reflect.DeepEqual(got, want) || len(got.Items) != 1 {
			t.Errorf("%+v: %+v, want %+v (%v)", q, got, want, err)
		}
	}
	if len(c.together) != 1 || len(c.alone) != 0 || len(own.alone) != 3 || len(own.together) != 0 {
		t.Fatalf("%d reads together and %d alone", len(c.together), len(c.alone))
	}
	for i, q := range c.together[0] {
		if !reflect.DeepEqual(q, own.alone[i]) {
			t.Errorf("ask %d is read as %+v, alone as %+v", i, q, own.alone[i])
		}
	}
}

// A list that is none of the request's, or is filtered, is read on its own.
func TestAListNotAskedTogetherIsReadAlone(t *testing.T) {
	for name, change := range map[string]func(*parking.Query){
		"another place":     func(q *parking.Query) { q.At.Lat++ },
		"another radius":    func(q *parking.Query) { q.RadiusM++ },
		"another limit":     func(q *parking.Query) { q.Limit++ },
		"another kind":      func(q *parking.Query) { q.Kind = "car_park" },
		"a filter":          func(q *parking.Query) { q.FreeMin = 1 },
		"an amenity":        func(q *parking.Query) { q.Amenities = []string{"toilet"} },
		"a licence's apart": func(q *parking.Query) { q.ShareAlikeApart = true },
	} {
		c := &circles{fake: &fake{}, near: byRadius}
		q := cardAsks[0]
		change(&q)
		if _, err := c.service().Parking(features.WithParkingTogether(context.Background(), cardAsks...), parkKey, q); err != nil {
			t.Fatal(err)
		}
		if len(c.together) != 0 || len(c.alone) == 0 {
			t.Errorf("%s: %d reads together, %d alone", name, len(c.together), len(c.alone))
		}
	}
}

// The first list asked reads, the others wait for it and answer its error; a
// failed read is not kept, so a list asked after it reads again, and one whose
// request ends while it waits answers that.
func TestTheParkingListsWaitForTheirOneRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := &circles{fake: &fake{}, near: byRadius, wait: time.Second, err: []error{errStore, nil}}
		s, ctx := c.service(), features.WithParkingTogether(t.Context(), cardAsks...)
		errs := make([]error, len(cardAsks))
		start := time.Now()
		var wg sync.WaitGroup
		for i, q := range cardAsks {
			wg.Go(func() { _, errs[i] = s.Parking(ctx, parkKey, q) })
		}
		wg.Wait()
		for i, err := range errs {
			if !errors.Is(err, errStore) {
				t.Errorf("list %d: %v", i, err)
			}
		}
		if len(c.together) != 1 || time.Since(start) != time.Second {
			t.Errorf("%d reads in %v", len(c.together), time.Since(start))
		}
		for i, q := range cardAsks {
			if a, err := s.Parking(ctx, parkKey, q); err != nil || len(a.Items) != 1 {
				t.Errorf("list %d asked after the failure: %+v, %v", i, a.Items, err)
			}
		}
		if len(c.together) != 2 {
			t.Errorf("%d reads after the failure", len(c.together))
		}
	})
	// A list of other families does not answer the failure of theirs.
	synctest.Test(t, func(t *testing.T) {
		c := &circles{fake: &fake{}, near: byRadius, wait: time.Second, err: []error{errStore}}
		s, ctx := c.service(), features.WithParkingTogether(t.Context(), cardAsks...)
		var wg sync.WaitGroup
		wg.Go(func() {
			if _, err := s.Parking(ctx, parkKey, cardAsks[0]); !errors.Is(err, errStore) {
				t.Error(err)
			}
		})
		synctest.Wait()
		wg.Go(func() {
			if _, err := s.Parking(ctx, ownKey("commercial", allScopes, everything...), cardAsks[1]); err != nil {
				t.Error(err)
			}
		})
		wg.Wait()
		if len(c.together) != 2 {
			t.Errorf("%d reads", len(c.together))
		}
	})
	synctest.Test(t, func(t *testing.T) {
		c := &circles{fake: &fake{}, near: byRadius, wait: time.Hour}
		ctx, cancel := context.WithTimeout(features.WithParkingTogether(t.Context(), cardAsks...), time.Second)
		defer cancel()
		var wg sync.WaitGroup
		for _, q := range cardAsks {
			wg.Go(func() {
				if _, err := c.service().Parking(ctx, parkKey, q); !errors.Is(err, context.DeadlineExceeded) {
					t.Error(err)
				}
			})
		}
		wg.Wait()
		if len(c.together) != 0 {
			t.Errorf("%d reads", len(c.together))
		}
	})
}

// Lists of other families than the read's are read again.
func TestTheParkingListsOfOtherFamiliesAreReadAgain(t *testing.T) {
	c := &circles{fake: &fake{}, near: byRadius}
	ctx := access.WithAccepted(features.WithParkingTogether(context.Background(), cardAsks...), []string{"p2-terms-1"})
	for _, k := range []access.Record{parkKey, ownKey("commercial", allScopes, everything...), ownKey("commercial", allScopes, everything...)} {
		if _, err := c.service().Parking(ctx, k, cardAsks[0]); err != nil {
			t.Fatal(err)
		}
	}
	if len(c.reports) != 2 || slices.Equal(c.reports[0], c.reports[1]) {
		t.Errorf("read of %v", c.reports)
	}
}

// Lists of the same families are read again when other ones of them are
// withheld: the next report of a withheld family is not read.
func TestTheParkingListsOfOtherWithheldFamiliesAreReadAgain(t *testing.T) {
	c := &circles{fake: &fake{}, near: byRadius}
	ctx := features.WithParkingTogether(context.Background(), cardAsks...)
	accepted := access.WithAccepted(ctx, []string{"p2-terms-1"})
	for _, ctx := range []context.Context{ctx, accepted, accepted} {
		if _, err := c.service().Parking(ctx, ownKey("commercial", allScopes, everything...), cardAsks[0]); err != nil {
			t.Fatal(err)
		}
	}
	if len(c.together) != 2 || !slices.Equal(c.reports[0], c.reports[1]) || len(c.together[0][0].Withheld) == 0 || len(c.together[1][0].Withheld) != 0 {
		t.Errorf("read of %v as %+v", c.listed, c.together)
	}
}

// The sites whose terms the lists of one request offer are one read too, and
// each list offers what its own read offers; a failed one is not kept.
func TestTheOfferedTermsOfOneRequestAreOneRead(t *testing.T) {
	near := func(q parking.Query) parking.Near {
		n := byRadius(q)
		if q.Limit == coverageScan && q.Kind == "truck" { // the one circle with a site behind the terms
			n.Sites = append(n.Sites, parking.Site{ID: "gated", Family: "p2"})
		}
		return n
	}
	own := &circles{fake: &fake{}, near: near}
	c := &circles{fake: &fake{}, near: near, wholeErr: errStore}
	k := ownKey("commercial", allScopes, everything...)
	ctx := features.WithParkingTogether(context.Background(), cardAsks...)
	if _, err := c.service().Parking(ctx, k, cardAsks[0]); !errors.Is(err, errStore) {
		t.Fatalf("the failed read answers %v", err)
	}
	offers := 0
	for _, q := range cardAsks {
		want, err := own.service().Parking(context.Background(), k, q)
		if err != nil {
			t.Fatal(err)
		}
		got, err := c.service().Parking(ctx, k, q)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%+v: %+v, want %+v (%v)", q, got, want, err)
		}
		if len(got.Terms) > 0 {
			offers++
		}
	}
	if len(c.together) != 1 || len(c.whole) != 2 || len(c.alone) != 0 || !slices.Equal(c.whole[1], []string{"p2"}) || offers != 1 {
		t.Errorf("%d lists, offers read of %v, %d alone, %d offer terms", len(c.together), c.whole, len(c.alone), offers)
	}
}

// Each list's sites are its caller's own: what one answer takes off a site
// stays on the read's.
func TestAParkingListIsItsCallersOwn(t *testing.T) {
	c := &circles{fake: &fake{}, near: byRadius}
	ctx := features.WithParkingTogether(context.Background(), cardAsks...)
	for range 2 {
		a, err := c.service().Parking(ctx, parkKey, cardAsks[0])
		if err != nil || len(a.Items) != 1 || a.Items[0].Occupancy == nil {
			t.Fatalf("%+v %v", a.Items, err)
		}
		a.Items[0].Occupancy = nil
	}
}

// An empty list that read every site of its circle names the coverage from
// that read, and asks for every kind only when it kept one; a list cut or
// filtered asks for its circle's.
func TestTheCoverageOfAWholeListIsNotReadAgain(t *testing.T) {
	gated := parking.Site{ID: "t", Family: "p2"}
	for name, c := range map[string]struct {
		q     parking.Query
		read  parking.Near
		kinds []string
		want  []string
	}{
		"nothing of any kind":        {parking.Query{Limit: 3}, parking.Near{}, nil, nil},
		"nothing, a kind not stored": {parking.Query{Limit: 3, Kind: "rest_area"}, parking.Near{}, nil, nil},
		"nothing of a kind":          {parking.Query{Limit: 3, Kind: "truck"}, parking.Near{}, []string{""}, []string{"p1"}},
		"a gated family's sites":     {parking.Query{Limit: 3}, parking.Near{Sites: []parking.Site{gated}}, nil, nil},
		"cut":                        {parking.Query{Limit: 3}, parking.Near{Sites: []parking.Site{gated}, More: true}, []string{""}, []string{"p1"}},
		"without a limit":            {parking.Query{Kind: "truck"}, parking.Near{}, []string{"truck"}, []string{"p1"}},
		"filtered":                   {parking.Query{Limit: 3, FreeMin: 1}, parking.Near{}, []string{""}, []string{"p1"}},
	} {
		p := &circles{fake: &fake{}, near: func(parking.Query) parking.Near { return c.read }}
		k := parkKey
		if len(c.read.Sites) > 0 { // a gated family's site is read for one of our own keys alone
			k = ownKey("commercial", allScopes, everything...)
		}
		a, err := p.service().Parking(context.Background(), k, c.q)
		var kinds []string
		for _, q := range p.families {
			if q.Limit != coverageScan || q.FreeMin != 0 {
				t.Errorf("%s: the coverage is read as %+v", name, q)
			}
			kinds = append(kinds, q.Kind)
		}
		if err != nil || len(a.Items) != 0 || !slices.Equal(kinds, c.kinds) || !slices.Equal(names(a.Families), c.want) || len(p.alone) != 1+min(len(c.read.Sites), 1) {
			t.Errorf("%s: %v %v, coverage of %q, want %v of %q (%d lists)", name, names(a.Families), err, kinds, c.want, c.kinds, len(p.alone))
		}
	}
}

// A coverage named from a list's own read takes the nearest
// parking.coverage_scan sites, as its own read would.
func TestTheCoverageOfAWholeListTakesTheScansSites(t *testing.T) {
	for _, before := range []int{36, 37} {
		sites := make([]parking.Site, before, before+1)
		for i := range sites {
			sites[i] = parking.Site{ID: "g", Family: "p2", Location: cardAt}
		}
		// A regional register's site outside its own Land is not listed, and
		// its family is credited all the same, but one's whose terms a
		// person must accept: that takes a place of the scan alone.
		sites = append(sites, parking.Site{ID: "a", Family: "park_nrw_pr", Location: cardAt})
		reg := []access.Terms{
			{Family: "p2", Domain: "parking", UseClasses: all, AcceptanceRequired: true, Version: "p2-terms-1"},
			{Family: "park_nrw_pr", Domain: "parking", UseClasses: all, Version: "v1"},
		}
		was := answers.Use(answerseed.Set(answers.Registered{Source: "p2", Answers: []byte(`{"land": "05"}`)}))
		p := &circles{fake: &fake{reg: reg, lands: map[geo.Point]string{cardAt: "08"}}, near: func(parking.Query) parking.Near { return parking.Near{Sites: sites} }}
		a, err := p.service().Parking(access.WithAccepted(context.Background(), []string{"p2-terms-1"}), ownKey("commercial", allScopes, "p2", "park_nrw_pr"), parking.Query{Limit: 50})
		answers.Use(was)
		var want []string
		if before == 36 {
			want = []string{"park_nrw_pr"}
		}
		if err != nil || len(a.Items) != 0 || !slices.Equal(names(a.Families), want) {
			t.Errorf("behind %d sites: %d items credited to %v (%v), want %v", before, len(a.Items), names(a.Families), err, want)
		}
	}
}
