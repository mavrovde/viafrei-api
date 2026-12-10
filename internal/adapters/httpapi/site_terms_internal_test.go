package httpapi

import (
	"testing"

	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// A site's term is held when one of its points holds it, whichever point
// states it first; stated false only when points state it and none holds
// it; null when no point states it (the platform's charging card facets).
func TestASitesTermsAreItsPoints(t *testing.T) {
	req.Covers(t, "FR-ENERGY-004")
	yes, no := true, false
	pts := []ChargePoint{
		{Terms: ChargeTerms{Open247: &no, Card: &yes}},
		{Terms: ChargeTerms{Open247: &yes, Card: &no, Free: &no}},
		{},
	}
	got := siteTerms(pts)
	if got.Open247 == nil || !*got.Open247 || got.Card == nil || !*got.Card || got.Free == nil || *got.Free || got.Public != nil {
		t.Errorf("terms %+v", got)
	}
	// the point read alone keeps its own word; no point states none
	if one := siteTerms(pts[:1]); *one.Open247 || !*one.Card || one.Free != nil {
		t.Errorf("one point %+v", one)
	}
	if none := siteTerms(nil); none != (ChargeTerms{}) {
		t.Errorf("no point %+v", none)
	}
	// the site's value is its own, never a point's pointer
	if *got.Card = false; !*pts[0].Terms.Card {
		t.Error("the site's term aliases a point's")
	}
}
