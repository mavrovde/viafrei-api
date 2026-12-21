//go:build integration

package store_test

import (
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// statusFrom is a status report of the point evse by the status source src.
func statusFrom(src, evse, status, age string) string {
	return `insert into public.charging_point_status (observed_at, evse_id, source_feed, raw, status)
values (now() - interval '` + age + `', '` + evse + `', '` + src + `', '{}', '` + status + `')`
}

// Two operators' sites near one point with their live states from two
// status sources, one of them reporting for both operators' points: every
// status source the database holds is read, not one (#306).
var statusSourcesSeed = []string{
	`select vf_test.ensure_day('public.charging_point_status', now())`,
	`insert into public.charging_feed_register (feed_key, source_id, role, site_rank, twin_radius_m, stale_after_s, statement_max_age_s) values
	   ('charge_alpha', 'a', 'site', 1, null, null, null), ('charge_beta', 'b', 'site', 2, null, null, null),
	   ('charge_zeta', 'z', 'status', null, null, 900, 3600), ('charge_alpha_stale', 's', 'status', null, null, 900, 3600)`,
	placeSite("charge_alpha", "a1", "Hafenlader", "Alpha", "", "", "", "", "", "70.000899"),
	placePoint("charge_alpha", "a1", "a1k1", "XX*ALP*E1", "iec62196T2", "22", "", "", ""),
	statusFrom("charge_zeta", "XX*ALP*E1", "AVAILABLE", "2 minutes"),
	placeSite("charge_beta", "g1", "Marktlader", "Gamma", "", "", "", "", "", "70.008993"),
	placePoint("charge_beta", "g1", "g1k1", "XX*GAM*E1", "iec62196T2", "22", "", "", ""),
	statusFrom("charge_alpha_stale", "XX*GAM*E1", "CHARGING", "3 minutes"),
	placeSite("charge_beta", "g2", "Kailader", "Gamma", "", "", "", "", "", "70.017986"),
	placePoint("charge_beta", "g2", "g2k1", "XX*GAM*E2", "iec62196T2", "22", "", "", ""),
	statusFrom("charge_zeta", "XX*GAM*E2", "AVAILABLE", "4 minutes"),
}

func TestChargingStatusIsReadFromEveryStatusSource(t *testing.T) {
	req.Covers(t, "FR-ENERGY-001", "FR-ENERGY-004")
	st, _ := private(t, statusSourcesSeed...)
	ctx := bounded(t)
	k := access.Record{Plan: access.Plan{Name: "t", UseClass: "commercial", Tier: "standard",
		Sources: []string{"charge_alpha", "charge_beta", "charge_zeta", "charge_alpha_stale"}}}
	want := map[string]energy.Tally{"a1": {Available: 1, Total: 1}, "g1": {Occupied: 1, Total: 1}, "g2": {Available: 1, Total: 1}}

	// One item a place: each place's live status, whichever source sent it.
	a, err := placesService(st).ChargingPlaces(ctx, k, features.PlaceQuery{At: placesAt, RadiusM: 10000, Limit: 10})
	if err != nil || len(a.Items) != 3 {
		t.Fatalf("places %+v %v", a.Items, err)
	}
	for _, p := range a.Items {
		m := p.Members[0]
		if tl := energy.TallyOf(m.States); tl != want[m.Record.SiteID] || m.StatusAsOf == nil {
			t.Errorf("place %s: %+v as of %v, want %+v", m.Record.SiteID, tl, m.StatusAsOf, want[m.Record.SiteID])
		}
	}

	// One item a site record, and a charger watch's site by its id: the same.
	sites, err := placesService(st).Charging(ctx, k, energy.Query{At: placesAt, RadiusM: 10000, Access: energy.FilterAll, Limit: 10,
		Filter: energy.Filter{StatusMaxAge: time.Hour}})
	if err != nil || len(sites.Items) != 3 {
		t.Fatalf("sites %+v %v", sites.Items, err)
	}
	var reported []string
	for _, s := range sites.Items {
		for _, p := range s.Points {
			if p.Availability != nil {
				reported = append(reported, s.ID)
			}
		}
	}
	if !slices.Equal(reported, []string{"charge_alpha:a1", "charge_beta:g1", "charge_beta:g2"}) {
		t.Errorf("sites with a reported status: %v", reported)
	}
	for _, id := range []string{"charge_alpha:a1", "charge_beta:g1", "charge_beta:g2"} {
		site, err := placesService(st).ChargingSite(ctx, k, id, time.Hour)
		if err != nil || len(site.Items) != 1 || len(site.Items[0].Points) != 1 || site.Items[0].Points[0].Availability == nil {
			t.Errorf("watch of %s: %+v %v", id, site.Items, err)
		}
	}
}
