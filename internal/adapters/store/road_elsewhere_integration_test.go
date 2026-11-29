//go:build integration

package store_test

import (
	"fmt"
	"maps"
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// TestALandCountsItsRoadsSituationsElsewhere (mcp #289 A8): a Land's answer
// counts, by road, the situations its filters keep on its own roads outside
// it, which the whole country's read holds and the Land's does not; de has
// none.
func TestALandCountsItsRoadsSituationsElsewhere(t *testing.T) {
	req.Covers(t, "FR-ROAD-001")
	st := seeded(t)
	now, _ := busiest(t)
	fams := roads.Families{Roads: families(t, st, "roads")}
	byRoad := func(state string) (map[string]int, roads.Page) {
		p, err := st.SituationsNear(bounded(t), roads.AreaQuery{State: state, Filter: roads.Filter{MinSeverity: roads.SeverityInfo}, Limit: 10000}, fams, now)
		if err != nil {
			t.Fatal(err)
		}
		n := map[string]int{}
		for _, s := range p.Items {
			if s.Road != nil {
				n[strings.ToUpper(strings.ReplaceAll(*s.Road, " ", ""))]++
			}
		}
		return n, p
	}
	all, de := byRoad("de")
	if len(de.Elsewhere) != 0 {
		t.Errorf("de elsewhere %v", de.Elsewhere)
	}
	some := false
	for l := 1; l <= 16; l++ {
		state := fmt.Sprintf("%02d", l)
		in, p := byRoad(state)
		want := map[string]int{}
		for r, n := range in {
			if all[r] > n {
				want[r] = all[r] - n
			}
		}
		if p.Elsewhere == nil || !maps.Equal(p.Elsewhere, want) {
			t.Errorf("%s: elsewhere %v, want %v", state, p.Elsewhere, want)
		}
		some = some || len(want) > 0
	}
	if !some {
		t.Error("no Land's road runs on in another: the seed proves nothing")
	}
}
