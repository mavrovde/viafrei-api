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
