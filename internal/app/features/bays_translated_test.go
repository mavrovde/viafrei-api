package features_test

import (
	"context"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/answers"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
	"github.com/mavrovde/viafrei-api/internal/testkit/answerseed"
)

// TestABaysHoursAreInThePagesLanguage (#551 A).
func TestABaysHoursAreInThePagesLanguage(t *testing.T) {
	before := answers.Use(answerseed.Set(answers.Registered{Source: "p1", MayTranslate: true}))
	t.Cleanup(func() { answers.Use(before) })
	b := &baysFake{out: parking.Bays{Items: []parking.Bay{{ID: "x", Family: "p1", ReservedWhen: ptr("Mo-Fr 8-18 Uhr")}}}}
	s := features.New(features.Repositories{Register: &fake{}, Bays: b, Translations: echoCache{}, TranslationFill: noFill{}}, features.Settings{Language: "en"}, func() time.Time { return now })
	a, err := s.ParkingBays(features.WithMessageLanguage(context.Background(), "tr"), key("commercial", []access.Scope{"parking"}, "p1"), parking.BayQuery{Kind: "disabled", Limit: 5})
	if err != nil || len(a.Items) != 1 || a.Items[0].ReservedWhenTranslation == nil || a.Items[0].ReservedWhenTranslation.Text != "Pzt-Cum 8:00-18:00" {
		t.Fatalf("%+v %v", a, err)
	}
}
