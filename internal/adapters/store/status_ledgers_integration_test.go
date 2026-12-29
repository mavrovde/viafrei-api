//go:build integration

package store_test

import (
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
)

// The ledgers of the status table a source's row may stand in, one a loader.
const newLoader, oldLoader = "feed", "ingest"

// A source that moved from one loader to another has a status row of each:
// the one it left is confirmed no more. Its freshness, its interval and its
// version are those of the row confirmed last, whichever ledger has it, and
// a row that was never confirmed counts only alone.
func TestASourceOfTwoLedgersHasTheStatusConfirmedLast(t *testing.T) {
	// The platform took every row of a source, and the longest interval.
	store.UnknownToThePlatform(t)
	_, cp := private(t)
	var fam string
	ownerOf(t, cp, `select s.source_ref from public.contract_sources s
 where s.cadence_s is null and s.publisher_name is not null and s.licence_code !~* '^pending'
   and not exists (select from public.contract_source_rules k where k.excluded and s.source_ref ~ k.pattern)
   and not exists (select from control.family_status_sources f where f.family = s.source_ref or f.key = s.source_ref)
 order by s.source_ref limit 1`, &fam)
	roadSources := ""
	for _, s := range store.NamedStatements() {
		if s.Name == "api_road_sources" {
			roadSources = s.SQL
		}
	}
	old := time.Now().UTC().Add(-50 * time.Hour).Truncate(time.Second)
	fresh := old.Add(49 * time.Hour)
	plant := func(ledger string, at *time.Time) {
		t.Helper()
		v := "null, null"
		if at != nil {
			v = "'" + at.Format(time.RFC3339) + "', '" + at.Format(time.RFC3339) + "'"
		}
		ownerExec(t, cp, `insert into control.feed_state (ledger, key, last_success_at, last_changed_at, updated_at, cadence_s)
values ('`+ledger+`', '`+fam+`', `+v+`, now(), `+map[string]string{newLoader: "300", oldLoader: "7200"}[ledger]+`)`)
	}
	for _, c := range []struct {
		name       string
		one, other *time.Time
		want       time.Time
		stale      time.Duration
	}{
		{"moved to the one ledger", &fresh, &old, fresh, 900 * time.Second},
		{"moved to the other ledger", &old, &fresh, fresh, 6 * time.Hour},
		{"the one row never confirmed", nil, &old, old, 6 * time.Hour},
		{"the other row never confirmed", &old, nil, old, 900 * time.Second},
	} {
		t.Run(c.name, func(t *testing.T) {
			ownerExec(t, cp, `delete from control.feed_state where key = '`+fam+`'`)
			plant(newLoader, c.one)
			plant(oldLoader, c.other)
			for form, st := range map[string]*store.Store{"split": storeWith(t, cp.ReaderURL, splitRead), "one": storeWith(t, cp.ReaderURL, oneStatement)} {
				got, err := st.Provenance(bounded(t), []string{fam}, "en")
				if err != nil || len(got) != 1 {
					t.Fatalf("%s: %+v %v", form, got, err)
				}
				if p := got[0]; p.DataAsOf == nil || !p.DataAsOf.Equal(c.want) || p.StaleAfter != c.stale {
					t.Errorf("%s: data of %v, stale after %v; want %v and %v", form, p.DataAsOf, p.StaleAfter, c.want, c.stale)
				}
			}
			var rows int
			ownerOf(t, cp, `select count(*) from (`+strings.ReplaceAll(roadSources, "$1", "array['"+fam+"']")+`) r`, &rows)
			if rows != 1 {
				t.Errorf("the road sources give the source %d rows, want 1", rows)
			}
		})
	}
}
