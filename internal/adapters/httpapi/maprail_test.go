package httpapi_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
)

func (f *fakeFeatures) MapRailDelays(_ context.Context, key access.Record, lang string) (features.MapRailDelaysAnswer, error) {
	f.record(func() { f.gotKey, f.gotLang = key, lang })
	return f.mapDelays, f.err
}

func TestGetMapRailDelaysIsTheShareAlikeLayer(t *testing.T) {
	f := &fakeFeatures{mapDelays: features.MapRailDelaysAnswer{Lines: "notice\ncredit", Items: []transit.MapDelayItem{
		{Slug: "koeln-hbf", State: transit.MapDelayLate, Label: "Köln Hbf"}, {Slug: "hamburg-hbf", State: transit.MapDelayBad, Label: "Hamburg Hbf"},
	}}}
	h := featureHandler(t, config.Defaults(), f, nil)
	body := decode(t, do(t, h, http.MethodGet, "/v1/map/layers/rail-delays?lang=de", bearer))
	data, _ := body["data"].(map[string]any)
	items, _ := data["items"].([]any)
	if f.gotLang != "de" || data["licence"] != "CC BY-SA 4.0" || data["lines"] != "notice\ncredit" || len(items) != 2 {
		t.Fatalf("%v (lang %q)", body, f.gotLang)
	}
	if it := items[1].(map[string]any); it["slug"] != "hamburg-hbf" || it["state"] != "bad" || it["label"] != "Hamburg Hbf" {
		t.Errorf("item %v", it)
	}
	f.mapDelays = features.MapRailDelaysAnswer{Items: []transit.MapDelayItem{}}
	body = decode(t, do(t, h, http.MethodGet, "/v1/map/layers/rail-delays", bearer))
	if data, _ = body["data"].(map[string]any); f.gotLang != "" || data["lines"] != "" || data["licence"] != "CC BY-SA 4.0" {
		t.Errorf("none: %v", body)
	}
	if items, ok := data["items"].([]any); !ok || len(items) != 0 {
		t.Errorf("none: %v", body)
	}
	assertProblem(t, do(t, h, http.MethodGet, "/v1/map/layers/rail-delays?lang=fr", bearer), 400, "invalid-parameter")
	assertProblem(t, do(t, featureHandler(t, config.Defaults(), nil, nil), http.MethodGet, "/v1/map/layers/rail-delays", bearer), 404, "feature-disabled")
	f.err = access.ErrNonePermitted
	if r := do(t, h, http.MethodGet, "/v1/map/layers/rail-delays", bearer); r.Code != http.StatusForbidden {
		t.Errorf("not permitted: %d", r.Code)
	}
}
