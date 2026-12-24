package features

import (
	"context"
	"slices"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/answers"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/translation"
	"github.com/mavrovde/viafrei-api/internal/testkit/answerseed"
)

func english() context.Context { return WithMessageLanguage(context.Background(), "en") }

// A source nobody has heard of is translated once the database states that it
// may be, with no change here; one that states nothing, or whose facts forbid
// it, is not (#551 C).
func TestASourceIsTranslatedByWhatTheDatabaseStates(t *testing.T) {
	t.Cleanup(func(before *answers.Set) func() { return func() { answers.Use(before) } }(answers.Use(answerseed.Set(
		answers.Registered{Source: "new_permits", MayTranslate: true},
		answers.Registered{Source: "new_silent"},
		answers.Registered{Source: "new_forbids", MayTranslate: true, Answers: []byte(`{"never_translate": true}`)}))))
	f := &fillFake{}
	got := map[string]*translation.Result{}
	var texts []freeText
	into := make([]*translation.Result, 4)
	for i, family := range []string{"new_permits", "new_silent", "new_forbids", "unregistered"} {
		texts = append(texts, origin{family: family}.beside(text("Hang abgerutscht"), &into[i]))
	}
	translating(&cacheFake{}, f).translateTexts(english(), nil, texts)
	for i, t := range texts {
		got[t.Family] = into[i]
	}
	if got["new_permits"] == nil || got["new_permits"].State != translation.Pending || got["new_silent"] != nil || got["new_forbids"] != nil || got["unregistered"] != nil || len(f.jobs) != 1 {
		t.Errorf("%+v, %d jobs", got, len(f.jobs))
	}
}

// The same words are one sentence of the cache on every answer that shows
// them, whichever field they stand in (#551 E); what stands beside a message
// waits for the messages (#551 F); and all are read at once.
func TestATextIsOneSentenceOnEveryAnswer(t *testing.T) {
	const words = "Hang abgerutscht"
	key := translation.Key(words)
	plans := &roads.MotorwayPlans{Plans: []roads.Plan{{Family: "traffic_kassel", Road: "A3", Title: text(words), Where: text("zwischen Haßfurt und Bogen"), What: roads.What{Measure: text(words)}, Facts: &roads.EntryFacts{WorksType: text(words)}}},
		Strategies: []roads.Strategy{{Family: "traffic_kassel", Words: text(words), Title: text(words), TitleEn: text("Slope slipped")}}}
	status := &roads.RoadStatusAnswer{Items: []roads.RoadStatusItem{{Family: "traffic_kassel", Road: "A3", Title: text(words), DetailText: text(words), Cause: text(words), PlaceText: text("zwischen Haßfurt und Bogen"), SiteName: text("Bogen")}}}
	bridges := &roads.Bridges{Items: []roads.Bridge{{Family: "traffic_kassel", Name: "Hochbrücke", Text: words}}}
	for name, c := range map[string]struct {
		texts []freeText
		ranks []translation.Rank
	}{
		"plans":       {planTexts(english(), plans), []translation.Rank{translation.RankMessage, 0, 0, 0}},
		"road status": {roadStatusTexts(english(), status), []translation.Rank{translation.RankMessage, 0, 0}},
		"bridges":     {bridgeTexts(bridges), []translation.Rank{translation.RankMessage}},
	} {
		cache, f := &cacheFake{}, &fillFake{}
		translating(cache, f).translateTexts(english(), nil, c.texts)
		var ranks []translation.Rank
		for _, j := range f.jobs {
			ranks = append(ranks, j.Rank)
			if j.Key != key {
				t.Errorf("%s: asked %+v", name, j)
			}
		}
		if cache.reads != 1 || !slices.Equal(cache.got.keys, []string{key}) || !slices.Equal(ranks, c.ranks) {
			t.Errorf("%s: %d reads of %v, ranks %v", name, cache.reads, cache.got.keys, ranks)
		}
		translating(&cacheFake{rows: map[string]string{key: "slope slipped"}}, f).translateTexts(english(), nil, c.texts)
	}
	const where = "between Haßfurt and Bogen"
	for name, r := range map[string]*translation.Result{"title": plans.Plans[0].TitleTranslation, "measure": plans.Plans[0].What.MeasureTranslation, "works type": plans.Plans[0].Facts.WorksTypeTranslation,
		"words": plans.Strategies[0].WordsTranslation, "status title": status.Items[0].TitleTranslation, "detail": status.Items[0].DetailTranslation, "cause": status.Items[0].CauseTranslation,
		"bridge": bridges.Items[0].Translation} {
		if r == nil || r.State != translation.Done || r.Text != "slope slipped" || !r.Machine {
			t.Errorf("%s: %+v", name, r)
		}
	}
	for name, r := range map[string]*translation.Result{"plan": plans.Plans[0].WhereTranslation, "status": status.Items[0].PlaceTranslation} {
		if r == nil || r.State != translation.Done || r.Text != where || r.Machine {
			t.Errorf("where of the %s: %+v", name, r)
		}
	}
	if status.Items[0].SiteTranslation != nil || plans.Strategies[0].TitleTranslation != nil {
		t.Errorf("a name alone %+v, the publisher's own English %+v", status.Items[0].SiteTranslation, plans.Strategies[0].TitleTranslation)
	}
	if bridgeTexts(nil) != nil {
		t.Error("no bridges, no texts")
	}
}

// In German, and where no language is asked, no text is translated and
// nothing is read.
func TestAGermanAnswerTranslatesNoText(t *testing.T) {
	for _, ctx := range []context.Context{context.Background(), WithMessageLanguage(context.Background(), "de")} {
		var r *translation.Result
		c := &cacheFake{}
		translating(c, &fillFake{}).translateTexts(ctx, nil, []freeText{origin{family: "traffic_kassel"}.beside(text("Hang abgerutscht"), &r)})
		if r != nil || c.reads != 0 {
			t.Errorf("%+v, %d reads", r, c.reads)
		}
	}
}

// A source whose licence asks that a change is stated is credited so where a
// translation of any text of it is shown; one that cannot be stays German.
func TestATranslatedTextIsCredited(t *testing.T) {
	const family, own, changed = "norderstedt-baustellen", "own line", "own line, changed"
	c := &cacheFake{rows: map[string]string{translation.Key("Hang abgerutscht"): "slope slipped"}}
	ask := func(notes ...provenance.Note) (string, *translation.Result) {
		var r *translation.Result
		fams := []provenance.Family{{Source: access.Source{Family: family, AttributionText: own}, Notes: notes}}
		translating(c, &fillFake{}).translateTexts(english(), fams, []freeText{origin{family: family}.beside(text("Hang abgerutscht"), &r)})
		return fams[0].Source.AttributionText, r
	}
	if credit, r := ask(provenance.Note{Kind: provenance.TranslatedCredit, Text: changed}); credit != changed || r == nil {
		t.Errorf("%q %+v", credit, r)
	}
	if credit, r := ask(); credit != own || r != nil {
		t.Errorf("no such line: %q %+v", credit, r)
	}
}
