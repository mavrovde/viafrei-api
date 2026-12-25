package features

import (
	"slices"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/translation"
)

// A stored translation longer than its German text allows is not shown: the
// message stays German, asks nothing, and does not touch the row; the others
// of the answer are shown. Without the limit it is shown as before.
func TestAStoredTranslationFarLongerThanItsTextIsNotShown(t *testing.T) {
	const invented = "Rental and leasing services of other machinery and equipment for the works"
	wrong, right := translation.Key("Dacharbeiten."), translation.Key("Baumfällung")
	for _, k := range []struct {
		limit   translation.Length
		state   translation.State
		touched int
	}{
		{translation.Length{Factor: 2, Extra: 25}, translation.None, 1},
		{translation.Length{Factor: 2, Extra: 60}, translation.Done, 2},
		{translation.Length{}, translation.Done, 2},
	} {
		c := &cacheFake{rows: map[string]string{wrong: invented, right: "Tree felling"}}
		f := &fillFake{}
		s := translating(c, f)
		s.set.Length = k.limit
		out := s.translate(english(), []translation.Message{
			{Text: "Dacharbeiten.", Family: "traffic_kassel", Plain: true},
			{Text: "Baumfällung", Family: "traffic_kassel", Plain: true},
			{Text: "Dacharbeiten. Leitungsbruch.", Family: "traffic_kassel", Plain: true},
		})
		if out[0] == nil || out[0].State != k.state || out[1] == nil || out[1].State != translation.Done || out[1].Text != "Tree felling" {
			t.Fatalf("%+v: %+v %+v", k.limit, out[0], out[1])
		}
		if k.state == translation.None && (out[0].Text != "" || len(f.jobs) != 0 || out[2].State != translation.None) {
			t.Errorf("%+v: %+v, jobs %v", k.limit, out[2], f.jobs)
		}
		if len(f.touched) != k.touched || slices.Contains(f.touched, wrong) != (k.touched == 2) {
			t.Errorf("%+v: touched %v", k.limit, f.touched)
		}
	}
}

// The pass before the readers asks nothing for a message with such a stored
// translation, and does not take it for translated.
func TestTheEarlyPassLeavesATranslationTooLongAlone(t *testing.T) {
	c := &cacheFake{rows: map[string]string{translation.Key("Dacharbeiten."): "Rental and leasing services of other machinery and equipment for the works"}}
	s := translating(c, &fillFake{})
	msgs := []translation.Message{{Text: "Dacharbeiten.", Family: "traffic_kassel", Plain: true}}
	for limit, settles := range map[translation.Length]bool{{Factor: 2, Extra: 25}: false, {}: true} {
		s.set.Length = limit
		settled := map[string]bool{}
		jobs, err := s.earlyJobs(english(), "en", []roads.Situation{{ID: "a"}}, msgs, settled)
		if err != nil || len(jobs) != 0 || (len(settled) == 1) != settles {
			t.Errorf("%+v: jobs %v, settled %v, %v", limit, jobs, settled, err)
		}
	}
}
