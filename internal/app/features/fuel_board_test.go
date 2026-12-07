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
	rows    []energy.FuelBoardRow
	readErr error
	reads   int
	gotAt   time.Time
	gotHeld time.Duration
	gotWin  time.Duration
}

func (f *fbFake) FuelBoard(_ context.Context, at time.Time, held, window time.Duration) ([]energy.FuelBoardRow, error) {
	f.reads++
	f.gotAt, f.gotHeld, f.gotWin = at, held, window
	return f.rows, f.readErr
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
