package features_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/weather"
)

// motorwaysFake is the motorway page's reads beside its conditions.
type motorwaysFake struct {
	rows        []roads.TimelineRow
	err         error
	gotRoad     string
	gotFrom     time.Time
	gotUntil    time.Time
	timelineHit int
	warnings    roads.RoadWarnings
	gotFams     []string
	gotNow      time.Time
	gotLimit    int
	warningsHit int
}

func (m *motorwaysFake) MotorwayWarnings(_ context.Context, road string, fams []string, at, until time.Time, limit int) (roads.RoadWarnings, error) {
	m.warningsHit++
	m.gotRoad, m.gotFams, m.gotNow, m.gotUntil, m.gotLimit = road, fams, at, until, limit
	return m.warnings, m.err
}

func (m *motorwaysFake) Timeline(_ context.Context, road string, from, until time.Time) ([]roads.TimelineRow, error) {
	m.timelineHit++
	m.gotRoad, m.gotFrom, m.gotUntil = road, from, until
	return m.rows, m.err
}

// motorwayRegister holds the road operator's family beside a roads family.
var motorwayRegister = []access.Terms{
	{Family: roads.MotorwayFamily, Domain: "roads", UseClasses: all, Version: "v1"},
	{Family: "r1", Domain: "roads", UseClasses: all, Version: "v1"},
	{Family: features.CorridorFamily, Domain: "roads", UseClasses: all, Version: "v1"},
	{Family: "w1", Domain: "weather", UseClasses: all, Version: "v1"},
	{Family: "w_en", Domain: "weather", UseClasses: all, Version: "v1"},
}

func motorwayViews(r *roadFake, m *motorwaysFake) *features.Service {
	if r.fake == nil {
		r.fake = &fake{}
	}
	r.reg = motorwayRegister
	return features.New(features.Repositories{Register: r, Roads: r, Motorways: m}, features.Settings{Language: "en", MotorwayLookAhead: 12 * time.Hour}, func() time.Time { return now })
}

func TestTheTimelineReadsTodaysLedgerOfTheRoadOperator(t *testing.T) {
	r, m := &roadFake{road: roads.Road{Ref: "A3"}}, &motorwaysFake{}
	s := motorwayViews(r, m)
	ctx := context.Background()
	start, _ := roads.TimelineBounds(now)
	m.rows = []roads.TimelineRow{{Start: start, Titles: []string{"A3 | Stau"}, Subtitles: []string{"Köln -> Frankfurt"}}}
	k := key("commercial", []access.Scope{"roads"}, roads.MotorwayFamily, "r1")
	a, err := s.MotorwayTimeline(ctx, k, "A3")
	if err != nil || m.gotRoad != "A3" || !m.gotFrom.Equal(start) || !m.gotUntil.Equal(now) {
		t.Fatalf("asked %+v: %v", m, err)
	}
	if a.Road != "A3" || !a.Hours[0].Observed || a.Hours[0].Jams != 1 || len(a.Meta.Families) != 1 || a.Meta.Families[0].Source.Family != roads.MotorwayFamily {
		t.Fatalf("answer %+v", a)
	}
	// a key that may not read the operator's events reads no hour, and credits none
	m.timelineHit = 0
	a, err = s.MotorwayTimeline(ctx, key("commercial", []access.Scope{"roads"}, "r1"), "A3")
	if err != nil || m.timelineHit != 0 || len(a.Meta.Families) != 0 || slices.ContainsFunc(a.Hours, func(h roads.TimelineHour) bool { return h.Observed }) {
		t.Fatalf("not permitted: %+v %v", a, err)
	}
	m.err = errStore
	if _, err = s.MotorwayTimeline(ctx, k, "A3"); !errors.Is(err, errStore) {
		t.Fatalf("store: %v", err)
	}
	r.roadErr = roads.ErrUnknownRoad
	if _, err = s.MotorwayTimeline(ctx, k, "A999"); !errors.Is(err, roads.ErrUnknownRoad) {
		t.Fatalf("unknown road: %v", err)
	}
}

func TestTheWeatherCardListsTheWarningsOnTheRoadWithTheirStretch(t *testing.T) {
	r, m := &roadFake{road: roads.Road{Ref: "A3"}}, &motorwaysFake{}
	s := motorwayViews(r, m)
	ctx := context.Background()
	en := "Frost"
	m.warnings = roads.RoadWarnings{Exits: exitsOf3(), Warnings: []roads.RoadWarning{
		{Warning: weather.Warning{ID: "dwd:1", Family: "w1", English: &weather.Text{Family: "w_en", Headline: &en}},
			Points: []geo.Point{{Lat: 50.2, Lon: 8.0}, {Lat: 50.0, Lon: 8.0}}},
	}}
	k := key("commercial", []access.Scope{"weather", "roads"}, "w1", "w_en", features.CorridorFamily)
	a, err := s.MotorwayWeather(ctx, k, "a3")
	if err != nil || m.gotRoad != "A3" || !m.gotNow.Equal(now) || !m.gotUntil.Equal(now.Add(12*time.Hour)) || m.gotLimit != 20 || !slices.Equal(m.gotFams, []string{"w1", "w_en"}) {
		t.Fatalf("asked %+v: %v", m, err)
	}
	if a.Road != "A3" || len(a.Warnings) != 1 || a.Warnings[0].From.ID != "j1" || a.Warnings[0].To.ID != "j3" || !slices.Equal(famNames(a.Meta.Families), []string{features.CorridorFamily, "w1", "w_en"}) {
		t.Fatalf("answer %+v, families %v", a, famNames(a.Meta.Families))
	}
	// a key that may not read the junctions' register reads no stretch, and credits none
	a, err = s.MotorwayWeather(ctx, key("commercial", []access.Scope{"weather"}, "w1", "w_en"), "A3")
	if err != nil || a.Warnings[0].From != nil || a.Warnings[0].At == nil || slices.Contains(famNames(a.Meta.Families), features.CorridorFamily) {
		t.Fatalf("no register: %+v %v", a, err)
	}
	// a quiet road: the weather families stand in the provenance
	m.warnings = roads.RoadWarnings{}
	a, err = s.MotorwayWeather(ctx, k, "A3")
	if err != nil || len(a.Warnings) != 0 || !slices.Equal(famNames(a.Meta.Families), []string{"w1", "w_en"}) {
		t.Fatalf("quiet: %+v %v", famNames(a.Meta.Families), err)
	}
	m.err = errStore
	if _, err = s.MotorwayWeather(ctx, k, "A3"); !errors.Is(err, errStore) {
		t.Fatalf("store: %v", err)
	}
	m.err, r.roadErr = nil, roads.ErrUnknownRoad
	if _, err = s.MotorwayWeather(ctx, k, "A999"); !errors.Is(err, roads.ErrUnknownRoad) {
		t.Fatalf("unknown road: %v", err)
	}
}

// exitsOf3 are three junctions about 11 km apart on one meridian.
func exitsOf3() []roads.Junction {
	return []roads.Junction{{ID: "j1", Lat: 50.0, Lon: 8.0}, {ID: "j2", Lat: 50.1, Lon: 8.0}, {ID: "j3", Lat: 50.2, Lon: 8.0}}
}

func famNames(fs []provenance.Family) []string {
	out := make([]string, len(fs))
	for i, f := range fs {
		out[i] = f.Source.Family
	}
	slices.Sort(out)
	return out
}
