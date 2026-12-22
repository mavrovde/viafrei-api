package features_test

import (
	"context"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// TestTheConditionsAndOneSituationWordTheirHeadlines (#105 B3): the list and
// the single situation both answer a message's headline in ViaFrei's own
// word, in the language asked beside it, under the credit that says the data
// was edited.
func TestTheConditionsAndOneSituationWordTheirHeadlines(t *testing.T) {
	typ := "constructionWorks"
	f := &roadFake{
		fake: &fake{
			reg:   []access.Terms{{Family: "traffic_sh", Domain: "roads", UseClasses: all, Version: "v1"}},
			texts: map[string]string{"traffic_sh": "Zeile"},
			notes: map[string][]provenance.Note{"traffic_sh": {{Kind: provenance.TranslatedCredit, Text: "Zeile, bearbeitet"}}},
		},
		sits: []roads.Situation{{ID: "message:x:1", Family: "traffic_sh", Kind: roads.KindRoadworks, Note: roads.SituationNote{EventType: &typ}}},
	}
	s := features.New(features.Repositories{Register: f, Roads: f}, features.Settings{Language: "de", EndedRetention: 24 * time.Hour}, func() time.Time { return now })
	ctx := features.WithMessageLanguage(context.Background(), "uk")
	k := key("commercial", roadsScope, "traffic_sh")
	list, err := s.RoadConditions(ctx, k, roads.AreaQuery{State: "01"})
	if err != nil {
		t.Fatal(err)
	}
	one, err := s.RoadSituation(ctx, k, "message:x:1")
	if err != nil {
		t.Fatal(err)
	}
	for name, a := range map[string]features.Answer[roads.Situation]{"the list": list.Answer, "one situation": one} {
		v := a.Items[0]
		if v.Headline != "Baustelle" || v.HeadlineBy != roads.HeadlineByViaFrei || v.HeadlineIn == nil || v.HeadlineIn.Text != "Дорожні роботи" {
			t.Errorf("%s: %q by %q, %+v", name, v.Headline, v.HeadlineBy, v.HeadlineIn)
		}
		if a.Families[0].Source.AttributionText != "Zeile, bearbeitet" {
			t.Errorf("%s: credited %q", name, a.Families[0].Source.AttributionText)
		}
	}
}

// TestATitleWithACodeIsHeadedByItsKind (#105 B3): the road operator's title
// and description that carry a code are left out of the list and of the single
// situation, headed by ViaFrei's own word and said to be, whether or not the
// family has a credit for edited data; where it has one, it is used.
func TestATitleWithACodeIsHeadedByItsKind(t *testing.T) {
	for note, want := range map[string]string{"": "Zeile", "Zeile, bearbeitet": "Zeile, bearbeitet"} {
		words := "roadClosed zwischen A und B"
		f := &roadFake{
			fake: &fake{reg: []access.Terms{{Family: "autobahn", Domain: "roads", UseClasses: all, Version: "v1"}}, texts: map[string]string{"autobahn": "Zeile"}},
			sits: []roads.Situation{{ID: "autobahn:x", Family: "autobahn", Kind: roads.KindClosure, Headline: "A1 | roadClosed", Description: &words}},
		}
		if note != "" {
			f.notes = map[string][]provenance.Note{"autobahn": {{Kind: provenance.TranslatedCredit, Text: note}}}
		}
		s := features.New(features.Repositories{Register: f, Roads: f}, features.Settings{Language: "de", EndedRetention: 24 * time.Hour}, func() time.Time { return now })
		ctx := features.WithMessageLanguage(context.Background(), "tr")
		k := key("commercial", roadsScope, "autobahn")
		one, err := s.RoadSituation(ctx, k, "autobahn:x")
		if err != nil {
			t.Fatal(err)
		}
		list, err := s.RoadConditions(ctx, k, roads.AreaQuery{State: "01"})
		if err != nil {
			t.Fatal(err)
		}
		// a road's answer reads the register again for its road status
		f.road = roads.Road{Ref: "A1", Class: roads.ClassMotorway}
		road, err := s.MotorwayConditions(ctx, k, roads.CorridorQuery{Road: "A1", Limit: 5})
		if err != nil || road.RoadStatus == nil {
			t.Fatalf("%+v %v", road, err)
		}
		for name, a := range map[string]features.Answer[roads.Situation]{"the list": list.Answer, "one situation": one, "the road": road.Answer} {
			v := a.Items[0]
			if v.Headline != "Straßensperrung" || v.HeadlineBy != roads.HeadlineByViaFrei || v.HeadlineIn == nil || v.HeadlineIn.Text != "Yol kapatma" || v.Description != nil {
				t.Errorf("%s: %+v", name, v)
			}
			if a.Families[0].Source.AttributionText != want {
				t.Errorf("%s: credited %q", name, a.Families[0].Source.AttributionText)
			}
		}
	}
}
