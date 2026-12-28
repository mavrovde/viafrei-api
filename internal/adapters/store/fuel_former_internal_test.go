package store

import (
	"strings"
	"testing"
)

// Exactly one statement reads the earlier fuel addresses, one row by the whole
// primary key; the list of a kind's earlier addresses is read by none (ruling
// 2026-12-28, C1, C3).
func TestOneStatementReadsTheEarlierFuelAddresses(t *testing.T) {
	const table = "energy_page_slug_history"
	for _, st := range namedList() {
		reads := strings.Count(st.SQL, table)
		charging := strings.Count(st.SQL, table+" h where h.kind = 'charging'") + strings.Count(st.SQL, table+" l where l.kind = 'charging'")
		if st.Name == fuelSlugFormer.Name {
			if reads != 1 || strings.Count(st.SQL, table+" h where h.kind = 'fuel' and h.slug = $1::text\n") != 1 || !strings.HasSuffix(st.SQL, "limit 1") || st.Types[0] != "text" {
				t.Errorf("%s does not read one row by the primary key:\n%s", st.Name, st.SQL)
			}
			continue
		}
		if reads != charging {
			t.Errorf("%s reads %s %d times, %d of them charging alone", st.Name, table, reads, charging)
		}
	}
}
