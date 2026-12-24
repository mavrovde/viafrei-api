package features_test

import (
	"bytes"
	"context"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/answers"
	"github.com/mavrovde/viafrei-api/internal/domain/catalogue"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/translation"
	"github.com/mavrovde/viafrei-api/internal/testkit/answerseed"
)

// TestEveryRoadAnswerTranslatesItsTexts (#551 A): the answers that list road
// texts beside the situations carry their translation in the language asked,
// and none in German.
func TestEveryRoadAnswerTranslatesItsTexts(t *testing.T) {
	const family = "roadworks_bayern"
	const words, where = "Hang abgerutscht", "zwischen Haßfurt und Bogen"
	reg := []access.Terms{{Family: family, Domain: "roads", UseClasses: all, Version: "v1"}, {Family: "routing_bayern", Domain: "roads", UseClasses: all, Version: "v1"},
		{Family: "bridges_sh", Domain: "roads", UseClasses: all, Version: "v1"}}
	k := key("consumer", []access.Scope{"roads"}, family, "routing_bayern", "bridges_sh")
	r := &roadFake{fake: &fake{reg: reg}, road: roads.Road{Ref: "A8", Class: roads.ClassMotorway},
		roadStatus: roads.RoadStatusRead{Tick: now, Planned: []roads.RoadStatusPlannedRow{{Family: family, PublicationID: ptr("p"), Road: ptr("A8"), DetailText: ptr(words), PlaceText: ptr(where), LastSeenAt: now, Total: 1}}}}
	m := &motorwaysFake{plans: roads.MotorwayPlansRead{Rows: []roads.StrategyRow{{Family: "routing_bayern", Road: "A8", EventType: ptr("reroutingManagement"), NowInForce: true, Words: ptr(words)}}},
		messages: roads.MessagesRead{Rows: []roads.MessageRow{{ReportRow: nowRow("bridges_sh", "2", "roadworks", ptr(54.3), ptr(9.7)), DetailText: ptr("gesperrt, " + words)}}}}
	p := &pagesFake{fake: r.fake}
	p.rsRows = []catalogue.RoadSituationRow{{Family: family, PublicationID: "p", PlaceText: ptr(where), DetailText: ptr(words)}}
	s := features.New(features.Repositories{Register: r, Roads: r, Motorways: m, Pages: p, Translations: echoCache{}, TranslationFill: noFill{}},
		features.Settings{Language: "en", StreetReads: 2, StreetNearM: 150}, func() time.Time { return now })
	for _, lang := range []string{"en", "de"} {
		ctx := features.WithMessageLanguage(context.Background(), lang)
		got := map[string]*translation.Result{}
		a, err := s.RoadSituations(ctx, k, catalogue.RoadPage{Key: "B10"}, 5)
		if err != nil || len(a.Items) != 1 {
			t.Fatalf("%+v %v", a, err)
		}
		got["situation detail"], got["situation place"] = a.Items[0].DetailTranslation, a.Items[0].PlaceTranslation
		c, err := s.MotorwayConditions(ctx, k, roads.CorridorQuery{Road: "A8", Limit: 5})
		if err != nil || c.RoadStatus == nil || len(c.RoadStatus.Items) != 1 {
			t.Fatalf("%+v %v", c.RoadStatus, err)
		}
		got["status detail"], got["status place"] = c.RoadStatus.Items[0].DetailTranslation, c.RoadStatus.Items[0].PlaceTranslation
		q, err := s.MotorwayPlans(ctx, k, "A8")
		if err != nil || len(q.Strategies) != 1 {
			t.Fatalf("%+v %v", q, err)
		}
		got["strategy words"] = q.Strategies[0].WordsTranslation
		l, err := s.MotorwayAlong(ctx, k, "A8", features.AlongQuery{Needs: []string{roads.AlongBridges}})
		if err != nil || l.Bridges == nil || len(l.Bridges.Items) != 1 {
			t.Fatalf("%+v %v", l.Bridges, err)
		}
		got["bridge"] = l.Bridges.Items[0].Translation
		for name, r := range got {
			if lang == "de" && r != nil || lang == "en" && (r == nil || r.State != translation.Done) {
				t.Errorf("%s in %s: %+v", name, lang, r)
			}
		}
	}
}

// TestARoadPagesReadingAsksItsAuthor (#551 C): a relay's reading whose author,
// named by its publication, permits no translation stays German, though the
// relay permits it.
func TestARoadPagesReadingAsksItsAuthor(t *testing.T) {
	const relay, author = "roadworks_bayern", "author"
	p := &pagesFake{fake: &fake{reg: []access.Terms{{Family: relay, Domain: "roads", UseClasses: all, Version: "v1"}}}}
	p.rsRows = []catalogue.RoadSituationRow{{Family: relay, PublicationID: "no-1", DetailText: ptr("Hang abgerutscht")}, {Family: relay, PublicationID: "own", DetailText: ptr("Hang abgerutscht")}}
	s := features.New(features.Repositories{Register: p, Pages: p, Translations: echoCache{}, TranslationFill: noFill{}}, features.Settings{Language: "en"}, func() time.Time { return now })
	for _, permits := range []bool{true, false} {
		registered := answerseed.Registered()
		at := slices.IndexFunc(registered, func(r answers.Registered) bool { return r.Source == relay })
		facts := bytes.TrimSpace(registered[at].Answers)
		registered[at].Answers = slices.Concat(facts[:len(facts)-1], []byte(`, "relayed": [{"id_pattern": "^no", "credit": "author"}, {"id_pattern": "^own", "land": "09"}]}`))
		set, wrong := answers.NewSet(append(registered, answers.Registered{Source: author, MayTranslate: permits}))
		if len(wrong) > 0 {
			t.Fatal(wrong)
		}
		before := answers.Use(set)
		a, err := s.RoadSituations(features.WithMessageLanguage(context.Background(), "en"), key("consumer", []access.Scope{"roads"}, relay), catalogue.RoadPage{Key: "B10"}, 5)
		answers.Use(before)
		if err != nil || len(a.Items) != 2 {
			t.Fatalf("%+v %v", a, err)
		}
		if (a.Items[0].DetailTranslation != nil) != permits || a.Items[1].DetailTranslation == nil {
			t.Errorf("author permits %t: %+v, its own %+v", permits, a.Items[0].DetailTranslation, a.Items[1].DetailTranslation)
		}
	}
}
