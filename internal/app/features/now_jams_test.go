package features_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	live "github.com/mavrovde/viafrei-api/internal/domain/now"
)

func (f *nowFake) NowJamsPolice(_ context.Context, families []string, _ time.Time) ([]live.PoliceJamRow, error) {
	f.policeFamilies = families
	return f.police, f.policeErr
}

func (f *nowFake) NowJamsMotorway(_ context.Context, _ []string, _ time.Time) ([]live.MotorwayJamRow, error) {
	f.motorwayAsked = true
	return f.motorway, f.motorwayErr
}

// TestJamsTileCountsTheCities: the permitted police sources asked, the road
// operator only when permitted; the tile credits the current sources, the
// road operator and the gazetteer; without the relay or the gazetteer it
// is withheld; a failed read is its own outcome.
func TestJamsTileCountsTheCities(t *testing.T) {
	ctx := context.Background()
	fam := func(f string) access.Terms {
		return access.Terms{Family: f, Domain: "roads", UseClasses: all, Version: "v1"}
	}
	reg := []access.Terms{fam("nms_events"), fam("traffic_bw"), fam("autobahn"), fam("bkg_gvisys")}
	checked := now.Add(-time.Minute)
	nms, ab := "nms_events", "autobahn"
	f := &nowFake{fake: &fake{reg: reg},
		police:   []live.PoliceJamRow{{City: 1, CurrentFeeds: []string{"traffic_bw", "nms_events"}, CheckedAt: &checked, Family: &nms, ID: "p1", Total: 1, VersionAt: now}},
		motorway: []live.MotorwayJamRow{{City: 2, Family: &ab, Road: "A1", ID: "w1", Total: 1}}}
	s := features.New(features.Repositories{Register: f, Now: f},
		features.Settings{Language: "en", NowCadence: time.Minute, NowStale: 15 * time.Minute}, func() time.Time { return now })
	site := []access.Scope{access.ScopeSite}
	a, err := s.Now(ctx, key("commercial", site, "nms_events", "traffic_bw", "autobahn", "bkg_gvisys"), []live.Topic{live.Jams})
	if err != nil {
		t.Fatal(err)
	}
	j := a.Tiles[0]
	if j.Outcome != live.OutcomeOK || !j.Jams.Current || j.Jams.Cities[0].Count != 1 || j.Jams.Cities[1].Count != 1 || !j.Jams.RVWD ||
		!slices.Equal(f.policeFamilies, []string{"nms_events", "traffic_bw"}) || !f.motorwayAsked ||
		!slices.Equal(j.Sources, []string{"nms_events", "traffic_bw", "autobahn", "bkg_gvisys"}) || !slices.Equal(j.Missing, []string{"traffic_sh"}) ||
		!j.Seen.At.Equal(checked) || j.Seen.StaleAfter != 30*time.Minute {
		t.Fatalf("%+v", j)
	}
	f.motorwayAsked = false
	if a, _ = s.Now(ctx, key("commercial", site, "nms_events", "bkg_gvisys"), []live.Topic{live.Jams}); a.Tiles[0].Outcome != live.OutcomeOK || f.motorwayAsked ||
		!slices.Equal(a.Tiles[0].Sources, []string{"nms_events", "traffic_bw", "bkg_gvisys"}) {
		t.Errorf("without the road operator %+v", a.Tiles[0])
	}
	for _, k := range [][]string{{"autobahn", "bkg_gvisys"}, {"nms_events", "autobahn"}} {
		if a, _ = s.Now(ctx, key("commercial", site, k...), []live.Topic{live.Jams}); a.Tiles[0].Outcome != live.OutcomeWithheld {
			t.Errorf("%v: %+v", k, a.Tiles[0])
		}
	}
	f.motorwayErr = errors.New("boom")
	if a, _ = s.Now(ctx, key("commercial", site, "nms_events", "autobahn", "bkg_gvisys"), []live.Topic{live.Jams}); a.Tiles[0].Outcome != live.OutcomeUnavailable {
		t.Errorf("a failed warning read %+v", a.Tiles[0])
	}
	f.policeErr = context.DeadlineExceeded
	if a, _ = s.Now(ctx, key("commercial", site, "nms_events", "bkg_gvisys"), []live.Topic{live.Jams}); a.Tiles[0].Outcome != live.OutcomeTimeout {
		t.Errorf("a late police read %+v", a.Tiles[0])
	}
}
