package httpapi_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/runtime/config"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// unavailableSentence is what a parking answer says of a family switched
// off on the instance (api#111 K5, B9).
const unavailableSentence = "its data is unavailable, which is not the same as no data"

// TestAParkingAnswerSaysASwitchedOffFamilyIsUnavailable: the partial
// warning, which no licence case has, of the parking list, the motorway's parking and the place
// overview says that a switched-off family's data is unavailable, and says
// no such thing when none is switched off.
func TestAParkingAnswerSaysASwitchedOffFamilyIsUnavailable(t *testing.T) {
	req.Covers(t, "FR-PARK-003", "SEC-033")
	targets := []string{"/v1/parking-options?at=52.52,13.405", "/v1/motorways/A7/parking-options", "/v1/places/pl-1/overview"}
	partial := func(off bool) map[string]string {
		t.Helper()
		f := everyAnswer()
		f.parking.Partial, f.overview.Partial = true, true // withheld beside it
		if off {
			f.parking.Unavailable = []string{"src-delta-parking"}
			f.overview.Parking.Unavailable = []string{"src-delta-parking"}
		}
		h := featureHandler(t, config.Defaults(), f, nil)
		out := map[string]string{}
		for _, target := range targets {
			w := do(t, h, http.MethodGet, target, bearer)
			if w.Code != http.StatusOK {
				t.Fatalf("%s: %d %s", target, w.Code, w.Body)
			}
			warnings, _ := meta(t, decode(t, w))["warnings"].([]any)
			for _, x := range warnings {
				if entry, _ := x.(map[string]any); entry["code"] == "partial" {
					out[target], _ = entry["detail"].(string)
				}
			}
		}
		return out
	}
	on, off := partial(false), partial(true)
	for _, target := range targets {
		if on[target] != "" {
			t.Errorf("%s with nothing switched off: %q", target, on[target])
		}
		if !strings.HasSuffix(off[target], unavailableSentence+".") || strings.Contains(off[target], "licence terms") {
			t.Errorf("%s with a family switched off: %q", target, off[target])
		}
	}
}
