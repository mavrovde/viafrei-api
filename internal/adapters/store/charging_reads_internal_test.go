package store

import (
	"strings"
	"testing"
)

// TestOnlyTheSitesChargingReadsReadPages: the reads without slugs (every key
// but the site's) read no page slug and keep the statement names they had
// before the slugs; the site's reads are statements of their own that do.
func TestOnlyTheSitesChargingReadsReadPages(t *testing.T) {
	for r, want := range map[chargingRead]string{
		{false, false}: "api_charging_near", {true, false}: "api_charging_by_id",
		{false, true}: "api_charging_near_pages", {true, true}: "api_charging_by_id_pages",
	} {
		st := chargingReads[r]
		pages := strings.Contains(st.SQL, "energy_page_slugs") && strings.Contains(st.SQL, "left join pages g")
		if st.Name != want || pages != r.slugs || !r.slugs && strings.Contains(st.SQL, "pages") {
			t.Errorf("%+v: %s, reads pages %v", r, st.Name, pages)
		}
		if geom := strings.Contains(st.SQL, "c.city, c.geom,") || strings.Contains(st.SQL, "n.city, n.geom,"); geom != r.slugs {
			t.Errorf("%+v: carries the geometry for the page slug %v", r, geom)
		}
	}
}

// TestTheChargingReadsMatchTheFamiliesOnce: each charging read matches the
// families $3 against their source rules once, in its fams, and every family
// filter reads that: an inline match is an init plan of its own, about
// 1.5 ms with a key's families, each time it is written.
//
//nolint:misspell // materialized is the SQL keyword
func TestTheChargingReadsMatchTheFamiliesOnce(t *testing.T) {
	for r, st := range chargingReads {
		if n, m := strings.Count(st.SQL, "x(f)"), strings.Count(st.SQL, "from fams fm"); n != 1 || m != 6 ||
			!strings.Contains(st.SQL, "with fams as materialized (") {
			t.Errorf("%+v: %d rule matches, %d filters on fams", r, n, m)
		}
	}
}
