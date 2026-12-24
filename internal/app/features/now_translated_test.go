package features_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	live "github.com/mavrovde/viafrei-api/internal/domain/now"
	"github.com/mavrovde/viafrei-api/internal/domain/translation"
)

// TestGermanyNowTranslatesItsReports (#551 A, D): a report's words and place
// are in the language asked where its source permits it, the road operator's
// stay German, and nothing is translated for a page in German.
func TestGermanyNowTranslatesItsReports(t *testing.T) {
	fam := func(f string) access.Terms {
		return access.Terms{Family: f, Domain: "roads", UseClasses: all, Version: "v1"}
	}
	row := func(source, key, road string) live.ReportRow {
		return live.ReportRow{Origin: source, Source: source, SourceID: "s", SourceKey: key, EventType: sp("closure"), Title: sp(road + " Hang abgerutscht"), Extent: sp("zwischen Musterstadt und Neudorf"), Road: &road, LastSeen: now}
	}
	f := &nowFake{fake: &fake{reg: []access.Terms{fam("autobahn"), fam("nms_events")}}, reports: []live.ReportRow{row("autobahn", "a", "A3"), row("nms_events", "LMS/r_LMS/1_LMS-TH/58", "A5")}}
	s := features.New(features.Repositories{Register: f, Now: f, Translations: echoCache{}, TranslationFill: noFill{}},
		features.Settings{Language: "en", NowCadence: time.Minute, NowStale: 15 * time.Minute}, func() time.Time { return now })
	for _, lang := range []string{"tr", "de"} {
		a, err := s.Now(features.WithMessageLanguage(context.Background(), lang), key("commercial", []access.Scope{access.ScopeSite}, "autobahn", "nms_events"), []live.Topic{live.Reports})
		if err != nil || len(a.Tiles[0].Reports.Items) != 2 {
			t.Fatalf("%+v %v", a, err)
		}
		for _, r := range a.Tiles[0].Reports.Items {
			want := lang == "tr" && r.Family == "nms_events"
			if (r.WhatTranslation != nil) != want || (r.WhereTranslation != nil) != want || want && (r.WhatTranslation.State != translation.Done || r.WhereTranslation.Machine || !strings.Contains(r.WhereTranslation.Text, "Musterstadt")) {
				t.Errorf("%s in %s: %+v %+v", r.Family, lang, r.WhatTranslation, r.WhereTranslation)
			}
		}
	}
}
