package httpapi_test

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
)

func placeLorryAnswer() features.PlaceLorryAnswer {
	s, v := "265", 3.8
	return features.PlaceLorryAnswer{
		Facts: roads.PlaceLorryFacts{
			Networks: []roads.PlaceLorry{
				{Network: "sevas", Covered: true, Kinds: []roads.PlaceLorryKind{{Kind: "max_height", N: 1, NearestM: 30}},
					Groups:       []roads.PlaceLorryGroup{{Group: "height", N: 1, Families: []string{"lorry_sevas_nrw"}}},
					Restrictions: []roads.PlaceLorryRestriction{{ID: 7, Family: "lorry_sevas_nrw", Kind: "max_height", Group: "height", Sign: &s, Value: &v, Lat: 50.8, Lon: 12.2, DistanceM: 30}},
					Priority:     []roads.PlaceLorryPriority{{Family: "lorry_sevas_nrw", Segments: 2, Routes: 1, NearestM: 40}},
					Reads:        []roads.PlaceLorryRead{{Family: "lorry_sevas_nrw", ReadAt: fixedNow}}},
				{Network: "ivm", Covered: true, Priority: []roads.PlaceLorryPriority{{Family: "lorry_ivm_vorrangnetz", Streets: []string{"Mainzer Landstraße"}}}},
				{Network: "city"},
			},
			Long: []roads.LorryLongRoad{{Road: "A4", Family: "lorry_bast_langlkw", Segments: 3, NearestM: 900}},
		},
		Credited:     [][]string{{"lorry_sevas_nrw"}, {"lorry_ivm_vorrangnetz"}, {}},
		LongCredited: []string{"lorry_bast_langlkw"},
		Meta: features.Answer[struct{}]{Families: []provenance.Family{{Source: access.Source{Family: "lorry_sevas_nrw", Domain: "roads", Publisher: "P", AttributionText: "T", Licence: "L", LicenceURL: "https://licences.example/l"},
			StaleAfter: time.Hour}}, Partial: true, At: fixedNow},
	}
}

// With include=lorry the area's answer carries each lorry network as its
// own block, with its own credit and ODbL databases, one ODbL offer for
// them all, the long-lorry roads, and the lorry families in meta; with
// include=permits the permit families among the credited; a family both
// reads credit, once; without either,
// neither field; a lorry read fault is the answer's problem.
func TestRoadConditionsIncludeLorryAndPermits(t *testing.T) {
	f := everyAnswer()
	f.placeLorry = placeLorryAnswer()
	koeln := provenance.Family{Source: access.Source{Family: "koeln_baustellen", Domain: "roads", Publisher: "P", AttributionText: "T", Licence: "L", LicenceURL: "https://licences.example/k"}, StaleAfter: time.Hour}
	f.conditions.Families = append(slices.Clone(f.conditions.Families), koeln, f.placeLorry.Meta.Families[0])
	h := featureHandler(t, config.Defaults(), f, nil)
	w := do(t, h, http.MethodGet, "/v1/road-conditions?at=50.8,12.2&include=lorry,permits", bearer)
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	body := decode(t, w)
	data, _ := body["data"].(map[string]any)
	l, _ := data["lorry"].(map[string]any)
	nets, _ := l["networks"].([]any)
	if len(nets) != 3 || l["odblOffer"] == nil || !strings.Contains(l["odblOffer"].(string), "SEVAS") {
		t.Fatalf("lorry %v", l)
	}
	n0, _ := nets[0].(map[string]any)
	n2, _ := nets[2].(map[string]any)
	rs, _ := n0["restrictions"].([]any)
	r0, _ := rs[0].(map[string]any)
	if dbs, _ := n0["odblDatabases"].([]any); len(dbs) != 1 || r0["id"] != "7" || r0["sign"] != "265" || len(r0["additionalSigns"].([]any)) != 0 {
		t.Errorf("sevas %v", n0)
	}
	if dbs, _ := n2["odblDatabases"].([]any); len(dbs) != 0 || n2["covered"] != false {
		t.Errorf("city %v", n2)
	}
	if long, _ := l["longLorryRoads"].([]any); len(long) != 1 {
		t.Errorf("long %v", l["longLorryRoads"])
	}
	if p, _ := data["permitFamilies"].([]any); len(p) != 1 || p[0] != "koeln_baustellen" {
		t.Errorf("permits %v", data["permitFamilies"])
	}
	m := meta(t, body)
	att, _ := m["attribution"].([]any)
	var credited []string
	for _, a := range att {
		x, _ := a.(map[string]any)
		f, _ := x["family"].(string)
		credited = append(credited, f)
	}
	if n := len(slices.DeleteFunc(slices.Clone(credited), func(f string) bool { return f != "lorry_sevas_nrw" })); n != 1 || !strings.Contains(fmt.Sprint(m["warnings"]), "code:withheld") {
		t.Errorf("meta %v", m)
	}
	plain := decode(t, do(t, h, http.MethodGet, "/v1/road-conditions?at=50.8,12.2", bearer))
	pd, _ := plain["data"].(map[string]any)
	if _, ok := pd["lorry"]; ok {
		t.Errorf("lorry without include: %v", pd["lorry"])
	}
	if _, ok := pd["permitFamilies"]; ok {
		t.Errorf("permits without include: %v", pd["permitFamilies"])
	}
	// A lorry family the conditions do not credit is credited beside them.
	f.conditions.Families = slices.DeleteFunc(slices.Clone(f.conditions.Families), func(x provenance.Family) bool { return x.Source.Family == "lorry_sevas_nrw" })
	att, _ = meta(t, decode(t, do(t, h, http.MethodGet, "/v1/road-conditions?at=50.8,12.2&include=lorry", bearer)))["attribution"].([]any)
	if !strings.Contains(fmt.Sprint(att), "family:lorry_sevas_nrw") {
		t.Errorf("the lorry family is not credited: %v", att)
	}
	f.placeLorryErr = errors.New("store down")
	if w := do(t, h, http.MethodGet, "/v1/road-conditions?at=50.8,12.2&include=lorry", bearer); w.Code < 500 {
		t.Errorf("fault: %d %s", w.Code, w.Body)
	}
}
