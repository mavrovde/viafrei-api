package store

import (
	"regexp"
	"strings"
	"testing"
)

// TestOneStatementServesEveryChargingRead (#337 AC1): the ring, the one
// site and the page slugs are one named statement; the ring is read once,
// only without a site ($14 empty), for its sites and its total, and only
// the kept sites are read whole; the site's branch runs only with one, and
// the pages are read only under $15.
func TestOneStatementServesEveryChargingRead(t *testing.T) {
	st := chargingNear
	if st.Name != "api_charging_near" || len(st.Types) != 16 || st.Types[13] != "text" || st.Types[14] != "bool" || st.Types[15] != "timestamptz" {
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
		"the site by its key":     p14 + ` <> '' and c\.source_feed = any\(array\[split_part\(` + p14,
		"the pages under $15":     `k\s+where \(\(select \$15::bool\)::bool\)::boolean\)`,
		"the ring read once":      `ring as materialized \(`, //nolint:misspell // the SQL keyword
		"the total of the ring":   `then \(select count\(\*\)::int from ring r\)`,
		"the kept sites only":     `fetch first \(\(select \$7::bigint\)::bigint\) rows with ties\) k\s+join`,
		"the register's pairs":    `pairs as materialized \(\s+select r\.feed_key status_feed, r\.points_from master_feed\s+from charging_feed_register r`, //nolint:misspell // the SQL keyword
		"the provider's id":       `select p\.provider_point_id, pr\.status_feed, 1\s+from pairs pr\s+where pr\.master_feed = p\.source_feed and p\.provider_point_id <> p\.point_id\s+union all`,
		"a twin's status source":  `join charging_points h on h\.source_feed = pr\.master_feed and h\.provider_point_id = p\.provider_point_id`,
		"the fixed tiebreak":      `order by o\.observed_at desc, o\.ord, o\.source_ref\s+limit 1\) o on true`,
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
// filter reads that (the register's pairs, the ring, the site's branch, the site's total, the
// two status laterals and the next report): an inline match is an init plan of its
// own, about 1.5 ms with a key's families, each time it is written.
//
//nolint:misspell // materialized is the SQL keyword
func TestTheChargingReadMatchesTheFamiliesOnce(t *testing.T) {
	st := chargingNear
	if n, m := strings.Count(st.SQL, "x(f)"), strings.Count(st.SQL, "from fams fm"); n != 1 || m != 8 ||
		!strings.Contains(st.SQL, "with fams as materialized (") {
		t.Errorf("%d rule matches, %d filters on fams", n, m)
	}
}
