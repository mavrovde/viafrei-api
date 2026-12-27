package httpapi

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	pagecat "github.com/mavrovde/viafrei-api/internal/domain/catalogue"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/now"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// Every answer that gives a road work's point says that it is approximate when
// it is its location code's (#586), and says nothing for a point of its own.
func TestAPositionTakenFromACodeIsSaidToBeApproximate(t *testing.T) {
	p := geo.Point{Lat: 50, Lon: 9}
	ll := roads.LatLon{Lat: 50, Lon: 9}
	answers := func(byCode bool) map[string]any {
		m := alongMessages(&roads.Messages{Items: []roads.AlongMessage{{At: &p, ByCode: byCode}}, Detours: []roads.Detour{{At: &p, ByCode: byCode}}})
		return map[string]any{
			"situation": roadSituation(roads.Situation{Location: &p, ByCode: byCode}),
			"around":    aroundItem(roads.Register{}, roads.AroundItem{Row: roads.AroundRow{Kind: roads.AroundMessage, ByCode: byCode}, At: ll, Junction: -1}),
			"report":    nowReports(now.ReportsFigures{Items: []now.Report{{Lat: &p.Lat, Lon: &p.Lon, ByCode: byCode}}}, time.Now()).Items[0],
			"road page": roadSituationItem(features.RoadSituation{RoadSituationRow: pagecat.RoadSituationRow{Lat: &p.Lat, Lon: &p.Lon, ByCode: byCode}}),
			"plan":      motorwayPlan(roads.Plan{At: &ll, ByCode: byCode}),
			"message":   m.Items[0],
			"detour":    m.Detours[0],
			"bridge":    alongBridges(&roads.Bridges{Items: []roads.Bridge{{At: &p, ByCode: byCode}}}).Items[0],
		}
	}
	for _, byCode := range []bool{true, false} {
		for name, a := range answers(byCode) {
			b, err := json.Marshal(a)
			if err != nil {
				t.Fatal(err)
			}
			if said := strings.Contains(string(b), `"positionApproximate":true`); said != byCode || !byCode && strings.Contains(string(b), "positionApproximate") {
				t.Errorf("%s placed by a code %t: %s", name, byCode, b)
			}
		}
	}
}
