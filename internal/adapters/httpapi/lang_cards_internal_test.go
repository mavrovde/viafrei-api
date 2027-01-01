package httpapi

import (
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/answers"
	"github.com/mavrovde/viafrei-api/internal/testkit/answerseed"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// A card of the road context is asked in the page's own language only where
// a source names a kind in it; every other page shares the card of its
// answer language. A card of provider messages always asks its own.
func TestPagesShareTheRoadContextOfTheLanguageItIsIn(t *testing.T) {
	req.Covers(t, "FR-PLACE-009")
	before := answers.Use(answerseed.Set(answers.Registered{Source: "s", Kinds: []byte(`[{"kind": "a1", "names": {"de": "x", "uk": "y"}}]`)}))
	defer answers.Use(before)
	for _, c := range []struct {
		op, lang string
		want     bool
	}{{"listRoadContext", "uk", true}, {"listRoadContext", "fr", false}, {"listRoadConditions", "fr", true}, {"getLocation", "uk", false}, {"listStopBoards", "uk", false}, {"getDrivingRules", "uk", false}} {
		if got := ownPageLanguage(c.op, c.lang); got != c.want {
			t.Errorf("%s in %s: %t", c.op, c.lang, got)
		}
	}
}
