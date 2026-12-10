package features_test

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// nationalSummary is a summary of three grades whose cheapest stations'
// towns name the same Gemeinde, sampled over n stations but e10 over n-1.
func nationalSummary(n int) []energy.FuelSummaryRow {
	p, m := "1.599", "1.689"
	from, to := now.Add(-20*time.Minute), now.Add(-5*time.Minute)
	t := townedSummary()
	rows := []energy.FuelSummaryRow{t[0], {Product: "e10", City: t[0].City, TownPlaces: t[0].TownPlaces}, t[1]}
	for i := range rows {
		rows[i].Price, rows[i].Median, rows[i].StationCount, rows[i].ObservedAt, rows[i].WindowFrom, rows[i].WindowTo = &p, &m, n, &to, &from, &to
	}
	rows[1].StationCount = n - 1
	return rows
}

// The national figure is the summary read at the service's now over the
// cache window, each grade sampled over the least or more stated, its towns'
// slugs read once, the prices' families and the gazetteer credited; the
// board is not read.
func TestFuelNationalIsTheSummarysWidelySampledGrades(t *testing.T) {
	req.Covers(t, "FR-ENERGY-008")
	f := &fbFake{sum: nationalSummary(120), slugs: map[string]string{"99999999": "musterstadt"}}
	n, err := fbService(f).FuelNational(context.Background(), siteKey(), 30*time.Minute, 120)
	if err != nil {
		t.Fatal(err)
	}
	if !f.sumAt.Equal(now) || !n.At.Equal(now) || f.sumWin != 30*time.Minute || f.reads != 0 || n.WindowS != 1800 {
		t.Errorf("read at %v over %v (board reads %d): %+v", f.sumAt, f.sumWin, f.reads, n)
	}
	if len(n.Grades) != 2 || n.Grades[0].Product != "diesel" || n.Grades[1].Product != "e5" || n.Grades[1].Town.Slug == nil || *n.Grades[1].Town.Slug != "musterstadt" {
		t.Errorf("grades %+v", n.Grades)
	}
	if !slices.Equal(f.gotAGS, []string{"99999999"}) {
		t.Errorf("keys read %v", f.gotAGS)
	}
	if got := names(n.Credits); !slices.Equal(got, []string{"bkg_gvisys", "f1", "f2"}) && !slices.Equal(got, []string{"f1", "f2", "bkg_gvisys"}) {
		t.Errorf("credits %v", got)
	}
	// No grade reaches the least: no town, so no slug is read.
	f = &fbFake{sum: nationalSummary(120), slugErr: errStore}
	if n, err := fbService(f).FuelNational(context.Background(), siteKey(), 30*time.Minute, 121); err != nil || len(n.Grades) != 0 || f.gotAGS != nil {
		t.Errorf("none qualifies: %+v read %v (%v)", n, f.gotAGS, err)
	}
}

// Only the site's key reads the figure, refused as the board is; each read
// failing fails the answer (FB2). No request leaves it (FB7).
func TestFuelNationalRefusals(t *testing.T) {
	req.Covers(t, "SEC-030", "SEC-033")
	for name, c := range map[string]struct {
		f    *fbFake
		k    access.Record
		want error
	}{
		"no site scope":  {&fbFake{}, key("consumer", []access.Scope{"energy"}, "f1", "f2"), access.ErrNonePermitted},
		"commercial":     {&fbFake{}, key("commercial", []access.Scope{"energy", access.ScopeSite}, "f1", "f2"), access.ErrNonePermitted},
		"none permitted": {&fbFake{}, key("consumer", []access.Scope{access.ScopeSite}), access.ErrNonePermitted},
		"no gazetteer":   {&fbFake{}, key("consumer", []access.Scope{"energy", access.ScopeSite}, "f1", "f2"), access.ErrNonePermitted},
		"register":       {&fbFake{fake: &fake{regErr: errStore}}, siteKey(), errStore},
		"summary":        {&fbFake{sumErr: errStore}, siteKey(), errStore},
		"slugs":          {&fbFake{slugErr: errStore, sum: nationalSummary(200)}, siteKey(), errStore},
		"credits":        {&fbFake{fake: &fake{provErr: errStore}}, siteKey(), errStore},
	} {
		_, err := fbService(c.f).FuelNational(context.Background(), c.k, 30*time.Minute, 100)
		if !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
		if !errors.Is(c.want, errStore) && !c.f.sumAt.IsZero() {
			t.Errorf("%s: the summary was read", name)
		}
	}
	c := &roundTripCounter{}
	was := http.DefaultTransport
	http.DefaultTransport = c
	t.Cleanup(func() { http.DefaultTransport = was })
	if _, err := fbService(&fbFake{sum: nationalSummary(200)}).FuelNational(context.Background(), siteKey(), 30*time.Minute, 100); err != nil || c.n != 0 {
		t.Errorf("%d requests sent (%v)", c.n, err)
	}
}
