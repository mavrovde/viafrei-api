package features_test

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// cityFake is the port to the city reads: what each answers and was asked.
type cityFake struct {
	mu       sync.Mutex // the states and the counts are read side by side
	states   []roads.CityState
	counts   roads.CountsRead
	past     []roads.CountPast
	near     roads.ContextNear
	coaches  transit.CoachRead
	err      map[string]error
	land     string
	gotFams  map[string][]string
	gotKind  string
	gotHour  int
	gotPast  []pastAsk
	gotNow   time.Time
	gotNear  roads.ContextQuery
	gotCoach transit.CoachQuery
}

type pastAsk struct {
	sites  []int64
	starts int
	length time.Duration
}

func (c *cityFake) asked(name string, fams []string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.gotFams == nil {
		c.gotFams = map[string][]string{}
	}
	c.gotFams[name] = fams
	return c.err[name]
}

func (c *cityFake) CityStates(_ context.Context, q roads.CityTrafficQuery, fams []string) ([]roads.CityState, error) {
	return c.states, c.asked("states", fams)
}

func (c *cityFake) CityCounts(_ context.Context, q roads.CityTrafficQuery, kind string, hour int, fams []string) (roads.CountsRead, error) {
	c.gotKind, c.gotHour = kind, hour
	return c.counts, c.asked("counts", fams)
}

func (c *cityFake) CityCountsPast(_ context.Context, sites []int64, starts []time.Time, length time.Duration, fams []string) ([]roads.CountPast, error) {
	c.gotPast = append(c.gotPast, pastAsk{sites, len(starts), length})
	return c.past, c.asked("past", fams)
}

func (c *cityFake) LandsAt(_ context.Context, at []geo.Point) ([]string, error) {
	return []string{c.land}, c.asked("land", nil)
}

func (c *cityFake) RoadContext(_ context.Context, q roads.ContextQuery, fams []string) (roads.ContextNear, error) {
	c.gotNow, c.gotNear = q.Now, q
	return c.near, c.asked("context", fams)
}

func (c *cityFake) CoachDepartures(_ context.Context, q transit.CoachQuery, fams []string) (transit.CoachRead, error) {
	c.gotCoach = q
	return c.coaches, c.asked("coaches", fams)
}

// cityClock is a Wednesday, 07:40 in Berlin.
var cityClock = time.Date(2026, 12, 23, 6, 40, 0, 0, time.UTC)

func cityRegister() []access.Terms {
	term := func(family, domain string) access.Terms {
		t := register[0]
		t.Family, t.Domain = family, domain
		return t
	}
	return []access.Terms{term("state", "roads"), term("sites", "roads"), term("counts", "roads"), term("bays", "parking"), term("flix", "transit"), term("flix-rt", "transit"), term("flix-times", "transit")}
}

func cityService(c *cityFake) *features.Service {
	return features.New(features.Repositories{Register: &fake{reg: cityRegister()}, CityTraffic: c, RoadContext: c, Coaches: c},
		features.Settings{Language: "en", PartDeadline: time.Second}, func() time.Time { return cityClock })
}

var cityKey = key("commercial", []access.Scope{"roads", "transit"}, "state", "sites", "counts", "bays", "flix", "flix-rt", "flix-times")

var citySettings = roads.CityTrafficSettings{StateMaxAge: 30 * time.Minute, CountMaxAge: 45 * time.Minute, HistoryDays: 14, MinDays: 2, ProfileMonths: 24}

func TestCityTrafficComparesEachSectionWithItsOwnPast(t *testing.T) {
	req.Covers(t, "FR-ROAD-001")
	start := time.Date(2026, 12, 23, 6, 15, 0, 0, time.UTC)
	site := func(id int64, section string, start time.Time, length time.Duration) roads.CountSite {
		return roads.CountSite{ID: id, Family: "sites", Section: section, Whole: true, Count: &roads.SiteCount{Family: "counts", Start: start, End: start.Add(length), Vehicles: 50}}
	}
	quarter := 15 * time.Minute
	silent := site(4, "a", start.Add(-quarter), quarter) // of the section, not of its newest interval
	c := &cityFake{land: "02", states: []roads.CityState{{Family: "state", MeasuredAt: cityClock}},
		counts: roads.CountsRead{Sections: 7, Sites: []roads.CountSite{site(1, "a", start, quarter), silent, site(2, "b", start, quarter), site(3, "c", start.Add(-45*time.Minute), time.Hour), {ID: 5, Family: "sites", Section: "d"}}},
		past:   []roads.CountPast{{Family: "bays", Site: 1, Start: start.AddDate(0, 0, -1), Vehicles: 100}, {Family: "bays", Site: 1, Start: start.AddDate(0, 0, -2), Vehicles: 100}, {Family: "bays", Site: 2, Start: start.AddDate(0, 0, -1), Vehicles: 100}}}
	a, err := cityService(c).CityTraffic(context.Background(), cityKey, roads.CityTrafficQuery{Set: citySettings})
	if err != nil {
		t.Fatal(err)
	}
	if c.gotKind != "workday" || c.gotHour != 7 || a.SectionsTotal != 7 || len(a.Counts) != 4 || len(a.States) != 1 {
		t.Fatalf("%q %d %+v", c.gotKind, c.gotHour, a)
	}
	// one read per interval length, each start asked once; the hour's own
	// start (06:30 Berlin) on the same nine workdays
	if len(c.gotPast) != 2 || !slices.Equal(c.gotPast[0].sites, []int64{1, 2}) || c.gotPast[0].starts != 10 || c.gotPast[0].length != quarter ||
		!slices.Equal(c.gotPast[1].sites, []int64{3}) || c.gotPast[1].length != time.Hour {
		t.Fatalf("past %+v", c.gotPast)
	}
	if u := a.Counts[0].Usual; u == nil || *u.Vehicles != 100 || !u.HolidaysKnown || *a.Counts[0].Percent != 50 || a.Counts[1].Usual != nil || a.Counts[3].UsualWhy != roads.UsualTooOld {
		t.Fatalf("usual %+v", a.Counts)
	}
	if got := names(a.Meta.Families); !slices.Equal(got, []string{"bays", "counts", "sites", "state"}) {
		t.Errorf("credited %v", got)
	}
	if fams := c.gotFams["states"]; !slices.Equal(fams, []string{"counts", "sites", "state"}) || !slices.Equal(c.gotFams["past"], fams) {
		t.Errorf("read %v", c.gotFams)
	}
	if !a.ChangesAt.Equal(time.Date(2026, 12, 23, 7, 0, 0, 0, time.UTC)) || !a.Meta.At.Equal(cityClock) {
		t.Errorf("changes %s", a.ChangesAt)
	}
}

func TestCityTrafficWithNothingCreditsNone(t *testing.T) {
	req.Covers(t, "FR-ROAD-001")
	c := &cityFake{}
	a, err := cityService(c).CityTraffic(context.Background(), cityKey, roads.CityTrafficQuery{Set: citySettings})
	if err != nil || len(a.Meta.Families) != 0 || len(a.Counts) != 0 || len(c.gotPast) != 0 {
		t.Fatalf("%+v %v", a, err)
	}
	// No earlier day in reach: nothing is asked.
	set := citySettings
	set.HistoryDays = 0
	c.counts.Sites = []roads.CountSite{{ID: 1, Family: "sites", Count: &roads.SiteCount{Family: "counts", Start: cityClock.Add(-time.Hour), End: cityClock}}}
	if a, err = cityService(c).CityTraffic(context.Background(), cityKey, roads.CityTrafficQuery{Set: set}); err != nil || len(c.gotPast) != 0 || a.Counts[0].UsualWhy != roads.UsualTooLittleHistory {
		t.Fatalf("no history: %+v %v", a, err)
	}
}

func TestCityTrafficFailsWithAnyOfItsReads(t *testing.T) {
	req.Covers(t, "FR-ROAD-001")
	for _, part := range []string{"states", "land", "counts", "past"} {
		c := &cityFake{err: map[string]error{part: errStore}, counts: roads.CountsRead{Sites: []roads.CountSite{{ID: 1, Family: "sites", Count: &roads.SiteCount{Family: "counts", Start: cityClock.Add(-time.Hour), End: cityClock}}}}}
		if _, err := cityService(c).CityTraffic(context.Background(), cityKey, roads.CityTrafficQuery{Set: citySettings}); !errors.Is(err, errStore) {
			t.Errorf("%s: %v", part, err)
		}
	}
}

func TestRoadContextCreditsWhatItLists(t *testing.T) {
	req.Covers(t, "FR-ROAD-001")
	c := &cityFake{near: roads.ContextNear{Rows: []roads.ContextEntry{{Kind: "loading_zone", Family: "bays", Total: 4}, {Kind: "loading_zone", Family: "bays", Total: 4}},
		Cameras: []roads.TrafficCamera{{ID: "1", Family: "sites"}}, CamerasTotal: 3}}
	a, err := cityService(c).RoadContext(context.Background(), cityKey, roads.ContextQuery{Limit: 5})
	if err != nil || len(a.Groups) != 1 || a.Groups[0].Total != 4 || len(a.Groups[0].Items) != 2 || a.CamerasTotal != 3 || len(a.Cameras) != 1 || !c.gotNow.Equal(cityClock) {
		t.Fatalf("%+v %v", a, err)
	}
	if !slices.Equal(names(a.Meta.Families), []string{"bays", "sites"}) {
		t.Errorf("credited %v", names(a.Meta.Families))
	}
	// the roads and the parking families are read
	if !slices.Equal(c.gotFams["context"], []string{"bays", "counts", "sites", "state"}) {
		t.Errorf("read %v", c.gotFams["context"])
	}
	c.err = map[string]error{"context": errStore}
	if _, err = cityService(c).RoadContext(context.Background(), cityKey, roads.ContextQuery{}); !errors.Is(err, errStore) {
		t.Errorf("%v", err)
	}
}

func TestCoachDeparturesCreditTimetableAndPrediction(t *testing.T) {
	req.Covers(t, "FR-TRANSIT-004")
	c := &cityFake{coaches: transit.CoachRead{Predicting: []string{"flix-rt"}, Departures: []transit.CoachDeparture{{Family: "flix", Timetable: []string{"flix-times", "flix"}}}}}
	s := cityService(c)
	a, err := s.CoachDepartures(context.Background(), cityKey, transit.CoachQuery{Limit: 5})
	if err != nil || len(a.Departures) != 1 || !slices.Equal(names(a.Meta.Families), []string{"flix", "flix-times"}) || !c.gotCoach.Now.Equal(cityClock) || !slices.Equal(c.gotFams["coaches"], []string{"flix", "flix-rt", "flix-times"}) {
		t.Fatalf("%+v %v %v", a, err, c.gotFams)
	}
	// the predictions' family is read though none is stated
	if want := []string{"flix", "flix-rt", "flix-times"}; !slices.Equal(a.Read, want) {
		t.Errorf("read %v, want %v", a.Read, want)
	}
	c.coaches.Departures = append(c.coaches.Departures, transit.CoachDeparture{Family: "flix", RealtimeFamily: "flix-rt"})
	if a, err = s.CoachDepartures(context.Background(), cityKey, transit.CoachQuery{}); err != nil || !slices.Equal(names(a.Meta.Families), []string{"flix", "flix-rt", "flix-times"}) {
		t.Fatalf("predicted: %v %v", names(a.Meta.Families), err)
	}
	c.err = map[string]error{"coaches": errStore}
	if _, err = s.CoachDepartures(context.Background(), cityKey, transit.CoachQuery{}); !errors.Is(err, errStore) {
		t.Errorf("%v", err)
	}
}

func TestParkingForecastsStandBesideTheirSites(t *testing.T) {
	req.Covers(t, "FR-PARK-001")
	f := &fake{reg: append(slices.Clone(register), access.Terms{Family: "p3", Domain: "parking", UseClasses: register[0].UseClasses, Version: "v1"}), parks: []parking.Site{{ID: "p:1", Family: "p1"}, {ID: "p:2", Family: "p1"}},
		forecast: []parking.ForecastRow{{Site: "p:2", Family: "p3", Class: "red", FromHour: 6, ToHour: 20, ValidFrom: "2024-12-01"}, {Site: "p:2", Family: "p3", Class: "green", FromHour: 20, ToHour: 6, ValidFrom: "2024-12-01"}}}
	k := key("commercial", []access.Scope{"parking"}, "p1", "p3")
	a, err := service(f, nil).Parking(context.Background(), k, parking.Query{Limit: 5, Forecast: true})
	if err != nil {
		t.Fatal(err)
	}
	if a.Around == nil || len(a.Around.Forecasts) != 2 || a.Around.Forecasts[0] != nil || a.Around.Forecasts[1] == nil || !slices.Equal(names(a.Families), []string{"p1", "p3"}) {
		t.Fatalf("%+v credited %v", a.Around, names(a.Families))
	}
	day, _ := parking.ForecastDay(now)
	if want := []string{"p:1", "p:2", day, "p1+p3", now.Format(time.RFC3339)}; !slices.Equal(f.gotForecast, want) {
		t.Errorf("asked %v, want %v", f.gotForecast, want)
	}
	// not asked, or nothing listed: not read
	f.gotForecast = nil
	if a, err = service(f, nil).Parking(context.Background(), k, parking.Query{Limit: 5}); err != nil || f.gotForecast != nil || a.Around != nil {
		t.Fatalf("not asked: %v %v %v", f.gotForecast, a.Around, err)
	}
	if _, err = service(&fake{}, nil).Parking(context.Background(), k, parking.Query{Limit: 5, Forecast: true}); err != nil {
		t.Fatal(err)
	}
	f.forecastErr = errStore
	// a forecast not read costs the list nothing, with a deadline or without
	bounded, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	for _, ctx := range []context.Context{context.Background(), bounded} {
		if a, err = service(f, nil).Parking(ctx, k, parking.Query{Limit: 5, Forecast: true}); err != nil || len(a.Items) != 2 || !a.Around.ForecastUnread || a.Around.Forecasts != nil || !slices.Equal(names(a.Families), []string{"p1"}) {
			t.Errorf("store: %v %+v", err, a.Around)
		}
	}
	// a family the key may not read is never answered
	f.forecastErr = nil
	for i := range f.forecast {
		f.forecast[i].Family = "e1"
	}
	if _, err = service(f, nil).Parking(context.Background(), k, parking.Query{Limit: 5, Forecast: true}); !errors.Is(err, features.ErrGateViolation) {
		t.Errorf("gate: %v", err)
	}
}
