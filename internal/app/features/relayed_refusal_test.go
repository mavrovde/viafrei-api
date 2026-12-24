package features_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/answers"
	live "github.com/mavrovde/viafrei-api/internal/domain/now"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/translation"
	"github.com/mavrovde/viafrei-api/internal/testkit/answerseed"
)

const (
	refusalRelay  = "nms_events"
	refusalPolice = "polizei_hamburg_lms"
	refusalID     = "LMS/r_LMS/100001_LMS-TH/58"
	refusalWords  = "Hang abgerutscht"
)

// linked is a register whose every source has a page of its own.
type linked struct{ *fake }

func pageOf(family string) *string { return ptr("https://example.org/" + family) }

func (l linked) Provenance(ctx context.Context, fams []string, lang string) ([]provenance.Family, error) {
	out, err := l.fake.Provenance(ctx, fams, lang)
	for i := range out {
		out[i].Source.TermsURL = pageOf(out[i].Source.Family)
	}
	return out, err
}

// policePermit answers by the seeded facts, the police permitting a
// translation of their messages or none.
func policePermit(t *testing.T, may bool) {
	t.Helper()
	all := answerseed.Registered()
	all[slices.IndexFunc(all, func(r answers.Registered) bool { return r.Source == refusalPolice })].MayTranslate = may
	set, _ := answers.NewSet(all)
	before := answers.Use(set)
	t.Cleanup(func() { answers.Use(before) })
}

// expectRefusal holds one text of the police and the credits beside it: the
// German words as published, translated only while the police permit it, and
// the relay and the police each credited once with the page of the original.
func expectRefusal(t *testing.T, may bool, german *string, r *translation.Result, fams []provenance.Family) {
	t.Helper()
	if german == nil || *german != refusalWords {
		t.Errorf("the original is %v", german)
	}
	if (r != nil) != may || may && (r.State != translation.Done || !r.Machine) {
		t.Errorf("the police permit it: %v, translated %+v", may, r)
	}
	for _, by := range []string{refusalRelay, refusalPolice} {
		n := 0
		for _, f := range fams {
			if f.Source.Family == by {
				n++
				if f.Source.TermsURL == nil || *f.Source.TermsURL != *pageOf(by) {
					t.Errorf("%s is credited without its page: %+v", by, f.Source)
				}
			}
		}
		if n != 1 {
			t.Errorf("%s is credited %d times in %v", by, n, names(fams))
		}
	}
}

// TestARoadsStatusKeepsAPoliceMessageGermanOnceTheyRefuse: the road status
// credits the relay and the police with their pages, and shows the police's
// words in German alone once they permit no translation.
func TestARoadsStatusKeepsAPoliceMessageGermanOnceTheyRefuse(t *testing.T) {
	for _, may := range []bool{true, false} {
		policePermit(t, may)
		road, id, words := "A7", refusalID, refusalWords
		f := &roadFake{fake: &fake{reg: []access.Terms{{Family: refusalRelay, Domain: "roads", UseClasses: all, Version: "v1"}}}, road: roads.Road{Ref: road, Class: roads.ClassMotorway},
			roadStatus: roads.RoadStatusRead{Planned: []roads.RoadStatusPlannedRow{{Family: refusalRelay, PublicationID: &id, Road: &road, DetailText: &words, LastSeenAt: now, Total: 1, Families: []string{refusalRelay}}}}}
		s := features.New(features.Repositories{Register: linked{f.fake}, Roads: f, Translations: echoCache{}, TranslationFill: noFill{}}, features.Settings{Language: "en"}, func() time.Time { return now })
		c, err := s.MotorwayConditions(features.WithMessageLanguage(context.Background(), "en"), key("commercial", roadsScope, refusalRelay), roads.CorridorQuery{Road: road, Limit: 3})
		if err != nil || c.RoadStatus == nil || len(c.RoadStatus.Items) != 1 {
			t.Fatalf("%+v %v", c.RoadStatus, err)
		}
		expectRefusal(t, may, c.RoadStatus.Items[0].DetailText, c.RoadStatus.Items[0].DetailTranslation, c.Families)
	}
}

// TestAJamKeepsAPoliceMessageGermanOnceTheyRefuse: so does a jam of Germany
// now, whose tile names both sources too.
func TestAJamKeepsAPoliceMessageGermanOnceTheyRefuse(t *testing.T) {
	for _, may := range []bool{true, false} {
		policePermit(t, may)
		relay, place, checked := refusalRelay, "11000000", now.Add(-time.Minute)
		f := &nowFake{fake: &fake{reg: []access.Terms{{Family: refusalRelay, Domain: "roads", UseClasses: all, Version: "v1"}, {Family: "bkg_gvisys", Domain: "places", UseClasses: all, Version: "v1"}}},
			police: []live.PoliceJamRow{{City: 1, CurrentFeeds: []string{relay}, CheckedAt: &checked, PlaceID: &place, Family: &relay, ID: refusalID, Total: 1, VersionAt: now, Text: ptr(refusalWords)}}}
		s := features.New(features.Repositories{Register: linked{f.fake}, Now: f, Translations: echoCache{}, TranslationFill: noFill{}},
			features.Settings{Language: "en", NowCadence: time.Minute, NowStale: 15 * time.Minute}, func() time.Time { return now })
		a, err := s.Now(features.WithMessageLanguage(context.Background(), "en"), key("commercial", []access.Scope{access.ScopeSite}, refusalRelay, "bkg_gvisys"), []live.Topic{live.Jams})
		if err != nil || a.Tiles[0].Jams == nil || len(a.Tiles[0].Jams.Longest) != 1 {
			t.Fatalf("%+v %v", a.Tiles, err)
		}
		tile := a.Tiles[0]
		expectRefusal(t, may, tile.Jams.Longest[0].Line.Text, tile.Jams.Longest[0].Line.TextTranslation, a.Meta.Families)
		if !slices.Contains(tile.Sources, refusalRelay) || !slices.Contains(tile.Sources, refusalPolice) {
			t.Errorf("the tile names %v", tile.Sources)
		}
	}
}
