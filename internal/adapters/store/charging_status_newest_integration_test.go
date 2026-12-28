//go:build integration

package store_test

import (
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// tickOf is a status report of the point evse by the status source src,
// age old, open or under the confidentiality conf.
func tickOf(src, evse, status, age, conf string) string {
	c := "null"
	if conf != "" {
		c = "'" + conf + "'"
	}
	return `insert into public.charging_point_status (observed_at, evse_id, source_feed, raw, status, confidentiality)
values (now() - interval '` + age + `', '` + evse + `', '` + src + `', '{}', '` + status + `', ` + c + `)`
}

// Each point a site of its own, one case of the newest reports each: all
// open and at or before the time asked (the newest rows answer), one after
// it, a confidential newest, a newer one of a second source, a newer one of
// a source the key does not hold, a newest row whose ticks retention
// dropped, only a confidential later report, and none.
var newestStatusSeed = func() []string {
	rows := []string{
		`select vf_test.ensure_day('public.charging_point_status', now())`,
		`insert into public.charging_feed_register (feed_key, source_id, role, site_rank, twin_radius_m, stale_after_s, statement_max_age_s) values
		   ('charge_alpha', 'a', 'site', 1, null, null, null), ('charge_zeta', 'z', 'status', null, null, 900, 3600),
		   ('charge_beta', 'b', 'status', null, null, 900, 3600), ('afir_other', 'o', 'status', null, null, 900, 3600)`,
	}
	for i := 1; i <= 8; i++ {
		id := fmt.Sprint(i)
		rows = append(rows, placeSite("charge_alpha", "n"+id, "Lader "+id, "Alpha", "", "", "", "", "", fmt.Sprintf("70.00%d", i)),
			placePoint("charge_alpha", "n"+id, "n"+id+"k", "XX*NEW*E"+id, "iec62196T2", "22", "", "", ""))
	}
	return append(rows,
		tickOf("charge_zeta", "XX*NEW*E1", "AVAILABLE", "20 minutes", ""), tickOf("charge_zeta", "XX*NEW*E1", "CHARGING", "10 minutes", ""),
		tickOf("charge_zeta", "XX*NEW*E2", "AVAILABLE", "10 minutes", ""), tickOf("charge_zeta", "XX*NEW*E2", "CHARGING", "2 minutes", ""),
		tickOf("charge_zeta", "XX*NEW*E3", "AVAILABLE", "10 minutes", ""),
		tickOf("charge_zeta", "XX*NEW*E3", "CHARGING", "7 minutes", "restrictedToNonCommercialUse"),
		tickOf("charge_zeta", "XX*NEW*E4", "AVAILABLE", "10 minutes", ""), tickOf("charge_beta", "XX*NEW*E4", "CHARGING", "8 minutes", ""),
		tickOf("charge_beta", "XX*NEW*E4", "AVAILABLE", "1 minute", ""),
		tickOf("charge_zeta", "XX*NEW*E5", "AVAILABLE", "10 minutes", ""), tickOf("afir_other", "XX*NEW*E5", "CHARGING", "1 minute", ""),
		`insert into public.charging_point_status_newest (evse_id, observed_at, source_feed, status)
		 values ('XX*NEW*E6', '2000-01-01T00:00:00Z', 'charge_zeta', 'AVAILABLE')`,
		tickOf("charge_zeta", "XX*NEW*E7", "AVAILABLE", "3 minutes", "restrictedToNonCommercialUse"),
	)
}()

// The charging reads take a point's status at the time asked, and the next
// report after it, from the newest reports where those answer, and from the
// ticks where a newest report is later or confidential: row for row what
// the reads over the ticks alone answer.
func TestTheChargingStatusFromTheNewestReportsIsTheTicksStatus(t *testing.T) {
	req.Covers(t, "FR-ENERGY-001", "FR-ENERGY-004")
	st, _ := private(t, newestStatusSeed...)
	ctx := bounded(t)
	fams := []string{"charge_alpha", "charge_zeta", "charge_beta"}
	now := time.Now()
	ring := func(at time.Time, id string, slugs bool) []any {
		return []any{70.0, -30.0, fams, 10000.0, nil, 0.0, int64(50), at, nil, 0.0, nil, false, nil, id, slugs, nil}
	}
	var statuses, nexts int
	for _, at := range []time.Time{now.Add(-5 * time.Minute), now.Add(-15 * time.Minute), now, now.Add(-30 * time.Minute)} {
		for _, r := range []struct {
			byID, slugs bool
			id          string
		}{{false, false, ""}, {false, true, ""}, {true, false, "charge_alpha:n4"}, {true, true, "charge_alpha:n2"}} {
			got, err := store.ChargingRows(ctx, st, false, ring(at, r.id, r.slugs)...)
			if err != nil {
				t.Fatal(err)
			}
			want, err := store.ChargingRows(ctx, st, true, ring(at, r.id, r.slugs)...)
			if err != nil {
				t.Fatal(err)
			}
			if len(got) == 0 || !reflect.DeepEqual(got, want) {
				t.Errorf("at %s %+v:\n got %v\nwant %v", at.Format(time.TimeOnly), r, got, want)
			}
			for _, row := range got {
				if row[11] != nil {
					statuses++
				}
				if row[14] != nil {
					nexts++
				}
			}
		}
	}
	// The ring five minutes ago: E1 to E5 carry a status, E2 and E4 a later
	// report; E6's newest row has no tick left, E7's only report is
	// confidential, E8 has none.
	got, err := store.ChargingRows(ctx, st, false, ring(now.Add(-5*time.Minute), "", false)...)
	if err != nil || len(got) != 8 {
		t.Fatalf("ring: %v %v", got, err)
	}
	wantState := []any{"occupied", "available", "available", "occupied", "available", nil, nil, nil}
	for i, row := range got {
		if row[11] != wantState[i] || (row[14] != nil) != (i == 1 || i == 3) {
			t.Errorf("point %v: %v as of %v, next %v", row[8], row[11], row[12], row[14])
		}
	}
	if statuses == 0 || nexts == 0 {
		t.Errorf("the cases read %d statuses and %d later reports", statuses, nexts)
	}
}

// A point's status carries the time its source states, its publication's,
// else its record's, beside the receipt, from the newest reports and from the
// ticks alike; the site carries the publication it was read from.
func TestAChargingStatusCarriesItsSourcesTime(t *testing.T) {
	req.Covers(t, "FR-ENERGY-004")
	now := time.Now().UTC().Truncate(time.Second)
	received, published, changed := now.Add(-time.Minute), now.Add(-5*time.Minute), now.Add(-9*time.Minute)
	rows := append([]string{}, newestStatusSeed[:2]...)
	quoted := func(at *time.Time) string {
		if at == nil {
			return "null"
		}
		return "'" + at.Format(time.RFC3339) + "'"
	}
	want := map[string]*time.Time{"XX*TIM*E1": &published, "XX*TIM*E2": &changed, "XX*TIM*E3": nil}
	for i, c := range []struct{ source, record *time.Time }{{&published, &changed}, {nil, &changed}, {nil, nil}} {
		id := fmt.Sprint(i + 1)
		rows = append(rows, placeSite("charge_alpha", "t"+id, "Lader "+id, "Alpha", "", "", "", "", "2026-07-01T00:00:16Z", "70.00"+id),
			placePoint("charge_alpha", "t"+id, "t"+id+"k", "XX*TIM*E"+id, "iec62196T2", "22", "", "", ""),
			`insert into public.charging_point_status (observed_at, evse_id, source_feed, raw, status, feed_ts, last_updated) values ('`+
				received.Format(time.RFC3339)+`', 'XX*TIM*E`+id+`', 'charge_zeta', '{}', 'AVAILABLE', `+quoted(c.source)+`, `+quoted(c.record)+`)`,
			// A later report sends the read at an earlier time to the ticks.
			`insert into public.charging_point_status (observed_at, evse_id, source_feed, raw, status) values ('`+
				now.Add(time.Minute).Format(time.RFC3339)+`', 'XX*TIM*E`+id+`', 'charge_zeta', '{}', 'CHARGING')`)
	}
	read := func(st *store.Store) {
		t.Helper()
		sites, _, _, _, err := st.ChargingNear(bounded(t), energy.Query{At: geo.Point{Lat: 70, Lon: -30}, RadiusM: 10000, Access: energy.FilterAll, Limit: 10},
			[]string{"charge_alpha", "charge_zeta"}, now)
		if err != nil || len(sites) != 3 {
			t.Fatalf("%v %v", sites, err)
		}
		for _, s := range sites {
			if s.SourceVersion == nil || *s.SourceVersion != "2026-07-01T00:00:16Z" {
				t.Errorf("%s: publication %v", s.ID, s.SourceVersion)
			}
			p := s.Points[0]
			a, w := p.Availability, want[p.ID]
			if a == nil || a.State != energy.StateAvailable || !a.ObservedAt.Equal(received) ||
				(a.StatedAt == nil) != (w == nil) || w != nil && !a.StatedAt.Equal(*w) {
				t.Errorf("%s: %+v, want the source's time %v", p.ID, a, w)
			}
		}
	}
	ticks, _ := private(t, rows...)
	read(ticks)
	var only []string
	for i, r := range rows {
		if i < 2 || (i-2)%4 != 3 {
			only = append(only, r)
		}
	}
	newest, _ := private(t, only...)
	read(newest)
}
