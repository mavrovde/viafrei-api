package store

import (
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// TestTheLorryReadsAskWhatTheProcessKnows: which sources have rows in the city
// network is known from the register, so its statement takes them ($7) and
// scans no table for each source to find out; and no network's statement
// compares the ledger of runs with the array of families, whose generic plan
// is estimated far above a custom one, so that Postgres plans every call.
func TestTheLorryReadsAskWhatTheProcessKnows(t *testing.T) {
	for _, n := range roads.LorryPlaceNetworks {
		sql := lorryPlace[n].SQL
		if strings.Contains(sql, "exists (select from lorry_") {
			t.Errorf("%s asks the table which sources have rows", n)
		}
		if strings.Contains(sql, "feed_key = any(") || !strings.Contains(sql, "order by r.finished_at desc limit 1") {
			t.Errorf("%s reads the runs of every family at once", n)
		}
		if strings.Contains(sql, "unnest($") {
			t.Errorf("%s lets a custom plan count the families the generic one cannot", n)
		}
		if takes := strings.Contains(sql, "$7::text[]"); takes != (n == roads.LorryCityNetwork) || takes != (len(lorryPlace[n].Types) == 7) {
			t.Errorf("%s takes the network's families: %v, types %v", n, takes, lorryPlace[n].Types)
		}
	}
}
