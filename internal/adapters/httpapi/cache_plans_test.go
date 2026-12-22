package httpapi_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// The plans of a kept read may be older than the versions their answer is
// tagged with. With no version moving, such an answer is validated until the
// kept read is due again and no longer: the next read's answer has a
// validator of its own. Plans read for the answer change with their
// families alone.
func TestAnAnswerOfKeptPlansEndsWithTheirRead(t *testing.T) {
	req.Covers(t, "NFR-PERF-005", "FR-BRIEF-005")
	refresh := config.Defaults().DB.KeptRefreshAt
	for name, c := range map[string]struct {
		url string
		set func(f *countingFeatures, keptAt time.Time)
	}{
		"nearby": {"/v1/nearby?at=50.1,8.6&categories=motorways", func(f *countingFeatures, keptAt time.Time) {
			f.nearby = features.NearbyAnswer{
				Motorways: &features.Answer[features.NearbyMotorway]{Items: []features.NearbyMotorway{{Plans: &features.PlansAnswer{Road: "A3", KeptAt: keptAt}}, {}}},
				Parts:     []features.PartResult{{Part: "motorways", Status: features.StatusOK}},
				Meta:      features.Answer[struct{}]{Families: []provenance.Family{f.charging.Families[0]}, At: fixedNow},
			}
		}},
		"plans": {"/v1/motorways/A3/plans", func(f *countingFeatures, keptAt time.Time) {
			f.mwPlans = features.PlansAnswer{Road: "A3", KeptAt: keptAt, Meta: features.Answer[struct{}]{Families: []provenance.Family{f.charging.Families[0]}, At: fixedNow}}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			r := newCacheRig(t, config.Defaults(), "v1")
			c.set(r.features, fixedNow.Add(-10*time.Second))
			etag := r.road(t, c.url, "").Header().Get("ETag")
			if w := r.road(t, c.url, etag); etag == "" || w.Code != http.StatusNotModified {
				t.Fatalf("before the kept read is due: ETag %q, %d", etag, w.Code)
			}
			r.clock.add(refresh - 10*time.Second)
			c.set(r.features, fixedNow.Add(refresh-10*time.Second))
			if w := r.road(t, c.url, etag); w.Code != http.StatusOK || w.Header().Get("ETag") == etag {
				t.Errorf("after the next kept read: %d, ETag %q", w.Code, w.Header().Get("ETag"))
			}

			live := newCacheRig(t, config.Defaults(), "v1")
			c.set(live.features, time.Time{})
			etag = live.road(t, c.url, "").Header().Get("ETag")
			live.clock.add(refresh)
			if w := live.road(t, c.url, etag); etag == "" || w.Code != http.StatusNotModified {
				t.Errorf("plans read for the answer: ETag %q, %d", etag, w.Code)
			}
		})
	}
}
