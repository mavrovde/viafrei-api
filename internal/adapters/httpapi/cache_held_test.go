package httpapi_test

import (
	"net/http"
	"reflect"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/runtime/config"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// A motorway page's answer is held (cache.pages_max_age): it is replayed as
// of its read, its data unchanged, though a family its lamp read took a new
// version since; its ETag is the hash of its data, so a revalidation after
// the hold is a 304 while the rows are the same, and a new answer when they
// changed; its Cache-Control states the hold and the stale-while-revalidate.
func TestAMotorwayPageAnswerIsHeldAsOfItsRead(t *testing.T) {
	req.Covers(t, "NFR-PERF-005", "FR-ROAD-004")
	r := newRoadRigWith(t, config.Defaults())
	first := r.road(t, motorwayURL, "")
	etag := first.Header().Get("ETag")
	if first.Code != http.StatusOK || etag == "" || first.Header().Get("Cache-Control") != "private, max-age=30, stale-while-revalidate=60" {
		t.Fatalf("first: %d %q %q", first.Code, etag, first.Header().Get("Cache-Control"))
	}
	firstData := decode(t, first)["data"]
	// A weather family the lamp read moves: within the hold the answer is
	// the replay of the first read, rows and validator unchanged.
	r.clock.add(10 * time.Second)
	r.versions.change(func(v *fakeVersions) { v.vs[quietWeather] = "w2" })
	replay := r.road(t, motorwayURL, "")
	if replay.Header().Get("Age") != "10" || replay.Header().Get("ETag") != etag {
		t.Fatalf("within the hold: Age %q, ETag %q", replay.Header().Get("Age"), replay.Header().Get("ETag"))
	}
	if !reflect.DeepEqual(decode(t, replay)["data"], firstData) {
		t.Fatalf("the replay's rows differ: %v", decode(t, replay)["data"])
	}
	if w := r.road(t, motorwayURL, etag); w.Code != http.StatusNotModified {
		t.Fatalf("a revalidation within the hold: %d", w.Code)
	}
	// Past the hold the answer is read again: the same rows, a new meta,
	// the same validator, so a revalidation is a 304.
	r.clock.add(91 * time.Second)
	r.versions.change(func(v *fakeVersions) { v.vs[quietWeather] = "w3" })
	if w := r.road(t, motorwayURL, etag); w.Code != http.StatusNotModified || w.Header().Get("ETag") != etag {
		t.Fatalf("the same rows read again: %d %q", w.Code, w.Header().Get("ETag"))
	}
	// Rows that change (the roads family's new version) give a new
	// validator once the hold has passed.
	c := r.features.conditions
	c.Lamp, c.Reason = "green", nil
	r.features.conditions = c
	r.clock.add(91 * time.Second)
	r.versions.change(func(v *fakeVersions) { v.vs["src-alpha-roads"] = "r2" })
	w := r.road(t, motorwayURL, etag)
	if w.Code != http.StatusOK || w.Header().Get("ETag") == etag {
		t.Fatalf("changed rows: %d %q", w.Code, w.Header().Get("ETag"))
	}
	if data, _ := decode(t, w)["data"].(map[string]any); data["lamp"] != "green" {
		t.Fatalf("changed rows: the lamp is %v", data["lamp"])
	}
}

// A held answer that changes with the clock is not replayed at or past that
// instant, and its max-age stops there.
func TestAHeldAnswerEndsWhenItChangesWithTheClock(t *testing.T) {
	req.Covers(t, "NFR-PERF-005", "FR-ROAD-004")
	r := newRoadRigWith(t, config.Defaults())
	c := r.features.conditions
	c.ChangesAt = tp(fixedNow.Add(20 * time.Second))
	r.features.conditions = c
	first := r.road(t, motorwayURL, "")
	if cc := first.Header().Get("Cache-Control"); cc != "private, max-age=20, stale-while-revalidate=60" {
		t.Fatalf("Cache-Control %q", cc)
	}
	r.clock.add(20 * time.Second)
	if w := r.road(t, motorwayURL, ""); w.Header().Get("Age") != "" {
		t.Fatalf("replayed at its change: Age %q", w.Header().Get("Age"))
	}
}

// A held answer is never served stale past its stale allowance: with a
// family it attributes, or one its lamp read, in cache.no_stale_families it
// has no stale-while-revalidate at all and is read again once its max-age
// passed; a stale allowance shorter than the hold and the
// stale-while-revalidate cuts the latter.
func TestAHeldAnswerIsNeverStalePastItsStaleAllowance(t *testing.T) {
	req.Covers(t, "NFR-PERF-005", "NFR-RES-004")
	for name, fam := range map[string]string{"attributed": "src-alpha-roads", "read by the lamp": quietWeather} {
		cfg := config.Defaults()
		cfg.Cache.NoStale = []string{fam}
		r := newRoadRigWith(t, cfg)
		if cc := r.road(t, motorwayURL, "").Header().Get("Cache-Control"); cc != "private, max-age=30" {
			t.Fatalf("%s no-stale family: Cache-Control %q", name, cc)
		}
		r.clock.add(30 * time.Second)
		if w := r.road(t, motorwayURL, ""); w.Header().Get("Age") != "" {
			t.Fatalf("%s no-stale family: replayed past its max-age (Age %q)", name, w.Header().Get("Age"))
		}
	}
	cfg := config.Defaults()
	cfg.Cache.StaleIfError.Roads = 40 * time.Second
	r := newRoadRigWith(t, cfg)
	if cc := r.road(t, motorwayURL, "").Header().Get("Cache-Control"); cc != "private, max-age=30, stale-while-revalidate=10" {
		t.Fatalf("a 40 s stale allowance: Cache-Control %q", cc)
	}
}
