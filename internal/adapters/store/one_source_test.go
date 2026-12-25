package store

import (
	"regexp"
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// TestANearestReadAsksForTheTablesSourceFirst: every statement that walks a
// table of one source by distance, or tests it against an area, and keeps the
// rows of the families' sources alone asks first whether the families hold
// that source (ofFamilies): else it walks the whole index for families that
// do not.
func TestANearestReadAsksForTheTablesSourceFirst(t *testing.T) {
	req.Covers(t, "NFR-PERF-001")
	walks := regexp.MustCompile(`<->|st_intersects`)
	checked := 0
	for _, s := range namedList() {
		if !walks.MatchString(s.SQL) {
			continue
		}
		for _, table := range oneSource {
			for _, m := range regexp.MustCompile(`from `+table+` (\w+)`).FindAllStringSubmatch(s.SQL, -1) {
				if m[1] == "z" || !strings.Contains(s.SQL, m[1]+".source_id = any(") {
					continue
				}
				checked++
				filters := strings.Count(s.SQL, m[1]+".source_id = any(")
				if asks := strings.Count(s.SQL, sourceOfTable(table)+" = any("); asks == 0 || !strings.Contains(s.SQL, "and "+m[1]+".source_id = any(") || asks < filters {
					t.Errorf("%s reads %s by distance and does not ask for its source first: use ofFamilies", s.Name, table)
				}
			}
		}
	}
	if checked < 8 {
		t.Errorf("only %d reads were checked: the test looks past them", checked)
	}
}
