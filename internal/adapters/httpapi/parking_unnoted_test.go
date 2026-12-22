package httpapi_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/runtime/config"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// TestAParkingAnswerNamesTheCauseOfUnavailableData (api#111 K5, B5, B9):
// data is unavailable for one of two causes and the warning states the one
// that holds, never the other: a family switched off on the instance, or a
// family whose figures may only be given beside register notes of which
// one is missing. Neither names the family.
func TestAParkingAnswerNamesTheCauseOfUnavailableData(t *testing.T) {
	req.Covers(t, "FR-PARK-003", "SEC-033")
	const switched, notes = "is switched off on this instance", "beside its register notes, and one of them is missing"
	for name, c := range map[string]struct {
		off, unnoted []string
		says, silent []string
	}{
		"switched off":  {off: []string{"src-delta-parking"}, says: []string{switched}, silent: []string{notes}},
		"notes missing": {unnoted: []string{"src-delta-parking"}, says: []string{notes}, silent: []string{switched}},
		"both":          {off: []string{"src-delta-parking"}, unnoted: []string{"src-gamma-parking"}, says: []string{switched, notes}},
		"neither":       {silent: []string{switched, notes, unavailableSentence}},
	} {
		f := everyAnswer()
		f.parking.Partial, f.overview.Partial = true, true
		f.parking.Unavailable, f.parking.Unnoted = c.off, c.unnoted
		f.overview.Parking.Unavailable, f.overview.Parking.Unnoted = c.off, c.unnoted
		h := featureHandler(t, config.Defaults(), f, nil)
		for _, target := range []string{"/v1/parking-options?at=52.52,13.405", "/v1/motorways/A7/parking-options", "/v1/places/pl-1/overview"} {
			w := do(t, h, http.MethodGet, target, bearer)
			if w.Code != http.StatusOK {
				t.Fatalf("%s, %s: %d %s", name, target, w.Code, w.Body)
			}
			detail := ""
			warnings, _ := meta(t, decode(t, w))["warnings"].([]any)
			for _, x := range warnings {
				if entry, _ := x.(map[string]any); entry["code"] == "partial" {
					detail, _ = entry["detail"].(string)
				}
			}
			for _, s := range c.says {
				if !strings.Contains(detail, s) || !strings.Contains(detail, unavailableSentence) {
					t.Errorf("%s, %s: the warning does not say %q: %q", name, target, s, detail)
				}
			}
			for _, s := range append(c.silent, "src-delta-parking", "src-gamma-parking") {
				if strings.Contains(detail, s) {
					t.Errorf("%s, %s: the warning says %q: %q", name, target, s, detail)
				}
			}
		}
	}
}
