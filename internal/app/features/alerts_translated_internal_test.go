package features

import (
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/answers"
	"github.com/mavrovde/viafrei-api/internal/domain/translation"
	"github.com/mavrovde/viafrei-api/internal/testkit/answerseed"
)

// TestAnAlertIsTranslatedWhenEveryCarrierPermits (#551): a headline is
// translated only when the database permits it of every family that carries
// the message, waits for the road messages, and stays German else.
func TestAnAlertIsTranslatedWhenEveryCarrierPermits(t *testing.T) {
	before := answers.Use(answerseed.Set(answers.Registered{Source: "one", MayTranslate: true}, answers.Registered{Source: "two", MayTranslate: true}, answers.Registered{Source: "silent"}))
	t.Cleanup(func() { answers.Use(before) })
	for _, c := range []struct {
		carriers []string
		want     bool
	}{{[]string{"one"}, true}, {[]string{"one", "two"}, true}, {[]string{"one", "silent"}, false}, {[]string{"silent"}, false}, {nil, false}} {
		f := &fillFake{}
		var r *translation.Result
		translating(&cacheFake{}, f).translateTexts(english(), nil, []freeText{alertText(text("Fahrt entfällt von Zoo bis Hafen"), c.carriers, "Zoo", nil, &r)})
		if (r != nil) != c.want || (len(f.jobs) == 1) != c.want {
			t.Errorf("%v: %+v, %d jobs", c.carriers, r, len(f.jobs))
		}
		if c.want && (f.jobs[0].Rank != translation.RankBeside || f.jobs[0].Text != "Fahrt entfällt von [1] bis [2]") {
			t.Errorf("%v: %+v", c.carriers, f.jobs[0])
		}
	}
}
