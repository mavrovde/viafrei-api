package transit_test

import (
	"reflect"
	"slices"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/transit"
)

// A stop's DHIDs are its roots' ids without the timetable prefix, its stops'
// ids and the station DHID of each, sorted, each once; an id that is no
// DHID adds no station.
func TestStopDHIDs(t *testing.T) {
	s := transit.NearStop{StopNear: transit.StopNear{StopIDs: []string{"de:08111:6115:1:1", "de:08111:6115_G", "x9"}},
		Roots: []string{"1:de:08111:6115", "2:abc"}}
	want := []string{"abc", "de:08111:6115", "de:08111:6115:1:1", "de:08111:6115_G", "x9"}
	if got := transit.StopDHIDs(s); !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func surveyOf(fam, dhid string, lifts int) transit.SurveyRow {
	return transit.SurveyRow{Family: fam, DHID: dhid, Lifts: lifts}
}

// The survey that speaks is the first by the survey order, then by DHID,
// among the rows that count anything at the stop's DHIDs; every survey of
// those rows that also lists the shown DHID is credited, in survey order.
func TestStopSurveyPicksAndCredits(t *testing.T) {
	yes, checked := "yes", true
	rows := []transit.SurveyRow{
		surveyOf("vbb_haltestellenzugaenge", "de:11000:900100001", 3),
		{Family: "bfrk_oepnv", DHID: "de:11000:900100001", Validated: &checked, Ramps: 1, Guidance: 2, Level: 1, RampBoarding: 2, Limited: 3, NoBoard: 4, StepFree: &yes},
		surveyOf("bfrk_spnv", "de:11000:900100009", 0), // counts nothing: silent
		surveyOf("bfrk_spnv", "de:11000:900100001", 0), // lists the shown DHID, counts nothing
		surveyOf("dresden_bf_haltestellen", "de:11000:900100002", 1),
		surveyOf("muenster_bf_haltestellen", "de:99999:1", 5), // another stop's
	}
	got, credited := transit.StopSurvey([]string{"de:11000:900100001", "de:11000:900100002", "de:11000:900100009"}, rows)
	want := &transit.Survey{Source: "bfrk_oepnv", Validated: &checked, Ramps: 1, Guidance: 2,
		Boarding: &transit.SurveyBoarding{Level: 3, Limited: 3, None: 4}, StepFree: &yes}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("survey %+v, want %+v", got, want)
	}
	// dresden counts, but at another DHID than the shown one: not credited.
	if !slices.Equal(credited, []string{"bfrk_oepnv", "vbb_haltestellenzugaenge"}) {
		t.Errorf("credited %v", credited)
	}
	// Ties in the order go by DHID; a row with no boarding class has none;
	// a family the order does not name comes last.
	got, credited = transit.StopSurvey([]string{"b", "a"}, []transit.SurveyRow{surveyOf("other", "a", 1), surveyOf("vbb_haltestellenzugaenge", "b", 2), surveyOf("vbb_haltestellenzugaenge", "a", 1)})
	if got.Source != "vbb_haltestellenzugaenge" || got.Lifts != 1 || got.Boarding != nil || got.StepFree != nil || got.Validated != nil ||
		!slices.Equal(credited, []string{"vbb_haltestellenzugaenge", "other"}) {
		t.Errorf("tie %+v %v", got, credited)
	}
	// A stop-level statement alone counts.
	partial := "partial"
	if got, _ := transit.StopSurvey([]string{"a"}, []transit.SurveyRow{{Family: "bfrk_spnv", DHID: "a", StepFree: &partial}}); got == nil || *got.StepFree != "partial" {
		t.Errorf("statement alone %+v", got)
	}
	// No row counting anything: silent, no credit.
	if got, credited := transit.StopSurvey([]string{"a"}, []transit.SurveyRow{surveyOf("bfrk_spnv", "a", 0)}); got != nil || credited != nil {
		t.Errorf("silent %+v %v", got, credited)
	}
}
