package features_test

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

type fbFake struct {
	*fake
	motorwayFuel
	rows    []energy.FuelBoardRow
	readErr error
	reads   int
	gotAt   time.Time
	gotHeld time.Duration
	gotWin  time.Duration
	sum     []energy.FuelSummaryRow
	sumErr  error
	sumAt   time.Time
	sumWin  time.Duration
	slugs   map[string]string
	slugErr error
	gotAGS  []string
}

func (f *fbFake) FuelBoard(_ context.Context, at time.Time, held, window time.Duration) ([]energy.FuelBoardRow, error) {
	f.reads++
	f.gotAt, f.gotHeld, f.gotWin = at, held, window
	return f.rows, f.readErr
}

func (f *fbFake) FuelSummary(_ context.Context, at time.Time, window time.Duration) ([]energy.FuelSummaryRow, error) {
	f.sumAt, f.sumWin = at, window
	return f.sum, f.sumErr
}

func (f *fbFake) TownSlugs(_ context.Context, ags []string) (map[string]string, error) {
	f.gotAGS = ags
	return f.slugs, f.slugErr
}

func fbService(f *fbFake) *features.Service {
	if f.fake == nil {
		f.fake = &fake{}
	}
	f.reg = append(slices.Clone(fuRegister), access.Terms{Family: "bkg_gvisys", Domain: "places", UseClasses: all, Version: "v1"})
	return features.New(features.Repositories{Register: f, FuelBoards: f}, features.Settings{Language: "de"}, func() time.Time { return now })
}

// siteKey is the site's key: consumer, the scope site, every fuel family
// and the gazetteer's.
func siteKey() access.Record {
	return key("consumer", []access.Scope{"energy", access.ScopeSite}, "f1", "f2", "bkg_gvisys")
}

// The board is read at the service's now over the held window (three days,
// or the cache window when longer) and built as the platform builds it.
func TestFuelBoardIsReadAndBuilt(t *testing.T) {
	req.Covers(t, "FR-ENERGY-008", "SEC-030")
	land := "05"
	f := &fbFake{rows: []energy.FuelBoardRow{{Land: &land, LandCount: 9, ObservedAt: now}, {LandCount: 2}}}
	b, err := fbService(f).FuelBoard(context.Background(), siteKey(), 30*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if !f.gotAt.Equal(now) || !b.At.Equal(now) || f.gotHeld != 72*time.Hour || f.gotWin != 30*time.Minute {
		t.Errorf("read at %v held %v window %v, board at %v", f.gotAt, f.gotHeld, f.gotWin, b.At)
	}
	if len(b.Lands) != 16 || b.Lands[4].Held != 9 || len(b.Lands[4].Stations) != 1 || b.Unplaced != 2 || b.WindowS != 1800 || b.HeldS != 259200 {
		t.Errorf("board %+v", b)
	}
	if _, err := fbService(f).FuelBoard(context.Background(), siteKey(), 100*time.Hour); err != nil || f.gotHeld != 100*time.Hour {
		t.Errorf("a cache window past three days holds as long: %v %v", f.gotHeld, err)
	}
}

// The summary is read at the same instant over the cache window and built
// as today's tile builds it; the answer credits the prices' families and
// the gazetteer, each once.
func TestFuelBoardCarriesTheSummaryAndItsCredits(t *testing.T) {
	req.Covers(t, "FR-ENERGY-008")
	p, m := "1.599", "1.689"
	from, to := now.Add(-20*time.Minute), now.Add(-5*time.Minute)
	brand, street, house, code, city := "Muster", "Musterweg", "1", "99999", "Musterstadt"
	f := &fbFake{sum: []energy.FuelSummaryRow{{Product: "diesel", Label: "Diesel", Unit: "EUR/l", Price: &p, Brand: &brand, Street: &street, HouseNo: &house,
		Postcode: &code, City: &city, ObservedAt: &to, Median: &m, StationCount: 7, WindowFrom: &from, WindowTo: &to, LastSeen: &to}}}
	b, err := fbService(f).FuelBoard(context.Background(), siteKey(), 30*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if !f.sumAt.Equal(now) || f.sumWin != 30*time.Minute || len(b.Summary.Grades) != 1 || b.Summary.Sample == nil || b.Summary.Sample.Stations != 7 ||
		!b.Summary.Sample.From.Equal(from) || !b.Summary.Sample.To.Equal(to) {
		t.Errorf("summary read at %v over %v: %+v", f.sumAt, f.sumWin, b.Summary)
	}
	if g := b.Summary.Grades[0]; g.Label != "Diesel" || g.Unit != "EUR/l" || !g.LastSeen.Equal(to) || *g.Brand != brand || *g.Street != street ||
		*g.HouseNo != house || *g.Postcode != code || *g.City != city {
		t.Errorf("grade %+v", g)
	}
	if got := names(b.Credits); !slices.Equal(got, []string{"bkg_gvisys", "f1", "f2"}) && !slices.Equal(got, []string{"f1", "f2", "bkg_gvisys"}) {
		t.Errorf("credits %v", got)
	}
}

// Only the site's key reads the board: any other key, a key that some
// family feeding the prices or the gazetteer's is not permitted to, is refused
// source-not-permitted and nothing is read (FB2).
func TestFuelBoardRefusals(t *testing.T) {
	req.Covers(t, "SEC-030", "SEC-033")
	for name, c := range map[string]struct {
		f    *fbFake
		k    access.Record
		want error
	}{
		// The plan check: an MCP or partner key, every fuel family
		// permitted, but no scope site.
		"no site scope":  {&fbFake{}, key("consumer", []access.Scope{"energy"}, "f1", "f2"), access.ErrNonePermitted},
		"commercial":     {&fbFake{}, key("commercial", []access.Scope{"energy", access.ScopeSite}, "f1", "f2"), access.ErrNonePermitted},
		"none permitted": {&fbFake{}, key("consumer", []access.Scope{access.ScopeSite}), access.ErrNonePermitted},
		// Every fuel family, but not the gazetteer's the towns are read from.
		"no gazetteer": {&fbFake{}, key("consumer", []access.Scope{"energy", access.ScopeSite}, "f1", "f2"), access.ErrNonePermitted},
		"register":     {&fbFake{fake: &fake{regErr: errStore}}, siteKey(), errStore},
		"feeding":      {&fbFake{fake: &fake{feedErr: errStore}}, siteKey(), errStore},
		"read":         {&fbFake{readErr: errStore}, siteKey(), errStore},
		"summary":      {&fbFake{sumErr: errStore}, siteKey(), errStore},
		"slugs":        {&fbFake{slugErr: errStore, sum: townedSummary()}, siteKey(), errStore},
		"credits":      {&fbFake{fake: &fake{provErr: errStore}}, siteKey(), errStore},
	} {
		_, err := fbService(c.f).FuelBoard(context.Background(), c.k, 30*time.Minute)
		if !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
		if !errors.Is(c.want, errStore) && c.f.reads != 0 {
			t.Errorf("%s: the board was read", name)
		}
	}
}

// roundTripCounter counts the requests sent through it.
type roundTripCounter struct{ n int }

func (c *roundTripCounter) RoundTrip(*http.Request) (*http.Response, error) {
	c.n++
	return nil, errors.New("no request may leave the board's read")
}

// The board reads the contract tables alone: no request leaves it, so no
// provider is called and no provider key is wanted (FB7).
func TestFuelBoardSendsNoRequest(t *testing.T) {
	req.Covers(t, "FR-ENERGY-008")
	c := &roundTripCounter{}
	was := http.DefaultTransport
	http.DefaultTransport = c
	t.Cleanup(func() { http.DefaultTransport = was })
	if _, err := fbService(&fbFake{}).FuelBoard(context.Background(), siteKey(), 30*time.Minute); err != nil || c.n != 0 {
		t.Errorf("%d requests sent (%v)", c.n, err)
	}
}

// townedSummary is a summary of two grades whose cheapest stations' towns
// name the same Gemeinde.
func townedSummary() []energy.FuelSummaryRow {
	city := "Musterstadt"
	places := []energy.FuelTown{{AGS: "99999999", Name: "Musterstadt"}}
	return []energy.FuelSummaryRow{{Product: "diesel", City: &city, TownPlaces: places}, {Product: "e5", City: &city, TownPlaces: places}}
}

// Every town the board and the summary name carries its stored slug, read
// once for the distinct keys; a town with none stored has none, and a board
// naming no town reads no slug.
func TestFuelBoardTownsCarryTheirSlugs(t *testing.T) {
	req.Covers(t, "FR-ENERGY-008")
	land, city := "05", "Anderswo"
	f := &fbFake{sum: townedSummary(), slugs: map[string]string{"99999999": "musterstadt"},
		rows: []energy.FuelBoardRow{{Land: &land, LandCount: 2, ObservedAt: now, City: &city, TownPlaces: []energy.FuelTown{{AGS: "88888888", Name: "Anderswo"}}}}}
	b, err := fbService(f).FuelBoard(context.Background(), siteKey(), 30*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(f.gotAGS, []string{"88888888", "99999999"}) {
		t.Errorf("keys read %v", f.gotAGS)
	}
	for _, g := range b.Summary.Grades {
		if g.Town == nil || g.Town.Slug == nil || *g.Town.Slug != "musterstadt" {
			t.Errorf("%s town %+v", g.Product, g.Town)
		}
	}
	if st := b.Lands[4].Stations[0]; st.Town == nil || st.Town.AGS != "88888888" || st.Town.Slug != nil {
		t.Errorf("board town %+v", st.Town)
	}
	f = &fbFake{slugErr: errStore}
	if _, err := fbService(f).FuelBoard(context.Background(), siteKey(), 30*time.Minute); err != nil || f.gotAGS != nil {
		t.Errorf("no town: read %v (%v)", f.gotAGS, err)
	}
}
