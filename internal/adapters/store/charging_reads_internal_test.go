package store

import (
	"regexp"
	"strings"
	"testing"
)

// TestOneStatementServesEveryChargingRead (#337 AC1): the ring, the one
// site and the page slugs are one named statement; the ring's branch runs
// only without a site ($14 empty), the site's only with one, and the pages
// are read only under $15.
func TestOneStatementServesEveryChargingRead(t *testing.T) {
	st := chargingNear
	if st.Name != "api_charging_near" || len(st.Types) != 15 || st.Types[13] != "text" || st.Types[14] != "bool" {
		t.Fatalf("%s %v", st.Name, st.Types)
	}
	for _, name := range []string{"api_charging_by_id", "api_charging_near_pages", "api_charging_by_id_pages"} {
		if _, ok := namedStmts[name]; ok {
			t.Errorf("%s is still a statement of its own", name)
		}
	}
	p14 := `\(\(select \$14::text\)::text\)::text`
	for what, re := range map[string]string{
		"the ring without a site": `st_dwithin\(c\.geom, here\.g, \(\(select \$4::float8\)::float8\)\) and ` + p14 + ` = ''`,
		"the site by its key":     p14 + ` <> '' and c\.source_feed = split_part\(` + p14,
		"the pages under $15":     `k\s+where \(\(select \$15::bool\)::bool\)::boolean\)`,
		"one branch after other":  `fetch first \(\(select \$7::bigint\)::bigint\) rows with ties\)\s+union all\s+\(`,
	} {
		if !regexp.MustCompile(re).MatchString(st.SQL) {
			t.Errorf("%s: not in the statement", what)
		}
	}
	if !strings.Contains(st.SQL, "energy_page_slugs") || !strings.Contains(st.SQL, "left join pages g") {
		t.Error("the page slug is not read")
	}
}

// TestTheChargingReadMatchesTheFamiliesOnce: the charging read matches the
// families $3 against their source rules once, in its fams, and every family
// filter reads that (both branches of near, the total, the two status
// laterals and the next report): an inline match is an init plan of its
// own, about 1.5 ms with a key's families, each time it is written.
//
//nolint:misspell // materialized is the SQL keyword
func TestTheChargingReadMatchesTheFamiliesOnce(t *testing.T) {
	st := chargingNear
	if n, m := strings.Count(st.SQL, "x(f)"), strings.Count(st.SQL, "from fams fm"); n != 1 || m != 7 ||
		!strings.Contains(st.SQL, "with fams as materialized (") {
		t.Errorf("%d rule matches, %d filters on fams", n, m)
	}
}
