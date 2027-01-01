package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/rules"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
	"github.com/mavrovde/viafrei-api/internal/domain/translation"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
)

func (f *fakeFeatures) CardTexts(ctx context.Context, asks []features.CardText) ([]*translation.Result, []provenance.Family, error) {
	lang, _ := features.MessageLanguageOf(ctx)
	f.record(func() { f.gotCardTexts = append(f.gotCardTexts, asks) })
	out := make([]*translation.Result, len(asks))
	for i, q := range asks {
		if q.By[0] != "forbids" {
			out[i] = &translation.Result{State: translation.Done, Lang: lang, Text: lang + ": " + q.Text, Machine: true, Terms: []string{}}
		}
	}
	changed := fresh
	changed.Source.Family, changed.Source.AttributionText = "src-alpha-transit", "A line, text machine-translated ("+lang+")"
	return out, []provenance.Family{changed}, f.cardTextsErr
}

// textPoint is where the texts of these tests lie.
var textPoint = geo.Point{Lat: 50.94, Lon: 6.96}

// TestThePlaceCardsGiveTheAlertsInThePagesLanguage: beside the
// stops card, which is one for them, each page has its alerts' headlines in
// its own language, each once; one that may not be translated is not there,
// and a German page has none.
func TestThePlaceCardsGiveTheAlertsInThePagesLanguage(t *testing.T) {
	f := everyAnswer()
	alert := func(header, carrier string) transit.StationAlert {
		return transit.StationAlert{Header: header, CarriedBy: []string{carrier}}
	}
	stop := func(name string, alerts ...transit.StationAlert) transit.StopBoard {
		return transit.StopBoard{Stop: transit.NearStop{StopNear: transit.StopNear{Root: "1:de:05315:" + name, Name: name, Family: "src-alpha-transit", At: textPoint}}, Alerts: alerts}
	}
	f.stops.Items = []transit.StopBoard{stop("Dom", alert("Aufzug defekt", "permits"), alert("Umleitung", "forbids")), stop("Zoo", alert("Aufzug defekt", "permits"))}
	credited := fresh
	credited.Source.Family, credited.Source.AttributionText = "src-alpha-transit", "A line"
	f.stops.Families = []provenance.Family{credited}
	h := featureHandler(t, config.Defaults(), f, nil)
	type headline struct {
		Original    string
		Translation struct {
			Text, Language string
			Machine        bool
		}
	}
	for _, lang := range []string{"tr", "uk", "de", ""} {
		target := "/v1/place-cards?at=52.52,13.405"
		if lang != "" {
			target += "&lang=" + lang
		}
		w := do(t, h, http.MethodGet, target, bearer)
		var body struct {
			Data struct {
				CardTexts []headline `json:"cardTexts"`
			} `json:"data"`
			Meta struct {
				Attribution []struct{ Family, Text string } `json:"attribution"`
			} `json:"meta"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || w.Code != http.StatusOK {
			t.Fatalf("%d %v", w.Code, err)
		}
		got := body.Data.CardTexts
		line := "A line"
		if lang != "de" && lang != "" {
			line += ", text machine-translated (" + lang + ")"
		}
		if !slices.Contains(body.Meta.Attribution, struct{ Family, Text string }{"src-alpha-transit", line}) {
			t.Errorf("%q credits %+v, want %q", lang, body.Meta.Attribution, line)
		}
		if lang == "de" || lang == "" {
			if len(got) != 0 {
				t.Errorf("a German page: %+v", got)
			}
			continue
		}
		if len(got) != 1 || got[0].Original != "Aufzug defekt" || got[0].Translation.Text != lang+": Aufzug defekt" || got[0].Translation.Language != lang || !got[0].Translation.Machine {
			t.Errorf("%s: %+v", lang, got)
		}
	}
	if len(f.gotCardTexts) != 2 || !slices.EqualFunc(f.gotCardTexts[0], f.gotCardTexts[1], func(a, b features.CardText) bool { return a.Text == b.Text && a.Stop == b.Stop }) || f.gotCardTexts[0][0].Stop != "Dom" || *f.gotCardTexts[0][0].At != textPoint {
		t.Errorf("asked %+v", f.gotCardTexts)
	}
}

// TestEqualTextsAreAskedForEveryAuthor: the same words of two sources of a card
// are asked for both, so the one that forbids it decides, and given once; those
// of another card are that card's own.
func TestEqualTextsAreAskedForEveryAuthor(t *testing.T) {
	f := everyAnswer()
	const same = "Zugang gesperrt"
	f.stops.Items = []transit.StopBoard{{Stop: transit.NearStop{StopNear: transit.StopNear{Root: "1:de:05315:1", Name: "Dom", Family: "src-alpha-transit"}},
		Alerts: []transit.StationAlert{{Header: same, CarriedBy: []string{"permits"}}, {Header: same, CarriedBy: []string{"credited"}}, {Header: same, CarriedBy: []string{"permits"}}}}}
	detail := same
	f.city.context.Groups = []roads.ContextGroup{{Kind: "pedestrian_zone_access", Total: 1, Items: []roads.ContextEntry{{Kind: "pedestrian_zone_access", ID: "p", Family: "forbids", Detail: &detail, SeenAt: fixedNow, Total: 1}}}}
	w := do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/place-cards?at=52.52,13.405&lang=tr", bearer)
	if w.Code != http.StatusOK || strings.Count(w.Body.String(), `"original":"`+same+`"`) != 1 || !strings.Contains(w.Body.String(), `"card":"stops","original":"`+same+`"`) {
		t.Errorf("%d %s", w.Code, w.Body)
	}
	var by []string
	for _, asks := range f.gotCardTexts {
		for _, q := range asks {
			by = append(by, q.By...)
		}
	}
	slices.Sort(by)
	if !slices.Equal(by, []string{"credited", "forbids", "permits"}) {
		t.Errorf("asked for %q", by)
	}
}

// The driving rules' card is one for every page that is not German, in
// English: their texts are beside it in the page's language, each once, from
// the service's own table. No translator is asked, so they are there when it
// is down; a wording the table does not hold says none.
func TestTheDrivingRulesAreAmongTheTexts(t *testing.T) {
	held := func(text string) *translation.Result {
		return &translation.Result{State: translation.Done, Lang: "uk", Text: text}
	}
	f := everyAnswer()
	f.cardTextsErr = errors.New("the translator is down")
	f.topic.Title, f.topic.TitleTranslation = "Zones", held("Зони")
	f.topic.Rules = []rules.Rule{
		{Text: "A green sticker.", TextTranslation: held("Зелена наклейка."), LegalBasisNote: sp("See the annex."), NoteTranslation: held("Див. додаток."), ToVerify: sp("The fee."), VerifyTranslation: held("Плата.")},
		{Text: "A green sticker.", TextTranslation: held("Зелена наклейка.")},
		{Text: "New wording.", TextTranslation: &translation.Result{State: translation.None, Lang: "uk"}},
	}
	h := featureHandler(t, config.Defaults(), f, nil)
	type said struct {
		Card, Original string
		Translation    struct {
			State, Text string
			Machine     bool
		}
	}
	read := func(lang string) []said {
		w := do(t, h, http.MethodGet, "/v1/place-cards?at=52.52,13.405&lang="+lang, bearer)
		var body struct{ Data struct{ CardTexts []said } }
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || w.Code != http.StatusOK {
			t.Fatalf("%d %v", w.Code, err)
		}
		return slices.DeleteFunc(body.Data.CardTexts, func(s said) bool { return s.Card != "rules" })
	}
	var got []string
	for _, s := range read("uk") {
		got = append(got, s.Original+"|"+s.Translation.State+"|"+s.Translation.Text)
		if s.Translation.Machine {
			t.Errorf("%q is called a machine's", s.Original)
		}
	}
	if want := []string{"Zones|done|Зони", "A green sticker.|done|Зелена наклейка.", "See the annex.|done|Див. додаток.", "The fee.|done|Плата.", "New wording.|none|"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	if f.gotTopic != "lez" {
		t.Errorf("read the topic %q", f.gotTopic)
	}
	if got := read("de"); len(got) != 0 {
		t.Errorf("a German page: %+v", got)
	}
}

// Where the rules cannot be read there are no texts of them, and the other
// cards stand.
func TestRulesThatCannotBeReadGiveNoTexts(t *testing.T) {
	f := everyAnswer()
	f.topicErrAfter = 1
	var log bytes.Buffer
	w := do(t, featureHandler(t, config.Defaults(), f, &log), http.MethodGet, "/v1/place-cards?at=52.52,13.405&lang=tr", bearer)
	if w.Code != http.StatusOK || strings.Contains(w.Body.String(), `"card":"rules"`) || !strings.Contains(log.String(), "card_texts_failed") {
		t.Errorf("%d %s", w.Code, log.String())
	}
}

// Headlines whose credits could not be read are left out, and the cards are
// answered all the same.
func TestHeadlinesWithoutTheirCreditsAreLeftOut(t *testing.T) {
	f := everyAnswer()
	f.cardTextsErr = errors.New("down")
	f.stops.Items = []transit.StopBoard{{Stop: transit.NearStop{StopNear: transit.StopNear{Root: "1:de:05315:1", Name: "Dom", Family: "src-alpha-transit"}},
		Alerts: []transit.StationAlert{{Header: "Aufzug defekt", CarriedBy: []string{"permits"}}}}}
	var log bytes.Buffer
	w := do(t, featureHandler(t, config.Defaults(), f, &log), http.MethodGet, "/v1/place-cards?at=52.52,13.405&lang=tr", bearer)
	if w.Code != http.StatusOK || strings.Contains(w.Body.String(), "cardTexts") || !strings.Contains(w.Body.String(), "Aufzug defekt") || !strings.Contains(log.String(), "card_texts_failed") {
		t.Errorf("%d %s", w.Code, log.String())
	}
}

// Where a lift is stands among the stops' texts, by the source that lists it,
// whichever tells its state; not where its source asks that it is not shown.
func TestTheStopsLiftsAreAmongTheTexts(t *testing.T) {
	f := everyAnswer()
	f.stops.Items = []transit.StopBoard{{Stop: transit.NearStop{StopNear: transit.StopNear{Root: "1:de:05315:1", Name: "Dom", Family: "src-alpha-transit", At: textPoint}}}}
	lift := func(id, where, family, listing string) transit.Facility {
		return transit.Facility{ID: id, Kind: "elevator", State: "active", Position: &where, Family: family, Listing: listing}
	}
	f.facilities.Items = []transit.Facility{lift("a", "zu Gleis 2", "forbids", "permits"), lift("b", "zum Vorplatz", "permits", ""), lift("c", "zu Gleis 2", "forbids", "permits"), lift("d", "Zugang", "permits", "forbids")}
	w := do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/place-cards?at=52.52,13.405&lang=tr", bearer)
	want := `"cardTexts":[{"card":"stops","original":"zu Gleis 2","translation":{"state":"done"`
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), want) || !strings.Contains(w.Body.String(), `"text":"tr: zum Vorplatz"`) || strings.Contains(w.Body.String(), "tr: Zugang") {
		t.Errorf("%d %s", w.Code, w.Body)
	}
	if len(f.gotCardTexts) != 1 || len(f.gotCardTexts[0]) != 3 || !f.gotCardTexts[0][0].Lift || *f.gotCardTexts[0][0].At != textPoint || f.gotCardTexts[0][2].By[0] != "forbids" {
		t.Errorf("asked %+v", f.gotCardTexts)
	}
}

// TestAStopWithoutFacilitiesStillHasItsAlertsAmongTheTexts: a stop the key may
// read no lifts of has its alert asked and given, and the lifts of the stop
// after it are asked too.
func TestAStopWithoutFacilitiesStillHasItsAlertsAmongTheTexts(t *testing.T) {
	f := everyAnswer()
	const bare, lifted = "1:de:05315:1", "1:de:05315:2"
	stop := func(root, name, alert string) transit.StopBoard {
		return transit.StopBoard{Stop: transit.NearStop{StopNear: transit.StopNear{Root: root, Name: name, Family: "src-alpha-transit", At: textPoint}},
			Alerts: []transit.StationAlert{{Header: alert, CarriedBy: []string{"permits"}}}}
	}
	f.stops.Items = []transit.StopBoard{stop(bare, "Dom", "Aufzug defekt"), stop(lifted, "Zoo", "Umleitung")}
	where := "zu Gleis 2"
	f.facilErr = map[string]error{bare: access.ErrNonePermitted}
	f.facilities.Items = []transit.Facility{{ID: "a", Kind: "elevator", State: "active", Position: &where, Family: "permits"}}
	w := do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/place-cards?at=52.52,13.405&lang=tr", bearer)
	if w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	for _, text := range []string{"Aufzug defekt", "Umleitung", where} {
		if !strings.Contains(w.Body.String(), `"text":"tr: `+text+`"`) {
			t.Errorf("%q is not given in the page's language: %s", text, w.Body)
		}
	}
	var asked []string
	for _, asks := range f.gotCardTexts {
		for _, q := range asks {
			asked = append(asked, q.Stop+"|"+q.Text)
		}
	}
	if !slices.Equal(asked, []string{"Dom|Aufzug defekt", "Zoo|Umleitung", "|" + where}) {
		t.Errorf("asked %q", asked)
	}
}

// What is said of an entry of the road context is among the texts, by its
// kind and source.
func TestTheRoadContextIsAmongTheTexts(t *testing.T) {
	f := everyAnswer()
	detail := "Taxi frei"
	f.city.context.Groups = []roads.ContextGroup{{Kind: "pedestrian_zone_access", Total: 1, Items: []roads.ContextEntry{{Kind: "pedestrian_zone_access", ID: "p", Family: "permits", Detail: &detail, SeenAt: fixedNow, Total: 1, At: textPoint}}}}
	w := do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/place-cards?at=52.52,13.405&lang=tr", bearer)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"cardTexts":[{"card":"roadContext","original":"Taxi frei","translation":{"state":"done"`) {
		t.Errorf("%d %s", w.Code, w.Body)
	}
	f.city.context.Groups[0].Items[0].DetailTranslation = said("taksi serbest")
	inBody(t, f, "/v1/road-context?at=52.52,13.405&lang=tr", map[string]string{"detailTranslation": "taksi serbest"})
	if n := len(f.gotCardTexts); n == 0 || !slices.ContainsFunc(f.gotCardTexts[n-1], func(q features.CardText) bool {
		return q.Kind == "pedestrian_zone_access" && q.By[0] == "permits" && *q.At == textPoint
	}) {
		t.Errorf("asked %+v", f.gotCardTexts)
	}
}
