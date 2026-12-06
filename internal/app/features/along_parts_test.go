package features_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/ampel"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

func alongService(r *roadFake, m *motorwaysFake, isTimeout func(error) bool) *features.Service {
	if r.fake == nil {
		r.fake = &fake{}
	}
	r.reg = append(append([]access.Terms{}, motorwayRegister...), access.Terms{Family: roads.WebcamsFamily, Domain: "roads", UseClasses: all, Version: "v1"})
	return features.New(features.Repositories{Register: r, Roads: r, Motorways: m},
		features.Settings{Language: "en", AlongPartDeadline: 50 * time.Millisecond, IsTimeout: isTimeout}, func() time.Time { return now })
}

// Each part answers its own outcome: the webcams while the camera list is
// current, each at its junction; a part the key may not read is withheld,
// a failed read unavailable, one past its deadline timeout, and only a part
// that lists rows is credited.
func TestTheMotorwayAlongAnswersEachPartWithItsOwnOutcome(t *testing.T) {
	checked, interval := now.Add(-time.Minute), 300.0
	r, m := &roadFake{road: roads.Road{Ref: "A1"}}, &motorwaysFake{webcams: roads.WebcamsRead{
		Rows:  []roads.WebcamRow{{ID: "c1", Label: "A1 Moorfleet", Location: geo.Point{Lat: 53.5, Lon: 10.1}, DistanceM: 12.4}},
		Check: &ampel.Confirmation{At: &checked, IntervalS: &interval},
		Exits: []roads.Junction{{ID: "58:1:1", Name: "Moorfleet", Lat: 53.501, Lon: 10.1}},
	}}
	s := alongService(r, m, nil)
	ctx := context.Background()
	k := key("commercial", []access.Scope{"roads"}, roads.WebcamsFamily)
	a, err := s.MotorwayAlong(ctx, k, "A1", features.AlongQuery{})
	if err != nil || m.gotRoad != "A1" || a.Road != "A1" || a.Webcams == nil || a.Webcams.Outcome != roads.OutcomeOK || a.Webcams.Items[0].Junction.Name != "Moorfleet" ||
		len(a.Meta.Families) != 1 || a.Meta.Families[0].Source.Family != roads.WebcamsFamily || a.Meta.Partial || len(a.Failed) != 0 {
		t.Fatalf("ok: %+v %v", a, err)
	}
	// none listed: empty, nothing credited
	m.webcams.Rows = nil
	if a, err = s.MotorwayAlong(ctx, k, "A1", features.AlongQuery{Needs: []string{roads.AlongWebcams}}); err != nil || a.Webcams.Outcome != roads.OutcomeEmpty || len(a.Meta.Families) != 0 {
		t.Errorf("empty: %+v %v", a, err)
	}
	// not asked
	if a, err = s.MotorwayAlong(ctx, k, "A1", features.AlongQuery{Needs: []string{roads.AlongMessages}}); err != nil || a.Webcams != nil {
		t.Errorf("not asked: %+v %v", a, err)
	}
	// withheld
	if a, err = s.MotorwayAlong(ctx, key("commercial", []access.Scope{"roads"}, "r1"), "A1", features.AlongQuery{}); err != nil ||
		a.Webcams.Outcome != roads.OutcomeWithheld || !a.Meta.Partial || a.Webcams.Items == nil {
		t.Errorf("withheld: %+v %v", a, err)
	}
	// a failed read
	boom := errors.New("boom")
	m.webcamsErr = boom
	if a, err = s.MotorwayAlong(ctx, k, "A1", features.AlongQuery{}); err != nil || a.Webcams.Outcome != roads.OutcomeUnavailable || len(a.Failed) != 1 ||
		a.Failed[0].Part != roads.AlongWebcams || !errors.Is(a.Failed[0].Err, boom) {
		t.Errorf("unavailable: %+v %v", a, err)
	}
	// a driver's timeout, and the part deadline
	s = alongService(r, m, func(err error) bool { return errors.Is(err, boom) })
	if a, err = s.MotorwayAlong(ctx, k, "A1", features.AlongQuery{}); err != nil || a.Webcams.Outcome != roads.OutcomeTimeout {
		t.Errorf("driver timeout: %+v %v", a, err)
	}
	m.webcamsErr, m.webcamsWait = nil, true
	if a, err = s.MotorwayAlong(ctx, k, "A1", features.AlongQuery{}); err != nil || a.Webcams.Outcome != roads.OutcomeTimeout || len(a.Failed) != 1 {
		t.Errorf("deadline: %+v %v", a, err)
	}
	// the request ended
	gone, cancel := context.WithCancel(ctx)
	cancel()
	if _, err = s.MotorwayAlong(gone, k, "A1", features.AlongQuery{}); !errors.Is(err, context.Canceled) {
		t.Errorf("request ended: %v", err)
	}
}

// The road, the register and the credits each fail the answer.
func TestTheMotorwayAlongFailsWithItsReads(t *testing.T) {
	k := key("commercial", []access.Scope{"roads"}, roads.WebcamsFamily)
	ctx, boom := context.Background(), errors.New("boom")
	if _, err := alongService(&roadFake{roadErr: roads.ErrUnknownRoad}, &motorwaysFake{}, nil).MotorwayAlong(ctx, k, "A999", features.AlongQuery{}); !errors.Is(err, roads.ErrUnknownRoad) {
		t.Errorf("unknown road: %v", err)
	}
	if _, err := alongService(&roadFake{fake: &fake{regErr: boom}}, &motorwaysFake{}, nil).MotorwayAlong(ctx, k, "A1", features.AlongQuery{}); !errors.Is(err, boom) {
		t.Errorf("register: %v", err)
	}
	if _, err := alongService(&roadFake{fake: &fake{provErr: boom}}, &motorwaysFake{}, nil).MotorwayAlong(ctx, k, "A1", features.AlongQuery{}); !errors.Is(err, boom) {
		t.Errorf("credits: %v", err)
	}
}
