package httpapi_test

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	pagecat "github.com/mavrovde/viafrei-api/internal/domain/catalogue"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

func (f *fakeFeatures) RoadFacts(_ context.Context, key access.Record, p pagecat.RoadPage) (features.RoadFactsAnswer, error) {
	f.record(func() { f.gotKey, f.gotRoadPage = key, p })
	return f.roadFacts, f.roadFactsErr
}

// A road's facts are answered as read: its towns, its first and last
// junction, the motorway junctions with their exit pages, and what lies at it
// of the kinds a source the key may read has, null for the others. It lists
// filling stations, so it is sent private, no-store.
func TestRoadFactsAreAnsweredAsRead(t *testing.T) {
	f := everyAnswer()
	yes, name, slug := true, "Tankstelle Nord", "tankstelle-nord"
	f.roadFacts = features.RoadFactsAnswer{Road: pagecat.RoadPage{Key: "L249", Land: "05"}, Permanent: &yes,
		Meta: features.Answer[struct{}]{At: fixedNow},
		Facts: pagecat.RoadFacts{Lands: []string{"05"}, Towns: []pagecat.RoadTown{{AGS: "05515000", Name: "Münster", Slug: "muenster"}}, Junctions: 2, From: "Anfang", To: "Ende",
			Motorways: []pagecat.RoadMotorway{{Road: "A1", No: "77", Name: "Münster-Süd"}, {Road: "A43", Name: "Münster"}},
			Fuel:      pagecat.RoadObjects{Known: true, Total: 7, Families: []string{"fuel", "fuel_two"}, Nearest: []pagecat.RoadObject{{ID: "f1", Family: "fuel", Name: &name, Slug: &slug, Lat: 52, Lon: 7.5, Metres: 41.6}}},
			Charging:  pagecat.RoadObjects{Known: true},
			Messages:  []pagecat.RoadMessage{{Total: 2, First: fixedNow.Add(-time.Hour), Last: fixedNow}, {Total: 1, First: fixedNow.Add(-2 * time.Hour), Last: fixedNow.Add(-time.Hour)}}},
		Kinds: []features.RoadMessageKind{{Kind: "roadworks", Total: 2, Families: []string{"land", "town"}}, {Kind: "closure", Total: 1, Families: []string{"another", "land"}}}}
	h := featureHandler(t, config.Defaults(), f, nil)
	w := do(t, h, http.MethodGet, "/v1/roads/l249/facts?state=05", bearer)
	if w.Code != http.StatusOK || f.gotRoadPage != (pagecat.RoadPage{Key: "L249", Land: "05"}) || w.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("%d %v %s", w.Code, f.gotRoadPage, w.Body.String())
	}
	data, _ := decode(t, w)["data"].(map[string]any)
	fuel, _ := data["fuel"].(map[string]any)
	near, _ := fuel["nearest"].([]any)
	charging, _ := data["charging"].(map[string]any)
	ms, _ := data["motorwayJunctions"].([]any)
	towns, _ := data["towns"].([]any)
	if data["road"] != "L249" || data["state"] != "05" || data["permanent"] != true || data["junctionCount"] != 2.0 || data["firstJunction"] != "Anfang" || data["lastJunction"] != "Ende" ||
		len(towns) != 1 || len(ms) != 2 || len(near) != 1 || fuel["total"] != 7.0 || charging["total"] != 0.0 || data["charging"] == nil || data["parking"] != nil {
		t.Fatalf("data %v", data)
	}
	if m, n := ms[0].(map[string]any), ms[1].(map[string]any); m["slug"] != "a1/exit-77-muenster-sued" || m["number"] != "77" || n["number"] != nil {
		t.Errorf("motorways %v", ms)
	}
	ms1, _ := data["messages"].(map[string]any)
	if kinds, _ := ms1["kinds"].([]any); ms1["total"] != 3.0 || ms1["firstSeen"] != "2026-03-28T23:30:00Z" || ms1["lastSeen"] != "2026-03-29T01:30:00Z" || len(kinds) != 2 || fmt.Sprint(kinds[0].(map[string]any)["sourceFamilies"]) != "[land town]" {
		t.Errorf("messages %v", ms1)
	}
	// Each count says whom to credit it to, the total of the messages every
	// source of its kinds once.
	if fmt.Sprint(ms1["sourceFamilies"]) != "[another land town]" || fmt.Sprint(fuel["sourceFamilies"]) != "[fuel fuel_two]" || fmt.Sprint(charging["sourceFamilies"]) != "[]" {
		t.Errorf("sources %v, %v, %v", ms1["sourceFamilies"], fuel["sourceFamilies"], charging["sourceFamilies"])
	}
	if o := near[0].(map[string]any); o["slug"] != slug || o["distanceM"] != 42.0 || o["operator"] != nil || o["sourceFamily"] != "fuel" {
		t.Errorf("fuel %v", o)
	}

	f.roadFacts = features.RoadFactsAnswer{Road: pagecat.RoadPage{Key: "B1"}, Facts: pagecat.RoadFactsOf(nil, nil), Meta: features.Answer[struct{}]{At: fixedNow}}
	data, _ = decode(t, do(t, h, http.MethodGet, "/v1/roads/B1/facts", bearer))["data"].(map[string]any)
	if data["state"] != nil || data["permanent"] != nil || data["firstJunction"] != nil || data["fuel"] != nil || data["charging"] != nil || data["parking"] != nil || data["messages"].(map[string]any)["firstSeen"] != nil || fmt.Sprint(data["messages"].(map[string]any)["sourceFamilies"]) != "[]" {
		t.Errorf("without anything: %v", data)
	}
}

// A road no road page has, one asked with the wrong Land, one the list does
// not hold, a key without the sources and features switched off are refused.
func TestRoadFactsRefusals(t *testing.T) {
	f := everyAnswer()
	h := featureHandler(t, config.Defaults(), f, nil)
	for _, q := range []string{"/v1/roads/A1/facts", "/v1/roads/K12/facts", "/v1/roads/L1100/facts", "/v1/roads/B27/facts?state=08"} {
		assertProblem(t, do(t, h, http.MethodGet, q, bearer), 400, "invalid-parameter")
	}
	f.roadFactsErr = roads.ErrUnknownRoad
	assertProblem(t, do(t, h, http.MethodGet, "/v1/roads/B999/facts", bearer), 404, "not-found")
	f.roadFactsErr = access.ErrNonePermitted
	assertProblem(t, do(t, h, http.MethodGet, "/v1/roads/B27/facts", bearer), 403, "source-not-permitted")
	assertProblem(t, do(t, featureHandler(t, config.Defaults(), nil, nil), http.MethodGet, "/v1/roads/B27/facts", bearer), 404, "feature-disabled")
}

// A lasting road says so in the catalogue, any other kind says nothing;
// while the lasting roads are not computed the catalogue is not ready and
// says when to ask again.
func TestTheRoadCatalogueSaysWhichRoadsLast(t *testing.T) {
	f := everyAnswer()
	yes, no := true, false
	f.objects.page = pagecat.Page{Total: 3, Items: []pagecat.Entry{{Slug: "b1", Permanent: &yes}, {Slug: "b2", Permanent: &no}, {Slug: "b3"}}}
	h := featureHandler(t, config.Defaults(), f, nil)
	data, _ := decode(t, do(t, h, http.MethodGet, "/v1/catalogue/roads", bearer))["data"].(map[string]any)
	items, _ := data["items"].([]any)
	if len(items) != 3 || items[0].(map[string]any)["permanent"] != true || items[1].(map[string]any)["permanent"] != false {
		t.Fatalf("data %v", data)
	}
	if _, told := items[2].(map[string]any)["permanent"]; told {
		t.Errorf("an entry nobody decided: %v", items[2])
	}
	f.err = pagecat.ErrNotComputed
	w := do(t, h, http.MethodGet, "/v1/catalogue/roads", bearer)
	assertProblem(t, w, 503, "not-ready")
	if w.Header().Get("Retry-After") != "10" {
		t.Errorf("Retry-After %q", w.Header().Get("Retry-After"))
	}
}

// The facts of a road list filling stations, which are never kept
// (api#345): each request reads them, credited with a fuel source or not, and
// no answer carries a validator.
func TestRoadFactsAreNeverCached(t *testing.T) {
	req.Covers(t, "NFR-PERF-005")
	r := newCacheRig(t, config.Defaults(), "v1")
	r.features.roadFacts = features.RoadFactsAnswer{Road: pagecat.RoadPage{Key: "B1"}, Meta: features.Answer[struct{}]{Families: r.features.charging.Families, At: fixedNow},
		Facts: pagecat.RoadFacts{Fuel: pagecat.RoadObjects{Known: true, Total: 1, Families: []string{"src-alpha-energy"}}}}
	for _, permanent := range []bool{false, true} {
		r.features.roadFacts.Permanent = &permanent
		w := do(t, r.h, http.MethodGet, "/v1/roads/B1/facts", http.Header{"Authorization": {"Bearer x"}, "If-None-Match": {"*"}})
		if w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "private, no-store" || w.Header().Get("ETag") != "" || w.Header().Get("Last-Modified") != "" {
			t.Fatalf("%d %v", w.Code, w.Header())
		}
		if data, _ := decode(t, w)["data"].(map[string]any); data["permanent"] != permanent {
			t.Errorf("permanent %v, want %t", data["permanent"], permanent)
		}
	}
}

// The road catalogue's ETag is of what it lists and whom it credits: a road
// that becomes permanent, or a source credited anew, is told to a client that
// holds the page, though no source took a new version.
func TestTheRoadCataloguesValidatorIsOfItsContent(t *testing.T) {
	req.Covers(t, "NFR-PERF-005")
	const url = "/v1/catalogue/roads"
	cfg := config.Defaults()
	cfg.Cache.MaxEntries = 0
	r := newCacheRig(t, cfg, "v1")
	yes, no := true, false
	r.features.objects.page = pagecat.Page{Total: 1, Items: []pagecat.Entry{{Slug: "b1", Permanent: &no}}}
	r.features.objects.fuelMeta = features.Answer[struct{}]{Families: r.features.charging.Families, At: fixedNow}
	first := revalidates(t, r, url)
	r.features.objects.page.Items = []pagecat.Entry{{Slug: "b1", Permanent: &yes}}
	w := r.road(t, url, first)
	if w.Code != http.StatusOK || w.Header().Get("ETag") == first {
		t.Fatalf("a road that lasts now: %d %q", w.Code, w.Header().Get("ETag"))
	}
	second := w.Header().Get("ETag")
	r.features.objects.fuelMeta.Families = nil
	if w := r.road(t, url, second); w.Code != http.StatusOK || w.Header().Get("ETag") == second {
		t.Errorf("another credit: %d %q", w.Code, w.Header().Get("ETag"))
	}
}
