package features

import (
	"slices"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// TestNoRawCodeReachesARoadStatusOrMotorway (#105 B3): the road status's
// and the motorway's publisher words lose their raw codes as the message
// answers do; a text with no code is the same text, a line left empty is
// dropped, and a family whose words may not be changed (the road
// operator's own, a family the settings leave untranslated) keeps them as
// published (the data terms are law).
func TestNoRawCodeReachesARoadStatusOrMotorway(t *testing.T) {
	s := translating(&cacheFake{}, &fillFake{})
	plain := "Zwischen A und B"
	a := roads.RoadStatusAnswer{
		Items: []roads.RoadStatusItem{
			{Family: "nms_events", Title: text("roadClosed"), Subtitle: &plain, Description: []string{"laneClosures zwischen A und B", "heavyTraffic", plain},
				PlaceText: text("bei B queuingTraffic"), DetailText: text("heavyTraffic"), SiteName: &plain, Cause: text("accidentInvestigationWork")},
			{Family: "traffic_berlin", Title: text("roadClosed"), Description: []string{"heavyTraffic"}},
		},
		Strategies: []roads.Strategy{{Family: "nms_events", Words: text("Umleitung wegen roadClosed"), Title: &plain, TitleEn: text("accident")}},
	}
	s.roadStatusWithoutCodes(&a)
	v := a.Items[0]
	if *v.Title != "Vollsperrung" || v.Subtitle != &plain || !slices.Equal(v.Description, []string{"Sperrung zwischen A und B", plain}) || *v.PlaceText != "bei B Stau" ||
		v.DetailText != nil || v.SiteName != &plain || v.SectionName != nil || *v.Cause != roads.WithoutRawCodes("accidentInvestigationWork") || *v.Cause == "accidentInvestigationWork" {
		t.Errorf("%+v", v)
	}
	if w := a.Items[1]; *w.Title != "roadClosed" || !slices.Equal(w.Description, []string{"heavyTraffic"}) {
		t.Errorf("a family whose words stay as published: %+v", w)
	}
	if st := a.Strategies[0]; *st.Words != "Umleitung wegen Vollsperrung" || st.Title != &plain || *st.TitleEn != "accident" {
		t.Errorf("%+v", st)
	}
	// the road operator's licence permits no translation (licences.json):
	// its words, raw codes included, stay as published, byte for byte
	same := []string{"roadClosed", "slowTraffic"}
	sub := "stationaryTraffic"
	m := roads.MotorwayAnswer{Entries: []roads.MotorwayEntry{{MotorwayEventRow: roads.MotorwayEventRow{Title: &plain, Subtitle: &sub}, DescriptionShown: same}}}
	s.motorwayWithoutCodes(&m)
	if e := m.Entries[0]; e.Title != &plain || e.Subtitle != &sub || &e.DescriptionShown[0] != &same[0] || !slices.Equal(e.DescriptionShown, []string{"roadClosed", "slowTraffic"}) {
		t.Errorf("%+v", e)
	}
}

// TestAnAlongPlaceLosesItsCodes (#105 B3): a message's place words along a
// motorway pass the same rule as its title and detail.
func TestAnAlongPlaceLosesItsCodes(t *testing.T) {
	s := translating(&cacheFake{}, &fillFake{})
	m := &roads.Messages{Items: []roads.AlongMessage{{Family: "nms_events", Author: "nms_events", Title: "Stau", Place: text("bei B queuingTraffic")}}}
	s.translateAlong(t.Context(), m)
	if *m.Items[0].Place != "bei B Stau" {
		t.Errorf("%q", *m.Items[0].Place)
	}
}

// TestARelayedMessageOfAnUncreditedAuthorKeepsItsWords (#105 B3): a
// message a relay names a publisher of, whose licence the list does not
// credit, may not be changed: its title, place and detail stay byte for
// byte, though its family alone would permit the change.
func TestARelayedMessageOfAnUncreditedAuthorKeepsItsWords(t *testing.T) {
	s := translating(&cacheFake{}, &fillFake{})
	place, detail := "bei B queuingTraffic", "roadClosed zwischen A und B"
	m := &roads.Messages{Items: []roads.AlongMessage{{Family: "nms_events", Author: "no_such_relay_author", Title: "roadClosed", Place: &place, Detail: &detail}}}
	s.translateAlong(t.Context(), m)
	v := m.Items[0]
	if v.Title != "roadClosed" || v.Place != &place || *v.Place != "bei B queuingTraffic" || v.Detail != &detail || *v.Detail != "roadClosed zwischen A und B" {
		t.Errorf("%q %v %v", v.Title, v.Place, v.Detail)
	}
}

// TestATextScrubbedToNothingIsNoText (#105 B3): a description, place or
// detail of a code alone with no term is absent, never an empty text.
func TestATextScrubbedToNothingIsNoText(t *testing.T) {
	s := translating(&cacheFake{}, &fillFake{})
	items := []roads.Situation{{Family: "nms_events", Headline: "Stau", Description: text("heavyTraffic")}}
	s.translateSituations(t.Context(), items, "")
	if items[0].Description != nil {
		t.Errorf("%q", *items[0].Description)
	}
	m := &roads.Messages{Items: []roads.AlongMessage{{Family: "nms_events", Author: "nms_events", Title: "Stau", Place: text("slowTraffic"), Detail: text("heavyTraffic")}}}
	s.translateAlong(t.Context(), m)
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
		{Family: roads.BridgeFamily, Name: "Brücke roadClosed", Text: "laneClosures, Gewicht 7,5 t"},
		{Family: "traffic_berlin", Name: "Brücke roadClosed", Text: "roadClosed"},
	}}
	s.bridgesWithoutCodes(b)
	if v := b.Items[0]; v.Name != "Brücke Vollsperrung" || v.Text != "Sperrung, Gewicht 7,5 t" {
		t.Errorf("%+v", v)
	}
	if v := b.Items[1]; v.Name != "Brücke roadClosed" || v.Text != "roadClosed" {
		t.Errorf("a family whose words stay as published: %+v", v)
	}
	plain := "Kreuz Kaiserberg"
	m := &roads.Messages{Detours: []roads.Detour{{Family: roads.NRWDetourFamily, Place: text("bei B roadClosed")}, {Family: roads.NRWDetourFamily, Place: &plain}, {Family: roads.NRWDetourFamily}}}
	s.translateAlong(t.Context(), m)
	if *m.Detours[0].Place != "bei B Vollsperrung" || m.Detours[1].Place != &plain || m.Detours[2].Place != nil {
		t.Errorf("%+v", m.Detours)
	}
	p := roads.MotorwayPlans{
		Plans:      []roads.Plan{{Family: "nms_events", Where: text("roadClosed AS Nord")}, {Family: "nms_events", Where: &plain}, {Family: "nms_events", Where: text("heavyTraffic")}, {Family: "traffic_berlin", Where: text("roadClosed")}},
		Strategies: []roads.Strategy{{Family: "nms_events", Words: text("wegen roadClosed")}},
	}
	s.plansWithoutCodes(&p)
	if *p.Plans[0].Where != "Vollsperrung AS Nord" || p.Plans[1].Where != &plain || p.Plans[2].Where != nil || *p.Plans[3].Where != "roadClosed" || *p.Strategies[0].Words != "wegen Vollsperrung" {
		t.Errorf("%+v", p)
	}
}
