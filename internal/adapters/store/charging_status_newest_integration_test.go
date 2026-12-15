//go:build integration

package store_test

import (
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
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
		   ('afir_alpha', 'a', 'site', 1, null, null, null), ('afir_zeta', 'z', 'status', null, null, 900, 3600),
		   ('afir_beta', 'b', 'status', null, null, 900, 3600), ('afir_other', 'o', 'status', null, null, 900, 3600)`,
	}
	for i := 1; i <= 8; i++ {
		id := fmt.Sprint(i)
		rows = append(rows, placeSite("afir_alpha", "n"+id, "Lader "+id, "Alpha", "", "", "", "", "", fmt.Sprintf("70.00%d", i)),
			placePoint("afir_alpha", "n"+id, "n"+id+"k", "XX*NEW*E"+id, "iec62196T2", "22", "", "", ""))
	}
	return append(rows,
		tickOf("afir_zeta", "XX*NEW*E1", "AVAILABLE", "20 minutes", ""), tickOf("afir_zeta", "XX*NEW*E1", "CHARGING", "10 minutes", ""),
		tickOf("afir_zeta", "XX*NEW*E2", "AVAILABLE", "10 minutes", ""), tickOf("afir_zeta", "XX*NEW*E2", "CHARGING", "2 minutes", ""),
		tickOf("afir_zeta", "XX*NEW*E3", "AVAILABLE", "10 minutes", ""),
		tickOf("afir_zeta", "XX*NEW*E3", "CHARGING", "7 minutes", "restrictedToNonCommercialUse"),
		tickOf("afir_zeta", "XX*NEW*E4", "AVAILABLE", "10 minutes", ""), tickOf("afir_beta", "XX*NEW*E4", "CHARGING", "8 minutes", ""),
		tickOf("afir_beta", "XX*NEW*E4", "AVAILABLE", "1 minute", ""),
		tickOf("afir_zeta", "XX*NEW*E5", "AVAILABLE", "10 minutes", ""), tickOf("afir_other", "XX*NEW*E5", "CHARGING", "1 minute", ""),
		`insert into public.charging_point_status_newest (evse_id, observed_at, source_feed, status)
		 values ('XX*NEW*E6', '2000-01-01T00:00:00Z', 'afir_zeta', 'AVAILABLE')`,
		tickOf("afir_zeta", "XX*NEW*E7", "AVAILABLE", "3 minutes", "restrictedToNonCommercialUse"),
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
	fams := []string{"afir_alpha", "afir_zeta", "afir_beta"}
	now := time.Now()
	ring := func(at time.Time, id string) []any {
		return []any{70.0, -30.0, fams, 10000.0, nil, 0.0, int64(50), at, nil, 0.0, nil, false, nil, id}
	}
	var statuses, nexts int
	for _, at := range []time.Time{now.Add(-5 * time.Minute), now.Add(-15 * time.Minute), now, now.Add(-30 * time.Minute)} {
		for _, r := range []struct {
			byID, slugs bool
			id          string
		}{{false, false, ""}, {false, true, ""}, {true, false, "afir_alpha:n4"}, {true, true, "afir_alpha:n2"}} {
			got, err := store.ChargingRows(ctx, st, r.byID, r.slugs, false, ring(at, r.id)...)
			if err != nil {
				t.Fatal(err)
			}
			want, err := store.ChargingRows(ctx, st, r.byID, r.slugs, true, ring(at, r.id)...)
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
	got, err := store.ChargingRows(ctx, st, false, false, false, ring(now.Add(-5*time.Minute), "")...)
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
