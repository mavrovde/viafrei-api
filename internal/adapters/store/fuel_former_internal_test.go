package store

import (
	"maps"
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
	// The reads that leave them in, how many a statement and alias.
	except := map[string]int{
		"api_fuel_slug_former f":   1, // says that the station of one address is withdrawn
		"api_fuel_withdrawn f":     1, // the last facts for the station's own page
		"api_fuel_summary s":       1, // the words of the stations its arm fresh chose
		"api_road_facts_kinds s":   1, // whether a family has stations at all, none named
		"api_road_facts_objects f": 1, // the names of the stations its arm s chose
	}
	seen := 0
	for _, st := range namedList() {
		for alias, open := range fuelStationReads(st.SQL) {
			seen++
			key := st.Name + " " + alias
			if open != except[key] {
				t.Errorf("%s: %d reads leave the withdrawn filling stations in, want %d", key, open, except[key])
			}
			delete(except, key)
		}
	}
	if seen < 10 || len(except) != 0 {
		t.Errorf("%d reads of the stations seen, exceptions not met: %v", seen, except)
	}
}

var (
	fuelStationsRead = regexp.MustCompile(`\bfuel_stations(?:_live)?\s+(?:as\s+)?([a-z_]+)`)
	nextArm          = regexp.MustCompile(`\b(?:union|intersect|except)\b`)
)

// fuelStationReads are the aliases sql reads the filling stations by, each with
// how many of its reads leave the withdrawn ones in: a read leaves them out by a
// condition of its own select, not by one on another table's same alias in
// another select.
func fuelStationReads(sql string) map[string]int {
	sql, out := strings.ToLower(sql), map[string]int{}
	for _, m := range fuelStationsRead.FindAllStringSubmatchIndex(sql, -1) {
		alias := sql[m[2]:m[3]]
		left := 1
		if regexp.MustCompile(`\b` + alias + `\.deleted_at is null\b`).MatchString(ownSelect(sql[m[1]:])) {
			left = 0
		}
		out[alias] += left
	}
	return out
}

// ownSelect is what follows in the select sql goes on in: up to its closing
// parenthesis or the next arm of its union, what stands in parentheses left out.
func ownSelect(sql string) string {
	var b strings.Builder
	depth := 0
	for _, r := range sql {
		switch r {
		case '(':
			depth++
		case ')':
			depth--
		default:
			if depth == 0 {
				b.WriteRune(r)
			}
		}
		if depth < 0 {
			break // the select ends here
		}
	}
	own := b.String()
	if at := nextArm.FindStringIndex(own); at != nil {
		own = own[:at[0]]
	}
	return own
}

func TestAReadOfTheFuelStationsIsJudgedByItsOwnCondition(t *testing.T) {
	for sql, want := range map[string]map[string]int{
		`select 1 from fuel_stations f where f.id = lower($1) and f.deleted_at is null`:                                      {"f": 0},
		`select 1 from p join public.fuel_stations AS s on s.deleted_at IS NULL and s.id = p.id`:                             {"s": 0},
		`select 1 from fuel_stations f where exists (select 1 from fuel_price_latest f where f.deleted_at is null)`:          {"f": 1},
		`select (select 1 from fuel_stations f where f.id = 'a') from fuel_price_latest f where f.deleted_at is null`:        {"f": 1},
		`select 1 from fuel_stations s where s.id = 'a' union all select 1 from charging_sites s where s.deleted_at is null`: {"s": 1},
		`select 1 from fuel_stations s where s.deleted_at is null union all select 1 from fuel_stations s where s.id = 'a'`:  {"s": 1},
		`select 1 from fuel_stations f join fuel_price_latest lf on lf.deleted_at is null`:                                   {"f": 1},
		`select 1 from fuel_stations f where f.deleted_at is not null`:                                                       {"f": 1},
		`select 1 from fuel_price_latest f where f.deleted_at is null`:                                                       {},
	} {
		if got := fuelStationReads(sql); !maps.Equal(got, want) {
			t.Errorf("%s: %v, want %v", sql, got, want)
		}
	}
}
