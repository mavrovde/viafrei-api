package features_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/ampel"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	nowpkg "github.com/mavrovde/viafrei-api/internal/domain/now"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// contextFamilies are the named families of the road context along a
// motorway, as a read of both parts asks them.
var contextFamilies = []string{"bb_grenzuebergaenge", "bw_bedarfsumleitungen", "hh_bedarfsumleitungen"}

func alongService(r *roadFake, m *motorwaysFake, isTimeout func(error) bool) *features.Service {
	if r.fake == nil {
		r.fake = &fake{}
	}
	r.reg = append(append([]access.Terms{}, motorwayRegister...), access.Terms{Family: "hh_verkehrskameras", Domain: "roads", UseClasses: all, Version: "v1"})
	for _, f := range append(append(slices.Clone(roads.MessageFamilies()), contextFamilies...), roads.LorryODbLFamilies()...) {
		r.reg = append(r.reg, access.Terms{Family: f, Domain: "roads", UseClasses: all, Version: "v1"})
	}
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
		Rows:   []roads.WebcamRow{{Family: "hh_verkehrskameras", ID: "c1", Label: "A1 Moorfleet", Location: geo.Point{Lat: 53.5, Lon: 10.1}, DistanceM: 12.4}},
		Checks: map[string]*ampel.Confirmation{"hh_verkehrskameras": {At: &checked, IntervalS: &interval}},
		Exits:  []roads.Junction{{ID: "58:1:1", Name: "Moorfleet", Lat: 53.501, Lon: 10.1}},
	}}
	s := alongService(r, m, nil)
	ctx := context.Background()
	k := key("commercial", []access.Scope{"roads"}, "hh_verkehrskameras")
	a, err := s.MotorwayAlong(ctx, k, "A1", features.AlongQuery{Needs: []string{roads.AlongWebcams}})
	if err != nil || m.gotRoad != "A1" || a.Road != "A1" || a.Webcams == nil || a.Webcams.Outcome != roads.OutcomeOK || a.Webcams.Items[0].Junction.Name != "Moorfleet" ||
		len(a.Meta.Families) != 1 || a.Meta.Families[0].Source.Family != "hh_verkehrskameras" || a.Meta.Partial || len(a.Failed) != 0 {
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
	k := key("commercial", []access.Scope{"roads"}, "hh_verkehrskameras")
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

// nowRow is a publisher's report of family at the point.
func nowRow(family, id, eventType string, lat, lon *float64) nowpkg.ReportRow {
	return nowpkg.ReportRow{Origin: "road_event", Source: family, SourceID: "s", SourceKey: id, EventType: &eventType, Lat: lat, Lon: lon, LastSeen: now}
}

// The messages and the bridges are one read of every message source the
// key may read: each part judged from it, a part the key may read none of
// withheld, a failed or late read failing both, only rows credited.
func TestTheMotorwayAlongReadsTheMessagesOnce(t *testing.T) {
	lat, lon, iv := 54.3, 9.7, 300.0
	checked := now.Add(-time.Minute)
	row := func(family, id, eventType string, place, detail *string) roads.MessageRow {
		return roads.MessageRow{ReportRow: nowRow(family, id, eventType, &lat, &lon), PlaceText: place, DetailText: detail}
	}
	place, closed := "A1 Hamburg", "gesperrt"
	r, m := &roadFake{road: roads.Road{Ref: "A1"}}, &motorwaysFake{messages: roads.MessagesRead{
		Rows:   []roads.MessageRow{row("traffic_sh", "1", "accident", &place, nil), row("bridges_sh", "2", "roadworks", nil, &closed)},
		Checks: map[string]ampel.Confirmation{"traffic_sh": {At: &checked, IntervalS: &iv}}, Lands: []string{"01"},
		Exits: []roads.Junction{{ID: "j", Name: "Rendsburg", Lat: 54.3, Lon: 9.7}},
	}}
	s := alongService(r, m, nil)
	ctx := context.Background()
	k := key("commercial", []access.Scope{"roads"}, append([]string{"hh_verkehrskameras"}, roads.MessageFamilies()...)...)
	a, err := s.MotorwayAlong(ctx, k, "A1", features.AlongQuery{Needs: []string{roads.AlongMessages, roads.AlongBridges}})
	if err != nil || m.messagesHit != 1 || len(m.gotMsgFams) != len(roads.MessageFamilies()) || !m.gotMsgAt.Equal(now) || m.gotMsgRoad != "A1" || a.Webcams != nil {
		t.Fatalf("read %+v %v hits %d fams %v", a, err, m.messagesHit, m.gotMsgFams)
	}
	if a.Messages.Outcome != roads.OutcomeOK || len(a.Messages.Items) != 1 || a.Messages.Items[0].Junction.Name != "Rendsburg" || a.Messages.Sight[0] != (roads.PoliceSight{Land: "01", Sight: ampel.SightFresh}) ||
		a.Bridges.Outcome != roads.OutcomeOK || a.Bridges.Items[0].State != "closed" || a.Bridges.Items[0].Name != roads.BridgeWord || a.Bridges.Items[0].NameBy != roads.HeadlineByViaFrei || len(a.Meta.Families) != 2 || a.Meta.Partial {
		t.Errorf("parts %+v %+v %+v", a.Messages, a.Bridges, a.Meta.Families)
	}
	// only the bridges readable: the messages withheld, the read of the bridges' source alone
	kb := key("commercial", []access.Scope{"roads"}, "bridges_sh")
	if a, err = s.MotorwayAlong(ctx, kb, "A1", features.AlongQuery{Needs: []string{roads.AlongMessages, roads.AlongBridges}}); err != nil ||
		a.Messages.Outcome != roads.OutcomeWithheld || a.Messages.Items == nil || a.Messages.Sight == nil || !a.Meta.Partial ||
		len(m.gotMsgFams) != 1 || m.gotMsgFams[0] != "bridges_sh" || a.Bridges.Outcome != roads.OutcomeOK {
		t.Errorf("withheld %+v %v %v", a, err, m.gotMsgFams)
	}
	// a failed read fails both parts
	m.messagesErr = errors.New("boom")
	if a, err = s.MotorwayAlong(ctx, k, "A1", features.AlongQuery{Needs: []string{roads.AlongMessages, roads.AlongBridges}}); err != nil ||
		a.Messages.Outcome != roads.OutcomeUnavailable || a.Bridges.Outcome != roads.OutcomeUnavailable || a.Bridges.Items == nil || len(a.Failed) != 2 || len(a.Meta.Families) != 0 {
		t.Errorf("failed %+v %v", a, err)
	}
	// a read past the deadline
	m.messagesErr, m.messagesWait = nil, true
	if a, err = s.MotorwayAlong(ctx, k, "A1", features.AlongQuery{Needs: []string{roads.AlongBridges}}); err != nil || a.Bridges.Outcome != roads.OutcomeTimeout {
		t.Errorf("late %+v %v", a, err)
	}
}

// The border crossings and the signed detours are one read of the road
// context along the line, for the families the key may read: each part
// lists its kind's rows at their junction and credits their family; a part
// the key may not read is withheld; a failed read fails both, a late one
// times out.
func TestTheMotorwayAlongReadsTheRoadContextOnce(t *testing.T) {
	name, detour := "Pomellen", "U 12"
	r, m := &roadFake{road: roads.Road{Ref: "A11"}}, &motorwaysFake{context: roads.ContextRead{
		Rows: []roads.ContextRow{
			{Kind: roads.BorderKind, Family: "bb_grenzuebergaenge", ID: "b1", Name: &name, At: geo.Point{Lat: 53.3, Lon: 14.4}, DistanceM: 40},
			{Kind: roads.MotorwayDetourKind, Family: "hh_bedarfsumleitungen", ID: "d1", Name: &detour, At: geo.Point{Lat: 53.5, Lon: 10.0}, DistanceM: 300},
		},
		Lands: []string{"12"},
		Exits: []roads.Junction{{ID: "j", Name: "Pomellen", Lat: 53.3, Lon: 14.4}},
	}}
	s := alongService(r, m, nil)
	ctx := context.Background()
	needs := features.AlongQuery{Needs: []string{roads.AlongBorders, roads.AlongDetours}}
	k := key("commercial", []access.Scope{"roads"}, contextFamilies...)
	a, err := s.MotorwayAlong(ctx, k, "A11", needs)
	if err != nil || m.contextHit != 1 || !slices.Equal(m.gotCtxFams, contextFamilies) || !m.gotCtxAt.Equal(now) || m.gotCtxRoad != "A11" || a.Messages != nil {
		t.Fatalf("read %+v %v hits %d fams %v", a, err, m.contextHit, m.gotCtxFams)
	}
	if a.Borders.Outcome != roads.OutcomeOK || len(a.Borders.Items) != 1 || a.Borders.Items[0].Junction.Name != "Pomellen" || !a.Borders.BorderLand ||
		a.Detours.Outcome != roads.OutcomeOK || a.Detours.Items[0].Junction != nil || len(a.Meta.Families) != 2 || a.Meta.Partial {
		t.Errorf("parts %+v %+v %+v", a.Borders, a.Detours, a.Meta.Families)
	}
	// only the detours readable: the borders withheld, the read of the detours' source alone
	kd := key("commercial", []access.Scope{"roads"}, "hh_bedarfsumleitungen")
	if a, err = s.MotorwayAlong(ctx, kd, "A11", needs); err != nil || a.Borders.Outcome != roads.OutcomeWithheld || a.Borders.Items == nil || !a.Meta.Partial ||
		!slices.Equal(m.gotCtxFams, []string{"hh_bedarfsumleitungen"}) || a.Detours.Outcome != roads.OutcomeOK {
		t.Errorf("withheld %+v %v %v", a, err, m.gotCtxFams)
	}
	// a failed read fails both parts
	m.contextErr = errors.New("boom")
	if a, err = s.MotorwayAlong(ctx, k, "A11", needs); err != nil || a.Borders.Outcome != roads.OutcomeUnavailable || a.Detours.Outcome != roads.OutcomeUnavailable ||
		a.Detours.Items == nil || len(a.Failed) != 2 || len(a.Meta.Families) != 0 {
		t.Errorf("failed %+v %v", a, err)
	}
	// a read past the deadline
	m.contextErr, m.contextWait = nil, true
	if a, err = s.MotorwayAlong(ctx, k, "A11", features.AlongQuery{Needs: []string{roads.AlongDetours}}); err != nil || a.Detours.Outcome != roads.OutcomeTimeout {
		t.Errorf("late %+v %v", a, err)
	}
}

// The lorry networks part reads the ODbL networks the key may read, one
// read per network: a failed network costs its block and is logged, both
// failing is unavailable, a key that may read neither is withheld.
func TestTheMotorwayAlongAnswersTheLorryNetworks(t *testing.T) {
	row := roads.LorryAlongRow{Families: []string{"lorry_ivm_vorrangnetz"}, Kinds: []roads.LorryKindCount{{Kind: "ban", N: 1}}}
	r, m := &roadFake{road: roads.Road{Ref: "A5"}}, &motorwaysFake{lorry: roads.LorryRead{Networks: []roads.LorryNetworkRead{{Err: errors.New("sevas down")}, {Row: &row}}}}
	s := alongService(r, m, nil)
	ctx := context.Background()
	needs := features.AlongQuery{Needs: []string{roads.AlongLorry}}
	k := key("commercial", []access.Scope{"roads"}, "lorry_ivm_vorrangnetz")
	a, err := s.MotorwayAlong(ctx, k, "A5", needs)
	if err != nil || a.Lorry == nil || a.Lorry.Outcome != roads.OutcomeOK || len(a.Lorry.Blocks) != 1 || !slices.Equal(m.gotLorryFams, []string{"lorry_ivm_vorrangnetz"}) ||
		len(a.Failed) != 1 || a.Failed[0].Part != roads.AlongLorry || len(a.Meta.Families) != 1 || a.Messages != nil {
		t.Fatalf("lorry %+v %v %v", a, err, m.gotLorryFams)
	}
	m.lorry = roads.LorryRead{Networks: []roads.LorryNetworkRead{{Err: errors.New("sevas down")}, {Err: errors.New("ivm down")}}}
	if a, err = s.MotorwayAlong(ctx, k, "A5", needs); err != nil || a.Lorry.Outcome != roads.OutcomeUnavailable || len(a.Failed) != 2 || len(a.Meta.Families) != 0 {
		t.Errorf("both networks %+v %v", a, err)
	}
	m.lorryErr = errors.New("line down")
	if a, err = s.MotorwayAlong(ctx, k, "A5", needs); err != nil || a.Lorry.Outcome != roads.OutcomeUnavailable || a.Lorry.Blocks == nil || len(a.Meta.Families) != 0 {
		t.Errorf("failed %+v %v", a.Lorry, err)
	}
	m.lorryErr, m.lorryWait = nil, true
	if a, err = s.MotorwayAlong(ctx, k, "A5", needs); err != nil || a.Lorry.Outcome != roads.OutcomeTimeout {
		t.Errorf("late %+v %v", a.Lorry, err)
	}
	m.lorryWait = false
	if a, err = s.MotorwayAlong(ctx, key("commercial", []access.Scope{"roads"}, "hh_verkehrskameras"), "A5", needs); err != nil || a.Lorry.Outcome != roads.OutcomeWithheld || !a.Meta.Partial {
		t.Errorf("withheld %+v %v", a.Lorry, err)
	}
}

// A part read that panics on its own goroutine is raised again on the
// request's, where the handler's recovery answers it (ERR-008).
func TestAnAlongPartThatPanicsPanicsOnTheRequestsGoroutine(t *testing.T) {
	m := &motorwaysFake{webcamsPanic: "index out of range [2] with length 0"}
	defer func() {
		if p, ok := recover().(*features.PartPanic); !ok || p.Value != m.webcamsPanic || len(p.Stack) == 0 {
			t.Fatalf("raised %v, want the part's panic with its stack", p)
		}
	}()
	_, _ = alongService(&roadFake{road: roads.Road{Ref: "A1"}}, m, nil).MotorwayAlong(context.Background(),
		key("commercial", []access.Scope{"roads"}, "hh_verkehrskameras"), "A1", features.AlongQuery{})
	t.Fatal("no panic raised")
}

// TestTheRoadContextAlongReadsEverySourceWithRowsOfItsKind: a source no code
// names, with border crossings or signed detours, is read after the named
// ones and credited; one the key may not read is not.
func TestTheRoadContextAlongReadsEverySourceWithRowsOfItsKind(t *testing.T) {
	r, m := &roadFake{road: roads.Road{Ref: "A11"}}, &motorwaysFake{context: roads.ContextRead{Rows: []roads.ContextRow{
		{Kind: roads.BorderKind, Family: "new-crossings", ID: "b1"}, {Kind: roads.MotorwayDetourKind, Family: "new-detours", ID: "d1"},
	}}}
	s := alongService(r, m, nil)
	for f, kind := range map[string]string{"new-detours": access.RowsMotorwayDetour, "a-new-detours": access.RowsMotorwayDetour, "new-crossings": access.RowsBorderCrossing} {
		r.reg = append(r.reg, access.Terms{Family: f, Domain: "roads", UseClasses: all, Version: "v1", Rows: []string{kind}})
	}
	needs := features.AlongQuery{Needs: []string{roads.AlongBorders, roads.AlongDetours}}
	k := key("commercial", []access.Scope{"roads"}, append(slices.Clone(contextFamilies), "new-crossings", "new-detours", "a-new-detours")...)
	a, err := s.MotorwayAlong(context.Background(), k, "A11", needs)
	want := append([]string{"bb_grenzuebergaenge", "new-crossings"}, []string{"bw_bedarfsumleitungen", "hh_bedarfsumleitungen", "a-new-detours", "new-detours"}...)
	if err != nil || !slices.Equal(m.gotCtxFams, want) || a.Borders.Outcome != roads.OutcomeOK || a.Detours.Outcome != roads.OutcomeOK || len(a.Meta.Families) != 2 {
		t.Errorf("read %v, want %v: %+v %v", m.gotCtxFams, want, a, err)
	}
	k = key("commercial", []access.Scope{"roads"}, contextFamilies...)
	if _, err := s.MotorwayAlong(context.Background(), k, "A11", needs); err != nil || !slices.Equal(m.gotCtxFams, contextFamilies) {
		t.Errorf("without them in the plan: %v %v", m.gotCtxFams, err)
	}
}
