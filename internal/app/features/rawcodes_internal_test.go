package features

import (
	"context"
	"slices"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/now"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// TestNoRawCodeReachesARoadStatusOrMotorway (#105 B3): the road status's
// and the motorway's publisher words lose their raw codes as the message
// answers do; a text with no code is the same text, a line left empty is
// dropped, and a text with a code of a family whose words may not be changed
// (the road operator's own, a family the settings leave untranslated) is left
// out as a whole, never edited (the data terms are law).
func TestNoRawCodeReachesARoadStatusOrMotorway(t *testing.T) {
	s := translating(&cacheFake{}, &fillFake{})
	plain, same := "Zwischen A und B", []string{"A3 | AS McDorf", "Stau"}
	a := roads.RoadStatusAnswer{
		Items: []roads.RoadStatusItem{
			{Family: "traffic_kassel", Title: text("roadClosed"), Subtitle: &plain, Description: []string{"laneClosures zwischen A und B", "heavyTraffic", plain},
				PlaceText: text("bei B queuingTraffic"), DetailText: text("heavyTraffic"), SiteName: &plain, Cause: text("accidentInvestigationWork")},
			{Family: "left_untranslated", Title: text("roadClosed"), Subtitle: &plain, Description: []string{plain, "A1: accident"},
				RefFrom: text("slowTraffic"), RefTo: &plain, DetourVia: text("contraflow")},
			{Family: "left_untranslated", Title: &plain, Description: same},
		},
		Strategies: []roads.Strategy{{Family: "traffic_kassel", Words: text("Umleitung wegen roadClosed"), Title: &plain, Via: text("laneClosures U1"), TitleEn: text("accident"), WordsEn: text("roadClosed")}},
	}
	s.roadStatusWithoutCodes(&a)
	v := a.Items[0]
	if *v.Title != "Vollsperrung" || v.Subtitle != &plain || !slices.Equal(v.Description, []string{"Sperrung zwischen A und B", plain}) || *v.PlaceText != "bei B Stau" ||
		v.DetailText != nil || v.SiteName != &plain || v.SectionName != nil || *v.Cause != roads.WithoutRawCodes("accidentInvestigationWork") || *v.Cause == "accidentInvestigationWork" {
		t.Errorf("%+v", v)
	}
	if w := a.Items[1]; w.Title != nil || w.Subtitle != &plain || w.Description == nil || len(w.Description) != 0 || w.RefFrom != nil || w.RefTo != &plain || w.DetourVia != nil {
		t.Errorf("a code in words that may not be changed: %+v", w)
	}
	if w := a.Items[2]; w.Title != &plain || &w.Description[0] != &same[0] {
		t.Errorf("a family whose words stay as published: %+v", w)
	}
	// in the publisher's own English a word is a word, a camel-case code a code
	if st := a.Strategies[0]; *st.Words != "Umleitung wegen Vollsperrung" || st.Title != &plain || *st.Via != "Sperrung U1" || *st.TitleEn != "accident" || st.WordsEn != nil {
		t.Errorf("%+v", st)
	}
	// the road operator's licence permits no translation (licences.json)
	end := roads.JamEnd{Text: plain}
	plans := []roads.PlanNow{{Family: "roadworks_akd", Name: text("roadworks A3"), Section: &plain, Cause: text("maintenanceWork")}}
	m := roads.MotorwayAnswer{Plans: plans, Entries: []roads.MotorwayEntry{
		{MotorwayEventRow: roads.MotorwayEventRow{Title: &plain, Subtitle: text("stationaryTraffic")}, DescriptionShown: same,
			Jam: &roads.JamDetail{End: &roads.JamEnd{Text: "zwischen roadClosed und B"}, Causes: []string{"accident"}, Detours: same}},
		{MotorwayEventRow: roads.MotorwayEventRow{Title: text("roadClosed")}, DescriptionShown: []string{plain, "slowTraffic"}, Jam: &roads.JamDetail{End: &end}},
	}}
	s.motorwayWithoutCodes(&m)
	if e := m.Entries[0]; e.Title != &plain || e.Subtitle != nil || &e.DescriptionShown[0] != &same[0] || e.Jam.End != nil || len(e.Jam.Causes) != 0 || &e.Jam.Detours[0] != &same[0] {
		t.Errorf("%+v %+v", e, e.Jam)
	}
	if e := m.Entries[1]; e.Title != nil || len(e.DescriptionShown) != 0 || e.Jam.End != &end {
		t.Errorf("%+v %+v", e, e.Jam)
	}
	if p := m.Plans[0]; p.Name != nil || p.Section != &plain || p.Cause != nil || plans[0].Name == nil {
		t.Errorf("%+v, the read's own %+v", p, plans[0])
	}
}

// TestNoRawCodeReachesAJamOrAnExit (#105 B3): a jam of the day whose headline
// carries a code is headed by ViaFrei's own word and says so, and an exit's
// event is left with its kind; the others keep the road operator's words.
func TestNoRawCodeReachesAJamOrAnExit(t *testing.T) {
	s := translating(&cacheFake{}, &fillFake{})
	plain := "A3 | Stau"
	tl := roads.Timeline{Hours: []roads.TimelineHour{{Items: []roads.TimelineJam{{Headline: plain, Subtitle: &plain}, {Headline: "A3 | queuingTraffic", Subtitle: text("heavyTraffic")}, {}}}}}
	s.timelineWithoutCodes(&tl)
	want := []roads.TimelineJam{{Headline: plain, Subtitle: &plain}, {Headline: "Stau", HeadlineBy: roads.HeadlineByViaFrei}, {}}
	if !slices.Equal(tl.Hours[0].Items, want) {
		t.Errorf("%+v", tl.Hours[0].Items)
	}
	event := func(title *string) roads.ExitWayEvent {
		return roads.ExitWayEvent{ExitEvent: roads.ExitEvent{Kind: "jam", Title: title}}
	}
	w := roads.ExitWays{Pos: roads.ExitWay{Events: []roads.ExitWayEvent{event(&plain), event(text("slowTraffic"))}}, Neg: roads.ExitWay{Events: []roads.ExitWayEvent{event(text("roadClosed"))}}}
	s.exitWithoutCodes(&w)
	if w.Pos.Events[0].Title != &plain || w.Pos.Events[1].Title != nil || w.Neg.Events[0].Title != nil {
		t.Errorf("%+v", w)
	}
}

// TestNoRawCodeReachesGermanyNow (#105 B3): a ranked report whose title carries
// a code is one with no title, its kind saying what it is, and its place
// words go with their codes; a longest jam's words likewise.
func TestNoRawCodeReachesGermanyNow(t *testing.T) {
	s := translating(&cacheFake{}, &fillFake{})
	plain := "A9 | Nord"
	top := []now.Event{
		{Source: "autobahn", Kind: "closure", What: "A9 | roadClosed", Subtitle: text("laneClosures"), Extent: text("slowTraffic"), ReferentFrom: &plain, ReferentTo: text("contraflow")},
		{Source: "autobahn", Kind: "closure", What: plain, Subtitle: &plain},
		{Source: "traffic_kassel", Kind: "jam", What: "queuingTraffic bei B"},
		{Source: "traffic_kassel", Kind: "jam", What: "abnormalTraffic", Untitled: true},
	}
	s.reportsWithoutCodes(top)
	if e := top[0]; e.What != "closure" || !e.Untitled || e.Subtitle != nil || e.Extent != nil || e.ReferentFrom != &plain || e.ReferentTo != nil {
		t.Errorf("%+v", e)
	}
	if top[1].What != plain || top[1].Untitled || top[1].Subtitle != &plain || top[2].What != "Stau bei B" || top[3].What != "abnormalTraffic" {
		t.Errorf("%+v", top[1:])
	}
	jams := []now.JamShown{
		{Line: now.JamLine{Family: "traffic_sh", Where: "A7, slowTraffic", Text: text("A7\nslowTraffic"), Direction: text("heavyTraffic")}},
		{Line: now.JamLine{Family: "autobahn", Where: plain, Direction: &plain}},
	}
	s.jamsWithoutCodes(jams)
	if l := jams[0].Line; l.Where != "—" || l.Text != nil || l.Direction != nil {
		t.Errorf("%+v", l)
	}
	if l := jams[1].Line; l.Where != plain || l.Direction != &plain {
		t.Errorf("%+v", l)
	}
}

// TestAnAlongPlaceLosesItsCodes (#105 B3): a message's place words along a
// motorway pass the same rule as its title and detail.
func TestAnAlongPlaceLosesItsCodes(t *testing.T) {
	s := translating(&cacheFake{}, &fillFake{})
	m := &roads.Messages{Items: []roads.AlongMessage{{Family: "traffic_kassel", Author: "traffic_kassel", Title: "Stau", Place: text("bei B queuingTraffic")}}}
	s.translateAlong(t.Context(), m, nil)
	if *m.Items[0].Place != "bei B Stau" {
		t.Errorf("%q", *m.Items[0].Place)
	}
}

// TestARelayedMessageOfAnUncreditedAuthorIsNeverEdited (#105 B3): a
// message a relay names a publisher of, whose licence the list does not
// credit, may not be changed, though its family alone would permit it: its
// texts with a code are left out, one without stays byte for byte.
func TestARelayedMessageOfAnUncreditedAuthorIsNeverEdited(t *testing.T) {
	s := translating(&cacheFake{}, &fillFake{})
	place, detail := "bei B queuingTraffic", "Zwischen A und B"
	m := &roads.Messages{Items: []roads.AlongMessage{{Family: "traffic_kassel", Author: "no_such_relay_author", Origins: []string{"no_such_relay_author"}, Title: "roadClosed", Place: &place, Detail: &detail}}}
	s.translateAlong(t.Context(), m, nil)
	v := m.Items[0]
	if v.Title != "" || v.Place != nil || v.Detail != &detail {
		t.Errorf("%q %v %v", v.Title, v.Place, v.Detail)
	}
}

// TestATextScrubbedToNothingIsNoText (#105 B3): a description, place or
// detail of a code alone with no term is absent, never an empty text.
func TestATextScrubbedToNothingIsNoText(t *testing.T) {
	s := translating(&cacheFake{}, &fillFake{})
	items := []roads.Situation{{Family: "traffic_kassel", Headline: "Stau", Description: text("heavyTraffic")}}
	s.translateSituations(t.Context(), items, "")
	if items[0].Description != nil {
		t.Errorf("%q", *items[0].Description)
	}
	m := &roads.Messages{Items: []roads.AlongMessage{{Family: "traffic_kassel", Author: "traffic_kassel", Title: "Stau", Place: text("slowTraffic"), Detail: text("heavyTraffic")}}}
	s.translateAlong(t.Context(), m, nil)
	if v := m.Items[0]; v.Place != nil || v.Detail != nil || v.Translation != nil {
		t.Errorf("%v %v %+v", v.Place, v.Detail, v.Translation)
	}
}

// TestBridgesDetoursAndPlansLoseTheirCodes (#105 B3): a bridge's name and
// text, a detour's place and a plan's place words pass the same rule,
// family by family; a text with no code is the same text.
func TestBridgesDetoursAndPlansLoseTheirCodes(t *testing.T) {
	s := translating(&cacheFake{}, &fillFake{})
	s.bridgesWithoutCodes(nil)
	b := &roads.Bridges{Items: []roads.Bridge{
		{Family: "bridges_sh", Name: "Brücke roadClosed", Text: "laneClosures, Gewicht 7,5 t"},
		{Family: "left_untranslated", Name: "Brücke roadClosed", Text: "roadClosed"},
	}}
	s.bridgesWithoutCodes(b)
	if v := b.Items[0]; v.Name != "Brücke Vollsperrung" || v.Text != "Sperrung, Gewicht 7,5 t" {
		t.Errorf("%+v", v)
	}
	if v := b.Items[1]; v.Name != "Brücke" || v.NameBy != roads.HeadlineByViaFrei || v.Text != "" || b.Items[0].NameBy != "" {
		t.Errorf("a code in words that may not be changed: %+v", v)
	}
	plain := "Kreuz Kaiserberg"
	m := &roads.Messages{Detours: []roads.Detour{{Family: "detours_nrw", Title: "roadClosed A1", Place: text("bei B roadClosed"), Via: text("laneClosures U1")}, {Family: "detours_nrw", Place: &plain}, {Family: "detours_nrw"}}}
	s.translateAlong(t.Context(), m, nil)
	if *m.Detours[0].Place != "bei B Vollsperrung" || m.Detours[0].Title != "Vollsperrung A1" || *m.Detours[0].Via != "Sperrung U1" || m.Detours[1].Place != &plain || m.Detours[2].Place != nil {
		t.Errorf("%+v", m.Detours)
	}
	p := roads.MotorwayPlans{
		Plans: []roads.Plan{{Family: "traffic_kassel", Where: text("roadClosed AS Nord")}, {Family: "traffic_kassel", Where: &plain}, {Family: "traffic_kassel", Where: text("heavyTraffic")}, {Family: "left_untranslated", Where: text("roadClosed"), Title: text("roadworks"),
			What: roads.What{Measure: text("narrowLanes")}, Facts: &roads.EntryFacts{WorksType: text("resurfacingWork")}}},
		Strategies: []roads.Strategy{{Family: "traffic_kassel", Words: text("wegen roadClosed")}},
	}
	s.plansWithoutCodes(&p)
	if *p.Plans[0].Where != "Vollsperrung AS Nord" || p.Plans[1].Where != &plain || p.Plans[2].Where != nil || p.Plans[3].Where != nil || p.Plans[3].Title != nil || p.Plans[3].What.Measure != nil || p.Plans[3].Facts.WorksType != nil || *p.Strategies[0].Words != "wegen Vollsperrung" {
		t.Errorf("%+v", p)
	}
}

// TestNoRawCodeReachesAWorksSection: the place of a work's section loses its
// raw codes as the work's own does (#546).
func TestNoRawCodeReachesAWorksSection(t *testing.T) {
	s := translating(&cacheFake{}, &fillFake{})
	plain := "Zwischen A und B"
	v := roads.Situation{Family: "traffic_kassel", Sections: []roads.Situation{{PlaceText: text("bei B queuingTraffic")}, {PlaceText: &plain}}}
	s.situationWithoutCodes(context.Background(), &v)
	if *v.Sections[0].PlaceText != "bei B Stau" || v.Sections[1].PlaceText != &plain {
		t.Errorf("%q, %q", *v.Sections[0].PlaceText, *v.Sections[1].PlaceText)
	}
}
