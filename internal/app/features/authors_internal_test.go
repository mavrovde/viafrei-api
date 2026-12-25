package features

import (
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/answers"
	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/domain/now"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/translation"
	"github.com/mavrovde/viafrei-api/internal/testkit/answerseed"
)

// relays registers a relay that may be translated and names two authors by
// their messages' ids: one that permits a translation, one that does not.
func relays(t *testing.T) {
	t.Helper()
	facts := `{"relayed": [{"id_pattern": "^yes", "credit": "permits"}, {"id_pattern": "^no", "credit": "forbids"}, {"id_pattern": "^own", "land": "11"}], "strategy": true, "strategies": true}`
	before := answers.Use(answerseed.Set(answers.Registered{Source: "relay", MayTranslate: true, Answers: []byte(facts)},
		answers.Registered{Source: "permits", MayTranslate: true}, answers.Registered{Source: "forbids"}))
	t.Cleanup(func() { answers.Use(before) })
}

// TestATextIsTranslatedWhenItsAuthorPermits (#551 C): whatever answer shows a
// relay's text, one whose real author the relay names, and who permits no
// translation, stays German, though the relay itself permits it; so does one
// whose author the relay's facts do not know.
func TestATextIsTranslatedWhenItsAuthorPermits(t *testing.T) {
	relays(t)
	s := translating(&cacheFake{}, &fillFake{})
	for id, want := range map[string]bool{"yes-1": true, "no-1": false, "own": true, "other": false} {
		by := roads.RelayedFrom("relay", id)
		words := "Hang abgerutscht"
		got := map[string]*translation.Result{}

		m := &roads.Messages{Detours: []roads.Detour{{Family: "relay", Origins: by, Title: words}}}
		s.translateAlong(english(), m, nil)
		got["a detour"] = m.Detours[0].TitleTranslation

		items := []roads.Situation{{ID: "message:relay:" + id, OriginKey: id, Family: "relay", Description: &words}}
		s.translateSituations(english(), items, "")
		got["a situation"] = items[0].Translation

		status := &roads.RoadStatusAnswer{Items: []roads.RoadStatusItem{{Family: "relay", Origins: by, Title: &words}}}
		plans := &roads.MotorwayPlans{Plans: []roads.Plan{{Family: "relay", Origins: by, Title: &words}}, Strategies: []roads.Strategy{{Family: "relay", Origins: by, Words: &words}}}
		bridges := &roads.Bridges{Items: []roads.Bridge{{Family: "relay", Origins: by, Text: words}}}
		for _, texts := range [][]freeText{roadStatusTexts(english(), status), planTexts(english(), plans), bridgeTexts(bridges)} {
			s.translateTexts(english(), nil, texts)
		}
		got["a road status"], got["a plan"], got["a strategy"], got["a bridge"] = status.Items[0].TitleTranslation, plans.Plans[0].TitleTranslation, plans.Strategies[0].WordsTranslation, bridges.Items[0].Translation
		tiles := []NowTile{{Reports: &now.ReportsFigures{Items: []now.Report{{Family: "relay", SourceKey: id, What: &words, Place: now.Place{Kind: now.PlaceNote, Text: &words}, WhereRaw: text("zwischen Musterstadt und Neudorf"), Also: []string{"permits"}}, {Family: "relay", SourceKey: id, What: &words, Also: []string{"forbids"}}}}},
			{Jams: &now.JamsFigures{Longest: []now.JamShown{{Line: now.JamLine{Family: "relay", ID: "relay:" + id, Text: &words}}, {Line: now.JamLine{Family: "relay", ID: "relay:" + id, Text: &words, Also: []string{"forbids"}}}}}}}
		s.translateTexts(english(), nil, nowTexts(tiles))
		report, jams := tiles[0].Reports.Items[0], tiles[1].Jams.Longest
		got["a report"], got["a report's line"], got["a report's place"], got["a jam"] = report.WhatTranslation, report.Place.TextTranslation, report.WhereTranslation, jams[0].Line.TextTranslation
		if jams[1].Line.TextTranslation != nil {
			t.Errorf("a jam another source carries, which forbids it: %+v", jams[1].Line.TextTranslation)
		}
		if r := tiles[0].Reports.Items[1].WhatTranslation; r != nil {
			t.Errorf("a report another source carries, which forbids it: %+v", r)
		}
		for what, r := range got {
			if (r != nil) != want {
				t.Errorf("%s of %s: %+v", what, id, r)
			}
		}
	}
}

// TestADetourKeepsTheAuthorItsRelayNames: a relay's detour and bridge along a
// motorway carry the author the relay names by the id, as its messages do.
func TestADetourKeepsTheAuthorItsRelayNames(t *testing.T) {
	facts := `{"relayed": [{"id_pattern": "^no", "credit": "forbids"}], "police": "relay"}`
	before := answers.Use(answerseed.Set(answers.Registered{Source: "relay", MayTranslate: true, Answers: []byte(facts)}, answers.Registered{Source: "forbids"}))
	t.Cleanup(func() { answers.Use(before) })
	road, kind, no := "A3", "reroutingManagement", false
	m, _ := roads.MessagesAlong(roads.MessagesRead{Rows: []roads.MessageRow{{ReportRow: now.ReportRow{Origin: "road_event", Source: "relay", SourceID: "s", SourceKey: "no-1", EventType: &kind, Road: &road}, DetourVehicles: &no}}}, "A3", time.Date(2026, 3, 29, 1, 0, 0, 0, time.UTC))
	if len(m.Detours) != 1 || len(m.Detours[0].Origins) != 1 || m.Detours[0].Origins[0] != "forbids" {
		t.Errorf("%+v", m.Detours)
	}
	// one whose author the relay's facts do not know has one that permits
	// nothing, and is credited to the relay alone
	what, closed := "Hang abgerutscht", "roadClosed"
	m, _ = roads.MessagesAlong(roads.MessagesRead{Rows: []roads.MessageRow{{ReportRow: now.ReportRow{Origin: "road_event", Source: "relay", SourceID: "s", SourceKey: "x-1", EventType: &closed, Road: &road, Title: &what}}}}, "A3", time.Date(2026, 3, 29, 1, 0, 0, 0, time.UTC))
	if len(m.Items) != 1 || !slices.Equal(m.Items[0].Origins, []string{roads.UnknownAuthor}) || m.Items[0].Author != "relay" || !slices.Equal(m.Items[0].Credits, []string{"relay"}) || !slices.Equal(m.Credits, []string{"relay"}) {
		t.Errorf("%+v", m)
	}
}

// TestEveryCarrierIsCreditedForATranslatedText: a text two sources carry is
// shown translated under the changed credit of each whose licence asks it,
// whichever is first; when one holds none, it stays German and no credit
// changes.
func TestEveryCarrierIsCreditedForATranslatedText(t *testing.T) {
	asks := []byte(`{"states_change": true}`)
	before := answers.Use(answerseed.Set(answers.Registered{Source: "free", MayTranslate: true}, answers.Registered{Source: "asks", MayTranslate: true, Answers: asks}, answers.Registered{Source: "asks_too", MayTranslate: true, Answers: asks}))
	t.Cleanup(func() { answers.Use(before) })
	fams := func(without string) []provenance.Family {
		var out []provenance.Family
		for _, f := range []string{"free", "asks", "asks_too"} {
			p := provenance.Family{Source: access.Source{Family: f, AttributionText: f}}
			if f != without {
				p.Notes = []provenance.Note{{Kind: provenance.TranslatedCredit, Text: f + ", translated"}}
			}
			out = append(out, p)
		}
		return out
	}
	held := translating(&cacheFake{rows: map[string]string{translation.Key("Hang abgerutscht"): "slope slipped"}}, &fillFake{})
	for _, c := range []struct {
		carriers []string
		without  string
		want     [3]string
		shown    bool
	}{
		{[]string{"free", "asks"}, "", [3]string{"free", "asks, translated", "asks_too"}, true},
		{[]string{"asks", "free", "asks_too"}, "", [3]string{"free", "asks, translated", "asks_too, translated"}, true},
		{[]string{"asks", "asks_too"}, "asks_too", [3]string{"free", "asks", "asks_too"}, false},
	} {
		credits := fams(c.without)
		var r *translation.Result
		held.translateTexts(english(), credits, []freeText{alertText(text("Hang abgerutscht"), c.carriers, "", nil, &r)})
		if (r != nil) != c.shown || [3]string{credits[0].Source.AttributionText, credits[1].Source.AttributionText, credits[2].Source.AttributionText} != c.want {
			t.Errorf("%v without %q: %+v, credited %q %q %q", c.carriers, c.without, r, credits[0].Source.AttributionText, credits[1].Source.AttributionText, credits[2].Source.AttributionText)
		}
	}
}

// TestATitleIsCreditedAsItsDescription: a roadwork whose title alone is
// translated credits its source so; one that holds no such credit has none.
func TestATitleIsCreditedAsItsDescription(t *testing.T) {
	before := answers.Use(answerseed.Set(answers.Registered{Source: "asks", MayTranslate: true, Answers: []byte(`{"states_change": true}`)}))
	t.Cleanup(func() { answers.Use(before) })
	for _, notes := range [][]provenance.Note{{{Kind: provenance.TranslatedCredit, Text: "translated"}}, nil} {
		fams := []provenance.Family{{Source: access.Source{Family: "asks", AttributionText: "own"}, Notes: notes}}
		items := []roads.Situation{{ID: "roadworks:asks:1", Family: "asks", TitleTranslation: &translation.Result{State: translation.Done}}}
		creditTranslated(fams, items)
		if held := notes != nil; (items[0].TitleTranslation != nil) != held || (fams[0].Source.AttributionText == "translated") != held {
			t.Errorf("a credit held %t: %+v, %q", held, items[0].TitleTranslation, fams[0].Source.AttributionText)
		}
	}
}

// TestDaysAndHoursAskNoMachine: a source that permits it has its days and
// hours in the page's language at once, nothing in the queue; one that does
// not, none.
func TestDaysAndHoursAskNoMachine(t *testing.T) {
	relays(t)
	f := &fillFake{}
	s := translating(&cacheFake{}, f)
	for family, want := range map[string]bool{"permits": true, "forbids": false} {
		var r *translation.Result
		s.translateTexts(english(), nil, []freeText{origin{family: family}.hours(text("Mo - Fr 8 - 18 Uhr"), &r)})
		if (r != nil) != want || want && (r.State != translation.Done || r.Machine || r.Text != "Mon - Fri 8:00 - 18:00") || len(f.jobs) != 0 {
			t.Errorf("%s: %+v, queued %+v", family, r, f.jobs)
		}
	}
}

// TestEverySiteLanguageHasTheDays: each its own words, none twice.
func TestEverySiteLanguageHasTheDays(t *testing.T) {
	for _, lang := range SiteLanguages {
		if lang == "de" {
			continue
		}
		seen := map[string]string{}
		for _, day := range []string{"Mo", "Di", "Mi", "Do", "Fr", "Sa", "So", "werktags", "durchgehend", "und", "bis 8 Uhr"} {
			p, ok := translation.HoursPlanOf(day, lang)
			if got, _, _ := p.Assemble(nil); !ok || got == "" || seen[got] != "" {
				t.Errorf("%s: %s is %q, as %q", lang, day, got, seen[got])
			} else {
				seen[got] = day
			}
		}
		// a range of days is a dash in every language, no word of a journey
		days, _ := translation.HoursPlanOf("Mo bis Fr", lang)
		mon, _ := translation.HoursPlanOf("Mo", lang)
		fri, _ := translation.HoursPlanOf("Fr", lang)
		if got := days.Sentences[0].Template; got != mon.Sentences[0].Template+" – "+fri.Sentences[0].Template {
			t.Errorf("%s: Monday to Friday is %q", lang, got)
		}
	}
}

// TestTheRoadContextsWordsAreTranslated: what a source says of an entry; not a
// place's name, whichever way it is given, and a town before the words stays.
func TestTheRoadContextsWordsAreTranslated(t *testing.T) {
	relays(t)
	for _, c := range []struct{ kind, detail, family, want string }{
		{"pedestrian_zone_access", "Taxi frei", "permits", "Taxi frei"},
		{"pedestrian_zone_access", "Taxi frei", "forbids", ""},
		{"coach_parking", "Rastatt", "permits", ""},
		{"coach_parking", "Parkscheibe 1 Std.", "permits", "Parkscheibe [1] Std."},
		{"coach_parking", "Landau; Parkdauer: unbegrenzt", "permits", "[1]; Parkdauer: unbegrenzt"},
		{"border_crossing", "Grenzübergang Rosow, kommunale Fähre", "permits", ""},
		{"motorway_detour", "Stader Straße", "permits", ""},
	} {
		f := &fillFake{}
		s := translating(&cacheFake{}, f)
		var r *translation.Result
		s.translateTexts(english(), nil, []freeText{contextText(c.kind, []string{c.family}, &c.detail, nil, &r)})
		asked := ""
		if len(f.jobs) > 0 {
			asked = f.jobs[0].Text
		}
		if asked != c.want || (r != nil) != (c.want != "") {
			t.Errorf("%s %q of %s: asked %q, want %q, %+v", c.kind, c.detail, c.family, asked, c.want, r)
		}
		if got, _, err := s.CardTexts(english(), []CardText{{Text: c.detail, By: []string{c.family}, Kind: c.kind}}); err != nil || (got[0] != nil) != (c.want != "") {
			t.Errorf("among the cards' texts: %+v %v", got, err)
		}
	}
}

// TestARawCodeIsTakenOutOnlyWhenEveryAuthorPermits (#105 B3): a relay's report
// or jam whose author, or another carrier, forbids a change is left out as a
// whole, never edited.
func TestARawCodeIsTakenOutOnlyWhenEveryAuthorPermits(t *testing.T) {
	relays(t)
	s := translating(&cacheFake{}, &fillFake{})
	const code, clean = "roadClosed bei B", "Vollsperrung bei B"
	for _, c := range []struct {
		id   string
		also []string
		want string
	}{{"yes-1", nil, clean}, {"no-1", nil, ""}, {"yes-1", []string{"forbids"}, ""}} {
		jam := []now.JamShown{{Line: now.JamLine{Family: "relay", ID: "relay:" + c.id, Where: code, Text: text(code), Also: c.also}}}
		s.jamsWithoutCodes(jam)
		if got := deref(jam[0].Line.Text); got != c.want {
			t.Errorf("a jam %+v: %q", c, got)
		}
		top := []now.Event{{Source: "relay", SourceKey: c.id, Also: c.also, Kind: "closure", What: code, Subtitle: text(code)}}
		s.reportsWithoutCodes(top)
		if got := deref(top[0].Subtitle); got != c.want || top[0].Untitled != (c.want == "") {
			t.Errorf("a report %+v: %+v", c, top[0])
		}
	}
}

// TestEqualTextsOfACardAreOneText: a card's reader is told the text, not its
// author, so equal texts are translated only when each author permits it and
// none is a name, whichever comes first.
func TestEqualTextsOfACardAreOneText(t *testing.T) {
	relays(t)
	s := translating(&cacheFake{}, &fillFake{})
	ask := func(family, kind string) CardText {
		return CardText{Text: "Stader Straße gesperrt", By: []string{family}, Kind: kind}
	}
	for _, c := range []struct {
		asks []CardText
		want bool
	}{
		{[]CardText{ask("permits", ""), ask("permits", "pedestrian_zone_access")}, true},
		{[]CardText{ask("permits", ""), ask("forbids", "")}, false},
		{[]CardText{ask("forbids", ""), ask("permits", "")}, false},
		{[]CardText{ask("permits", "pedestrian_zone_access"), ask("permits", "motorway_detour")}, false},
		{[]CardText{ask("permits", "motorway_detour"), ask("permits", "pedestrian_zone_access")}, false},
	} {
		got, _, err := s.CardTexts(english(), c.asks)
		if err != nil || (got[0] != nil) != c.want || (got[1] != nil) != c.want {
			t.Errorf("%+v: %+v %v", c.asks, got, err)
		}
	}
}

// TestATwinPermitsAndMarksNothing: a situation another source tells in words of
// its own (AlsoFrom) shows the first source's words alone, so that one's
// licence decides. The twin is credited as it stands: neither its refusal
// keeps the text German nor does its credit say that a text was changed.
func TestATwinPermitsAndMarksNothing(t *testing.T) {
	const plan, twin = "roadworks_bast", "ald_14d"
	asks := []byte(`{"states_change": true}`)
	before := answers.Use(answerseed.Set(answers.Registered{Source: plan, MayTranslate: true, Answers: asks}, answers.Registered{Source: twin, Answers: asks}))
	t.Cleanup(func() { answers.Use(before) })
	const words = "Hang abgerutscht"
	s := translating(&cacheFake{rows: map[string]string{translation.Key(words): "slope slipped"}}, &fillFake{})
	for _, c := range []struct {
		family, also string
		translated   bool
	}{{plan, twin, true}, {twin, plan, false}} {
		var fams []provenance.Family
		for _, f := range []string{plan, twin} {
			fams = append(fams, provenance.Family{Source: access.Source{Family: f, AttributionText: f}, Notes: []provenance.Note{{Kind: provenance.TranslatedCredit, Text: f + ", translated"}}})
		}
		items := []roads.Situation{{ID: "roadworks:" + c.family + ":1", Family: c.family, AlsoFrom: []string{c.also}, Headline: words, Description: text(words)}}
		s.translateSituations(english(), items, "")
		creditChanges(fams, items)
		v, credited := items[0], map[string]string{}
		for _, f := range fams {
			credited[f.Source.Family] = f.Source.AttributionText
		}
		want := map[string]string{plan: plan, twin: twin}
		if c.translated {
			want[plan] = plan + ", translated"
		}
		for what, r := range map[string]*translation.Result{"title": v.TitleTranslation, "description": v.Translation} {
			if (r != nil) != c.translated || r != nil && (r.Text != "slope slipped" || !r.Machine) {
				t.Errorf("%s beside %s, its %s: %+v", c.family, c.also, what, r)
			}
		}
		if !maps.Equal(credited, want) || v.Headline != words || *v.Description != words || !slices.Equal(v.AlsoFrom, []string{c.also}) {
			t.Errorf("%s beside %s: %+v credited %v", c.family, c.also, v, credited)
		}
	}
}

// TestATextShownTranslatedNeedsItsCredit: a text already translated goes back
// to German where the answer holds no credit that says it was changed; and
// hours that are none in the table's words are not translated.
func TestATextShownTranslatedNeedsItsCredit(t *testing.T) {
	before := answers.Use(answerseed.Set(answers.Registered{Source: "asks", MayTranslate: true, Answers: []byte(`{"states_change": true}`)}))
	t.Cleanup(func() { answers.Use(before) })
	o := origin{family: "asks"}
	r := &translation.Result{State: translation.Done}
	creditTexts(nil, []freeText{o.message(text("Hang abgerutscht"), &r)})
	if r != nil {
		t.Errorf("shown without its credit: %+v", r)
	}
	f := &fillFake{}
	translating(&cacheFake{}, f).translateTexts(english(), nil, []freeText{o.hours(text("nach Bedarf"), &r)})
	if r != nil || len(f.jobs) != 0 {
		t.Errorf("no hours: %+v %+v", r, f.jobs)
	}
}

// TestAWorksHoursAndReasonAreTranslated: by the one mechanism, for a source
// that permits it and holds the credit its licence asks; for any other the
// German stands alone.
func TestAWorksHoursAndReasonAreTranslated(t *testing.T) {
	before := answers.Use(answerseed.Set(answers.Registered{Source: "asks", MayTranslate: true, Answers: []byte(`{"states_change": true}`)}))
	t.Cleanup(func() { answers.Use(before) })
	const why = "Hang abgerutscht"
	s := translating(&cacheFake{rows: map[string]string{translation.Key(why): "slope slipped"}}, &fillFake{})
	for _, c := range []struct {
		family string
		notes  []provenance.Note
		want   bool
	}{{"asks", []provenance.Note{{Kind: provenance.TranslatedCredit, Text: "translated"}}, true}, {"asks", nil, false}, {"forbids", nil, false}} {
		fams := []provenance.Family{{Source: access.Source{Family: c.family, AttributionText: "own"}, Notes: c.notes}}
		items := []roads.Situation{{ID: "roadworks:x:1", Family: c.family, WorkFacts: &roads.WorkFacts{Hours: text("Mo - Fr 8 - 18 Uhr"), Explanation: text(why)}}}
		s.translateSituations(english(), items, "")
		creditChanges(fams, items)
		f := items[0].WorkFacts
		if got := f.HoursTranslation; (got != nil) != c.want || got != nil && got.Text != "Mon - Fri 8:00 - 18:00" {
			t.Errorf("%s: hours %+v", c.family, got)
		}
		if got := f.ExplanationTranslation; (got != nil) != c.want || got != nil && got.Text != "slope slipped" {
			t.Errorf("%s: reason %+v", c.family, got)
		}
		if (fams[0].Source.AttributionText == "translated") != c.want {
			t.Errorf("%s credited %q", c.family, fams[0].Source.AttributionText)
		}
	}
}

// TestAFeesSentenceIsTranslatedWhereItsOperatorWritesNone: the operator's own
// English stands, its German is translated where the source permits it.
func TestAFeesSentenceIsTranslatedWhereItsOperatorWritesNone(t *testing.T) {
	relays(t)
	const words = "Hang abgerutscht"
	s := translating(&cacheFake{rows: map[string]string{translation.Key(words): "slope slipped"}}, &fillFake{})
	german, english2 := energy.FeeText{Lang: "de", Text: words}, energy.FeeText{Lang: "en", Text: "own words"}
	for _, c := range []struct {
		family string
		texts  []energy.FeeText
		want   bool
	}{{"permits", []energy.FeeText{german}, true}, {"permits", []energy.FeeText{german, english2}, false}, {"forbids", []energy.FeeText{german}, false}, {"permits", nil, false}} {
		p := &energy.Prices{Fees: []energy.TimeFee{{Texts: c.texts}}}
		s.translateTexts(english(), nil, feeTexts(english(), feeTexts(english(), nil, c.family, nil), c.family, p))
		if r := p.Fees[0].Translation; (r != nil) != c.want || r != nil && r.Text != "slope slipped" {
			t.Errorf("%s %v: %+v", c.family, c.texts, r)
		}
	}
}
