package store

import (
	"regexp"
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// TestAReadOfATableOfOneSourceAsksForItFirst: every statement that keeps the
// rows of a table of one source by their families asks first whether the
// families hold that source (ofFamilies, heldBy), once for each such filter:
// else it reads its way through the table for families that hold none of it,
// whether it walks by distance, by area or by another column.
func TestAReadOfATableOfOneSourceAsksForItFirst(t *testing.T) {
	req.Covers(t, "NFR-PERF-001")
	checked := 0
	named := namedList()
	for _, table := range oneSource {
		read := regexp.MustCompile(`(?:from|join) ` + table + `\b(?: (\w+))?`)
		for _, s := range named {
			if !strings.Contains(s.SQL, table) {
				continue
			}
			aliases := map[string]bool{}
			for _, m := range read.FindAllStringSubmatch(s.SQL, -1) {
				if m[1] != "z" { // sourceOfTable's own
					aliases[m[1]] = true
				}
			}
			filters := 0
			for a := range aliases {
				of := `\b` + a + `\.source_id = any\(`
				if a == "" || a == "where" {
					of = `(?:[^.\w]|\b` + table + `\.)source_id = any\(`
				}
				filters += len(regexp.MustCompile(of).FindAllString(s.SQL, -1))
			}
			if filters == 0 {
				continue
			}
			checked++
			if asks := strings.Count(s.SQL, sourceOfTable(table)+" = any("); asks < filters {
				t.Errorf("%s filters %s by its rows' source %d times and asks for the table's source %d times: use ofFamilies", s.Name, table, filters, asks)
			}
		}
	}
	if checked < 30 {
		t.Errorf("only %d reads were checked: the test looks past them", checked)
	}
	t.Logf("%d reads", checked)
}
