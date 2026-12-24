package httpapi_test

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// TestWithheldAndUnansweredAreTwoWarnings: an answer that leaves a source out
// under the key's licence terms warns withheld, one whose source did not
// answer warns partial, one with both warns of each, and each code has its
// own text.
func TestWithheldAndUnansweredAreTwoWarnings(t *testing.T) {
	req.Covers(t, "ENV-004", "SEC-033", "NFR-RES-003")
	for name, c := range map[string]struct {
		withheld, unanswered bool
		want                 []string
	}{
		"neither":    {want: nil},
		"withheld":   {withheld: true, want: []string{"withheld"}},
		"unanswered": {unanswered: true, want: []string{"partial"}},
		"both":       {withheld: true, unanswered: true, want: []string{"withheld", "partial"}},
	} {
		t.Run(name, func(t *testing.T) {
			f := everyAnswer()
			f.objects.now.Meta.Partial, f.objects.now.Meta.Unanswered = c.withheld, c.unanswered
			f.nearby = features.NearbyAnswer{Parts: []features.PartResult{{Part: "fuel", Status: features.StatusOK}},
				Meta: features.Answer[struct{}]{At: fixedNow, Partial: c.withheld, Unanswered: c.unanswered}}
			f.mexit.Meta.Partial, f.mexit.Meta.Unanswered = c.withheld, c.unanswered
			h := featureHandler(t, config.Defaults(), f, nil)
			for _, target := range []string{"/v1/germany/now", "/v1/nearby?at=52.52,13.405&categories=fuel", "/v1/motorways/A3/exits/58:1:100"} {
				w := do(t, h, http.MethodGet, target, bearer)
				if w.Code != http.StatusOK {
					t.Fatalf("%s: %d %s", target, w.Code, w.Body)
				}
				m := meta(t, decode(t, w))
				got := slices.DeleteFunc(warningCodes(m), func(code string) bool { return code == "data_stale" })
				if !slices.Equal(got, c.want) {
					t.Errorf("%s: warnings %v, want %v", target, got, c.want)
				}
				for _, x := range m["warnings"].([]any) {
					v, _ := x.(map[string]any)
					if d, _ := v["detail"].(string); strings.Contains(d, "licence terms") != (v["code"] == "withheld") {
						t.Errorf("%s: %v says %q", target, v["code"], d)
					}
				}
			}
		})
	}
}
