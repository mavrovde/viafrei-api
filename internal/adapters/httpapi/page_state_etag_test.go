package httpapi_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/runtime/config"
)

// An answer stored for one state of a page is never confirmed for another:
// the site its source lists no more has another ETag under the same versions.
func TestAPagesStateIsPartOfItsETag(t *testing.T) {
	last := fixedNow.Add(-48 * time.Hour)
	tag := func(asked string, reported *time.Time) string {
		r := newCacheRig(t, config.Defaults(), "v1")
		slug := "tanke-koeln"
		r.features.charging.Items = r.features.charging.Items[:1]
		r.features.charging.Items[0].Slug, r.features.charging.Items[0].LastReported = &slug, reported
		w := do(t, r.h, http.MethodGet, "/v1/charging-options/"+asked, http.Header{"Authorization": {"Bearer x"}})
		if w.Code != http.StatusOK || w.Header().Get("ETag") == "" {
			t.Fatalf("%s: %d %v", asked, w.Code, w.Header())
		}
		return w.Header().Get("ETag")
	}
	listed := tag("tanke-koeln", nil)
	if again := tag("tanke-koeln", nil); again != listed {
		t.Errorf("the same answer has two ETags: %s, %s", listed, again)
	}
	if waiting := tag("tanke-koeln", &last); waiting == listed {
		t.Errorf("listed and not listed any more share the ETag %s", listed)
	}
}
