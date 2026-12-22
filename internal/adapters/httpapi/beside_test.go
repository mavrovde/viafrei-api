package httpapi_test

import (
	"bytes"
	"context"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
)

// slowAnswers is fakeFeatures whose reads of the road and the stops card
// each take slowRead; the lorry read panics with lorryPanic when it is set.
type slowAnswers struct {
	*fakeFeatures
	lorryPanic any
}

const slowRead = 100 * time.Millisecond

func (s slowAnswers) RoadConditions(ctx context.Context, k access.Record, q roads.AreaQuery) (features.Conditions, error) {
	time.Sleep(slowRead)
	return s.fakeFeatures.RoadConditions(ctx, k, q)
}

func (s slowAnswers) PlaceLorry(ctx context.Context, k access.Record, at geo.Point) (features.PlaceLorryAnswer, error) {
	time.Sleep(slowRead)
	if s.lorryPanic != nil {
		panic(s.lorryPanic)
	}
	return s.fakeFeatures.PlaceLorry(ctx, k, at)
}

func (s slowAnswers) StopFacilities(ctx context.Context, k access.Record, ids []string, limit int) ([]*features.StationFacilities, error) {
	time.Sleep(slowRead)
	return s.fakeFeatures.StopFacilities(ctx, k, ids, limit)
}

func (s slowAnswers) Sharing(ctx context.Context, k access.Record, q transit.SharingQuery) (features.SharingAnswer, error) {
	time.Sleep(slowRead)
	return s.fakeFeatures.Sharing(ctx, k, q)
}

// Reads that ask the position alone run beside each other: the lorry
// networks beside the situations, the sharing beside the stops' facilities,
// so each answer takes its slowest read, not their sum.
func TestIndependentReadsOfACardRunSideBySide(t *testing.T) {
	f := everyAnswer()
	f.placeLorry.LongCredited = []string{}
	f.stops.Items = []transit.StopBoard{{Stop: transit.NearStop{StopNear: transit.StopNear{Root: "1:de:05315:11201", Name: "Dom", Family: "src-alpha-transit"}}}}
	for _, c := range []struct{ target, part string }{
		{"/v1/road-conditions?at=50.8,12.2&include=lorry", `"lorry":{`},
		{"/v1/stop-boards?at=50.94,6.96&include=facilities,sharing", `"sharing":{`},
	} {
		synctest.Test(t, func(t *testing.T) {
			h := featureHandler(t, config.Defaults(), slowAnswers{fakeFeatures: f}, nil)
			start := time.Now()
			w := do(t, h, http.MethodGet, c.target, bearer)
			if took := time.Since(start); w.Code != http.StatusOK || took != slowRead {
				t.Errorf("%s: %d after %v, want one read's %v", c.target, w.Code, took, slowRead)
			}
			if !strings.Contains(w.Body.String(), c.part) {
				t.Errorf("%s: no %s in %s", c.target, c.part, w.Body)
			}
		})
	}
}

// The stops' facilities are one read, however many stops the board has.
func TestTheStopsFacilitiesAreOneRead(t *testing.T) {
	f := everyAnswer()
	f.stops.Items = nil
	for _, id := range []string{"1:de:05315:11201", "1:de:05315:11202", "1:de:05315:11203"} {
		f.stops.Items = append(f.stops.Items, transit.StopBoard{Stop: transit.NearStop{StopNear: transit.StopNear{Root: id, Name: "Dom", Family: "src-alpha-transit"}}})
	}
	w := do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/stop-boards?at=50.94,6.96&include=facilities", bearer)
	if w.Code != http.StatusOK || f.facilReads != 1 || strings.Count(w.Body.String(), `"facilities":{`) != 3 {
		t.Errorf("%d, %d reads: %s", w.Code, f.facilReads, w.Body)
	}
}

// At most config's ReadsAtOnce of them run together: a key whose share is
// one permit has them read one after another.
func TestTheReadsOfACardKeepReadsAtOnce(t *testing.T) {
	f := everyAnswer()
	f.placeLorry.LongCredited = []string{}
	cfg := config.Defaults()
	cfg.Tiers.PerKeyInflight = 1
	synctest.Test(t, func(t *testing.T) {
		h := featureHandler(t, cfg, slowAnswers{fakeFeatures: f}, nil)
		start := time.Now()
		w := do(t, h, http.MethodGet, "/v1/road-conditions?at=50.8,12.2&include=lorry", bearer)
		if took := time.Since(start); w.Code != http.StatusOK || took != 2*slowRead {
			t.Errorf("%d after %v, want two reads' %v", w.Code, took, 2*slowRead)
		}
	})
}

// A panic of the read beside is the request's own 500, logged with the stack
// it was raised with; the process goes on.
func TestAPanicOfTheReadBesideIsTheRequests(t *testing.T) {
	for name, v := range map[string]any{
		"plain":              "lorry",
		"carrying its stack": &features.PartPanic{Value: "lorry", Stack: []byte("PlaceLorry")},
	} {
		var log bytes.Buffer
		h := featureHandler(t, config.Defaults(), slowAnswers{fakeFeatures: everyAnswer(), lorryPanic: v}, &log)
		w := do(t, h, http.MethodGet, "/v1/road-conditions?at=50.8,12.2&include=lorry", bearer)
		if w.Code != http.StatusInternalServerError || !strings.Contains(log.String(), "PlaceLorry") {
			t.Errorf("%s: %d, logged %s", name, w.Code, log.String())
		}
	}
}
