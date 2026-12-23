package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/httpapi"
	"github.com/mavrovde/viafrei-api/internal/app/admission"
	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/buildinfo"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// tierFeatures notes the tier a card and the late ones are read in; the card
// ends once every late one is read.
type tierFeatures struct {
	*fakeFeatures
	mu    sync.Mutex
	tiers map[string]admission.Tier
	lates sync.WaitGroup
	alone bool // the card ended before the late ones were read
}

func (f *tierFeatures) Charging(ctx context.Context, key access.Record, q energy.Query) (features.Answer[energy.Site], error) {
	read := make(chan struct{})
	go func() { f.lates.Wait(); close(read) }()
	alone := false
	select {
	case <-read:
	case <-ctx.Done():
		alone = true
	}
	f.mu.Lock()
	f.alone, f.tiers["charging"] = alone, admission.TierOf(ctx)
	f.mu.Unlock()
	return f.fakeFeatures.Charging(ctx, key, q)
}

func (f *tierFeatures) late(ctx context.Context, name string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tiers[name] = admission.TierOf(ctx)
	f.lates.Done()
}

func (f *tierFeatures) CityTraffic(ctx context.Context, key access.Record, q roads.CityTrafficQuery) (features.CityTrafficAnswer, error) {
	f.late(ctx, "cityTraffic")
	return f.fakeFeatures.CityTraffic(ctx, key, q)
}

func (f *tierFeatures) RoadContext(ctx context.Context, key access.Record, q roads.ContextQuery) (features.RoadContextAnswer, error) {
	f.late(ctx, "roadContext")
	return f.fakeFeatures.RoadContext(ctx, key, q)
}

func (f *tierFeatures) CoachDepartures(ctx context.Context, key access.Record, q transit.CoachQuery) (features.CoachesAnswer, error) {
	f.late(ctx, "coaches")
	return f.fakeFeatures.CoachDepartures(ctx, key, q)
}

// The late cards are read together with the others, and their reads are
// admitted below the request's tier.
func TestTheLateCardsAreReadWithTheOthersAndBelow(t *testing.T) {
	req.Covers(t, "FR-PLACE-009")
	f := &tierFeatures{fakeFeatures: everyAnswer(), tiers: map[string]admission.Tier{}}
	f.lates.Add(3)
	p := featureScopes()
	p.Key.ID, p.Key.Plan.Tier = "k1", "critical"
	w := do(t, featureHandlerAs(t, config.Defaults(), f, nil, p), http.MethodGet, "/v1/place-cards?at=52.52,13.405", bearer)
	if w.Code != http.StatusOK || f.alone || f.tiers["charging"] != admission.Critical {
		t.Errorf("%d, the late cards waited for another: %v, which was read in %s", w.Code, f.alone, f.tiers["charging"])
	}
	for _, name := range []string{"cityTraffic", "roadContext", "coaches"} {
		if tier, ok := f.tiers[name]; !ok || tier != admission.Standard {
			t.Errorf("%s read %v in tier %s", name, ok, tier)
		}
	}
}

// cityRig answers f from the result cache under vs and a clock.
func cityRig(t *testing.T, f httpapi.Features, vs *fakeVersions, c *clock) http.Handler {
	t.Helper()
	h, err := httpapi.NewHandler(httpapi.Deps{Config: config.Defaults(), Build: buildinfo.Info{Version: "t", Commit: "c"}, ContractVersion: "0.1", Now: c.now,
		Auth: &fakeAuth{p: featureScopes()}, Sources: &fakeSources{register: fixtureRegister}, Features: f, Versions: vs})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func askAgain(t *testing.T, h http.Handler, target, etag string) (code int, tag, cc string) {
	t.Helper()
	hd := bearer.Clone()
	if etag != "" {
		hd.Set("If-None-Match", etag)
	}
	w := do(t, h, http.MethodGet, target, hd)
	return w.Code, w.Header().Get("ETag"), w.Header().Get("Cache-Control")
}

// An answer that lists nothing credits nobody and still has a validator and
// a short max-age; a source it holds back or lets go (the register's
// fingerprint) and a first row end it.
func TestAnEmptyAnswerIsValidatedForAShortTime(t *testing.T) {
	req.Covers(t, "NFR-PERF-005")
	for path, fill := range map[string]func(*fakeFeatures){
		"/v1/city-traffic?at=1,2":              func(f *fakeFeatures) { f.city.traffic = cityFixture().traffic },
		"/v1/road-context?at=1,2":              func(f *fakeFeatures) { f.city.context = cityFixture().context },
		"/v1/coach-departures?at=1,2":          func(f *fakeFeatures) { f.city.coaches = cityFixture().coaches },
		"/v1/parking-bays?at=1,2&radius_m=100": nil,
	} {
		f := everyAnswer()
		f.city.traffic.ChangesAt = fixedNow.Add(time.Hour)
		f.city.context.Meta.At, f.city.coaches.Meta.At = fixedNow, fixedNow
		vs := &fakeVersions{vs: map[string]string{"src-alpha-transit": "t1"}, register: "r1"}
		c := &clock{t: fixedNow}
		h := cityRig(t, f, vs, c)
		code, tag, cc := askAgain(t, h, path, "")
		if code != http.StatusOK || tag == "" || cc != "private, max-age=30" {
			t.Errorf("%s: %d %q %q", path, code, tag, cc)
			continue
		}
		if code, _, _ = askAgain(t, h, path, tag); code != http.StatusNotModified {
			t.Errorf("%s repeated: %d", path, code)
		}
		// read again after its time, still the same
		c.add(31 * time.Second)
		if code, _, _ = askAgain(t, h, path, tag); code != http.StatusNotModified {
			t.Errorf("%s read again: %d", path, code)
		}
		if fill != nil {
			c.add(31 * time.Second)
			fill(f)
			if code, _, _ = askAgain(t, h, path, tag); code != http.StatusOK {
				t.Errorf("%s with a first row: %d", path, code)
			}
			continue
		}
		c.add(10 * time.Second)
		vs.change(func(v *fakeVersions) { v.register = "r2" })
		if code, _, _ = askAgain(t, h, path, tag); code != http.StatusOK {
			t.Errorf("%s under another register: %d", path, code)
		}
	}
}

// Cards with nothing to list keep the bundle's validator and max-age.
func TestEmptyCardsKeepTheBundlesValidator(t *testing.T) {
	req.Covers(t, "FR-PLACE-009")
	f := everyAnswer()
	f.city.traffic.ChangesAt = fixedNow.Add(time.Hour)
	f.city.context.Meta.At, f.city.coaches.Meta.At = fixedNow, fixedNow
	versions := &fakeVersions{vs: map[string]string{}, register: "r1"}
	for _, s := range everySource() {
		versions.vs[s] = "v1"
	}
	h := cityRig(t, f, versions, &clock{t: fixedNow})
	const target = "/v1/place-cards?at=52.52,13.405"
	w := do(t, h, http.MethodGet, target, bearer)
	var body struct {
		Data map[string]struct {
			Status int
			Answer struct {
				Meta struct{ Attribution []any }
			}
		}
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"bays", "cityTraffic", "roadContext", "coaches"} {
		if c := body.Data[name]; c.Status != http.StatusOK || len(c.Answer.Meta.Attribution) != 0 {
			t.Errorf("%s is not an empty answer: %+v", name, c)
		}
	}
	tag := w.Header().Get("ETag")
	if cc := w.Header().Get("Cache-Control"); tag == "" || !strings.HasPrefix(cc, "private, max-age=") || cc == "private, max-age=0" {
		t.Fatalf("the bundle of empty cards: ETag %q, %q", tag, cc)
	}
	if code, _, _ := askAgain(t, h, target, tag); code != http.StatusNotModified {
		t.Errorf("repeated: %d", code)
	}
}

// A coach cancelled after it was listed without a prediction ends the
// answer: the predictions' family is one it was read from. What it lists is
// part of its ETag, so a change no version tells is seen after its max-age.
func TestALaterCancellationEndsACoachAnswer(t *testing.T) {
	req.Covers(t, "FR-TRANSIT-004")
	f := everyAnswer()
	planned := fixedNow.Add(2 * time.Hour)
	f.city.coaches = features.CoachesAnswer{Meta: cityMeta(), Read: []string{"src-alpha-transit", "src-coach-rt"},
		Departures: []transit.CoachDeparture{{Family: "src-alpha-transit", StopID: "s1", Planned: planned, RouteName: sp("N05")}}}
	vs := &fakeVersions{vs: map[string]string{"src-alpha-transit": "t1", "src-coach-rt": "p1"}, register: "r1"}
	c := &clock{t: fixedNow}
	h := cityRig(t, f, vs, c)
	const target = "/v1/coach-departures?at=1,2"
	_, tag, cc := askAgain(t, h, target, "")
	if tag == "" || cc != "private, max-age=30" {
		t.Fatalf("%q %q", tag, cc)
	}
	c.add(5 * time.Second)
	if code, _, _ := askAgain(t, h, target, tag); code != http.StatusNotModified {
		t.Fatalf("unchanged: %d", code)
	}
	f.city.coaches.Departures[0].Cancelled = true
	vs.change(func(v *fakeVersions) { v.vs["src-coach-rt"] = "p2" })
	c.add(5 * time.Second)
	code, cancelled, _ := askAgain(t, h, target, tag)
	if code != http.StatusOK || cancelled == tag {
		t.Fatalf("cancelled: %d %q", code, cancelled)
	}
	// a departure enters the window with the clock alone
	f.city.coaches.Departures = append(f.city.coaches.Departures, transit.CoachDeparture{Family: "src-alpha-transit", StopID: "s2", Planned: planned.Add(time.Hour)})
	c.add(31 * time.Second)
	if code, _, _ = askAgain(t, h, target, cancelled); code != http.StatusOK {
		t.Errorf("a new departure: %d", code)
	}
}

// A parking list whose forecast could not be read stands, says so and is
// asked again soon.
func TestAParkingListStandsWithoutItsForecast(t *testing.T) {
	req.Covers(t, "FR-PARK-001")
	f := everyAnswer()
	f.parking.Around = &parking.Around{ForecastUnread: true}
	vs := &fakeVersions{vs: map[string]string{}, register: "r1"}
	for _, s := range everySource() {
		vs.vs[s] = "v1"
	}
	h := cityRig(t, f, vs, &clock{t: fixedNow})
	var d []map[string]any
	const target = "/v1/parking-options?at=52.52,13.405&include=forecast"
	m := answerOf(t, h, target, &d)
	warned := false
	for _, w := range m["warnings"].([]any) {
		warned = warned || w.(map[string]any)["code"] == "partial" && strings.Contains(w.(map[string]any)["detail"].(string), "forecast")
	}
	if len(d) != len(f.parking.Items) || !warned {
		t.Errorf("%d sites, meta %v", len(d), m)
	}
	_, tag, cc := askAgain(t, h, target, "")
	if tag == "" || cc != "private, max-age=15" {
		t.Errorf("%q %q", tag, cc)
	}
	f.parking.Around = &parking.Around{Forecasts: make([]*parking.Forecast, len(f.parking.Items))}
	if _, read, _ := askAgain(t, cityRig(t, f, vs, &clock{t: fixedNow}), target, ""); read == tag {
		t.Error("a read forecast has the unread one's ETag")
	}
}

// everySource are the families the fixtures' answers credit.
func everySource() []string {
	var out []string
	for _, n := range []string{"alpha", "beta", "gamma", "delta", "epsilon", "zeta", "omega", "lsr"} {
		for _, d := range []string{"energy", "parking", "bays", "places", "roads", "transit", "weather", "rules"} {
			out = append(out, "src-"+n+"-"+d)
		}
	}
	return out
}
