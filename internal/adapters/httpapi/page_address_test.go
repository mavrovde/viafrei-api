package httpapi_test

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/catalogue"
	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
)

// pageOf is meta.page of the answer to path as fmt prints it, "" when absent.
func pageOf(t *testing.T, h http.Handler, path string) string {
	t.Helper()
	w := do(t, h, http.MethodGet, path, bearer)
	if w.Code != http.StatusOK {
		t.Fatalf("%s: status %d: %s", path, w.Code, w.Body)
	}
	meta, _ := decode(t, w)["meta"].(map[string]any)
	p, ok := meta["page"].(map[string]any)
	if !ok {
		return ""
	}
	return fmt.Sprint(p["state"], " ", p["slug"], " ", p["lastReportedAt"])
}

// Every read a page is about names the page's address in one form: moved
// only when it was asked by another address than the present one.
func TestPageReadsNameThePagesAddress(t *testing.T) {
	last := fixedNow.Add(-48 * time.Hour)
	slug := "tanke-koeln"
	stamp := last.UTC().Format(time.RFC3339)

	f := everyAnswer()
	f.objects.fuel = energy.FuelStationPage{FuelStation: energy.FuelStation{ID: "fuel-1", Slug: &slug}}
	f.overview.Place.ID = "100001"
	f.roadSits = roadSituationsAnswer(catalogue.RoadPage{Key: "B51"})
	f.charging.Items[0].Slug = nil
	// One handler for every case: it reads f at each request.
	h := featureHandler(t, config.Defaults(), f, nil)
	for path, want := range map[string]string{
		"/v1/fuel-options/tanke-koeln":              "current tanke-koeln <nil>",
		"/v1/fuel-options/tanke-alt":                "moved tanke-koeln <nil>",
		"/v1/fuel-options/" + f.objects.fuel.ID:     "current tanke-koeln <nil>",
		"/v1/charging-options/tanke-alt":            "",
		"/v1/roads/B51/situations":                  "current b51 <nil>",
		"/v1/states/09/facts":                       "current bayern <nil>",
		"/v1/motorways/A3/exits/58:1:101":           "current a3/exit-12-koeln-ost <nil>",
		"/v1/places/100001/overview?needs=charging": "",
	} {
		if got := pageOf(t, h, path); got != want {
			t.Errorf("%s: %q, want %q", path, got, want)
		}
	}

	f.charging.Items[0].Slug, f.page.Record.Slug, f.overview.Place.Slug = &slug, &slug, &slug
	for path, want := range map[string]string{
		"/v1/charging-options/tanke-koeln":       "current tanke-koeln <nil>",
		"/v1/charging-options/tanke-alt":         "moved tanke-koeln <nil>",
		"/v1/charging-options/charge_alpha:cs-1": "current tanke-koeln <nil>",
		"/v1/stations/tanke-alt/page":            "moved tanke-koeln <nil>",
		"/v1/stations/1:de:05315:1/page":         "current tanke-koeln <nil>",
		"/v1/places/tanke-koeln/overview":        "current tanke-koeln <nil>",
		"/v1/places/100001/overview":             "current tanke-koeln <nil>",
	} {
		if got := pageOf(t, h, path); got != want {
			t.Errorf("%s: %q, want %q", path, got, want)
		}
	}

	// In the wait the answer says when the source last reported the object,
	// also to a key that is not told the address.
	f.charging.Items[0].LastReported, f.page.Record.LastReported, f.overview.Place.LastReported = &last, &last, &last
	for _, path := range []string{"/v1/charging-options/tanke-koeln", "/v1/stations/tanke-koeln/page", "/v1/places/tanke-koeln/overview"} {
		if got := pageOf(t, h, path); got != "current tanke-koeln "+stamp {
			t.Errorf("%s: %q", path, got)
		}
	}
	f.charging.Items[0].Slug = nil
	if got := pageOf(t, h, "/v1/charging-options/tanke-koeln"); got != "current <nil> "+stamp {
		t.Errorf("no address for the key: %q", got)
	}
}

// A known address whose source is not up to date is neither 404 nor 410.
func TestAnAddressThatCannotBeToldIsNotReady(t *testing.T) {
	h := featureHandler(t, config.Defaults(), &fakeFeatures{err: features.ErrUnsure, pageErr: features.ErrUnsure}, nil)
	for _, path := range []string{"/v1/charging-options/tanke-alt", "/v1/stations/koeln-hbf/page", "/v1/places/koeln/overview"} {
		w := do(t, h, http.MethodGet, path, bearer)
		assertProblem(t, w, http.StatusServiceUnavailable, "not-ready")
		if got := w.Header().Get("Retry-After"); got != "600" {
			t.Errorf("%s: Retry-After %q", path, got)
		}
	}
	assertProblem(t, do(t, featureHandler(t, config.Defaults(), &fakeFeatures{err: places.ErrGone}, nil), http.MethodGet, "/v1/places/koeln/overview", bearer), http.StatusGone, "gone")
}
