package httpapi_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

func (f *fakeFeatures) GemeindeByAGS(_ context.Context, key access.Record, ags string) (places.AgsGemeinde, features.Answer[struct{}], error) {
	f.record(func() { f.gotKey, f.gotAGS = key, ags })
	return f.gemeinde, features.Answer[struct{}]{Families: []provenance.Family{transitFamily}, At: fixedNow}, f.err
}

// A Gemeinde by its key: its stored slug, else its name made a slug; its
// Land by the key's first two digits, named in the answer's language; a key
// that is not eight digits is refused, an unknown one not found.
func TestGemeindeByAGSAnswer(t *testing.T) {
	req.Covers(t, "ENV-040")
	f := everyAnswer()
	f.gemeinde = places.AgsGemeinde{AGS: "05315000", Name: "Köln", StoredSlug: sp("koeln"), Family: "src-alpha-places"}
	f.gemeinde.Location.Lat, f.gemeinde.Location.Lon = 50.94, 6.96
	h := featureHandler(t, config.Defaults(), f, nil)
	w := do(t, h, http.MethodGet, "/v1/places/by-ags/05315000", bearer)
	body := w.Body.String()
	if w.Code != http.StatusOK || f.gotAGS != "05315000" || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("status %d (asked %q): %s", w.Code, f.gotAGS, body)
	}
	for _, want := range []string{`"ags":"05315000"`, `"name":"Köln"`, `"slug":"koeln"`, `"state":"05"`, `"lat":50.94`} {
		if !strings.Contains(body, want) {
			t.Errorf("answer lacks %s: %s", want, body)
		}
	}
	f.gemeinde = places.AgsGemeinde{AGS: "09162000", Name: "München", Family: "src-alpha-places"}
	for lang, want := range map[string]string{"de": `"stateName":"Bayern"`, "en": `"stateName":"Bavaria"`} {
		body := do(t, h, http.MethodGet, "/v1/places/by-ags/09162000?lang="+lang, bearer).Body.String()
		if !strings.Contains(body, want) || !strings.Contains(body, `"slug":"muenchen"`) {
			t.Errorf("%s: %s", lang, body)
		}
	}
	for _, bad := range []string{"0531500", "053150001", "0531500x"} {
		assertProblem(t, do(t, h, http.MethodGet, "/v1/places/by-ags/"+bad, bearer), 400, "invalid-parameter")
	}
	assertProblem(t, do(t, featureHandler(t, config.Defaults(), nil, nil), http.MethodGet, "/v1/places/by-ags/05315000", bearer), 404, "feature-disabled")
	f.err = places.ErrNotFound
	assertProblem(t, do(t, h, http.MethodGet, "/v1/places/by-ags/99999999", bearer), 404, "not-found")
	f.err = access.ErrNonePermitted
	assertProblem(t, do(t, h, http.MethodGet, "/v1/places/by-ags/05315000", bearer), 403, "source-not-permitted")
}
