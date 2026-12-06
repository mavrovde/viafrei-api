package httpapi_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
)

func pint(n int) *int { return &n }

// The plans answer states the strategies as roadStatus.guidance does, each
// plan with its window in UTC and Berlin, its facts, impact and place, and
// the sources not read.
func TestTheMotorwayPlansStateTheOperatorsPlans(t *testing.T) {
	from, until, checked := time.Date(2026, 12, 7, 20, 0, 0, 0, time.UTC), time.Date(2026, 12, 8, 5, 0, 0, 0, time.UTC), time.Date(2026, 12, 6, 8, 0, 0, 0, time.UTC)
	via, title, no := "A5", "A3 von Nord (AS) nach Süd (AD) Arbeiten", "12"
	town := roads.Town{ID: "p1", Name: "Alpha"}
	nord, sued := roads.RegisterJunction{Code: 1, No: &no, Name: "Nord", Type: "AS", Town: &town}, roads.RegisterJunction{Code: 5, Name: "Süd", Type: "AD"}
	pl := roads.Plan{Road: "A3", Family: "roadworks_akd", ID: "a#3", From: &from, To: &until, Now: true, Title: &title, MoreWindows: 2, At: &roads.LatLon{Lat: 50.1, Lon: 8.2},
		Facts: &roads.EntryFacts{LcdFrom: pint(1), Senses: []string{"positive"}, LanesClosed: pint(1), LanesTotal: pint(3), Management: []string{"laneClosures"},
			Ends: []roads.LatLon{{Lat: 50, Lon: 8}}},
		Impact: []roads.Impact{{Code: "lanes_closed", N: pint(1), Of: pint(3)}, {Code: "speed_limit", Kmh: pint(80)}}}
	nord.Land = &no
	pl.Place = roads.PlacePlan(roads.Register{Junctions: []roads.RegisterJunction{nord, sued}}, nil, &title, nil)
	code, measure, toward := "maintenanceWorks", "Fahrbahnerneuerung", "Alpha"
	pl.What = roads.What{Code: &code, Measure: &measure, Terms: []string{"surfaceRenewal"}}
	pl.Direction = roads.PlanDirection{Kind: "toward", Toward: &toward}
	// A strategy's window as the store reads it, in the process's zone: the
	// answer states it in UTC whatever that zone is.
	sinceBerlin := from.In(time.FixedZone("CET", 3600))
	f := &fakeFeatures{mwPlans: features.PlansAnswer{Road: "A3", MotorwayPlans: roads.MotorwayPlans{
		Strategies: []roads.Strategy{{Road: "A3", Family: "routing_bab", ID: "s#1", Kind: "detour", Via: &via, Since: &sinceBerlin}},
		Plans:      []roads.Plan{pl, {Road: "A3", Family: "roadworks_akd", ID: "a#4", Direction: roads.PlanDirection{Kind: "unknown"}}}, More: 4,
		Stale: []roads.SourceCheck{{Family: "routing_bayern", CheckedAt: &checked}}}}}
	h := featureHandler(t, config.Defaults(), f, nil)
	w := do(t, h, http.MethodGet, "/v1/motorways/a3/plans", bearer)
	if w.Code != http.StatusOK || f.gotMotorway != "A3" {
		t.Fatalf("status %d, asked %q: %s", w.Code, f.gotMotorway, w.Body)
	}
	d := decode(t, w)["data"].(map[string]any)
	st := d["strategies"].([]any)[0].(map[string]any)
	ps := d["plans"].([]any)
	p, bare := ps[0].(map[string]any), ps[1].(map[string]any)
	win, facts, place := p["window"].(map[string]any), p["facts"].(map[string]any), p["place"].(map[string]any)
	impact := p["impact"].([]any)
	if d["road"] != "A3" || d["morePlans"] != 4.0 || st["via"] != "A5" || st["sourceFamily"] != "routing_bab" || st["since"] != "2026-12-07T20:00:00Z" ||
		d["sourcesNotRead"].([]any)[0].(map[string]any)["lastChecked"] != "2026-12-06T08:00:00Z" {
		t.Errorf("answer %v", d)
	}
	if p["id"] != "a#3" || p["now"] != true || p["moreWindows"] != 2.0 || p["title"] != title || win["from"] != "2026-12-07T20:00:00Z" ||
		win["fromLocal"] != "2026-12-07T21:00:00+01:00" || win["untilLocal"] != "2026-12-08T06:00:00+01:00" || p["location"].(map[string]any)["lat"] != 50.1 {
		t.Errorf("plan %v", p)
	}
	if facts["locationFrom"] != 1.0 || facts["lanes"].(map[string]any)["closed"] != 1.0 || facts["management"].([]any)[0] != "laneClosures" || len(facts["ends"].([]any)) != 1 {
		t.Errorf("facts %v", facts)
	}
	if i0, i1 := impact[0].(map[string]any), impact[1].(map[string]any); i0["n"] != 1.0 || i0["of"] != 3.0 || i1["kmh"] != 80.0 || i1["n"] != nil {
		t.Errorf("impact %v", impact)
	}
	from0, to0 := place["from"].(map[string]any), place["to"].(map[string]any)
	if from0["code"] != 1.0 || from0["number"] != "12" || from0["kind"] != "junction" || to0["kind"] != "triangle" || place["town"].(map[string]any)["name"] != "Alpha" {
		t.Errorf("place %v", place)
	}
	what, dir, mp := p["what"].(map[string]any), p["direction"].(map[string]any), p["mapPoint"].(map[string]any)
	if what["code"] != code || what["measure"] != measure || what["terms"].([]any)[0] != "surfaceRenewal" || dir["kind"] != "toward" || dir["toward"] != "Alpha" ||
		mp["lon"] == nil || place["placer"] != "publisher" || place["land"] != "12" {
		t.Errorf("what %v, direction %v, map point %v, place %v", what, dir, mp, place)
	}
	if bw := bare["what"].(map[string]any); bw["code"] != nil || bw["measure"] != nil || len(bw["terms"].([]any)) != 0 || bare["mapPoint"] != nil ||
		bare["direction"].(map[string]any)["kind"] != "unknown" || bare["direction"].(map[string]any)["toward"] != nil {
		t.Errorf("bare what %v", bare)
	}
	if bare["place"] != nil || bare["facts"] != nil || bare["location"] != nil || bare["window"].(map[string]any)["from"] != nil || len(bare["impact"].([]any)) != 0 {
		t.Errorf("bare %v", bare)
	}
	f.mwPlans.Plans[0].Place = roads.PlacePlan(roads.Register{Junctions: []roads.RegisterJunction{sued}}, nil, nil, &roads.EntryFacts{LcdFrom: pint(5)})
	got := decode(t, do(t, h, http.MethodGet, "/v1/motorways/A3/plans", bearer))["data"].(map[string]any)["plans"].([]any)[0].(map[string]any)["place"].(map[string]any)
	if got["town"] != nil {
		t.Errorf("no town: %v", got)
	}
	unknown := featureHandler(t, config.Defaults(), &fakeFeatures{err: roads.ErrUnknownRoad}, nil)
	assertProblem(t, do(t, unknown, http.MethodGet, "/v1/motorways/A999/plans", bearer), 404, "not-found")
	refused := featureHandler(t, config.Defaults(), &fakeFeatures{err: access.ErrNonePermitted}, nil)
	assertProblem(t, do(t, refused, http.MethodGet, "/v1/motorways/A3/plans", bearer), 403, "source-not-permitted")
	assertProblem(t, do(t, h, http.MethodGet, "/v1/motorways/B8/plans", bearer), 400, "invalid-parameter")
}
