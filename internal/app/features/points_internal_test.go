package features

import (
	"slices"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/answers"
	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/now"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
	"github.com/mavrovde/viafrei-api/internal/domain/translation"
	"github.com/mavrovde/viafrei-api/internal/domain/weather"
	"github.com/mavrovde/viafrei-api/internal/testkit/answerseed"
)

// TestATextIsQueuedWithItsPoint (#551 B): whatever answer shows a text, the
// fill is told the text's own point, near which it looks up the names in it.
func TestATextIsQueuedWithItsPoint(t *testing.T) {
	relays(t)
	const words = "Hang abgerutscht"
	lat, lon := 53.55, 9.96
	at := geo.Point{Lat: lat, Lon: lon}
	var r *translation.Result
	lift := []transit.Facility{{Family: "permits", Position: text(words)}}
	for name, texts := range map[string][]freeText{
		"an alert":      {alertText(text(words), []string{"permits"}, "Dom", &at, &r)},
		"a lift":        liftTexts(lift, &at),
		"road context":  {contextText("pedestrian_zone_access", []string{"permits"}, text(words), &at, &r)},
		"a lorry sign":  lorryTexts("permits", nil, nil, text(words), nil, nil, &at, &roads.LorryTexts{}),
		"a road status": roadStatusTexts(english(), &roads.RoadStatusAnswer{Items: []roads.RoadStatusItem{{Family: "permits", Title: text(words), Lat: &lat, Lon: &lon}}}),
		"a plan":        planTexts(english(), &roads.MotorwayPlans{Plans: []roads.Plan{{Family: "permits", Title: text(words), At: &roads.LatLon{Lat: lat, Lon: lon}}}}),
		"a bridge":      bridgeTexts(&roads.Bridges{Items: []roads.Bridge{{Family: "permits", Text: words, At: &at}}}),
		"a report":      nowTexts([]NowTile{{Reports: &now.ReportsFigures{Items: []now.Report{{Family: "permits", What: text(words), Lat: &lat, Lon: &lon}}}}}),
		"a jam":         nowTexts([]NowTile{{Jams: &now.JamsFigures{Longest: []now.JamShown{{Line: now.JamLine{Family: "permits", Text: text(words), Lat: lat, Lon: lon}}}}}}),
	} {
		f := &fillFake{}
		translating(&cacheFake{}, f).translateTexts(english(), nil, texts)
		if len(f.jobs) != 1 || f.jobs[0].At == nil || *f.jobs[0].At != translation.Point(at) {
			t.Errorf("%s: %+v", name, f.jobs)
		}
	}
	f := &fillFake{}
	s := translating(&cacheFake{}, f)
	s.translateAlong(english(), &roads.Messages{Items: []roads.AlongMessage{{Family: "permits", Detail: text(words), At: &at}}, Detours: []roads.Detour{{Family: "permits", Title: words + " hier", At: &at}}}, nil)
	s.translateSituations(english(), []roads.Situation{{ID: "message:permits:1", Family: "permits", Description: text(words + " da"), Location: &at}}, "")
	if _, _, err := s.CardTexts(english(), []CardText{{Text: words + " dort", By: []string{"permits"}, At: &at}, {Text: words + " oben", By: []string{"permits"}, Lift: true, At: &at}}); err != nil {
		t.Fatal(err)
	}
	if len(f.jobs) != 5 || slices.ContainsFunc(f.jobs, func(j translation.Job) bool { return j.At == nil || *j.At != translation.Point(at) }) {
		t.Errorf("%+v", f.jobs)
	}
	if pointAt(&lat, nil) != nil || pointAt(nil, &lon) != nil {
		t.Error("half a point is none")
	}
}

// TestEveryTextOfAnAnswerIsTranslated (#551 A): a jam of a motorway's day, a
// weather warning, the events of a Kreis, the roads of a detour and what is the
// matter with a lift, each by the one mechanism; none of a source that forbids
// it, and none in place of its issuer's own English.
func TestEveryTextOfAnAnswerIsTranslated(t *testing.T) {
	relays(t)
	const words = "Hang abgerutscht"
	cache := &cacheFake{rows: map[string]string{translation.Key(words): "slope slipped"}}
	done := func(name string, r *translation.Result, want bool) {
		t.Helper()
		if (r != nil) != want || r != nil && (r.State != translation.Done || r.Text != "slope slipped") {
			t.Errorf("%s: %+v, want one %v", name, r, want)
		}
	}
	for _, c := range []struct {
		family    string
		off, want bool
	}{{"permits", false, true}, {"forbids", false, false}, {"permits", true, false}} {
		family, want := c.family, c.want
		f := &fillFake{}
		s := translating(cache, f)
		s.set.FurtherTextsOff = c.off
		for _, own := range []*weather.Text{nil, {}, {Headline: text("Frost"), Description: text("Frost"), Instruction: text("Mind it")}} {
			w := weather.Warning{Family: family, TextLanguage: "de-DE", Headline: words, Event: text(words), Description: text(words), Instruction: text(words), English: own}
			s.translateTexts(english(), nil, warningTexts(english(), &w))
			missing := own == nil || own.Headline == nil
			done("event", w.EventTranslation, want)
			done("headline", w.HeadlineTranslation, want && missing)
			done("description", w.DescriptionTranslation, want && missing)
			done("instruction", w.InstructionTranslation, want && missing)
		}
		ds := []weather.District{{Events: []string{"Frost", words}, Families: []string{family}}, {}}
		s.translateTexts(english(), nil, districtTexts(english(), ds))
		done("a Kreis", ds[0].EventTranslations[1], want)
		lift := []transit.Facility{{Family: family, StateExplanation: text(words)}}
		s.translateTexts(english(), nil, liftTexts(lift, nil))
		done("a lift", lift[0].StateExplanationTranslation, want)
		m := roads.Messages{Detours: []roads.Detour{{Family: family, Via: text("zwischen A7 und B10")}}}
		s.translateAlong(english(), &m, nil)
		if r := m.Detours[0].ViaTranslation; (r != nil) != want {
			t.Errorf("a detour's roads: %+v", r)
		}
		fee := energy.Prices{Fees: []energy.TimeFee{{Texts: []energy.FeeText{{Lang: "de", Text: words}}}}}
		s.translateTexts(english(), nil, feeTexts(english(), nil, family, &fee))
		done("a fee", fee.Fees[0].Translation, want)
		works := []roads.Situation{{ID: "message:" + family + ":1", Family: family, Description: text(words), WorkFacts: &roads.WorkFacts{Hours: text("Mo-Fr 7:00-16:00"), Explanation: text(words)},
			Sections: []roads.Situation{{Family: family, WorkFacts: &roads.WorkFacts{Explanation: text(words)}}}}}
		s.translateSituations(english(), works, "")
		done("a work's reason", works[0].WorkFacts.ExplanationTranslation, want)
		done("the reason of a work's section", works[0].Sections[0].WorkFacts.ExplanationTranslation, want)
		if r := works[0].WorkFacts.HoursTranslation; (r != nil) != want {
			t.Errorf("a work's hours: %+v", r)
		}
		// what was translated before stays, whatever the setting
		done("a message", works[0].Translation, family == "permits")
		if c.off && len(f.jobs) != 0 {
			t.Errorf("switched off, asked: %+v", f.jobs)
		}
	}
	if got := warningTexts(english(), &weather.Warning{TextLanguage: "en", Headline: "Frost"}); got != nil {
		t.Errorf("an English warning: %+v", got)
	}
	for _, w := range warningTexts(english(), &weather.Warning{Family: "permits", TextLanguage: "de-DE", Headline: words, Event: text(words), Description: text(words), Instruction: text(words)}) {
		if !w.Beside {
			t.Errorf("a warning's text goes before a road message: %+v", w)
		}
	}
	ds := []weather.District{{Events: []string{words}, Families: []string{"permits"}}}
	if got := districtTexts(t.Context(), ds); got != nil || ds[0].EventTranslations != nil {
		t.Errorf("no language asked: %+v", got)
	}
	tl := roads.Timeline{Road: "A8", Hours: []roads.TimelineHour{{Items: []roads.TimelineJam{{Headline: words, Subtitle: text("Karlsruhe")}, {Headline: "Stau", HeadlineBy: roads.HeadlineByViaFrei}}}}}
	if got := timelineTexts(&tl); len(got) != 3 || got[0].Text != words || got[0].Family != roads.MotorwayFamily || got[0].into != &tl.Hours[0].Items[0].HeadlineTranslation || got[1].into != &tl.Hours[0].Items[0].SubtitleTranslation || !got[1].Place {
		t.Errorf("a day's jams: %+v", got)
	}
	before := answers.Use(answerseed.Set(answers.Registered{Source: roads.MotorwayFamily, MayTranslate: true}))
	defer answers.Use(before)
	for _, off := range []bool{false, true} {
		f := &fillFake{}
		s := translating(cache, f)
		s.set.FurtherTextsOff = off
		day := roads.Timeline{Road: "A8", Hours: []roads.TimelineHour{{Items: []roads.TimelineJam{{Headline: words, Subtitle: text("zwischen A7 und B10")}, {Headline: "Fels gelockert"}}}}}
		s.translateTexts(english(), nil, timelineTexts(&day))
		jams := day.Hours[0].Items
		done("a jam", jams[0].HeadlineTranslation, !off)
		if (jams[0].SubtitleTranslation != nil) == off || (jams[1].HeadlineTranslation != nil) == off || (len(f.jobs) == 0) != off {
			t.Errorf("a day's jams, off %t: %+v, asked %+v", off, jams, f.jobs)
		}
	}
}

// A unit's place without its own kind is translated beside its description;
// where the two are the same words, once.
func TestAUnitsPlaceIsTranslated(t *testing.T) {
	relays(t)
	rows := map[string]string{translation.Key("Aufzug zum Steg"): "lift to the jetty", translation.Key("zum Steg"): "to the jetty"}
	s := translating(&cacheFake{rows: rows}, &fillFake{})
	lifts := []transit.Facility{{Family: "permits", Position: text("Aufzug zum Steg")}, {Family: "permits", Position: text("zum Steg")}, {Family: "permits", Position: text("Aufzug")}}
	texts := liftTexts(lifts, nil)
	s.translateTexts(english(), nil, texts)
	for i, want := range []string{"to the jetty", "to the jetty", ""} {
		got := ""
		if r := lifts[i].PlaceIn(); r != nil {
			got = r.Text
		}
		if got != want || (lifts[i].Place != nil) != (want != "") {
			t.Errorf("unit %d: %+v in English %q, want %q", i, lifts[i], got, want)
		}
	}
}
