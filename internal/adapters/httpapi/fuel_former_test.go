package httpapi_test

import (
	"bytes"
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
)

// The answer to a former fuel address, against the ruling of 2026-12-28: the
// present address alone (C2), for one address in full (C1), closed for good a
// 410 with no station datum (C5), no refresh asked (C6) and logged as a read
// of a present address is (C7).
func TestAFormerFuelAddressGivesThePresentAddressAlone(t *testing.T) {
	slug, name := "tanke-koeln", "Tanke"
	f := everyAnswer()
	f.objects.fuelMeta = features.Answer[struct{}]{Families: []provenance.Family{fresh}, At: fixedNow}
	f.objects.fuel = energy.FuelStationPage{FuelStation: energy.FuelStation{Family: "src-alpha-energy", Slug: &slug}}
	var log bytes.Buffer
	h := featureHandler(t, config.Defaults(), f, &log)
	fields := func(path string, want int) []string {
		t.Helper()
		log.Reset()
		if w := do(t, h, http.MethodGet, path, bearer); w.Code != want {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
		for l := range strings.Lines(log.String()) {
			var line map[string]any
			if err := json.Unmarshal([]byte(l), &line); err != nil {
				t.Fatal(err)
			}
			if line["msg"] == "request" {
				return slices.Sorted(maps.Keys(line))
			}
		}
		t.Fatalf("%s: no request line in %s", path, log.String())
		return nil
	}

	w := do(t, h, http.MethodGet, "/v1/fuel-options/tanke-alt", bearer)
	body := decode(t, w)
	if v, held := body["data"]; w.Code != http.StatusOK || !held || v != nil {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if got := slices.Sorted(maps.Keys(body)); !slices.Equal(got, []string{"data", "links", "meta"}) {
		t.Errorf("members %v", got)
	}
	meta, _ := body["meta"].(map[string]any)
	if got := slices.Sorted(maps.Keys(meta)); !slices.Equal(got, []string{"asOf", "attribution", "freshness", "generatedAt", "language", "notes", "notesByFamily", "page", "requestId", "warnings"}) {
		t.Errorf("meta %v", got)
	}
	page, _ := meta["page"].(map[string]any)
	if len(page) != 3 || page["state"] != "moved" || page["slug"] != slug || page["lastReportedAt"] != nil {
		t.Errorf("page %v", page)
	}
	if w.Header().Get("Cache-Control") != "private, no-store" {
		t.Errorf("Cache-Control %q", w.Header().Get("Cache-Control"))
	}
	former := fields("/v1/fuel-options/tanke-alt", http.StatusOK)
	f.objects.fuel.ID, f.objects.fuel.Name = "fuel-1", &name
	if present := fields("/v1/fuel-options/tanke-koeln", http.StatusOK); !slices.Equal(former, present) {
		t.Errorf("logged %v, a present address %v", former, present)
	}
	if f.gotRefresh.Source != "" {
		t.Errorf("a refresh was asked: %+v", f.gotRefresh)
	}

	for _, path := range []string{"/v1/fuel-options/tanke-*", "/v1/fuel-options/tanke-%25", "/v1/fuel-options/tanke-alt,tanke-neu"} {
		if w := do(t, h, http.MethodGet, path, bearer); w.Code < 400 || w.Code >= 500 {
			t.Errorf("%s: %d", path, w.Code)
		}
	}

	f.err = energy.ErrGone
	gone := do(t, h, http.MethodGet, "/v1/fuel-options/tanke-alt", bearer)
	assertProblem(t, gone, http.StatusGone, "gone")
	if strings.Contains(gone.Body.String(), name+"\"") || strings.Contains(gone.Body.String(), slug) {
		t.Errorf("the 410 names the station: %s", gone.Body)
	}
	f.err = features.ErrUnsure
	assertProblem(t, do(t, h, http.MethodGet, "/v1/fuel-options/tanke-alt", bearer), http.StatusServiceUnavailable, "not-ready")
}

// The page of a station its source lists no more: its last facts, when it was
// last reported, the credit and the purpose note, and no price, opening state
// or refresh (ruling 2026-12-28, F3, F4, F6, F7).
func TestAWithdrawnFuelStationAnswersItsLastFactsAndWhenItWasReported(t *testing.T) {
	slug, name, street, seen := "tanke-koeln", "Tanke", "Ring", fixedNow.Add(-72*time.Hour)
	f := everyAnswer()
	f.objects.fuelMeta = features.Answer[struct{}]{Families: []provenance.Family{purpose}, At: fixedNow}
	f.objects.fuel = energy.FuelStationPage{FuelStation: energy.FuelStation{ID: "fuel-1", Name: &name, Family: "src-gamma-energy", Slug: &slug},
		Address: energy.Address{Street: &street}, LastReported: &seen}
	h := featureHandler(t, config.Defaults(), f, &bytes.Buffer{})
	w := do(t, h, http.MethodGet, "/v1/fuel-options/tanke-koeln", bearer)
	body := decode(t, w)
	data, _ := body["data"].(map[string]any)
	prices, _ := data["prices"].([]any)
	address, _ := data["address"].(map[string]any)
	if w.Code != http.StatusOK || data["name"] != name || address["street"] != street || data["slug"] != slug ||
		prices == nil || len(prices) != 0 || data["openingState"] != "unknown" || data["aroundTheClock"] != false {
		t.Errorf("%d %s", w.Code, w.Body)
	}
	meta, _ := body["meta"].(map[string]any)
	page, _ := meta["page"].(map[string]any)
	if page["state"] != "current" || page["slug"] != slug || page["lastReportedAt"] != seen.Format(time.RFC3339) {
		t.Errorf("page %v", page)
	}
	credits, _ := meta["attribution"].([]any)
	notes, _ := meta["notes"].(map[string]any)
	said, _ := notes["purpose"].([]any)
	if len(credits) != 1 || len(said) != 1 || said[0] != purpose.Notes[0].Text {
		t.Errorf("credits %v, notes %v", credits, notes)
	}
	if f.gotRefresh.Source != "" {
		t.Errorf("a refresh was asked: %+v", f.gotRefresh)
	}
}
