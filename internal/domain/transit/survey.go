package transit

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
)

// SurveyOrder are the step-free surveys of a stop (the DL-DE surveys the
// platform keeps by stop DHID), in the order a stop's survey is taken from:
// a railway station's survey before a stop's, then the city surveys. A
// stop several surveys list is said once, by the first, and every survey
// listing it is credited (the platform's stepFreeShown and SURVEY_ORDER).
var SurveyOrder = []string{"bfrk_spnv", "bfrk_oepnv", "dresden_bf_haltestellen", "muenster_bf_haltestellen", "vbb_haltestellenzugaenge"}

// SurveyRow is what one survey counted at one stop DHID: lifts, ramps,
// platforms with a tactile guidance strip, the platforms by boarding class
// (level, with the vehicle's ramp, limited, none), whether the publisher
// checked the row (nil when it states no data status) and its stop-level
// statement (yes, partial, or nil).
type SurveyRow struct {
	Family, DHID                          string
	Validated                             *bool
	Lifts, Ramps, Guidance                int
	Level, RampBoarding, Limited, NoBoard int
	StepFree                              *string
}

// counts reports whether r says anything a stop shows: a count, a boarding
// class or a stop-level statement.
func (r SurveyRow) counts() bool {
	return r.Lifts+r.Ramps+r.Guidance+r.boarding() > 0 || r.StepFree != nil
}

func (r SurveyRow) boarding() int { return r.Level + r.RampBoarding + r.Limited + r.NoBoard }

// SurveyBoarding are a stop's platforms by the publisher's boarding class:
// level (level boarding and boarding with the vehicle's ramp, both
// step-free, said as one), limited, none.
type SurveyBoarding struct {
	Level, Limited, None int
}

// Survey is what the survey that speaks for a stop counted there: its
// family, whether it was checked, its lifts, ramps and guided platforms,
// its platforms by boarding class (nil when it classed none) and its
// stop-level statement (nil when none). A survey says what was counted,
// never that a lift works.
type Survey struct {
	Source                 string
	Validated              *bool
	Lifts, Ramps, Guidance int
	Boarding               *SurveyBoarding
	StepFree               *string
}

// stationDHID is the station part of a stop DHID (de:<AGS>:<stop>).
var stationDHID = regexp.MustCompile(`^(de:[0-9]{5}:[^:_]+)`)

// StopDHIDs are the DHIDs a listed stop's survey rows are filed under: its
// roots' ids without their timetable's prefix, its stops' ids, and the
// station DHID each of them lies under, sorted, each once (familyDhids).
func StopDHIDs(s NearStop) []string {
	var ids []string
	for _, r := range s.Roots {
		ids = append(ids, r[strings.Index(r, ":")+1:])
	}
	ids = append(ids, s.StopIDs...)
	out := slices.Clone(ids)
	for _, id := range ids {
		if m := stationDHID.FindStringSubmatch(id); m != nil {
			out = append(out, m[1])
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// surveyRank is family's place in SurveyOrder; a family it does not name
// comes after every survey it names.
func surveyRank(family string) int {
	if i := slices.Index(SurveyOrder, family); i >= 0 {
		return i
	}
	return len(SurveyOrder)
}

// StopSurvey is the survey a stop of the DHIDs shows from rows (every
// survey row read for the answer's stops) and the surveys to credit for it:
// of the rows filed under the stop's DHIDs that count anything, the first
// by SurveyOrder, then by DHID; credited are the surveys of those rows that
// also list the shown row's DHID. Nil and none when no row counts anything:
// the survey is then silent, never "no lift".
func StopSurvey(dhids []string, rows []SurveyRow) (*Survey, []string) {
	var mine []SurveyRow
	for _, r := range rows {
		if slices.Contains(dhids, r.DHID) && r.counts() {
			mine = append(mine, r)
		}
	}
	if len(mine) == 0 {
		return nil, nil
	}
	shown := slices.MinFunc(mine, func(a, b SurveyRow) int {
		return cmp.Or(cmp.Compare(surveyRank(a.Family), surveyRank(b.Family)), strings.Compare(a.DHID, b.DHID))
	})
	var credited []string
	for _, r := range mine {
		listsShown := slices.ContainsFunc(rows, func(o SurveyRow) bool { return o.Family == r.Family && o.DHID == shown.DHID })
		if listsShown && !slices.Contains(credited, r.Family) {
			credited = append(credited, r.Family)
		}
	}
	slices.SortFunc(credited, func(a, b string) int { return cmp.Compare(surveyRank(a), surveyRank(b)) })
	v := &Survey{Source: shown.Family, Validated: shown.Validated, Lifts: shown.Lifts, Ramps: shown.Ramps, Guidance: shown.Guidance, StepFree: shown.StepFree}
	if shown.boarding() > 0 {
		v.Boarding = &SurveyBoarding{Level: shown.Level + shown.RampBoarding, Limited: shown.Limited, None: shown.NoBoard}
	}
	return v, credited
}
