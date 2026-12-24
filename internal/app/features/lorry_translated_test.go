package features

import (
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/translation"
)

// TestALorryRulesTextsAreTranslated (#551 A, B, C): a sign in words and the
// publisher's text go to the machine, its days do not, a sign's number and a
// text of names and figures are none, and one carrier that forbids it keeps
// them all German.
func TestALorryRulesTextsAreTranslated(t *testing.T) {
	relays(t)
	const sign = `zz:„Dienstleister frei“`
	ask := func(family string, by []string, published string) (roads.LorryTexts, []translation.Job) {
		f := &fillFake{}
		var out roads.LorryTexts
		translating(&cacheFake{}, f).translateTexts(english(), nil, lorryTexts(family, by, text("Hafenweg"), &published, text("Mo-Fr"), []string{"zz:1026-32", sign}, nil, &out))
		return out, f.jobs
	}
	got, jobs := ask("permits", nil, "Hafenweg, Anlieger frei")
	if got.PublishedTextTranslation == nil || got.DaysTranslation == nil || got.DaysTranslation.Text != "Mon-Fri" || len(got.Signs) != 1 || got.Signs[0].As != sign || got.Signs[0].Translation == nil ||
		len(jobs) != 2 || jobs[0].Text != "[1], Anlieger frei" || jobs[1].Text != "Dienstleister frei" {
		t.Errorf("%+v, queued %+v", got, jobs)
	}
	if got, jobs = ask("permits", nil, "Unter den Eichen: 3,8 m"); got.PublishedTextTranslation != nil || len(jobs) != 1 {
		t.Errorf("names and figures alone: %+v, queued %+v", got, jobs)
	}
	if got, jobs = ask("permits", []string{"permits", "forbids"}, "Anlieger frei"); got.PublishedTextTranslation != nil || got.DaysTranslation != nil || got.Signs[0].Translation != nil || len(jobs) != 0 {
		t.Errorf("a carrier that forbids it: %+v, queued %+v", got, jobs)
	}
}
