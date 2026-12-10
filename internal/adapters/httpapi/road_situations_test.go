package httpapi_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	pagecat "github.com/mavrovde/viafrei-api/internal/domain/catalogue"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
)

func (f *fakeFeatures) RoadSituations(_ context.Context, key access.Record, p pagecat.RoadPage, limit int) (features.RoadSituationsAnswer, error) {
	f.record(func() { f.gotKey, f.gotRoadPage, f.gotLimit = key, p, limit })
	return f.roadSits, f.roadSitsErr
}

// roadSituationsAnswer holds a reading in force with every word and a
// Gemeinde of a stored slug, and an ended one with none and a Gemeinde
// named by its name alone.
func roadSituationsAnswer(p pagecat.RoadPage) features.RoadSituationsAnswer {
	s := func(v string) *string { return &v }
	f := func(v float64) *float64 { return &v }
	at := fixedNow
	start, ended := at.Add(-2*time.Hour), at.Add(-time.Hour)
	return features.RoadSituationsAnswer{Road: p, More: true, Items: []features.RoadSituation{
		{RoadSituationRow: pagecat.RoadSituationRow{Family: "traffic_bw", SourceID: "s1", PublicationID: "p1", EventType: s("constructionWorks"),
			Start: &start, FirstSeen: start, LastSeen: at, Lat: f(48.7), Lon: f(9.1), InForce: true, Fresh: true, Closes: true,
			PlaceText: s("zwischen A und B"), DetailText: s("Fahrbahnerneuerung"), DetourVia: s("L 1100"),
			GemAGS: s("08111000"), GemName: s("Stuttgart"), GemSlug: s("stuttgart-mitte")}, Kind: "roadworks", Group: "now"},
		{RoadSituationRow: pagecat.RoadSituationRow{Family: "traffic_bw", SourceID: "s2", PublicationID: "p2", ClosedAt: &ended, EndedAt: &ended,
			FirstSeen: start, LastSeen: ended, GemAGS: s("08115003"), GemName: s("Böblingen")}, Kind: "other"},
	}, Meta: features.Answer[struct{}]{At: at}}
}

// A federal road's readings are listed as read, each with its kind, group,
// windows, words and Gemeinde (its stored slug, else its name made one);
// the road is upper-cased, the limit defaults to the road page's 40.
func TestRoadSituationsListTheReadings(t *testing.T) {
	f := everyAnswer()
	f.roadSits = roadSituationsAnswer(pagecat.RoadPage{Key: "B27"})
	h := featureHandler(t, config.Defaults(), f, nil)
	w := do(t, h, http.MethodGet, "/v1/roads/b27/situations", bearer)
	if w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	if f.gotRoadPage != (pagecat.RoadPage{Key: "B27"}) || f.gotLimit != 40 || w.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("asked %v %d %q", f.gotRoadPage, f.gotLimit, w.Header().Get("Cache-Control"))
	}
	data, _ := decode(t, w)["data"].(map[string]any)
	items, _ := data["items"].([]any)
	if data["road"] != "B27" || data["state"] != nil || data["more"] != true || len(items) != 2 {
		t.Fatalf("data %v", data)
	}
	a, _ := items[0].(map[string]any)
	g, _ := a["gemeinde"].(map[string]any)
	if a["kind"] != "roadworks" || a["group"] != "now" || a["closes"] != true || a["inForce"] != true ||
		a["start"] != "2026-03-28T23:30:00Z" || a["end"] != nil || a["detourVia"] != "L 1100" || a["sourceFamily"] != "traffic_bw" ||
		g["slug"] != "stuttgart-mitte" || g["ags"] != "08111000" || a["lat"] != 48.7 {
		t.Errorf("first %v", a)
	}
	b, _ := items[1].(map[string]any)
	if gb, _ := b["gemeinde"].(map[string]any); b["group"] != nil || b["eventType"] != nil || b["endedAt"] != "2026-03-29T00:30:00Z" || gb["slug"] != "boeblingen" || b["lat"] != nil {
		t.Errorf("second %v", b)
	}
}

// A Land's road is asked with its Land and a limit; a reading with no
// Gemeinde names none.
func TestRoadSituationsOfALandsRoad(t *testing.T) {
	f := everyAnswer()
	a := roadSituationsAnswer(pagecat.RoadPage{Key: "L1100", Land: "08"})
	a.Items = a.Items[1:]
	a.Items[0].GemAGS = nil
	f.roadSits = a
	h := featureHandler(t, config.Defaults(), f, nil)
	w := do(t, h, http.MethodGet, "/v1/roads/L1100/situations?state=08&limit=5", bearer)
	if w.Code != http.StatusOK || f.gotRoadPage != (pagecat.RoadPage{Key: "L1100", Land: "08"}) || f.gotLimit != 5 {
		t.Fatalf("%d %v %d", w.Code, f.gotRoadPage, f.gotLimit)
	}
	data, _ := decode(t, w)["data"].(map[string]any)
	if it, _ := data["items"].([]any); data["state"] != "08" || len(it) != 1 || it[0].(map[string]any)["gemeinde"] != nil {
		t.Errorf("data %v", data)
	}
}

// A road no road page has, a Land's road without its Land, a federal road
// with one and a limit out of range are 400s; a key that may read no
// family is a 403.
func TestRoadSituationsRefusals(t *testing.T) {
	f := everyAnswer()
	f.roadSits = roadSituationsAnswer(pagecat.RoadPage{Key: "B27"})
	h := featureHandler(t, config.Defaults(), f, nil)
	for _, q := range []string{"/v1/roads/A1/situations", "/v1/roads/K12/situations", "/v1/roads/L1100/situations", "/v1/roads/B27/situations?state=08",
		"/v1/roads/L1100/situations?state=17", "/v1/roads/B27/situations?limit=201"} {
		assertProblem(t, do(t, h, http.MethodGet, q, bearer), 400, "invalid-parameter")
	}
	f.roadSitsErr = access.ErrNonePermitted
	assertProblem(t, do(t, h, http.MethodGet, "/v1/roads/B27/situations", bearer), 403, "source-not-permitted")
	assertProblem(t, do(t, featureHandler(t, config.Defaults(), nil, nil), http.MethodGet, "/v1/roads/B27/situations", bearer), 404, "feature-disabled")

	// The settings bound it tighter than the schema: a limit above
	// roads.situations_max is a 400 naming it, the default is theirs.
	f.roadSitsErr = nil
	cfg := config.Defaults()
	cfg.Roads.SituationsDefault, cfg.Roads.SituationsMax = 7, 20
	h = featureHandler(t, cfg, f, nil)
	w := do(t, h, http.MethodGet, "/v1/roads/B27/situations?limit=21", bearer)
	assertProblem(t, w, 400, "invalid-parameter")
	if !strings.Contains(w.Body.String(), `"parameter":"query.limit"`) || !strings.Contains(w.Body.String(), "at most 20") {
		t.Errorf("limit 21: %s", w.Body.String())
	}
	if w := do(t, h, http.MethodGet, "/v1/roads/B27/situations", bearer); w.Code != http.StatusOK || f.gotLimit != 7 {
		t.Errorf("default %d %d", w.Code, f.gotLimit)
	}
	if w := do(t, h, http.MethodGet, "/v1/roads/B27/situations?limit=20", bearer); w.Code != http.StatusOK || f.gotLimit != 20 {
		t.Errorf("at the bound %d %d", w.Code, f.gotLimit)
	}
}
