package store

import (
	"regexp"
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

// A withdrawn filling station is in no list, nearby answer, page list or road
// answer (ruling 2026-12-28, F8): every statement that reads the stations
// leaves the withdrawn ones out, but for those named here.
func TestNoStatementListsAWithdrawnFuelStation(t *testing.T) {
	except := map[string]string{
		"api_fuel_slug_former f":   "says that the station of one address is withdrawn",
		"api_fuel_withdrawn f":     "the last facts for the station's own page",
		"api_road_facts_kinds s":   "whether a family has stations at all, none named",
		"api_road_facts_objects f": "the names of the stations its arm s chose",
	}
	table := regexp.MustCompile(`(?i)\bfuel_stations(?:_live)?\s+(?:as\s+)?([a-z_]+)`)
	seen := 0
	for _, st := range namedList() {
		sql := strings.ToLower(st.SQL)
		for _, m := range table.FindAllStringSubmatch(sql, -1) {
			seen++
			key := st.Name + " " + m[1]
			filtered := strings.Contains(sql, m[1]+".deleted_at is null")
			if _, ok := except[key]; ok {
				delete(except, key)
				continue
			}
			if !filtered {
				t.Errorf("%s reads withdrawn filling stations as %s", st.Name, m[1])
			}
		}
	}
	if seen < 10 || len(except) != 0 {
		t.Errorf("%d reads of the stations seen, exceptions not met: %v", seen, except)
	}
}
