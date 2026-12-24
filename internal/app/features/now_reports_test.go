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

func (f *nowFake) NowReports(_ context.Context, families []string, _ time.Time) ([]live.ReportRow, error) {
	f.reportFamilies = families
	return f.reports, f.reportErr
}

func (f *nowFake) NowReportPlaces(_ context.Context, events []live.Event) ([]live.NearRow, error) {
	f.placesAsked = len(events)
	return f.near, f.nearErr
}

func (f *nowFake) NowJunctions(_ context.Context, roads, families []string) ([]live.Junction, error) {
	f.junctionRoads, f.junctionFamilies = roads, families
	return f.junctions, f.junctionErr
}

func sp(s string) *string { return &s }

func fp(f float64) *float64 { return &f }

// TestReportsTileRanksAndPlacesTheReports: the reports of the permitted
// families ranked, each placed by the junction lookup and linked to its
// exit page by the location-code list, which the tile then credits; a
// failed lookup costs the names, not the tile; a failed junction read the
// tile; no road family withheld; nothing in force empty.
func TestReportsTileRanksAndPlacesTheReports(t *testing.T) {
	ctx := context.Background()
	reg := []access.Terms{{Family: "autobahn", Domain: "roads", UseClasses: all, Version: "v1"},
		{Family: "nms_events", Domain: "roads", UseClasses: all, Version: "v1"},
		{Family: "bast_lcl", Domain: "places", UseClasses: all, Version: "v1"}}
	since := now.Add(-time.Hour)
	f := &nowFake{fake: &fake{reg: reg},
		reports: []live.ReportRow{
			{Origin: "autobahn", Source: "autobahn", SourceID: "autobahn", SourceKey: "w1", EventType: sp("warning"), Title: sp("A1 | AS Holz - AK Köln-Nord"),
				Road: sp("A1"), Lon: fp(7), Lat: fp(51), Since: &since, LastSeen: now.Add(-time.Minute)},
			{Origin: "autobahn", Source: "autobahn", SourceID: "autobahn", SourceKey: "c1", EventType: sp("closure"), Title: sp("A3 Sperrung"),
				Road: sp("A3"), Lon: fp(8), Lat: fp(50), Since: &since, LastSeen: now.Add(-2 * time.Minute)},
		},
		near:      []live.NearRow{{Ord: 1, Name: sp("AS Frankfurt-Süd"), Source: sp("autobahn"), Metres: ptr(900), Loaded: true}},
		junctions: []live.Junction{{Road: "A1", No: "100", Name: "Holz", Subtype: 3}, {Road: "A1", No: "101", Name: "Köln-Nord", Subtype: 1}}}
	s := features.New(features.Repositories{Register: f, Now: f},
		features.Settings{Language: "en", NowCadence: time.Minute, NowStale: 15 * time.Minute}, func() time.Time { return now })
	site := []access.Scope{access.ScopeSite}
	a, err := s.Now(ctx, key("commercial", site, "autobahn", "nms_events", "bast_lcl"), []live.Topic{live.Reports})
	if err != nil || len(a.Tiles) != 1 {
		t.Fatalf("%+v %v", a, err)
	}
	r := a.Tiles[0]
	if r.Outcome != live.OutcomeOK || len(r.Reports.Items) != 2 || !slices.Equal(f.reportFamilies, []string{"autobahn", "nms_events"}) ||
		!slices.Equal(r.Sources, []string{"autobahn", "bast_lcl"}) || !slices.Equal(f.junctionRoads, []string{"A3", "A1"}) || !slices.Equal(f.junctionFamilies, []string{"bast_lcl"}) ||
		r.Seen.StaleAfter != 30*time.Minute || !r.Seen.At.Equal(now.Add(-time.Minute)) || f.placesAsked != 2 {
		t.Fatalf("tile %+v families %v roads %v", r, f.reportFamilies, f.junctionRoads)
	}
	closure, works := r.Reports.Items[0], r.Reports.Items[1]
	if closure.Kind != "closure" || closure.Place.Kind != live.PlaceJunction || *closure.Place.Name != "AS Frankfurt-Süd" || len(closure.Place.ExitSlugs) != 1 || closure.Place.ExitSlugs[0] != nil {
		t.Errorf("closure %+v", closure)
	}
	if works.Place.Kind != live.PlaceSection || len(works.Place.ExitSlugs) != 2 || *works.Place.ExitSlugs[0] != "exit-100-holz" || *works.Place.ExitSlugs[1] != "exit-101-koeln-nord" {
		t.Errorf("section %+v", works.Place)
	}
	// A title that carries a raw code is left out (#105 B3): the kind stays.
	title := f.reports[1].Title
	f.reports[1].Title = sp("A3 roadClosed")
	if a, _ = s.Now(ctx, key("commercial", site, "autobahn"), []live.Topic{live.Reports}); a.Tiles[0].Reports.Items[0].WhatVerbatim != "" || a.Tiles[0].Reports.Items[0].What != nil {
		t.Errorf("a code in a title %+v", a.Tiles[0].Reports.Items[0])
	}
	f.reports[1].Title = title
	// A failed lookup costs the names; without the location-code list no exit is linked.
	f.nearErr = errors.New("boom")
	a, _ = s.Now(ctx, key("commercial", site, "autobahn"), []live.Topic{live.Reports})
	if r := a.Tiles[0]; r.Outcome != live.OutcomeOK || *r.Reports.Items[0].Place.Why != live.WhyLookupUnavailable || len(r.Reports.Items[1].Place.ExitSlugs) != 0 ||
		!slices.Equal(r.Sources, []string{"autobahn"}) || !slices.Equal(r.Missing, []string{"roadworks_bast", "ald_14d", "bab_messages", "nms_events", "bast_lcl"}) {
		t.Errorf("without names %+v", r)
	}
	f.junctionErr = errors.New("boom")
	if a, _ = s.Now(ctx, key("commercial", site, "autobahn", "bast_lcl"), []live.Topic{live.Reports}); a.Tiles[0].Outcome != live.OutcomeUnavailable {
		t.Errorf("a failed junction read %+v", a.Tiles[0])
	}
	if a, _ = s.Now(ctx, key("commercial", site, "bast_lcl"), []live.Topic{live.Reports}); a.Tiles[0].Outcome != live.OutcomeWithheld {
		t.Errorf("withheld %+v", a.Tiles[0])
	}
	f.reports = nil
	if a, _ = s.Now(ctx, key("commercial", site, "autobahn"), []live.Topic{live.Reports}); a.Tiles[0].Outcome != live.OutcomeEmpty {
		t.Errorf("empty %+v", a.Tiles[0])
	}
	f.reportErr = context.DeadlineExceeded
	if a, _ = s.Now(ctx, key("commercial", site, "autobahn"), []live.Topic{live.Reports}); a.Tiles[0].Outcome != live.OutcomeTimeout {
		t.Errorf("timeout %+v", a.Tiles[0])
	}
}
