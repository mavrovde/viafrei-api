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
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// Each point a site of its own, of the site source charge_alpha, whose
// status source by the register is charge_zeta (charge_beta speaks for no
// site source). One case of the status key each: a report filed under the
// provider's id by the paired source, one by the unpaired source, a point
// whose provider's id is its EVSE id, two reports under the provider's id
// around the time asked, a report under each key, and a point without a
// provider's id reported under its EVSE id by the unpaired source.
var providerKeySeed = func() []string {
	rows := []string{
		`select vf_test.ensure_day('public.charging_point_status', now())`,
		`insert into public.charging_feed_register (feed_key, source_id, role, site_rank, twin_radius_m, stale_after_s, statement_max_age_s, points_from) values
		   ('charge_alpha', 'a', 'site', 1, null, null, null, null), ('charge_zeta', 'z', 'status', null, null, 900, 3600, 'charge_alpha'),
		   ('charge_beta', 'b', 'status', null, null, 900, 3600, null)`,
	}
	provider := []string{"prv-1", "prv-2", "XX*PRV*E3", "prv-4", "prv-5", ""}
	for i, prv := range provider {
		id := fmt.Sprint(i + 1)
		rows = append(rows, placeSite("charge_alpha", "v"+id, "Lader "+id, "Alpha", "", "", "", "", "", "70.00"+id),
			placePoint("charge_alpha", "v"+id, "v"+id+"k", "XX*PRV*E"+id, "iec62196T2", "22", "", "", ""))
		if prv != "" {
			rows = append(rows, `update public.charging_points set provider_point_id = '`+prv+`' where source_feed = 'charge_alpha' and point_key = 'v`+id+`k'`)
		}
	}
	return append(rows,
		tickOf("charge_zeta", "prv-1", "AVAILABLE", "10 minutes", ""),
		tickOf("charge_beta", "prv-2", "AVAILABLE", "10 minutes", ""),
		tickOf("charge_zeta", "XX*PRV*E3", "CHARGING", "10 minutes", ""),
		tickOf("charge_zeta", "prv-4", "AVAILABLE", "10 minutes", ""), tickOf("charge_zeta", "prv-4", "CHARGING", "2 minutes", ""),
		tickOf("charge_zeta", "XX*PRV*E5", "AVAILABLE", "10 minutes", ""), tickOf("charge_zeta", "prv-5", "CHARGING", "8 minutes", ""),
		tickOf("charge_beta", "XX*PRV*E6", "AVAILABLE", "10 minutes", ""),
	)
}()

// A status source that files its reports under the provider's own id of a
// point, where the point states an EVSE id apart, is the point's status in
// the charging read as it is in the place read: matched under the status
// source the register pairs with the point's site source, and under no
// other. The site's families then name the status source, which the answer
// credits.
func TestTheChargingStatusIsMatchedByTheProviderPointIDOfTheRegisterPair(t *testing.T) {
	req.Covers(t, "FR-ENERGY-001", "FR-ENERGY-004")
	st, _ := private(t, providerKeySeed...)
	ctx := bounded(t)
	fams := []string{"charge_alpha", "charge_zeta", "charge_beta"}
	now := time.Now()
	ring := func(at time.Time, fams []string, id string) []any {
		return []any{70.0, -30.0, fams, 10000.0, nil, 0.0, int64(50), at, nil, 0.0, nil, false, nil, id, false}
	}
	at := now.Add(-5 * time.Minute)
	got, err := store.ChargingRows(ctx, st, false, ring(at, fams, "")...)
	if err != nil || len(got) != 6 {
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
	}
	for i, row := range got {
		w := want[i]
		if row[8] != fmt.Sprintf("XX*PRV*E%d", i+1) || row[11] != w.state || row[13] != w.family || (row[14] != nil) != w.next {
			t.Errorf("point %v: %v by %v, next %v; want %v by %v, next %v", row[8], row[11], row[13], row[14], w.state, w.family, w.next)
		}
	}
	// The newest reports answer what the ticks alone answer, at every time
	// and by the site's key.
	for _, when := range []time.Time{at, now, now.Add(-9 * time.Minute), now.Add(-30 * time.Minute)} {
		for _, id := range []string{"", "charge_alpha:v1", "charge_alpha:v4", "charge_alpha:v5"} {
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
}
