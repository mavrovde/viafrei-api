package features_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/ampel"
	"github.com/mavrovde/viafrei-api/internal/domain/answers"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// roadRegister: two roads families, one for consumer use only, and two
// weather families, one for consumer use only.
var roadRegister = []access.Terms{
	{Family: "r1", Domain: "roads", UseClasses: all, Version: "v1"},
	{Family: "r2", Domain: "roads", UseClasses: []access.UseClass{"consumer"}, Version: "v1"},
	{Family: "e1", Domain: "energy", UseClasses: all, Version: "v1"},
	{Family: "w1", Domain: "weather", UseClasses: all, Version: "v1"},
	{Family: "w2", Domain: "weather", UseClasses: []access.UseClass{"consumer"}, Version: "v1"},
}

type roadFake struct {
	*fake
	// readAt is the kept read's instant the area page carries (#365).
	readAt time.Time
	// next is the area page's NextChange.
	next             *time.Time
	road             roads.Road
	roadErr, readErr error
	motorway         roads.MotorwayRead
	motorwayErr      error
	gotMotorway      *roads.MotorwayQuery
	roadStatus       roads.RoadStatusRead
	roadStatusErr    error
	gotRoadStatus    *roads.RoadStatusQuery
	sits             []roads.Situation
	counts           map[string]int
	msgs             []roads.Message
	warns            []roads.Warning
	stale, missing   []string
	// unconfirmed families have no confirmation; lapsed ones were last
	// confirmed an hour before now.
	unconfirmed, lapsed []string
	// states overrides the states in scope ("01" when nil); coverage the
	// coverage of state "01" (own r1, carried r2 when nil).
	states   []string
	coverage *ampel.Coverage
	// placed are the families that placed the scope's situations in a Land.
	placed []string
	// covering are the families an unregistered road's read names.
	covering             []string
	gotSince             time.Time
	gotRoad              roads.CorridorQuery
	gotArea              roads.AreaQuery
	gotFamilies          []string
	gotFams              roads.Families
	gotNow               time.Time
	roadCalls, readCalls int
}

func (f *roadFake) Road(_ context.Context, ref string) (roads.Road, error) {
	f.roadCalls++
	f.gotRoad.Road = ref
	return f.road, f.roadErr
}

// page answers every family given fresh at now, except those in f.stale,
// and leaves out those in f.missing; every family it answers is confirmed
// at now, except those in f.unconfirmed and f.lapsed; the warnings only
// when a weather family was given, and the coverage only of the roads
// families given, as the store reads them.
func (f *roadFake) page(fams roads.Families, more bool) roads.Page {
	p := roads.Page{Items: f.sits, HasMore: more, Counts: f.counts, Messages: f.msgs, States: []string{"01"},
		Coverage: map[string]ampel.Coverage{}, Confirmations: map[string]ampel.Confirmation{}, Placed: f.placed}
	if f.states != nil {
		p.States = f.states
	}
	if len(fams.Weather) > 0 {
		p.Warnings = append([]roads.Warning{}, f.warns...)
	}
	cov := ampel.Coverage{Own: []string{"r1"}, Carried: []string{"r2"}}
	if f.coverage != nil {
		cov = *f.coverage
	}
	read := func(fs []string) []string {
		return slices.DeleteFunc(slices.Clone(fs), func(x string) bool { return !slices.Contains(fams.Roads, x) })
	}
	if c := (ampel.Coverage{Own: read(cov.Own), Carried: read(cov.Carried), CurrentOnly: read(cov.CurrentOnly)}); len(c.Own)+len(c.Carried) > 0 {
		p.Coverage["01"] = c
	}
	old := now.Add(-2 * time.Minute)
	gone := now.Add(-time.Hour)
	for _, fam := range append(slices.Clone(fams.Roads), fams.Weather...) {
		if slices.Contains(f.missing, fam) {
			continue
		}
		pf := provenance.Family{Source: access.Source{Family: fam}, StaleAfter: time.Minute, DataAsOf: &now}
		if slices.Contains(f.stale, fam) {
			pf.DataAsOf = &old
		}
		p.Sources = append(p.Sources, pf)
		switch {
		case slices.Contains(f.unconfirmed, fam):
		case slices.Contains(f.lapsed, fam):
			p.Confirmations[fam] = ampel.Confirmation{At: &gone}
		default:
			p.Confirmations[fam] = ampel.Confirmation{At: &now}
		}
	}
	return p
}

func (f *roadFake) Motorway(_ context.Context, q roads.MotorwayQuery) (roads.MotorwayRead, error) {
	f.gotMotorway = &q
	return f.motorway, f.motorwayErr
}

func (f *roadFake) RoadStatus(_ context.Context, q roads.RoadStatusQuery) (roads.RoadStatusRead, error) {
	f.gotRoadStatus = &q
	return f.roadStatus, f.roadStatusErr
}

func (f *roadFake) SituationsOnRoad(_ context.Context, q roads.CorridorQuery, fams roads.Families, at time.Time) (roads.Page, error) {
	f.readCalls++
	f.gotRoad, f.gotFams, f.gotNow = q, fams, at
	p := f.page(fams, true)
	if q.Unregistered {
		p.Covering = f.covering
	}
	return p, f.readErr
}

func (f *roadFake) SituationsNear(_ context.Context, q roads.AreaQuery, fams roads.Families, at time.Time) (roads.Page, error) {
	f.readCalls++
	f.gotArea, f.gotFams, f.gotNow = q, fams, at
	p := f.page(fams, false)
	p.ReadAt, p.NextChange = f.readAt, f.next
	return p, f.readErr
}

func (f *roadFake) Situation(_ context.Context, id string, fams []string, endedSince time.Time) (roads.Situation, error) {
	f.readCalls++
	f.gotFamilies, f.gotSince = fams, endedSince
	if len(f.sits) == 0 {
		return roads.Situation{}, f.readErr
	}
	s := f.sits[0]
	s.ID = id
	return s, f.readErr
}

// Situations answers sits[0] for each id but "gone", counting one read.
func (f *roadFake) Situations(_ context.Context, ids []string, fams []string, endedSince time.Time) ([]roads.Situation, error) {
	f.readCalls++
	f.gotFamilies, f.gotSince = fams, endedSince
	if f.readErr != nil {
		return nil, f.readErr
	}
	var out []roads.Situation
	for _, id := range ids {
		if len(f.sits) > 0 && id != "gone" {
			s := f.sits[0]
			s.ID = id
			out = append(out, s)
		}
	}
	return out, nil
}

func roadService(f *roadFake) *features.Service {
	if f.fake == nil {
		f.fake = &fake{}
	}
	f.reg = roadRegister
	return features.New(features.Repositories{Register: f, Roads: f},
		features.Settings{Language: "en", EndedRetention: 24 * time.Hour}, func() time.Time { return now })
}

var (
	roadsScope   = []access.Scope{"roads"}
	weatherScope = []access.Scope{"roads", "weather"}
)

func msg(kind roads.Kind, headline string) roads.Message {
	return roads.Message{Record: roads.RecordTrafficMessage, Kind: kind, Headline: headline}
}

func lit(t *testing.T, name string, c features.Conditions, lamp roads.Lamp, reason roads.Reason) {
	t.Helper()
	if c.Lamp != lamp || (reason == "") != (c.Reason == nil) || (c.Reason != nil && *c.Reason != reason) {
		t.Errorf("%s: lamp %s %v, want %s %q", name, c.Lamp, c.Reason, lamp, reason)
	}
}

func TestMotorwayConditionsResolveTheRoadFirst(t *testing.T) {
	req.Covers(t, "FR-ROAD-001")
	f := &roadFake{roadErr: errStore, fake: &fake{regErr: errStore}}
	if _, err := roadService(f).MotorwayConditions(context.Background(), key("commercial", roadsScope), roads.CorridorQuery{Road: "A8"}); !errors.Is(err, errStore) {
		t.Fatalf("got %v", err)
	}
	if f.regCalls != 0 || f.readCalls != 0 {
		t.Errorf("a failed road read went on to the register (%d) or the situations (%d)", f.regCalls, f.readCalls)
	}
}

// TestAnUnregisteredRoadIsAnsweredWithWhatWasRead (G6): a road the register
// does not hold is answered, as the platform's roadworks-ahead answer
// answers it, from the situations that name it, with the families read that
// hold any situation on a road of its class; a read naming none answers an
// empty, never a nil, coverage.
func TestAnUnregisteredRoadIsAnsweredWithWhatWasRead(t *testing.T) {
	req.Covers(t, "FR-ROAD-001", "FR-ROAD-003")
	ctx := context.Background()
	for _, tc := range []struct {
		ref      string
		class    roads.Class
		covering []string
		want     []string
	}{
		{"L1025", roads.ClassState, []string{"r1"}, []string{"r1"}},
		{"B6", roads.ClassFederal, nil, []string{}},
	} {
		f := &roadFake{roadErr: roads.ErrUnknownRoad, covering: tc.covering}
		c, err := roadService(f).MotorwayConditions(ctx, key("commercial", roadsScope, "r1", "r2"), roads.CorridorQuery{Road: tc.ref, Limit: 5})
		if err != nil {
			t.Fatalf("%s: %v", tc.ref, err)
		}
		if !f.gotRoad.Unregistered || f.gotRoad.Class != tc.class || f.gotRoad.Road != tc.ref {
			t.Errorf("%s: asked %+v", tc.ref, f.gotRoad)
		}
		if c.Road == nil || c.Road.Ref != tc.ref || c.Road.Class != tc.class || c.Road.States == nil || len(c.Road.States) != 0 {
			t.Errorf("%s: road %+v", tc.ref, c.Road)
		}
		if c.Covering == nil || !slices.Equal(c.Covering, tc.want) {
			t.Errorf("%s: covering %#v, want %#v", tc.ref, c.Covering, tc.want)
		}
		if len(c.Families) != 0 {
			t.Errorf("%s: an empty answer credits %v", tc.ref, c.Families)
		}
	}
	// A motorway the register lacks is unknown, as the platform refuses it.
	f := &roadFake{roadErr: roads.ErrUnknownRoad}
	if _, err := roadService(f).MotorwayConditions(ctx, key("commercial", roadsScope, "r1"), roads.CorridorQuery{Road: "A999", Limit: 5}); !errors.Is(err, roads.ErrUnknownRoad) || f.readCalls != 0 {
		t.Errorf("unknown motorway: %v, %d reads", err, f.readCalls)
	}
	// A watch reads it as any other road the register lacks.
	f = &roadFake{roadErr: roads.ErrUnknownRoad, covering: []string{"r1"}}
	c, err := roadService(f).MotorwayConditions(ctx, key("commercial", roadsScope, "r1"), roads.CorridorQuery{Road: "A999", Limit: 5, AnyMotorway: true})
	if err != nil || !f.gotRoad.Unregistered || f.gotRoad.Class != roads.ClassMotorway || c.Road == nil || c.Road.Ref != "A999" || len(c.Families) != 0 {
		t.Errorf("unknown motorway, watched: %+v, asked %+v, %v", c, f.gotRoad, err)
	}
	// A registered road names no coverage.
	f = &roadFake{road: roads.Road{Ref: "A8", Class: roads.ClassMotorway}, covering: []string{"r1"}}
	c, err = roadService(f).MotorwayConditions(ctx, key("commercial", roadsScope, "r1"), roads.CorridorQuery{Road: "A8", Limit: 5})
	if err != nil || c.Covering != nil || f.gotRoad.Unregistered {
		t.Errorf("registered road: covering %v, unregistered %v, %v", c.Covering, f.gotRoad.Unregistered, err)
	}
}

func TestMotorwayConditionsAreGatedAttributedAndLit(t *testing.T) {
	req.Covers(t, "FR-ROAD-003", "FR-ROAD-004", "SEC-030", "ENV-003")
	ctx := context.Background()
	f := &roadFake{
		road: roads.Road{Ref: "A8", Class: roads.ClassMotorway},
		sits: []roads.Situation{{ID: "a", Family: "r1"}, {ID: "b", Family: "r1"}},
		msgs: []roads.Message{msg(roads.KindRoadworks, "Baustelle")},
	}
	commercial := key("commercial", weatherScope, "r1", "r2", "e1", "w1")
	c, err := roadService(f).MotorwayConditions(ctx, commercial, roads.CorridorQuery{Road: "A8", Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if c.Road == nil || c.Road.Ref != "A8" || f.gotRoad.Road != "A8" || f.gotRoad.Limit != 1 || !slices.Equal(f.gotFams.Roads, []string{"r1"}) || !slices.Equal(f.gotFams.Weather, []string{"w1"}) || !f.gotNow.Equal(now) {
		t.Errorf("road %v, asked %+v of %v", c.Road, f.gotRoad, f.gotFams)
	}
	if !c.Partial || !c.HasMore || !c.At.Equal(now) || len(c.Items) != 2 || !slices.Equal(names(c.Families), []string{"r1", "w1"}) {
		t.Errorf("answer %+v", c.Answer)
	}
	// Works on the carriageway are amber, and come before the limited sight
	// of r2, which is withheld from a commercial key.
	lit(t, "works on a partial answer", c, roads.LampAmber, roads.ReasonNarrowing)
	f.msgs = nil
	c, _ = roadService(f).MotorwayConditions(ctx, commercial, roads.CorridorQuery{Road: "A8"})
	lit(t, "nothing on a partial answer", c, roads.LampAmber, roads.ReasonLimitedSight)
	// A safety word is red on any kind, even on a partial answer; a word
	// outside the platform's list is any other message.
	f.msgs = []roads.Message{msg(roads.KindOther, "Falschfahrer auf der A8")}
	c, _ = roadService(f).MotorwayConditions(ctx, commercial, roads.CorridorQuery{Road: "A8"})
	lit(t, "a wrong-way driver", c, roads.LampRed, roads.ReasonSafety)
	f.msgs = []roads.Message{msg(roads.KindOther, "Wrong-way driver on the A8")}
	c, _ = roadService(f).MotorwayConditions(ctx, key("consumer", weatherScope, "r1", "r2", "w1", "w2"), roads.CorridorQuery{Road: "A8"})
	lit(t, "a word outside the list", c, roads.LampAmber, roads.ReasonWarning)

	f = &roadFake{road: roads.Road{Ref: "A8"}}
	c, err = roadService(f).MotorwayConditions(ctx, key("consumer", weatherScope, "r1", "r2", "w1", "w2"), roads.CorridorQuery{Road: "A8"})
	if err != nil || c.Partial || !slices.Equal(names(c.Families), []string{"r1", "r2", "w1", "w2"}) {
		t.Errorf("an empty answer names the consulted roads and weather families: %v %v %v", names(c.Families), c.Partial, err)
	}
	lit(t, "nothing, every group fresh", c, roads.LampGreen, "")
}

func TestRoadConditionsAnswerAnArea(t *testing.T) {
	req.Covers(t, "FR-ROAD-006")
	f := &roadFake{sits: []roads.Situation{{ID: "a", Family: "r2"}}, msgs: []roads.Message{msg(roads.KindClosure, "Vollsperrung")}}
	q := roads.AreaQuery{RadiusM: 900, Classes: []roads.Class{roads.ClassUrban}}
	c, err := roadService(f).RoadConditions(context.Background(), key("consumer", roadsScope, "r1", "r2"), q)
	if err != nil {
		t.Fatal(err)
	}
	if c.Road != nil || c.HasMore || f.gotArea.RadiusM != 900 || !slices.Equal(names(c.Families), []string{"r2"}) {
		t.Errorf("answer %+v, asked %+v", c, f.gotArea)
	}
	lit(t, "a closure", c, roads.LampRed, roads.ReasonRoadClosed)
}

// TestASituationTwoPublishersStateCreditsBoth: a situation listed once for
// two publishers credits both, and one that stands for a family the key may
// not read is refused, never answered uncredited.
func TestASituationTwoPublishersStateCreditsBoth(t *testing.T) {
	req.Covers(t, "FR-ROAD-006", "SEC-030")
	f := &roadFake{sits: []roads.Situation{{ID: "a", Family: "r2", AlsoFrom: []string{"r1"}}}}
	q := roads.AreaQuery{RadiusM: 900}
	c, err := roadService(f).RoadConditions(context.Background(), key("consumer", roadsScope, "r1", "r2"), q)
	if err != nil || len(c.Items) != 1 || !slices.Equal(names(c.Families), []string{"r1", "r2"}) {
		t.Errorf("credits %v: %v", names(c.Families), err)
	}
	if _, err := roadService(f).RoadConditions(context.Background(), key("consumer", roadsScope, "r2"), q); err == nil {
		t.Error("a situation that stands for a family the key may not read is answered")
	}
}

// A kept page (#365) is answered as of its own read, not the request: its
// age is the read's, and what changes after it is judged from it.
func TestAKeptPageIsAnsweredAsOfItsRead(t *testing.T) {
	read := now.Add(-45 * time.Second)
	next := now.Add(-10 * time.Second)
	f := &roadFake{readAt: read, sits: []roads.Situation{{ID: "a", Family: "r2"}}}
	f.next = &next
	c, err := roadService(f).RoadConditions(context.Background(), key("consumer", roadsScope, "r1", "r2"), roads.AreaQuery{State: "09"})
	if err != nil {
		t.Fatal(err)
	}
	if !c.At.Equal(read) {
		t.Errorf("at %v, want the kept read's %v", c.At, read)
	}
	if c.ChangesAt == nil || !c.ChangesAt.Equal(next) {
		t.Errorf("changes at %v, want %v: a change after the read is the answer's", c.ChangesAt, next)
	}
	lf := &roadFake{sits: f.sits}
	live, err := roadService(lf).RoadConditions(context.Background(), key("consumer", roadsScope, "r1", "r2"), roads.AreaQuery{State: "09"})
	if err != nil || !live.At.Equal(now) {
		t.Errorf("a live page at %v, want the request's %v: %v", live.At, now, err)
	}
	// A held read around a place is answered as of it too, but credits the
	// place's own families, which no keeper holds.
	near := &roadFake{readAt: read, sits: f.sits}
	if c, err := roadService(near).RoadConditions(context.Background(), key("consumer", roadsScope, "r1", "r2"), roads.AreaQuery{RadiusM: 1000}); err != nil || !c.At.Equal(read) ||
		!slices.Equal(near.gotProvKept, []bool{false}) {
		t.Errorf("around a place at %v, provenance reads marked kept %v: %v", c.At, near.gotProvKept, err)
	}
	// #402: a kept page's provenance may come from a kept read; a live
	// page's is read live.
	if !slices.Equal(f.gotProvKept, []bool{true}) || !slices.Equal(lf.gotProvKept, []bool{false}) {
		t.Errorf("provenance reads marked kept: kept page %v, live page %v", f.gotProvKept, lf.gotProvKept)
	}
}

func TestAWindowAheadReadsThePlannedWorksAlone(t *testing.T) {
	req.Covers(t, "FR-ROAD-006")
	f := &roadFake{sits: []roads.Situation{{ID: "a", Family: "r2"}}}
	q := roads.AreaQuery{Filter: roads.Filter{From: now, Until: now.Add(14 * 24 * time.Hour), Ahead: true}}
	c, err := roadService(f).RoadConditions(context.Background(), key("consumer", weatherScope, "r1", "r2", "w1"), q)
	if err != nil || !slices.Equal(f.gotFams.Roads, []string{"r2"}) || f.gotFams.Weather != nil || !slices.Equal(names(c.Families), []string{"r2"}) {
		t.Errorf("a window ahead read %+v, credits %v: %v", f.gotFams, names(c.Families), err)
	}
	// A watch's window is not a question ahead: it reads every family.
	w := &roadFake{}
	q.Ahead, q.State = false, "de"
	if _, err := roadService(w).RoadConditions(context.Background(), key("consumer", weatherScope, "r1", "r2", "w1"), q); err != nil || !slices.Equal(w.gotFams.Roads, []string{"r1", "r2"}) || w.gotFams.Weather == nil {
		t.Errorf("a watch window read %+v: %v", w.gotFams, err)
	}
}

// TestAWindowAheadAroundAPositionReadsEveryCityWithRoadworks: a source no
// setting names whose rows are the cities' roadworks is read around a
// position, and in a Land not, whose list reads no city roadworks.
func TestAWindowAheadAroundAPositionReadsEveryCityWithRoadworks(t *testing.T) {
	req.Covers(t, "FR-ROAD-006")
	f := &roadFake{}
	s := roadService(f)
	f.reg = append(slices.Clone(roadRegister), access.Terms{Family: "a-new-town", Domain: "roads", UseClasses: all, Version: "v1", Rows: []string{access.RowsCityWorks}})
	q := roads.AreaQuery{Filter: roads.Filter{From: now, Until: now.Add(14 * 24 * time.Hour), Ahead: true}}
	c, err := s.RoadConditions(context.Background(), key("consumer", weatherScope, "r1", "r2", "a-new-town"), q)
	if err != nil || !slices.Equal(slices.Sorted(slices.Values(f.gotFams.Roads)), []string{"a-new-town", "r2"}) || c.Partial {
		t.Errorf("around a position read %v, partial %t: %v", f.gotFams.Roads, c.Partial, err)
	}
	if c, err = s.RoadConditions(context.Background(), key("consumer", weatherScope, "r1", "r2"), q); err != nil || !slices.Equal(f.gotFams.Roads, []string{"r2"}) || !c.Partial {
		t.Errorf("a key without it read %v, partial %t: %v", f.gotFams.Roads, c.Partial, err)
	}
	q.State = "de"
	if _, err = s.RoadConditions(context.Background(), key("consumer", weatherScope, "r1", "r2", "a-new-town"), q); err != nil || slices.Contains(f.gotFams.Roads, "a-new-town") {
		t.Errorf("a Land read %v: %v", f.gotFams.Roads, err)
	}
}

// TestAWindowAheadReadsThePlannedWorksOfTheRoadsClass: a road's answer over
// a window ahead reads the planned works of its class, as the platform's
// roadworks-ahead answer reads an Autobahn from the motorway planning families
// and a federal or Land road from the Länder's roadworks families; a road of
// another class is read as a motorway. A B road's and an L road's works in
// the window are listed and credited (the regression: they read the
// motorway planning families alone and answered no roadworks).
func TestAWindowAheadReadsThePlannedWorksOfTheRoadsClass(t *testing.T) {
	req.Covers(t, "FR-ROAD-003")
	k := key("consumer", weatherScope, "r1", "r2", "w1")
	for _, c := range []struct {
		road string
		want []string
	}{{"A8", []string{"r2"}}, {"B27", []string{"r1"}}, {"L1025", []string{"r1", "r2"}}, {"S296", []string{"r1", "r2"}}, {"K12", []string{"r2"}}} {
		f := &roadFake{sits: []roads.Situation{{ID: "a", Family: c.want[0]}}}
		if c.road == "A8" {
			f.road = roads.Road{Ref: "A8", Class: roads.ClassMotorway, States: []string{"09"}}
		} else {
			f.roadErr = roads.ErrUnknownRoad
		}
		got, err := roadService(f).MotorwayConditions(context.Background(), k, roads.CorridorQuery{Road: c.road, Ahead: true})
		if err != nil || !slices.Equal(f.gotFams.Roads, c.want) || f.gotFams.Weather != nil || !slices.Contains(names(got.Families), c.want[0]) || len(got.Items) != 1 {
			t.Errorf("%s over a window ahead read %+v, credits %v, lists %d: %v", c.road, f.gotFams, names(got.Families), len(got.Items), err)
		}
	}
	// A place reads the place's families, a Land the Land's and those of
	// each road class asked, every class's when none is (viafrei-api#382):
	// a Land's list reads no city roadworks.
	ahead := roads.Filter{Ahead: true}
	for _, c := range []struct {
		q    roads.AreaQuery
		want []string
	}{
		{roads.AreaQuery{RadiusM: 900, Filter: ahead}, []string{"r2"}},
		{roads.AreaQuery{State: "02", Filter: ahead}, []string{"r1", "r2"}},
		{roads.AreaQuery{State: "02", Filter: ahead, Classes: []roads.Class{roads.ClassMotorway}}, []string{"r1", "r2"}},
		{roads.AreaQuery{State: "02", Filter: ahead, Classes: []roads.Class{roads.ClassFederal}}, []string{"r1"}},
	} {
		f := &roadFake{}
		if _, err := roadService(f).RoadConditions(context.Background(), k, c.q); err != nil || !slices.Equal(f.gotFams.Roads, c.want) {
			t.Errorf("%+v over a window ahead read %+v: %v", c.q, f.gotFams, err)
		}
		// A Land's list and a place's over a window are told the motorway
		// planning families, whose rows count as works whatever the class
		// asked.
		if !slices.Equal(f.gotFams.MotorwayPlans, features.PlannedWorksOf(answers.Current()).Motorway) {
			t.Errorf("%+v: motorway plans %v", c.q, f.gotFams.MotorwayPlans)
		}
	}
}

// TestALandWindowReadsTheMotorwayPlanningFamilies (viafrei-api#382): a Land
// asked over a window ahead reads the Land's families and the planning
// families of each road class asked, so its motorway works starting this
// week come from the motorway planning families; a federal question reads the
// federal set and no motorway family. The regression read the Land's
// families alone and listed no motorway works.
func TestALandWindowReadsTheMotorwayPlanningFamilies(t *testing.T) {
	req.Covers(t, "FR-ROAD-003")
	land := []string{"roadworks_ald_sn", "roadworks_nrw_lvz", "detours_nrw"}
	motorway := []string{"roadworks_bast", "ald_14d", "roadworks_akd"}
	federal := []string{"roadworks_ald_sn", "roadworks_he"}
	p := features.PlannedWorks{Motorway: motorway, Federal: federal, State: []string{"roadworks_mv"}, Land: land}
	got := p.InLand([]roads.Class{roads.ClassMotorway})
	for _, f := range append(slices.Clone(land), motorway...) {
		if !slices.Contains(got, f) {
			t.Errorf("a motorway Land window reads %v, without %s", got, f)
		}
	}
	got = p.InLand([]roads.Class{roads.ClassFederal})
	if want := []string{"roadworks_ald_sn", "roadworks_nrw_lvz", "detours_nrw", "roadworks_he"}; !slices.Equal(got, want) {
		t.Errorf("a federal Land window reads %v, want %v", got, want)
	}
	if got = p.InLand(nil); !slices.Equal(got, []string{"roadworks_ald_sn", "roadworks_nrw_lvz", "detours_nrw", "roadworks_bast", "ald_14d", "roadworks_akd", "roadworks_he", "roadworks_mv"}) {
		t.Errorf("a Land window of every class reads %v", got)
	}
	// Around a position the motorway's works are works too (viafrei-api#599),
	// each source once, and then the cities'.
	p.Place = []string{"roadworks_ald_sn", "ald_14d"}
	if got = p.Around([]access.Terms{{Family: "a-new-town", Rows: []string{access.RowsCityWorks}}}); !slices.Equal(got, []string{"roadworks_ald_sn", "ald_14d", "roadworks_bast", "roadworks_akd", "a-new-town"}) {
		t.Errorf("around a position a window reads %v", got)
	}
	// A place asked for what is in force is told none: every row is of its
	// own kind.
	inForce := &roadFake{}
	if _, err := roadService(inForce).RoadConditions(context.Background(), key("consumer", weatherScope, "r1", "r2", "w1"), roads.AreaQuery{RadiusM: 900}); err != nil || len(inForce.gotFams.MotorwayPlans) != 0 {
		t.Errorf("a place now: motorway plans %v, %v", inForce.gotFams.MotorwayPlans, err)
	}
	// The rows counted as works whatever their type are the motorway
	// plans alone, whatever the class asked.
	for _, cl := range [][]roads.Class{nil, {roads.ClassMotorway}, {roads.ClassFederal}} {
		f := &roadFake{fake: &fake{}}
		svc := features.New(features.Repositories{Register: f, Roads: f},
			features.Settings{Language: "en", EndedRetention: 24 * time.Hour}, func() time.Time { return now })
		f.reg = roadRegister
		if _, err := svc.RoadConditions(context.Background(), key("consumer", roadsScope, "r1"), roads.AreaQuery{State: "05", Classes: cl, Filter: roads.Filter{Ahead: true}}); err != nil ||
			!slices.Equal(f.gotFams.MotorwayPlans, features.PlannedWorksOf(answers.Current()).Motorway) {
			t.Errorf("%v: motorway plans %v: %v", cl, f.gotFams.MotorwayPlans, err)
		}
	}
}

// TestTheLampOfAWindowAheadSeesThePlannedWorks: the lamp of an answer over
// a window ahead judges the sight of the families it read, the planned
// works, alone: the weather and the traffic messages it does not read are
// no limited sight of its question. A stale family of planned works still
// is.
func TestTheLampOfAWindowAheadSeesThePlannedWorks(t *testing.T) {
	req.Covers(t, "FR-ROAD-004")
	k := key("consumer", weatherScope, "r1", "r2", "w1")
	f := &roadFake{roadErr: roads.ErrUnknownRoad}
	c, err := roadService(f).MotorwayConditions(context.Background(), k, roads.CorridorQuery{Road: "L1025", Ahead: true})
	if err != nil {
		t.Fatal(err)
	}
	lit(t, "fresh planned works, nothing in the window", c, roads.LampGreen, "")
	if want := []ampel.SightEntry{{Group: roads.GroupRoads, State: ampel.SightFresh, Family: "r1"}, {Group: roads.GroupRoads, State: ampel.SightFresh, Family: "r2"}}; !slices.Equal(c.Sight, want) {
		t.Errorf("the sight of a window ahead %+v, want %+v", c.Sight, want)
	}
	f = &roadFake{stale: []string{"r2"}}
	if c, err = roadService(f).RoadConditions(context.Background(), k, roads.AreaQuery{RadiusM: 900, Filter: roads.Filter{Ahead: true}}); err != nil {
		t.Fatal(err)
	}
	lit(t, "a stale family of planned works", c, roads.LampAmber, roads.ReasonLimitedSight)
	if !slices.Equal(c.Sight, []ampel.SightEntry{{Group: roads.GroupRoads, State: ampel.SightStale, Family: "r2"}}) {
		t.Errorf("the sight of a place's window ahead %+v", c.Sight)
	}
	// A key that may not read every family of planned works: limited sight.
	f = &roadFake{roadErr: roads.ErrUnknownRoad}
	if c, err = roadService(f).MotorwayConditions(context.Background(), key("commercial", roadsScope, "r1", "r2"), roads.CorridorQuery{Road: "L1025", Ahead: true}); err != nil {
		t.Fatal(err)
	}
	lit(t, "a family of planned works withheld", c, roads.LampAmber, roads.ReasonLimitedSight)
	// A roads family the key may not read that is no family of planned works
	// is no part of the question ahead: the federal road reads r1, the only
	// planned family the register holds, and the lamp is green.
	f = &roadFake{roadErr: roads.ErrUnknownRoad}
	if c, err = roadService(f).MotorwayConditions(context.Background(), key("consumer", roadsScope, "r1"), roads.CorridorQuery{Road: "B27", Ahead: true}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(f.gotFams.Roads, []string{"r1"}) || c.Partial {
		t.Errorf("B27 ahead read %v, partial %v", f.gotFams.Roads, c.Partial)
	}
	lit(t, "a roads family withheld that is no planned family", c, roads.LampGreen, "")
}

// TestTheConditionsNearAPositionReadTheWeather: the lamp of the conditions
// near a position reads the weather warnings, as main's /v1 contract states
// it (VER-001), and the answer credits the weather families it read.
func TestTheConditionsNearAPositionReadTheWeather(t *testing.T) {
	req.Covers(t, "FR-ROAD-006")
	f := &roadFake{sits: []roads.Situation{{ID: "a", Family: "r2"}}}
	c, err := roadService(f).RoadConditions(context.Background(), key("consumer", weatherScope, "r1", "r2", "w1"), roads.AreaQuery{RadiusM: 900})
	if err != nil || !slices.Equal(f.gotFams.Roads, []string{"r1", "r2"}) || !slices.Equal(f.gotFams.Weather, []string{"w1"}) || !slices.Equal(names(c.Families), []string{"r2", "w1"}) {
		t.Errorf("near a position read %+v, credits %v: %v", f.gotFams, names(c.Families), err)
	}
}

func TestALandsAnswerCreditsThePlacement(t *testing.T) {
	req.Covers(t, "FR-ROAD-006")
	f := &roadFake{sits: []roads.Situation{{ID: "a", Family: "r2"}}, placed: []string{"p1"}}
	c, err := roadService(f).RoadConditions(context.Background(), key("consumer", roadsScope, "r1", "r2"), roads.AreaQuery{State: "01"})
	if err != nil || !slices.Equal(names(c.Families), []string{"p1", "r2"}) {
		t.Errorf("a Land's answer credits the family that placed its situations: %v %v", names(c.Families), err)
	}
}

func TestTheLampSeesStaleFamilies(t *testing.T) {
	req.Covers(t, "FR-ROAD-004", "ENV-003")
	consumer := key("consumer", weatherScope, "r1", "r2", "w1", "w2")
	// r1 contributed nothing and is stale: the sight is limited, so amber,
	// while the attribution names only the roads family that answered and
	// the weather families the lamp read.
	f := &roadFake{sits: []roads.Situation{{ID: "a", Family: "r2"}}, stale: []string{"r1"}}
	c, err := roadService(f).RoadConditions(context.Background(), consumer, roads.AreaQuery{State: "de"})
	if err != nil || !slices.Equal(names(c.Families), []string{"r2", "w1", "w2"}) {
		t.Errorf("a stale family: %v, %v", names(c.Families), err)
	}
	lit(t, "a stale roads family", c, roads.LampAmber, roads.ReasonLimitedSight)
	if !slices.Contains(c.Sight, ampel.SightEntry{Group: roads.GroupRoads, State: ampel.SightStale, Family: "r1"}) ||
		!slices.Contains(c.Sight, ampel.SightEntry{Group: roads.GroupRoads, State: ampel.SightFresh, Family: "r2"}) ||
		len(c.Reasons) != 1 || c.Reasons[0] != (roads.ReasonCount{Reason: roads.ReasonLimitedSight, Lamp: roads.LampAmber, Count: 1}) {
		t.Errorf("the account of a stale family: reasons %+v, sight %+v", c.Reasons, c.Sight)
	}
	f = &roadFake{}
	if c, err = roadService(f).RoadConditions(context.Background(), consumer, roads.AreaQuery{State: "de"}); err != nil {
		t.Fatal(err)
	}
	lit(t, "every family fresh and nothing reported", c, roads.LampGreen, "")
	if !slices.Equal(f.gotProv[0], []string{"r1", "r2", "w1", "w2"}) || len(f.gotProv) != 1 {
		t.Errorf("the register was asked %v", f.gotProv)
	}
	for name, f := range map[string]*roadFake{
		"a roads family without data":    {sits: []roads.Situation{{ID: "a", Family: "r2"}}, missing: []string{"r1"}},
		"a weather family not confirmed": {lapsed: []string{"w2"}},
		"a weather family without data":  {missing: []string{"w1"}},
	} {
		c, err = roadService(f).RoadConditions(context.Background(), consumer, roads.AreaQuery{State: "de"})
		if err != nil {
			t.Fatal(err)
		}
		lit(t, name, c, roads.LampAmber, roads.ReasonLimitedSight)
	}
}

func TestTheLampReadsTheWeatherWarnings(t *testing.T) {
	req.Covers(t, "FR-ROAD-004")
	ctx := context.Background()
	consumer := key("consumer", weatherScope, "r1", "r2", "w1", "w2")
	for _, c := range []struct {
		level  int
		lamp   roads.Lamp
		reason roads.Reason
	}{
		{4, roads.LampRed, roads.ReasonWeatherWarning},
		{3, roads.LampRed, roads.ReasonWeatherWarning},
		{2, roads.LampAmber, roads.ReasonWeatherWarning},
		{1, roads.LampAmber, roads.ReasonWeatherWarning},
	} {
		f := &roadFake{warns: []roads.Warning{{Family: "w2", Level: c.level}}}
		got, err := roadService(f).RoadConditions(ctx, consumer, roads.AreaQuery{State: "de"})
		// A warning is no situation: with none, every roads family is
		// credited beside the weather families, as the platform credits
		// a road status that found only a warning.
		if err != nil || !slices.Equal(names(got.Families), []string{"r1", "r2", "w1", "w2"}) || !slices.Equal(f.gotFams.Weather, []string{"w1", "w2"}) {
			t.Errorf("level %d: attributed %v, asked %v, %v", c.level, names(got.Families), f.gotFams, err)
		}
		lit(t, "a weather warning", got, c.lamp, c.reason)
	}
	// A jam of 30 minutes comes before a red warning in the platform's order.
	delay := 30
	f := &roadFake{warns: []roads.Warning{{Family: "w1", Level: 3}}, msgs: []roads.Message{{Kind: roads.KindJam, Headline: "Stau", DelayMin: &delay}}}
	c, _ := roadService(f).RoadConditions(ctx, consumer, roads.AreaQuery{State: "de"})
	lit(t, "a long jam and a red warning", c, roads.LampRed, roads.ReasonLongJam)

	// A key that may read only some of the weather families, or none, does
	// not see the warnings: the weather group is missing, so the sight is
	// limited.
	for name, k := range map[string]access.Record{
		"some weather families only": key("commercial", weatherScope, "r1", "w1", "w2"),
		"no weather family":          key("consumer", weatherScope, "r1", "r2"),
	} {
		f := &roadFake{}
		c, err := roadService(f).RoadConditions(ctx, k, roads.AreaQuery{State: "de"})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		lit(t, name, c, roads.LampAmber, roads.ReasonLimitedSight)
	}
	// The warnings are public: a key without the weather scope reads them
	// too, and the answer credits the weather families read.
	f = &roadFake{}
	c, err := roadService(f).RoadConditions(ctx, key("consumer", roadsScope, "r1", "r2", "w1", "w2"), roads.AreaQuery{State: "de"})
	if err != nil || !slices.Equal(f.gotFams.Weather, []string{"w1", "w2"}) || !slices.Equal(names(c.Families), []string{"r1", "r2", "w1", "w2"}) {
		t.Errorf("a key without the weather scope asked for %v, credited %v, %v", f.gotFams.Weather, names(c.Families), err)
	}
	lit(t, "no weather scope", c, roads.LampGreen, "")
}

func TestConditionsRefusals(t *testing.T) {
	req.Covers(t, "SEC-030", "SEC-033")
	ctx := context.Background()
	ask := func(f *roadFake, k access.Record) error {
		_, err := roadService(f).RoadConditions(ctx, k, roads.AreaQuery{State: "de"})
		return err
	}
	full := key("commercial", weatherScope, "r1", "w1")
	for name, c := range map[string]struct {
		f    *roadFake
		k    access.Record
		want error
	}{
		"register":           {&roadFake{fake: &fake{regErr: errStore}}, full, errStore},
		"none":               {&roadFake{}, key("commercial", roadsScope, "e1"), access.ErrNonePermitted},
		"read":               {&roadFake{readErr: errStore}, full, errStore},
		"post-check":         {&roadFake{sits: []roads.Situation{{Family: "r2"}}}, full, features.ErrGateViolation},
		"warning post-check": {&roadFake{warns: []roads.Warning{{Family: "w2", Level: 1}}}, full, features.ErrGateViolation},
		"provenance":         {&roadFake{fake: &fake{provErr: errStore}}, full, errStore},
		"withheld all":       {&roadFake{}, key("commercial", roadsScope, "r2"), access.ErrNonePermitted},
	} {
		if err := ask(c.f, c.k); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
	f := &roadFake{road: roads.Road{Ref: "A8"}, readErr: errStore}
	if _, err := roadService(f).MotorwayConditions(ctx, full, roads.CorridorQuery{Road: "A8"}); !errors.Is(err, errStore) {
		t.Errorf("motorway read: %v", err)
	}
}

func TestOneSituationIsNeverPartial(t *testing.T) {
	req.Covers(t, "FR-ROAD-002", "SEC-030")
	ctx := context.Background()
	f := &roadFake{sits: []roads.Situation{{Family: "r1"}}}
	a, err := roadService(f).RoadSituation(ctx, key("commercial", roadsScope, "r1", "r2"), "ev-1")
	if err != nil || len(a.Items) != 1 || a.Items[0].ID != "ev-1" || a.Partial || !slices.Equal(f.gotFamilies, []string{"r1"}) || !slices.Equal(names(a.Families), []string{"r1"}) || !a.At.Equal(now) {
		t.Fatalf("answer %+v, asked %v, %v", a, f.gotFamilies, err)
	}
	// An ended situation answers for roads.ended_retention_h, then not.
	if !f.gotSince.Equal(now.Add(-24 * time.Hour)) {
		t.Errorf("asked for situations ended since %v", f.gotSince)
	}
	full := key("commercial", roadsScope, "r1")
	for name, c := range map[string]struct {
		f    *roadFake
		k    access.Record
		want error
	}{
		"register":   {&roadFake{fake: &fake{regErr: errStore}}, full, errStore},
		"none":       {&roadFake{}, key("commercial", roadsScope, "e1"), access.ErrNonePermitted},
		"unknown":    {&roadFake{readErr: roads.ErrUnknownSituation}, full, roads.ErrUnknownSituation},
		"post-check": {&roadFake{sits: []roads.Situation{{Family: "r2"}}}, full, features.ErrGateViolation},
		"provenance": {&roadFake{sits: []roads.Situation{{Family: "r1"}}, fake: &fake{provErr: errStore}}, full, errStore},
	} {
		if _, err := roadService(c.f).RoadSituation(ctx, c.k, "ev-1"); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
}

func TestTheWeatherSightIsTheConfirmation(t *testing.T) {
	req.Covers(t, "FR-ROAD-004", "ENV-003")
	ctx := context.Background()
	consumer := key("consumer", weatherScope, "r1", "r2", "w1", "w2")
	// A quiet read of a weather family that is not current by its newest
	// confirmation is no sight; a warning held is a sight whatever the
	// confirmation.
	for name, c := range map[string]struct {
		f    *roadFake
		lamp roads.Lamp
		why  roads.Reason
	}{
		"a weather family never confirmed":       {&roadFake{unconfirmed: []string{"w2"}}, roads.LampAmber, roads.ReasonLimitedSight},
		"a weather family confirmed long ago":    {&roadFake{lapsed: []string{"w1"}}, roads.LampAmber, roads.ReasonLimitedSight},
		"a warning held, the family not current": {&roadFake{lapsed: []string{"w1", "w2"}, warns: []roads.Warning{{Family: "w1", Level: 1}}}, roads.LampAmber, roads.ReasonWeatherWarning},
	} {
		got, err := roadService(c.f).RoadConditions(ctx, consumer, roads.AreaQuery{State: "de"})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		lit(t, name, got, c.lamp, c.why)
	}
}

func TestTheLampSeesEveryStateInScope(t *testing.T) {
	req.Covers(t, "FR-ROAD-004", "ENV-003")
	ctx := context.Background()
	consumer := key("consumer", weatherScope, "r1", "r2", "w1", "w2")
	cover := func(own, carried, currentOnly []string) *ampel.Coverage {
		return &ampel.Coverage{Own: own, Carried: carried, CurrentOnly: currentOnly}
	}
	for name, c := range map[string]struct {
		f    *roadFake
		key  access.Record
		lamp roads.Lamp
	}{
		"one state covered by its own family":         {&roadFake{}, consumer, roads.LampGreen},
		"its own family lapsed, a carrier current":    {&roadFake{lapsed: []string{"r1"}}, consumer, roads.LampGreen},
		"every covering family lapsed":                {&roadFake{lapsed: []string{"r1", "r2"}}, consumer, roads.LampAmber},
		"no state in scope":                           {&roadFake{states: []string{}}, consumer, roads.LampAmber},
		"a state nobody covers":                       {&roadFake{states: []string{"01", "02"}}, consumer, roads.LampAmber},
		"a current-only family lapsed caps the state": {&roadFake{lapsed: []string{"r1"}, coverage: cover([]string{"r1"}, []string{"r2"}, []string{"r1"})}, consumer, roads.LampAmber},
		"the only covering family not readable":       {&roadFake{coverage: cover(nil, []string{"r2"}, nil)}, key("commercial", weatherScope, "r1", "r2", "w1"), roads.LampAmber},
	} {
		got, err := roadService(c.f).RoadConditions(ctx, c.key, roads.AreaQuery{State: "de"})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		why := roads.Reason("")
		if c.lamp != roads.LampGreen {
			why = roads.ReasonLimitedSight
		}
		lit(t, name, got, c.lamp, why)
	}
}

// TestAConditionsAnswerSaysWhatItRestsOn: the answer names every family the
// lamp read, whether or not it contributed, and the earliest instant it
// changes with the clock alone, here the families turning stale a minute
// and a second after their data.
func TestAConditionsAnswerSaysWhatItRestsOn(t *testing.T) {
	req.Covers(t, "FR-ROAD-004", "NFR-PERF-005")
	f := &roadFake{road: roads.Road{Ref: "A8"}}
	c, err := roadService(f).MotorwayConditions(context.Background(), key("commercial", weatherScope, "r1", "r2", "e1", "w1"), roads.CorridorQuery{Road: "A8"})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(c.Read.Roads, []string{"r1"}) || !slices.Equal(c.Read.Weather, []string{"w1"}) {
		t.Errorf("read %+v", c.Read)
	}
	if c.ChangesAt == nil || !c.ChangesAt.Equal(now.Add(61*time.Second)) {
		t.Errorf("changes at %v, want %s", c.ChangesAt, now.Add(61*time.Second))
	}
}

// TestAnEndedSituationChangesWhenItLeavesTheRetention: an ended situation is
// not found once roads.ended_retention_h has passed since its end; an
// open-ended one never changes with the clock.
func TestAnEndedSituationChangesWhenItLeavesTheRetention(t *testing.T) {
	req.Covers(t, "FR-ROAD-002", "NFR-PERF-005")
	end := now.Add(-time.Hour)
	f := &roadFake{sits: []roads.Situation{{Family: "r1", Until: &end}}}
	a, err := roadService(f).RoadSituation(context.Background(), key("commercial", roadsScope, "r1"), "ev-1")
	if err != nil || a.ChangesAt == nil || !a.ChangesAt.Equal(end.Add(24*time.Hour)) {
		t.Fatalf("changes at %v (%v)", a.ChangesAt, err)
	}
	f.sits[0].Until = nil
	if a, _ := roadService(f).RoadSituation(context.Background(), key("commercial", roadsScope, "r1"), "ev-1"); a.ChangesAt != nil {
		t.Errorf("an open-ended situation changes at %v", a.ChangesAt)
	}
}

type catFake struct {
	*roadFake
	ms      []roads.Motorway
	counted []string
	gotQ    roads.CatalogueQuery
	// lampReads counts the reads of the lamps.
	lampReads int
	// listAt and lampsAt are the instants the list and the lamps were read
	// at, as kept reads state them (#402); zero for live reads.
	listAt, lampsAt time.Time
	// after runs once the catalogue is read: the register may change before
	// the lamps' read of it.
	after func()
}

func (f *catFake) Motorways(_ context.Context, q roads.CatalogueQuery, _ []string, _ time.Time) ([]roads.Motorway, []string, time.Time, error) {
	f.gotQ = q
	if f.after != nil {
		f.after()
	}
	return slices.Clone(f.ms), f.counted, f.listAt, nil
}

// RoadLamps reads each road's page as a conditions read of the whole road
// in both directions would, so a lamp is what that answer states.
func (f *catFake) RoadLamps(ctx context.Context, refs []string, fams roads.Families, now time.Time) (map[string]roads.Page, error) {
	f.lampReads++
	out := map[string]roads.Page{}
	for _, ref := range refs {
		p, err := f.SituationsOnRoad(ctx, roads.CorridorQuery{Road: ref, Direction: roads.DirectionBoth,
			Filter: roads.Filter{MinSeverity: roads.SeverityInfo}, Limit: 1}, fams, now)
		if err != nil {
			return nil, err
		}
		p.ReadAt = f.lampsAt
		out[ref] = p
	}
	return out, nil
}

func catService(f *catFake) *features.Service {
	return features.New(features.Repositories{Register: f, Roads: f, Catalogue: f}, features.Settings{Language: "en"}, func() time.Time { return now })
}

// TestMotorwayCatalogueCredits: an answer credits what the site's motorway
// index credits, the families its counts state on any motorway and the
// register of the motorways it lists when the key may read it; with no
// situation anywhere, the families consulted, carrying no condition.
func TestMotorwayCatalogueCredits(t *testing.T) {
	req.Covers(t, "SEC-030")
	cond := []provenance.Note{{Kind: provenance.Condition, Text: "c"}, {Kind: provenance.Purpose, Text: "p", Lang: "de"}}
	f := &catFake{roadFake: &roadFake{fake: &fake{reg: roadRegister, notes: map[string][]provenance.Note{"r1": cond}}}, ms: []roads.Motorway{
		{Road: "A1", Family: "ref", Registers: []string{"r2"}, Sources: []string{"r1"}},
		{Road: "A2", Family: "ref"},
	}, counted: []string{"r1"}}
	s := catService(f)
	a, err := s.Motorways(context.Background(), key("commercial", []access.Scope{"roads"}, "r1", "r2"), roads.CatalogueQuery{Limit: 3})
	if err != nil {
		t.Fatal(err)
	}
	if len(a.Motorways) != 2 || !slices.Equal(names(a.Meta.Families), []string{"r1"}) || len(a.Meta.Families[0].Notes) != 2 {
		t.Errorf("answer %+v", a.Meta)
	}
	// The summary counts while it is as fresh as the settings allow.
	if f.gotQ.SummaryFresh != 0 {
		t.Errorf("summary freshness %v, the settings state none", f.gotQ.SummaryFresh)
	}
	fresh := features.New(features.Repositories{Register: f, Roads: f, Catalogue: f}, features.Settings{Language: "en", MotorwaySummaryFresh: 30 * time.Minute}, func() time.Time { return now })
	if _, err := fresh.Motorways(context.Background(), key("commercial", []access.Scope{"roads"}, "r1", "r2"), roads.CatalogueQuery{Limit: 3}); err != nil || f.gotQ.SummaryFresh != 30*time.Minute {
		t.Errorf("summary freshness %v: %v", f.gotQ.SummaryFresh, err)
	}
	a, err = s.Motorways(context.Background(), key("consumer", []access.Scope{"roads"}, "r1", "r2"), roads.CatalogueQuery{Limit: 3})
	if err != nil || !slices.Equal(names(a.Meta.Families), []string{"r1", "r2"}) {
		t.Errorf("a register the key may read is credited: %+v %v", a.Meta, err)
	}
	f.ms, f.counted, f.readCalls = nil, nil, 0
	if a, err = s.Motorways(context.Background(), key("commercial", []access.Scope{"roads"}, "r1"), roads.CatalogueQuery{Limit: 3}); err != nil || !slices.Equal(names(a.Meta.Families), []string{"r1"}) {
		t.Errorf("a catalogue with no situation names the families consulted: %+v %v", a.Meta, err)
	}
	if n := a.Meta.Families[0].Notes; len(n) != 1 || n[0].Kind != provenance.Purpose {
		t.Errorf("a catalogue with no situation carries no condition: %+v", n)
	}
	if f.readCalls != 0 {
		t.Errorf("an empty catalogue read %d lamps", f.readCalls)
	}
}

// TestTheCatalogueAroundAPositionIsItsNearMotorways: around a position the
// catalogue lists the motorways whose overview line lies within the radius,
// nearest first, each with its distance, at most the limit; read from the
// whole catalogue, whatever the limit asked.
func TestTheCatalogueAroundAPositionIsItsNearMotorways(t *testing.T) {
	f := &catFake{roadFake: &roadFake{fake: &fake{reg: roadRegister}}, ms: []roads.Motorway{
		{Road: "A1", Family: "ref"}, {Road: "A7", Family: "ref"}, {Road: "A44", Family: "ref"},
	}}
	east := func(km float64) [][]roads.LatLon {
		d := km / (111.32 * math.Cos(51*math.Pi/180))
		return [][]roads.LatLon{{{Lat: 50.9, Lon: 9 + d}, {Lat: 51.1, Lon: 9 + d}}}
	}
	m := &mapFake{lines: []roads.MapLine{{Road: "A44", Chains: east(-3)}, {Road: "A7", Chains: east(5)}, {Road: "A9", Chains: east(1)}, {Road: "A1", Chains: east(40)}}}
	s := features.New(features.Repositories{Register: f, Roads: f, Catalogue: f, MapLayers: m}, features.Settings{Language: "en"}, func() time.Time { return now })
	k := key("commercial", []access.Scope{"roads"}, "r1")
	near := &roads.NearQuery{At: roads.LatLon{Lat: 51, Lon: 9}, RadiusKm: 25}
	a, err := s.Motorways(context.Background(), k, roads.CatalogueQuery{Limit: 8, Near: near})
	if err != nil || len(a.Motorways) != 2 || a.Motorways[0].Road != "A44" || *a.Motorways[0].DistanceM != 3000 || a.Motorways[1].Road != "A7" || f.gotQ.Limit != roads.CatalogueDefaultLimit || f.gotQ.Near != nil {
		t.Fatalf("%+v %v (read with query %+v)", a.Motorways, err, f.gotQ)
	}
	if a, err = s.Motorways(context.Background(), k, roads.CatalogueQuery{Limit: 1, Near: near}); err != nil || len(a.Motorways) != 1 || a.Motorways[0].Road != "A44" {
		t.Fatalf("limit 1: %+v %v", a.Motorways, err)
	}
	if a, err = s.Motorways(context.Background(), k, roads.CatalogueQuery{Limit: 8}); err != nil || len(a.Motorways) != 3 || a.Motorways[0].DistanceM != nil {
		t.Fatalf("no position: %+v %v", a.Motorways, err)
	}
	if m.gotPosition != (geo.Point{Lat: 51, Lon: 9}) {
		t.Errorf("judged %v", m.gotPosition)
	}
	// A search around a position keeps what it names, then the nearest of
	// them to the limit: A1 named first lies outside the radius, A10 not.
	f.ms = append(f.ms, roads.Motorway{Road: "A10", Family: "ref"})
	m.lines = append(m.lines, roads.MapLine{Road: "A10", Chains: east(2)})
	searching := features.New(features.Repositories{Register: f, Roads: f, Catalogue: f, MapLayers: m},
		features.Settings{Language: "en", MotorwaySearch: roads.SearchLimits{NumberMax: 12, NameMax: 40, QueryMax: 60, HitsPerRoad: 6, Suggestions: 5}}, func() time.Time { return now })
	if a, err = searching.Motorways(context.Background(), k, roads.CatalogueQuery{Limit: 1, Near: near, Search: "1"}); err != nil || len(a.Motorways) != 1 || a.Motorways[0].Road != "A10" || a.Motorways[0].Hits == nil {
		t.Fatalf("searched around: %+v %v", a.Motorways, err)
	}
	f.ms = f.ms[:3]
	m.linesErr = errStore
	if _, err = s.Motorways(context.Background(), k, roads.CatalogueQuery{Limit: 8, Near: near}); !errors.Is(err, errStore) {
		t.Fatalf("lines: %v", err)
	}
	// A position that is no German place has nothing around it, and a
	// judgement that fails fails the answer.
	m.facts = &places.PositionFacts{Loaded: true}
	if _, err = s.Motorways(context.Background(), k, roads.CatalogueQuery{Limit: 8, Near: near}); !errors.Is(err, places.ErrOutsideGermany) {
		t.Fatalf("abroad: %v", err)
	}
	m.factsErr = errStore
	if _, err = s.Motorways(context.Background(), k, roads.CatalogueQuery{Limit: 8, Near: near}); !errors.Is(err, errStore) {
		t.Fatalf("judgement: %v", err)
	}
	// A chosen Gemeinde is listed around at its centroid, never judged; no
	// such Gemeinde is no German place, and a read that fails fails it.
	m.factsErr, m.linesErr, m.gotPosition = nil, nil, geo.Point{}
	m.centroid = &geo.Point{Lat: 51, Lon: 9}
	byKey := &roads.NearQuery{AGS: "09162000", RadiusKm: 25}
	if got, err := s.Motorways(context.Background(), k, roads.CatalogueQuery{Limit: 8, Near: byKey}); err != nil || m.gotAGS != "09162000" || byKey.At != (roads.LatLon{Lat: 51, Lon: 9}) || m.gotPosition != (geo.Point{}) || len(got.Motorways) == 0 || f.gotQ.Near != nil {
		t.Fatalf("by key: %+v %v", got, err)
	}
	m.centroid = nil
	if _, err = s.Motorways(context.Background(), k, roads.CatalogueQuery{Limit: 8, Near: &roads.NearQuery{AGS: "09999999"}}); !errors.Is(err, places.ErrOutsideGermany) {
		t.Fatalf("no such Gemeinde: %v", err)
	}
	m.centroidErr = errStore
	if _, err = s.Motorways(context.Background(), k, roads.CatalogueQuery{Limit: 8, Near: &roads.NearQuery{AGS: "09162000"}}); !errors.Is(err, errStore) {
		t.Fatalf("centroid: %v", err)
	}
}

func TestCatalogueNearFiltersLinesBeforeNearCap(t *testing.T) {
	f := &catFake{roadFake: &roadFake{fake: &fake{reg: roadRegister}}, ms: []roads.Motorway{{Road: "A50"}, {Road: "A60"}}}
	line := func(road string, lon float64) roads.MapLine {
		return roads.MapLine{Road: road, Chains: [][]roads.LatLon{{{Lat: 50.9, Lon: lon}, {Lat: 51.1, Lon: lon}}}}
	}
	m := &mapFake{}
	for i := 1; i <= roads.NearListMax; i++ {
		m.lines = append(m.lines, line(fmt.Sprintf("A%d", i), 9))
	}
	m.lines = append(m.lines, line("A60", 9.2), line("A50", 9.1))
	s := features.New(features.Repositories{Register: f, Roads: f, Catalogue: f, MapLayers: m}, features.Settings{Language: "en"}, func() time.Time { return now })
	k := key("commercial", roadsScope, "r1")
	for _, tc := range []struct {
		q    roads.CatalogueQuery
		ms   []roads.Motorway
		want []string
	}{
		{roads.CatalogueQuery{State: "09", WithExits: true, Limit: 8}, []roads.Motorway{{Road: "A50"}, {Road: "A60"}}, []string{"A50", "A60"}},
		{roads.CatalogueQuery{Road: "A50", Limit: 1}, []roads.Motorway{{Road: "A50"}}, []string{"A50"}},
	} {
		q := tc.q
		f.ms = tc.ms
		q.Near = &roads.NearQuery{At: roads.LatLon{Lat: 51, Lon: 9}, RadiusKm: 25}
		a, err := s.Motorways(context.Background(), k, q)
		var got []string
		for _, motorway := range a.Motorways {
			got = append(got, motorway.Road)
		}
		if err != nil || !slices.Equal(got, tc.want) {
			t.Fatalf("query %+v: motorways %+v, error %v", q, a.Motorways, err)
		}
		if f.gotQ.Near != nil || f.gotQ.State != q.State || f.gotQ.Road != q.Road || f.gotQ.WithExits != q.WithExits || f.gotQ.Limit != roads.CatalogueDefaultLimit {
			t.Errorf("storage query %+v", f.gotQ)
		}
	}
	if len(m.lines) != roads.NearListMax+2 || m.lines[0].Road != "A1" {
		t.Errorf("map lines were modified: %+v", m.lines)
	}
}

// TestAKeptMotorwayCatalogueIsAsOfItsRead (#402): a list or lamps read
// from a kept read are as of their read, and the answer is as of the older
// of the two; live reads answer as of now.
func TestAKeptMotorwayCatalogueIsAsOfItsRead(t *testing.T) {
	f := &catFake{roadFake: &roadFake{fake: &fake{reg: roadRegister}}, ms: []roads.Motorway{{Road: "A1", Family: "ref", Sources: []string{"r1"}}}, counted: []string{"r1"}}
	k := key("commercial", []access.Scope{"roads"}, "r1", "r2")
	ask := func() time.Time {
		t.Helper()
		a, err := catService(f).Motorways(context.Background(), k, roads.CatalogueQuery{Limit: 3})
		if err != nil {
			t.Fatal(err)
		}
		return a.Meta.At
	}
	if at := ask(); !at.Equal(now) {
		t.Errorf("live: as of %v, want %v", at, now)
	}
	// Its provenance may come from a kept read (#402); a road's conditions
	// answer reads its own live.
	if len(f.gotProvKept) == 0 || slices.Contains(f.gotProvKept, false) {
		t.Errorf("provenance reads marked kept: %v", f.gotProvKept)
	}
	f.gotProvKept = nil
	if _, err := roadService(f.roadFake).MotorwayConditions(context.Background(), k, roads.CorridorQuery{Road: "A1"}); err != nil || len(f.gotProvKept) == 0 || slices.Contains(f.gotProvKept, true) {
		t.Errorf("a road's conditions: provenance reads marked kept %v (%v)", f.gotProvKept, err)
	}
	f.listAt, f.lampsAt = now.Add(-2*time.Minute), now.Add(-time.Minute)
	if at := ask(); !at.Equal(f.listAt) {
		t.Errorf("the list older: as of %v, want %v", at, f.listAt)
	}
	f.listAt, f.lampsAt = now.Add(-time.Minute), now.Add(-2*time.Minute)
	if at := ask(); !at.Equal(f.lampsAt) {
		t.Errorf("the lamps older: as of %v, want %v", at, f.lampsAt)
	}
}

// TestMotorwayCatalogueLamps: each motorway carries the lamp its own
// conditions answer states, read over the whole road in both directions
// with the roads and weather families the key may read.
func TestMotorwayCatalogueLamps(t *testing.T) {
	req.Covers(t, "FR-ROAD-004")
	f := &catFake{roadFake: &roadFake{fake: &fake{reg: roadRegister}}, ms: []roads.Motorway{{Road: "A1"}, {Road: "A2"}}}
	s := catService(f)
	k := key("consumer", []access.Scope{"roads"}, "r1", "r2", "w1", "w2")
	a, err := s.Motorways(context.Background(), k, roads.CatalogueQuery{Limit: 3})
	if err != nil {
		t.Fatal(err)
	}
	c, err := roadService(&roadFake{fake: &fake{}}).MotorwayConditions(context.Background(), k, roads.CorridorQuery{Road: "A2", Direction: roads.DirectionBoth, Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range a.Motorways {
		if m.Lamp != c.Lamp || m.Lamp == "" {
			t.Errorf("%s: lamp %q, its conditions state %q", m.Road, m.Lamp, c.Lamp)
		}
	}
	if f.lampReads != 1 || f.readCalls != 2 || f.gotRoad.Road != "A2" || f.gotRoad.Direction != roads.DirectionBoth || f.gotRoad.MinSeverity != roads.SeverityInfo ||
		!slices.Equal(f.gotFams.Roads, []string{"r1", "r2"}) || !slices.Equal(f.gotFams.Weather, []string{"w1", "w2"}) {
		t.Errorf("lamps read %d times (%d roads), last %+v with %+v", f.lampReads, f.readCalls, f.gotRoad, f.gotFams)
	}
	f.readErr = errors.New("down")
	f.ms = []roads.Motorway{{Road: "A1"}}
	if _, err := s.Motorways(context.Background(), k, roads.CatalogueQuery{Limit: 3}); err == nil {
		t.Error("a failed read answered")
	}
	f.readErr = nil
	f.after = func() { f.regErr = errors.New("register down") }
	if _, err := s.Motorways(context.Background(), k, roads.CatalogueQuery{Limit: 3}); err == nil {
		t.Error("a lamp read without its register answered")
	}
	f.regErr = nil
	f.after = func() { f.reg = roadRegister[2:] }
	if _, err := s.Motorways(context.Background(), k, roads.CatalogueQuery{Limit: 3}); err == nil {
		t.Error("a lamp read with no roads family answered")
	}
	f.reg = nil
	if _, err := s.Motorways(context.Background(), key("consumer", []access.Scope{"roads"}, "e1"), roads.CatalogueQuery{Limit: 3}); err == nil {
		t.Error("a key that may read no roads family answered")
	}
}

// TestMotorwayConditionsCarryTheMotorwayAnswer: a registered motorway asked
// now by a key that may read the road operator's events carries the
// platform's motorway answer, with the measured state's and the plan's
// families credited beside the situations'; any other road, a window ahead,
// a key without the operator's events or a road without a sweep carries none.
func TestMotorwayConditionsCarryTheMotorwayAnswer(t *testing.T) {
	req.Covers(t, "FR-ROAD-003", "FR-ROAD-004")
	ctx := context.Background()
	reg := append(slices.Clone(roadRegister), access.Terms{Family: "autobahn", Domain: "roads", UseClasses: all, Version: "v1"},
		access.Terms{Family: "los_nrw", Domain: "roads", UseClasses: all, Version: "v1"}, access.Terms{Family: "los_nrw_sites", Domain: "roads", UseClasses: all, Version: "v1"},
		access.Terms{Family: "roadworks_akd", Domain: "roads", UseClasses: all, Version: "v1"})
	jam := roads.MotorwayEventRow{Kind: "warning", TrafficType: ptr("STATIONARY_TRAFFIC"), Segments: 2, DelayS: ptr(1800)}
	f := &roadFake{road: roads.Road{Ref: "A8", Class: roads.ClassMotorway}, sits: []roads.Situation{{ID: "a", Family: "r1"}},
		msgs: []roads.Message{msg(roads.KindJam, "Stau"), msg(roads.KindJam, "Stau")},
		motorway: roads.MotorwayRead{Tick: now, Events: []roads.MotorwayEventRow{jam}, Lamp: []roads.MotorwayEventRow{jam},
			Measured: &roads.Measured{Sites: 1, Families: []string{"los_nrw", "los_nrw_sites"}}, Plans: []roads.PlanNow{{Family: "roadworks_akd"}}}}
	s := roadService(f)
	f.reg = reg
	k := key("commercial", roadsScope, "r1", "autobahn", "los_nrw", "los_nrw_sites", "roadworks_akd")
	c, err := s.MotorwayConditions(ctx, k, roads.CorridorQuery{Road: "A8", Limit: 3})
	if err != nil || c.Motorway == nil || len(c.Motorway.Entries) != 1 {
		t.Fatalf("%+v %v", c.Motorway, err)
	}
	total := 0
	for _, r := range c.Reasons {
		total += r.Count
	}
	// The police and Land messages the lamp read, counted by kind (#319).
	if c.Police != (roads.PoliceCounts{Jams: 2}) {
		t.Errorf("police %+v", c.Police)
	}
	if c.Motorway.LampReasonsTotal != total-1 {
		t.Errorf("reasons %d of %d", c.Motorway.LampReasonsTotal, total)
	}
	if q := f.gotMotorway; q.Road != "A8" || q.Limit != 3 || !slices.Equal(q.Measured, []string{"los_nrw", "los_nrw_sites"}) || len(q.Lanes) != 0 || !slices.Equal(q.Plans, []string{"roadworks_akd"}) {
		t.Errorf("asked %+v", q)
	}
	if got := names(c.Families); !slices.Equal(got, []string{"autobahn", "los_nrw", "los_nrw_sites", "r1", "roadworks_akd"}) {
		t.Errorf("families %v", got)
	}
	// No sweep; a failed read; no operator's events; a window ahead; another road.
	f.motorway = roads.MotorwayRead{}
	if c, err = s.MotorwayConditions(ctx, k, roads.CorridorQuery{Road: "A8"}); err != nil || c.Motorway != nil {
		t.Errorf("no sweep: %+v %v", c.Motorway, err)
	}
	f.motorwayErr = errStore
	if _, err = s.MotorwayConditions(ctx, k, roads.CorridorQuery{Road: "A8"}); !errors.Is(err, errStore) {
		t.Errorf("failed read: %v", err)
	}
	f.gotMotorway = nil
	if c, err = s.MotorwayConditions(ctx, key("commercial", roadsScope, "r1"), roads.CorridorQuery{Road: "A8"}); err != nil || c.Motorway != nil || f.gotMotorway != nil {
		t.Errorf("no operator: %+v %v", c.Motorway, err)
	}
	if c, err = s.MotorwayConditions(ctx, k, roads.CorridorQuery{Road: "A8", Ahead: true}); err != nil || c.Motorway != nil || f.gotMotorway != nil {
		t.Errorf("ahead: %+v %v", c.Motorway, err)
	}
	f.road = roads.Road{Ref: "B6", Class: roads.ClassFederal}
	if c, err = s.MotorwayConditions(ctx, k, roads.CorridorQuery{Road: "B6"}); err != nil || c.Motorway != nil || f.gotMotorway != nil {
		t.Errorf("federal: %+v %v", c.Motorway, err)
	}
}

// TestMotorwayConditionsCarryTheRoadStatus: the road's status is read over
// the sources the key may read, the strategies on a motorway only, over the
// window asked or the tool's three days; its answered sources and
// strategies are credited, a strategy of a source the key may not read
// ends the answer, and a key that may read none of its sources carries none.
func TestMotorwayConditionsCarryTheRoadStatus(t *testing.T) {
	req.Covers(t, "FR-ROAD-003", "SEC-030")
	ctx := context.Background()
	reg := append(slices.Clone(roadRegister), access.Terms{Family: "autobahn", Domain: "roads", UseClasses: all, Version: "v1"},
		access.Terms{Family: "routing_bab", Domain: "roads", UseClasses: all, Version: "v1"})
	f := &roadFake{road: roads.Road{Ref: "A8", Class: roads.ClassMotorway}, sits: []roads.Situation{{ID: "a", Family: "r1"}},
		roadStatus: roads.RoadStatusRead{Tick: now, Live: []roads.RoadStatusLiveRow{{Family: "autobahn", Road: "A8", Kind: "closure", ID: "x", Total: 1, Closed: 1}},
			Strategies: []roads.StrategyRow{{Family: "routing_bab", NowInForce: true, EventType: ptr("generalNetworkManagement")}}}}
	s := roadService(f)
	f.reg = reg
	k := key("commercial", roadsScope, "r1", "autobahn", "routing_bab")
	f.regCalls = 0
	c, err := s.MotorwayConditions(ctx, k, roads.CorridorQuery{Road: "A8", Limit: 3})
	if err != nil || c.RoadStatus == nil || len(c.RoadStatus.Items) != 1 || len(c.RoadStatus.Strategies) != 1 {
		t.Fatalf("%+v %v", c.RoadStatus, err)
	}
	if q := f.gotRoadStatus; q.Road != "A8" || q.Limit != 3 || !slices.Equal(q.Open, []string{"autobahn"}) || !slices.Equal(q.Strategies, []string{"routing_bab"}) || !q.WindowEnd.Equal(now.Add(72*time.Hour)) {
		t.Errorf("asked %+v", q)
	}
	if got := names(c.Families); !slices.Contains(got, "routing_bab") || !slices.Contains(got, "autobahn") || !slices.Contains(got, "r1") {
		t.Errorf("families %v", got)
	}
	calls := f.regCalls
	until := now.Add(time.Hour)
	if _, err = s.MotorwayConditions(ctx, k, roads.CorridorQuery{Road: "A8", Ahead: true, Until: until}); err != nil || !f.gotRoadStatus.WindowEnd.Equal(until) {
		t.Errorf("ahead: %v %+v", err, f.gotRoadStatus)
	}
	f.roadStatus.Strategies[0].Family = "routing_bayern"
	if _, err = s.MotorwayConditions(ctx, k, roads.CorridorQuery{Road: "A8"}); !errors.Is(err, features.ErrGateViolation) {
		t.Errorf("foreign strategy: %v", err)
	}
	f.roadStatusErr = errStore
	if _, err = s.MotorwayConditions(ctx, k, roads.CorridorQuery{Road: "A8"}); !errors.Is(err, errStore) {
		t.Errorf("failed read: %v", err)
	}
	f.roadStatusErr, f.gotRoadStatus = nil, nil
	// A watch reads the situations alone: no road status, no motorway
	// answer, though the key may read both (#300).
	f.motorway, f.gotMotorway = roads.MotorwayRead{Tick: now}, nil
	if c, err = s.MotorwayConditions(ctx, k, roads.CorridorQuery{Road: "A8", Limit: 3, SituationsOnly: true}); err != nil || c.RoadStatus != nil || f.gotRoadStatus != nil || c.Motorway != nil || f.gotMotorway != nil || len(c.Items) != 1 || !slices.Equal(names(c.Families), []string{"r1"}) {
		t.Errorf("situations only: %+v, asked %+v %+v, %v", c, f.gotRoadStatus, f.gotMotorway, err)
	}
	f.motorway = roads.MotorwayRead{}
	f.roadStatusErr, f.gotRoadStatus = nil, nil
	if c, err = s.MotorwayConditions(ctx, key("commercial", roadsScope, "r1"), roads.CorridorQuery{Road: "A8"}); err != nil || c.RoadStatus != nil || f.gotRoadStatus != nil {
		t.Errorf("none readable: %+v %v", c.RoadStatus, err)
	}
	f.regCalls, f.regFailAt = 0, calls
	if _, err = s.MotorwayConditions(ctx, k, roads.CorridorQuery{Road: "A8"}); !errors.Is(err, errStore) || f.gotRoadStatus != nil {
		t.Errorf("failed register: %v", err)
	}
}

// TestMotorwayConditionsAttributeOnceAfterTheSituations: a motorway's
// answer with its motorway block and its road status reads the families'
// provenance twice, the situations' and once for every family the answer
// credits (#318: it read it once a part, three statements of the request's
// one budget), and its failure ends the answer.
func TestMotorwayConditionsAttributeOnceAfterTheSituations(t *testing.T) {
	req.Covers(t, "FR-ROAD-003", "NFR-PERF-001")
	ctx := context.Background()
	reg := append(slices.Clone(roadRegister), access.Terms{Family: "autobahn", Domain: "roads", UseClasses: all, Version: "v1"},
		access.Terms{Family: "routing_bab", Domain: "roads", UseClasses: all, Version: "v1"})
	f := &roadFake{road: roads.Road{Ref: "A8", Class: roads.ClassMotorway}, sits: []roads.Situation{{ID: "a", Family: "r1"}},
		motorway: roads.MotorwayRead{Tick: now},
		roadStatus: roads.RoadStatusRead{Tick: now, Live: []roads.RoadStatusLiveRow{{Family: "autobahn", Road: "A8", Kind: "closure", ID: "x", Total: 1, Closed: 1}},
			Strategies: []roads.StrategyRow{{Family: "routing_bab", NowInForce: true, EventType: ptr("generalNetworkManagement")}}}}
	s := roadService(f)
	f.reg = reg
	k := key("commercial", roadsScope, "r1", "autobahn", "routing_bab")
	c, err := s.MotorwayConditions(ctx, k, roads.CorridorQuery{Road: "A8", Limit: 3})
	if err != nil || c.Motorway == nil || c.RoadStatus == nil {
		t.Fatalf("%+v %+v %v", c.Motorway, c.RoadStatus, err)
	}
	if f.provCalls != 2 || !slices.Equal(f.gotProv[1], []string{"autobahn", "r1", "routing_bab"}) {
		t.Errorf("provenance read %d times: %v", f.provCalls, f.gotProv)
	}
	if got := names(c.Families); !slices.Equal(got, []string{"autobahn", "r1", "routing_bab"}) {
		t.Errorf("families %v", got)
	}
	f.provCalls, f.provErr, f.provErrOnCall = 0, errStore, 2
	if _, err = s.MotorwayConditions(ctx, k, roads.CorridorQuery{Road: "A8"}); !errors.Is(err, errStore) || f.provCalls != 2 {
		t.Errorf("failed attribution: %v after %d", err, f.provCalls)
	}
}

// The names of parties that are not on the reviewed list are counted in one
// line of the log, over the whole answer; an answer without any says nothing.
func TestTheNamesLeftOutAreCountedInTheLog(t *testing.T) {
	var logs bytes.Buffer
	f := &roadFake{sits: []roads.Situation{{ID: "a", Family: "r2", WorksUnlisted: 2}, {ID: "b", Family: "r2", WorksUnlisted: 1}, {ID: "c", Family: "r2"}}}
	ask := func() string {
		logs.Reset()
		svc := roadService(f).WithLogger(slog.New(slog.NewJSONHandler(&logs, nil)))
		if _, err := svc.RoadConditions(context.Background(), key("consumer", roadsScope, "r1", "r2"), roads.AreaQuery{RadiusM: 900}); err != nil {
			t.Fatal(err)
		}
		return logs.String()
	}
	if l := ask(); strings.Count(l, "\n") != 1 || !strings.Contains(l, `"kind":"works_names_unlisted","count":3`) {
		t.Errorf("log %q", l)
	}
	f.sits = f.sits[2:]
	if l := ask(); l != "" {
		t.Errorf("nothing left out, log %q", l)
	}
}
