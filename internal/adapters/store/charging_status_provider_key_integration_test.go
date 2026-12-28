//go:build integration

package store_test

import (
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// providerTwin is a provider's point id in the UUID spelling, held by a
// point of each of the two site sources.
const providerTwin = "0a0a0a0a-0000-4000-8000-00000000000b"

// providerKeyPoints are the points of providerKeySeed, each a site of its
// own, in the ring's order: its site source and its provider's id ("" for
// none); its EVSE id is XX*PRV*E and its number.
var providerKeyPoints = []struct{ feed, provider string }{
	{"charge_alpha", "prv-1"}, {"charge_alpha", "prv-2"}, {"charge_alpha", "XX*PRV*E3"}, {"charge_alpha", "prv-4"},
	{"charge_alpha", "prv-5"}, {"charge_alpha", ""}, {"charge_alpha", "prv-7"}, {"charge_gamma", "prv-7"},
	{"charge_alpha", "prv-9"}, {"charge_alpha", providerTwin}, {"charge_gamma", providerTwin},
}

// The site sources charge_alpha and charge_gamma, whose status sources by
// the register are charge_zeta and charge_delta (charge_beta speaks for no
// site source). One case of the status key each: a report filed under the
// provider's id by the paired source, one by the unpaired source, a point
// whose provider's id is its EVSE id, two reports under the provider's id
// around the time asked, a report under each key, a point without a
// provider's id reported under its EVSE id by the unpaired source, one
// provider's id that is no UUID at a point of each site source, each
// reported by its own status source, two reports of one instant under the
// two keys, and one provider's UUID at a point of each site source,
// reported by the second's status source alone.
var providerKeySeed = func() []string {
	rows := []string{
		`select vf_test.ensure_day('public.charging_point_status', now())`,
		`insert into public.charging_feed_register (feed_key, source_id, role, site_rank, twin_radius_m, stale_after_s, statement_max_age_s, points_from) values
		   ('charge_alpha', 'a', 'site', 1, null, null, null, null), ('charge_zeta', 'z', 'status', null, null, 900, 3600, 'charge_alpha'),
		   ('charge_gamma', 'g', 'site', 2, null, null, null, null), ('charge_delta', 'd', 'status', null, null, 900, 3600, 'charge_gamma'),
		   ('charge_beta', 'b', 'status', null, null, 900, 3600, null)`,
	}
	for i, p := range providerKeyPoints {
		id := fmt.Sprint(i + 1)
		rows = append(rows, placeSite(p.feed, "v"+id, "Lader "+id, "Alpha "+id, "", "", "", "", "", fmt.Sprintf("70.%03d", i+1)),
			placePoint(p.feed, "v"+id, "v"+id+"k", "XX*PRV*E"+id, "iec62196T2", "22", "", "", ""))
		if p.provider != "" {
			rows = append(rows, `update public.charging_points set provider_point_id = '`+p.provider+`' where source_feed = '`+p.feed+`' and point_key = 'v`+id+`k'`)
		}
	}
	return append(rows,
		tickOf("charge_zeta", "prv-1", "AVAILABLE", "10 minutes", ""),
		tickOf("charge_beta", "prv-2", "AVAILABLE", "10 minutes", ""),
		tickOf("charge_zeta", "XX*PRV*E3", "CHARGING", "10 minutes", ""),
		tickOf("charge_zeta", "prv-4", "AVAILABLE", "10 minutes", ""), tickOf("charge_zeta", "prv-4", "CHARGING", "2 minutes", ""),
		tickOf("charge_zeta", "XX*PRV*E5", "AVAILABLE", "10 minutes", ""), tickOf("charge_zeta", "prv-5", "CHARGING", "8 minutes", ""),
		tickOf("charge_beta", "XX*PRV*E6", "AVAILABLE", "10 minutes", ""),
		tickOf("charge_zeta", "prv-7", "AVAILABLE", "10 minutes", ""), tickOf("charge_delta", "prv-7", "CHARGING", "9 minutes", ""),
		// One statement, one instant: the report under the EVSE id and the
		// one under the provider's id.
		`insert into public.charging_point_status (observed_at, evse_id, source_feed, raw, status)
		 select now() - interval '10 minutes', k.id, k.src, '{}', k.status
		 from (values ('prv-9', 'charge_zeta', 'CHARGING'), ('XX*PRV*E9', 'charge_beta', 'AVAILABLE')) k(id, src, status)`,
		tickOf("charge_delta", providerTwin, "CHARGING", "10 minutes", ""),
	)
}()

// A status source that files its reports under the provider's own id of a
// point, where the point states an EVSE id apart, is the point's status in
// the charging read as it is in the place read: matched under the status
// source the register pairs with the point's site source, under the one
// paired with a twin's site source when the id is a UUID, and under no
// other. Two reports of one instant are told apart the same way by both
// reads. The site's families then name the status source, which the answer
// credits.
func TestTheChargingStatusIsMatchedByTheProviderPointIDOfTheRegisterPair(t *testing.T) {
	req.Covers(t, "FR-ENERGY-001", "FR-ENERGY-004")
	st, _ := private(t, providerKeySeed...)
	ctx := bounded(t)
	fams := []string{"charge_alpha", "charge_gamma", "charge_zeta", "charge_delta", "charge_beta"}
	now := time.Now()
	ring := func(at time.Time, fams []string, id string) []any {
		return []any{70.0, -30.0, fams, 10000.0, nil, 0.0, int64(50), at, nil, 0.0, nil, false, nil, id, false, nil}
	}
	at := now.Add(-5 * time.Minute)
	got, err := store.ChargingRows(ctx, st, false, ring(at, fams, "")...)
	if err != nil || len(got) != len(providerKeyPoints) {
		t.Fatalf("ring: %v %v", got, err)
	}
	want := []struct {
		state, family any
		next          bool
	}{
		{"available", "charge_zeta", false}, // under the provider's id, by the paired source
		{nil, nil, false},                   // under the provider's id, by a source paired with no site source
		{"occupied", "charge_zeta", false},  // the provider's id is the EVSE id: read once
		{"available", "charge_zeta", true},  // the report at the time asked, and the next after it
		{"occupied", "charge_zeta", false},  // the newer of the reports under the two keys
		{"available", "charge_beta", false}, // under the EVSE id, by any status source, as before
		{"available", "charge_zeta", false}, // one id, no UUID, at two site sources: its own source's report,
		{"occupied", "charge_delta", false}, // and the other point its own, neither the other's
		{"available", "charge_beta", false}, // one instant under two keys: the point's own key answers
		{"occupied", "charge_delta", false}, // a UUID held by a twin of another site source: the twin's report
		{"occupied", "charge_delta", false}, // the twin itself, by its own pair
	}
	for i, row := range got {
		w := want[i]
		if row[8] != fmt.Sprintf("XX*PRV*E%d", i+1) || row[11] != w.state || row[13] != w.family || (row[14] != nil) != w.next {
			t.Errorf("point %v: %v by %v, next %v; want %v by %v, next %v", row[8], row[11], row[13], row[14], w.state, w.family, w.next)
		}
	}
	// The newest reports answer what the ticks alone answer, at every time
	// and by the site's key.
	for _, when := range []time.Time{at, now, now.Add(-9*time.Minute - 30*time.Second), now.Add(-30 * time.Minute)} {
		ctx := bounded(t)
		for _, id := range []string{"", "charge_alpha:v4", "charge_alpha:v9", "charge_alpha:v10"} {
			newest, err := store.ChargingRows(ctx, st, false, ring(when, fams, id)...)
			if err != nil {
				t.Fatal(err)
			}
			ticks, err := store.ChargingRows(ctx, st, true, ring(when, fams, id)...)
			if err != nil {
				t.Fatal(err)
			}
			if len(newest) == 0 || !reflect.DeepEqual(newest, ticks) {
				t.Errorf("at %s %q:\n got %v\nwant %v", when.Format(time.TimeOnly), id, newest, ticks)
			}
		}
	}
	// A key that may not read the status source reads no status of it.
	ctx = bounded(t)
	without, err := store.ChargingRows(ctx, st, false, ring(at, []string{"charge_alpha", "charge_beta"}, "charge_alpha:v1")...)
	if err != nil || len(without) != 1 || without[0][11] != nil {
		t.Errorf("without the status source: %v %v", without, err)
	}
	// The site's own answer carries the report and names its source among
	// the families to credit.
	sites, _, _, _, err := st.ChargingNear(ctx, energy.Query{SiteID: "charge_alpha:v1", Access: energy.FilterAll, Limit: 1}, fams, now)
	if err != nil || len(sites) != 1 || len(sites[0].Points) != 1 {
		t.Fatalf("site: %+v %v", sites, err)
	}
	a := sites[0].Points[0].Availability
	if a == nil || a.State != energy.MapState("available") || a.Family != "charge_zeta" {
		t.Fatalf("availability: %+v", a)
	}
	if f := sites[0].Families(); !slices.Equal(f, []string{"charge_alpha", "charge_zeta"}) {
		t.Errorf("families to credit: %v", f)
	}
	// The place read names the same source for the same point: under the
	// provider's id, of the two reports of one instant, and by the twin.
	reg, err := st.ChargingRegister(ctx, fams)
	if err != nil {
		t.Fatal(err)
	}
	recs, err := st.ChargingPlaceRecords(ctx, energy.PlaceRead{At: geo.Point{Lat: 70, Lon: -30}, RadiusM: 10000, Scan: 50}, reg, now)
	if err != nil {
		t.Fatal(err)
	}
	place := map[string]string{}
	for _, r := range recs {
		for _, p := range r.Points {
			if p.EvseID != nil && p.StatusSource != nil && p.Status != nil {
				place[*p.EvseID] = *p.StatusSource + " " + *p.Status
			}
		}
	}
	for evse, w := range map[string]string{
		"XX*PRV*E1": "charge_zeta AVAILABLE", "XX*PRV*E7": "charge_zeta AVAILABLE", "XX*PRV*E8": "charge_delta CHARGING",
		"XX*PRV*E9": "charge_beta AVAILABLE",
	} {
		if place[evse] != w {
			t.Errorf("the place read, point %s: %q, want %q (all: %v)", evse, place[evse], w, place)
		}
	}
	// The twins are one point to the place read: whichever it keeps
	// carries the twin's report.
	if w := "charge_delta CHARGING"; place["XX*PRV*E10"] != w && place["XX*PRV*E11"] != w {
		t.Errorf("the place read, the twins: %v", place)
	}
}
