package features_test

import (
	"context"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/answers"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/testkit/answerseed"
)

// TestTheRoadContextAnswersItsWordsTranslated (#551 A).
func TestTheRoadContextAnswersItsWordsTranslated(t *testing.T) {
	before := answers.Use(answerseed.Set(answers.Registered{Source: "bays", MayTranslate: true}))
	t.Cleanup(func() { answers.Use(before) })
	c := &cityFake{near: roads.ContextNear{Rows: []roads.ContextEntry{{Kind: "loading_zone", Family: "bays", Total: 1, Detail: ptr("sonst frei")}}}}
	s := features.New(features.Repositories{Register: &fake{reg: cityRegister()}, RoadContext: c, Translations: echoCache{}, TranslationFill: noFill{}},
		features.Settings{Language: "en", PartDeadline: time.Second}, func() time.Time { return cityClock })
	a, err := s.RoadContext(features.WithMessageLanguage(context.Background(), "tr"), cityKey, roads.ContextQuery{Limit: 5})
	if err != nil || len(a.Groups) != 1 || a.Groups[0].Items[0].DetailTranslation == nil {
		t.Fatalf("%+v %v", a, err)
	}
}
