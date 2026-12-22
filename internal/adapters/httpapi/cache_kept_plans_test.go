package httpapi_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// The plans of a kept read may be older than the versions their answer is
// tagged with. With no version moving, such an answer is held until the
// keeper's next read has landed; the answer read again then has the same
// validator while the plans are the same, and another one once they changed.
// While the keeper's reads are overdue it is held for one more try each
// time, never read on every request. Plans read for the answer end with
// their families alone.
func TestAnAnswerOfKeptPlansEndsOnceTheNextReadHasLanded(t *testing.T) {
	db := config.Defaults().DB
	try := db.KeptTick + db.KeptTimeout
	plans := func(id string, keptAt time.Time) features.PlansAnswer {
		return features.PlansAnswer{Road: "A3", KeptAt: keptAt, MotorwayPlans: roads.MotorwayPlans{Stale: []roads.SourceCheck{{Family: id}}}}
	}
	for name, c := range map[string]struct {
		url string
		set func(f *countingFeatures, p features.PlansAnswer)
	}{
		"nearby": {"/v1/nearby?at=50.1,8.6&categories=motorways", func(f *countingFeatures, p features.PlansAnswer) {
			f.nearby = features.NearbyAnswer{
				Motorways: &features.Answer[features.NearbyMotorway]{Items: []features.NearbyMotorway{{Plans: &p}, {}}},
				Parts:     []features.PartResult{{Part: "motorways", Status: features.StatusOK}},
				Meta:      features.Answer[struct{}]{Families: []provenance.Family{f.charging.Families[0]}, At: fixedNow},
			}
		}},
		"plans": {"/v1/motorways/A3/plans", func(f *countingFeatures, p features.PlansAnswer) {
			p.Meta = features.Answer[struct{}]{Families: []provenance.Family{f.charging.Families[0]}, At: fixedNow}
			f.mwPlans = p
		}},
	} {
		t.Run(name, func(t *testing.T) {
			req.Covers(t, "NFR-PERF-005", "FR-BRIEF-005")
			cfg := config.Defaults()
			cfg.Cache.MaxAge.Energy = time.Hour // the credited family's domain
			r := newCacheRig(t, cfg, "v1")
			replayed := func(when string, want bool) {
				t.Helper()
				if w := r.road(t, c.url, ""); w.Code != http.StatusOK || (w.Header().Get("Age") != "") != want {
					t.Errorf("%s: %d, Age %q, want replayed %v", when, w.Code, w.Header().Get("Age"), want)
				}
			}
			c.set(r.features, plans("a", fixedNow))
			etag := r.road(t, c.url, "").Header().Get("ETag")
			r.clock.add(db.KeptRefreshAt + try - time.Second)
			replayed("before the next read has landed", true)
			// Landed with the same plans: read again, the same validator.
			c.set(r.features, plans("a", fixedNow.Add(db.KeptRefreshAt)))
			r.clock.add(time.Second)
			if w := r.road(t, c.url, etag); etag == "" || w.Code != http.StatusNotModified {
				t.Errorf("the same plans of a later read: ETag %q, %d", etag, w.Code)
			}
			// Overdue, the keeper's reads fail: read once a try.
			r.clock.add(db.KeptRefreshAt + try)
			replayed("overdue", false)
			r.clock.add(time.Second)
			replayed("overdue, asked again", true)
			r.clock.add(try)
			replayed("after one more try", false)
			// Landed with other plans: never a 304 of the old ones.
			c.set(r.features, plans("b", r.clock.now()))
			r.clock.add(try)
			if w := r.road(t, c.url, etag); w.Code != http.StatusOK || w.Header().Get("ETag") == etag {
				t.Errorf("changed plans: %d, ETag %q", w.Code, w.Header().Get("ETag"))
			}

			r = newCacheRig(t, cfg, "v1")
			c.set(r.features, plans("a", time.Time{}))
			replayed("read for the answer", false)
			r.clock.add(db.KeptRefreshAt + 2*try)
			replayed("read for the answer, asked later", true)
		})
	}
}
