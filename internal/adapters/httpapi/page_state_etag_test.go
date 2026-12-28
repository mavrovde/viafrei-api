package httpapi_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/runtime/config"
)

// An answer stored for one state of a page is never confirmed for another:
// the site its source lists no more has another ETag under the same versions.
func TestAPagesStateAndAddressArePartOfItsETag(t *testing.T) {
	last := fixedNow.Add(-48 * time.Hour)
	tag := func(asked, slug string, reported *time.Time) string {
		r := newCacheRig(t, config.Defaults(), "v1")
		r.features.charging.Items = r.features.charging.Items[:1]
		r.features.charging.Items[0].Slug, r.features.charging.Items[0].LastReported = &slug, reported
		w := do(t, r.h, http.MethodGet, "/v1/charging-options/"+asked, http.Header{"Authorization": {"Bearer x"}})
		if w.Code != http.StatusOK || w.Header().Get("ETag") == "" {
			t.Fatalf("%s: %d %v", asked, w.Code, w.Header())
		}
		return w.Header().Get("ETag")
	}
	listed := tag("tanke-koeln", "tanke-koeln", nil)
	if again := tag("tanke-koeln", "tanke-koeln", nil); again != listed {
		t.Errorf("the same answer has two ETags: %s, %s", listed, again)
	}
	if waiting := tag("tanke-koeln", "tanke-koeln", &last); waiting == listed {
		t.Errorf("listed and not listed any more share the ETag %s", listed)
	}
	// Renamed twice: the first address leads to the last one, and an answer
	// that led to the one between is not confirmed.
	if between, now := tag("tanke-alt", "tanke-mitte", nil), tag("tanke-alt", "tanke-koeln", nil); between == now {
		t.Errorf("two present addresses share the ETag %s", now)
	}
}
