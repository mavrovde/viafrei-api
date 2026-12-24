package answers_test

import (
	"slices"
	"strconv"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/answers"
	"github.com/mavrovde/viafrei-api/internal/testkit/answerseed"
)

// TestASetThatIsNotWholeSaysWhatItLacks: the sources' values are whole, or
// lost: with none, with one source's alone, with too few, or without the
// ones an answer rests on.
func TestASetThatIsNotWholeSaysWhatItLacks(t *testing.T) {
	whole := answerseed.Registered()
	lacking := func(minPercent int, keep func(answers.Registered) bool) []string {
		read := slices.Clone(whole)
		for i := range read {
			if !keep(read[i]) {
				read[i].Answers = nil
			}
		}
		s, _ := answers.NewSet(read)
		return s.Lacking(minPercent)
	}
	all := func(answers.Registered) bool { return true }
	if got := lacking(50, all); len(got) != 0 {
		t.Errorf("the whole set lacks %v", got)
	}
	first := whole[0].Source
	if got := lacking(100, func(r answers.Registered) bool { return r.Source != first }); !slices.Equal(got, []string{"answers"}) {
		t.Errorf("not every source states any: %v", got)
	}
	everything := []string{"answers", "role warnings", "role sweep", "motorway_operator", "plan plans_only", "planned_for", "police"}
	// A source with facts of its own may state no answers: it counts in no
	// share of those that lost theirs.
	news := slices.Clone(whole)
	for range len(whole) * 3 {
		news = append(news, answers.Registered{Source: "new" + strconv.Itoa(len(news))})
	}
	if s, _ := answers.NewSet(news); len(s.Lacking(50)) != 0 {
		t.Errorf("many new sources without answers: %v", s.Lacking(50))
	}
	if got := lacking(50, func(answers.Registered) bool { return false }); !slices.Equal(got, everything) {
		t.Errorf("none states any: %v", got)
	}
	if got := lacking(50, func(r answers.Registered) bool { return r.Source == "bochum-baustellen" }); !slices.Contains(got, "answers") || len(got) != len(everything)-1 {
		t.Errorf("one source alone: %v", got)
	}
	set := answerseed.Set()
	if got := lacking(50, func(r answers.Registered) bool { return set.Of(r.Source).Role != answers.RoleWarnings }); !slices.Equal(got, []string{"role warnings"}) {
		t.Errorf("without the warnings' source: %v", got)
	}
}

// TestLostAnswersKeepTheLastOnesOnTheRestrictingSide: a source that states
// nothing any more is answered as before and not translated; one never
// known has every fact that can restrict on that side; one that still states
// its own is answered by it.
func TestLostAnswersKeepTheLastOnesOnTheRestrictingSide(t *testing.T) {
	before, _ := answers.NewSet([]answers.Registered{{Source: "a", Answers: []byte(`{"rank": 5}`), MayTranslate: true}, {Source: "silent"}})
	read := []answers.Registered{{Source: "a", MayTranslate: true}, {Source: "silent", MayTranslate: true}, {Source: "new", MayTranslate: true},
		{Source: "own", Answers: []byte(`{"rank": 7}`), MayTranslate: true}}
	s, _ := answers.NewSet(answers.Restricted(read, before))
	if f := s.Of("a"); f.Rank != 5 || f.ClosureInText || s.MayTranslate("a") {
		t.Errorf("a source known before: %+v, translated %t", f, s.MayTranslate("a"))
	}
	for _, name := range []string{"silent", "new"} {
		if f := s.Of(name); !f.ClosureInText || !f.Permit || !f.NeverTranslate || f.Plan != answers.PlanNone || s.MayTranslate(name) {
			t.Errorf("%s: %+v", name, f)
		}
	}
	if f := s.Of("own"); f.Rank != 7 || f.ClosureInText || !s.MayTranslate("own") {
		t.Errorf("a source that states its own: %+v", f)
	}
	if read[0].Answers != nil {
		t.Error("the read itself was changed")
	}
	// Lost once more: what was kept stays kept.
	again, _ := answers.NewSet(answers.Restricted(read, s))
	first, _ := answers.NewSet(answers.Restricted(read, nil))
	if again.Of("a").Rank != 5 || first.Of("a").Rank != answers.DefaultRank || !first.Of("a").ClosureInText {
		t.Errorf("again %+v, at a start %+v", again.Of("a"), first.Of("a"))
	}
}

// TestAnUnplacedSourceIsNamed: at a start without the values, a source whose
// tables tell the kind of its rows is read by them; one without such a row may
// belong to the answer and is named, until its values are read. A set that
// knows its values, from the register or from before, names none.
func TestAnUnplacedSourceIsNamed(t *testing.T) {
	sweep := []byte(`{"role": "sweep", "reads": ["road_status"]}`)
	read := []answers.Registered{{Source: "own-tables"}, {Source: "events", Rows: []string{answers.RowsRoadEvents}}, {Source: "states", Answers: []byte(`{"rank": 7}`)}}
	for name, c := range map[string]struct {
		set  []answers.Registered
		want []string
	}{
		"lost at a start": {answers.Restricted(read, nil), []string{"own-tables"}},
		"not lost":        {read, []string{}},
	} {
		s, _ := answers.NewSet(c.set)
		if got := s.Unplaced(answers.ReadRoadStatus); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
	before, _ := answers.NewSet([]answers.Registered{{Source: "own-tables", Answers: sweep}})
	s, _ := answers.NewSet(answers.Restricted(read, before))
	if got := s.Unplaced(answers.ReadRoadStatus); len(got) != 0 || !slices.Contains(s.Reading(answers.ReadRoadStatus), "own-tables") {
		t.Errorf("lost while running: %v unplaced, read %v", got, s.Reading(answers.ReadRoadStatus))
	}
}

// TestNamesAreOfTheSourcesThatMayBeNamed: a source is answered by another's
// name only while it may be; the name outlives the values, whether it may be
// used is the last read's.
func TestNamesAreOfTheSourcesThatMayBeNamed(t *testing.T) {
	named := []byte(`{"public_name": "known"}`)
	read := []answers.Registered{{Source: "open", Answers: named, MayBeNamed: true}, {Source: "held", Answers: named},
		{Source: "own", Answers: []byte(`{"public_name": "own"}`), MayBeNamed: true}, {Source: "silent", MayBeNamed: true}}
	s, _ := answers.NewSet(read)
	if got := s.Names(); got != `{"open":"known"}` {
		t.Errorf("names %s", got)
	}
	for i := range read {
		read[i].Answers = nil
	}
	lost, _ := answers.NewSet(answers.Restricted(read, s))
	if got := lost.Names(); got != `{"open":"known"}` {
		t.Errorf("lost: names %s", got)
	}
	read[0].MayBeNamed = false
	if closed, _ := answers.NewSet(answers.Restricted(read, s)); closed.Names() != "{}" {
		t.Errorf("no longer open: names %s", closed.Names())
	}
}
