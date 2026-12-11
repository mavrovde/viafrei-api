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
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/weather"
)

// motorwaysFake is the motorway page's reads beside its conditions.
type motorwaysFake struct {
	// pages answers JunctionPages, failing with pagesErr when it is set;
	// gotJunctions and gotPageFams are what it was asked.
	pages        map[roads.JunctionRef]roads.Page
	pagesErr     error
	gotJunctions []roads.JunctionRef
	gotPageFams  roads.Families
	rows         []roads.TimelineRow
	land         roads.LandJamHours
	gotReach     float64
	err          error
	gotRoad      string
	gotFrom      time.Time
	gotUntil     time.Time
	timelineHit  int
	warnings     roads.RoadWarnings
	gotFams      []string
	gotNow       time.Time
	gotLimit     int
	warningsHit  int
	roadWeather  roads.RoadWeatherRead
	// roadWeatherErr, when set, fails MotorwayRoadWeather alone.
	roadWeatherErr error
	gotRWFrom      time.Time
	gotOldest      time.Time
	crossings      roads.CrossingsRead
	crossingsErr   error
	// webcamsPanic, when set, is what MotorwayWebcams panics with.
	webcamsPanic any
	// keptAt, when set, is the kept read the crossings and the towns are
	// answered from (provenance.NoteKeptRead).
	keptAt       time.Time
	along        roads.AlongRead
	alongHit     int
	gotWeather   []string
	crossingsHit int
	plans        roads.MotorwayPlansRead
	gotPlace     bool
	webcams      roads.WebcamsRead
	webcamsErr   error
	webcamsWait  bool
	messages     roads.MessagesRead
	messagesErr  error
	messagesWait bool
	messagesHit  int
	gotMsgFams   []string
	gotMsgRoad   string
	gotMsgAt     time.Time
	context      roads.ContextRead
	contextErr   error
	contextWait  bool
	contextHit   int
	gotCtxFams   []string
	gotCtxRoad   string
	gotCtxAt     time.Time
	lorry        roads.LorryRead
	lorryErr     error
	lorryWait    bool
	lorryHit     int
	gotLorryFams []string
	exit         roads.ExitRead
	exitErr      error
	gotExit      []any
	ix           []roads.InterchangePoint
	ixErr        error
	gotIx        []any
}

func (m *motorwaysFake) MotorwayInterchange(_ context.Context, road string, code int) ([]roads.InterchangePoint, error) {
	m.gotIx = append(m.gotIx, road, code)
	return m.ix, m.ixErr
}

func (m *motorwaysFake) MotorwayExit(_ context.Context, road string, at time.Time, fresh time.Duration, live bool) (roads.ExitRead, error) {
	m.gotExit = []any{road, at, fresh, live}
	return m.exit, m.exitErr
}

func (m *motorwaysFake) MotorwayLorry(ctx context.Context, road string, families []string) (roads.LorryRead, error) {
	m.gotLorryFams = families
	m.lorryHit++
	if m.lorryWait {
		<-ctx.Done()
		return roads.LorryRead{}, ctx.Err()
	}
	return m.lorry, m.lorryErr
}

func (m *motorwaysFake) MotorwayContext(ctx context.Context, road string, families []string, at time.Time) (roads.ContextRead, error) {
	m.gotCtxRoad, m.gotCtxFams, m.gotCtxAt = road, families, at
	m.contextHit++
	if m.contextWait {
		<-ctx.Done()
		return roads.ContextRead{}, ctx.Err()
	}
	return m.context, m.contextErr
}

func (m *motorwaysFake) MotorwayMessages(ctx context.Context, road string, families []string, at time.Time) (roads.MessagesRead, error) {
	m.gotMsgRoad, m.gotMsgFams, m.gotMsgAt = road, families, at
	m.messagesHit++
	if m.messagesWait {
		<-ctx.Done()
		return roads.MessagesRead{}, ctx.Err()
	}
	return m.messages, m.messagesErr
}

func (m *motorwaysFake) MotorwayWebcams(ctx context.Context, road string) (roads.WebcamsRead, error) {
	m.gotRoad = road
	if m.webcamsPanic != nil {
		panic(m.webcamsPanic)
	}
	if m.webcamsWait {
		<-ctx.Done()
		return roads.WebcamsRead{}, ctx.Err()
	}
	return m.webcams, m.webcamsErr
}

func (m *motorwaysFake) MotorwayRoadWeather(_ context.Context, road string, fams []string, at, from, until, oldest time.Time) (roads.RoadWeatherRead, error) {
	m.gotOldest = oldest
	m.gotRoad, m.gotFams, m.gotNow, m.gotRWFrom, m.gotUntil = road, fams, at, from, until
	if m.roadWeatherErr != nil {
		return roads.RoadWeatherRead{}, m.roadWeatherErr
	}
	return m.roadWeather, m.err
}

func (m *motorwaysFake) MotorwayWarnings(_ context.Context, road string, fams []string, at, until time.Time, limit int) (roads.RoadWarnings, error) {
	m.warningsHit++
	m.gotRoad, m.gotFams, m.gotNow, m.gotUntil, m.gotLimit = road, fams, at, until, limit
	return m.warnings, m.err
}

func (m *motorwaysFake) MotorwayCrossings(ctx context.Context, road string, fams roads.Families, at time.Time) (roads.CrossingsRead, error) {
	m.crossingsHit++
	provenance.NoteKeptRead(ctx, m.keptAt)
	m.gotRoad, m.gotFams, m.gotWeather, m.gotNow = road, fams.Roads, fams.Weather, at
	if m.crossingsErr != nil {
		return roads.CrossingsRead{}, m.crossingsErr
	}
	return m.crossings, m.err
}

func (m *motorwaysFake) MotorwayPlans(_ context.Context, road string, fams []string, at time.Time, place bool) (roads.MotorwayPlansRead, error) {
	m.gotRoad, m.gotFams, m.gotNow, m.gotPlace = road, fams, at, place
	return m.plans, m.err
}

func (m *motorwaysFake) MotorwayPlaces(ctx context.Context, road string, fams roads.Families, at time.Time) (roads.AlongRead, error) {
	m.alongHit++
	provenance.NoteKeptRead(ctx, m.keptAt)
	m.gotRoad, m.gotFams, m.gotWeather, m.gotNow = road, fams.Roads, fams.Weather, at
	return m.along, m.err
}

// PlaceNeighbours is neighboursFake's (neighbours_test.go): the motorway
// views read no town.
func (m *motorwaysFake) PlaceNeighbours(context.Context, places.Place, roads.NeighboursQuery, bool, roads.Families, time.Time) (roads.NeighboursRead, error) {
	return roads.NeighboursRead{}, errors.New("no town read here")
}

// JunctionPages answers pages (nearby_motorways_test.go).
func (m *motorwaysFake) JunctionPages(_ context.Context, junctions []roads.JunctionRef, fams roads.Families, _ time.Time) (map[roads.JunctionRef]roads.Page, error) {
	m.gotJunctions, m.gotPageFams = junctions, fams
	return m.pages, m.pagesErr
}

func (m *motorwaysFake) LandJamHours(_ context.Context, until time.Time, reach float64) (roads.LandJamHours, error) {
	m.timelineHit++
	m.gotUntil, m.gotReach = until, reach
	return m.land, m.err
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
	{Family: "rw", Domain: "weather", UseClasses: all, Version: "v1"},
	{Family: "rw_f", Domain: "weather", UseClasses: all, Version: "v1"},
}

func motorwayViews(r *roadFake, m *motorwaysFake) *features.Service {
	if r.fake == nil {
		r.fake = &fake{}
	}
	r.reg = motorwayRegister
	return features.New(features.Repositories{Register: r, Roads: r, Motorways: m}, features.Settings{Language: "en", MotorwayLookAhead: 12 * time.Hour,
		Road: features.RoadReach{Current: time.Hour, LookAhead: 24 * time.Hour}, MotorwayRuns: roads.RoadWeatherRuns{Stale: 4 * time.Hour, Unavailable: 24 * time.Hour}}, func() time.Time { return now })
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

// A Land's day reads today's ledger with every jam placed, lists the
// Land's, and credits the operator and the gazetteer that placed them; a
// key that may not read either reads no hour.
func TestTheLandTimelineReadsTodaysLedgerPlacedInTheLand(t *testing.T) {
	r, m := &roadFake{}, &motorwaysFake{}
	s := motorwayViews(r, m)
	r.reg = append(slices.Clone(motorwayRegister), access.Terms{Family: places.KreisFamily, Domain: "places", UseClasses: all, Version: "v1"})
	ctx := context.Background()
	start, _ := roads.TimelineBounds(now)
	m.land = roads.LandJamHours{Swept: []time.Time{start}, Jams: []roads.LandJam{
		{Start: start, Road: "A9", Title: "A9 | Stau", Land: "16"}, {Start: start, Road: "A8", Title: "A8 | Stau", Land: "09"}}}
	k := key("commercial", []access.Scope{"roads", "places"}, roads.MotorwayFamily, places.KreisFamily, "r1")
	a, err := s.StateTimeline(ctx, k, "16")
	if err != nil || !m.gotUntil.Equal(now) || m.gotReach != features.LandTownReachM {
		t.Fatalf("asked %+v: %v", m, err)
	}
	if a.Road != "16" || !a.Hours[0].Observed || a.Hours[0].Jams != 1 || a.Hours[0].Items[0].Headline != "A9 | Stau" ||
		!slices.Equal(names(a.Meta.Families), []string{roads.MotorwayFamily, places.KreisFamily}) {
		t.Fatalf("answer %+v %v", a, names(a.Meta.Families))
	}
	// a key that may not read the operator's events reads no hour, the
	// family withheld (partial, named in the warnings)
	m.timelineHit = 0
	a, err = s.StateTimeline(ctx, key("commercial", []access.Scope{"roads", "places"}, places.KreisFamily, "r1"), "16")
	if err != nil || m.timelineHit != 0 || len(a.Meta.Families) != 0 || !a.Meta.Partial || slices.ContainsFunc(a.Hours, func(h roads.TimelineHour) bool { return h.Observed }) {
		t.Fatalf("without the operator: %+v %v", a, err)
	}
	// one that may not read the gazetteer that places the jams is refused,
	// as the Land's facts are
	if _, err = s.StateTimeline(ctx, key("commercial", []access.Scope{"roads", "places"}, roads.MotorwayFamily, "r1"), "16"); !errors.Is(err, access.ErrNonePermitted) || m.timelineHit != 0 {
		t.Fatalf("without the gazetteer: %v", err)
	}
	if _, err = s.StateTimeline(ctx, k, "17"); !errors.Is(err, features.ErrUnknownLand) {
		t.Fatalf("no Land: %v", err)
	}
	m.err = errStore
	if _, err = s.StateTimeline(ctx, k, "16"); !errors.Is(err, errStore) {
		t.Fatalf("store: %v", err)
	}
	r.regErr = errStore
	if _, err = s.StateTimeline(ctx, k, "16"); !errors.Is(err, errStore) {
		t.Fatalf("register: %v", err)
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

// rwOn is a road-weather station of the families rw and rw_f at lat on
// lon 8, distance m, with an hour an hour from now of a run an hour ago.
func rwOn(id string, lat float64, m int) weather.RoadStation {
	return weather.RoadStation{ID: id, Name: id, Family: "rw", ForecastFamily: "rw_f", Location: geo.Point{Lat: lat, Lon: 8.0}, DistanceM: m,
		Hours: []weather.RoadHour{{ValidAt: now.Add(time.Hour), RunAt: now.Add(-time.Hour)}}}
}

func TestTheRoadWeatherCardListsTheStationsAlongTheRoadByJunction(t *testing.T) {
	r, m := &roadFake{road: roads.Road{Ref: "A3"}}, &motorwaysFake{}
	s := motorwayViews(r, m)
	ctx := context.Background()
	m.roadWeather = roads.RoadWeatherRead{Exits: exitsOf3(), Stations: []weather.RoadStation{rwOn("s1", 50.2, 10), rwOn("s2", 50.0, 20)}}
	k := key("commercial", []access.Scope{"weather", "roads"}, "rw", "rw_f", "w1", features.CorridorFamily)
	a, err := s.MotorwayRoadWeather(ctx, k, "a3")
	if err != nil || m.gotRoad != "A3" || !m.gotNow.Equal(now) || !m.gotRWFrom.Equal(now.Add(-time.Hour)) || !m.gotUntil.Equal(now.Add(24*time.Hour)) || !m.gotOldest.Equal(now.Add(-24*time.Hour)) ||
		!slices.Equal(m.gotFams, []string{"rw", "rw_f", "w1"}) {
		t.Fatalf("asked %+v: %v", m, err)
	}
	if a.Road != "A3" || len(a.Stations) != 2 || a.Stations[0].ID != "s2" || a.Stations[0].Junction.ID != "j1" || a.RunAt == nil ||
		!slices.Equal(famNames(a.Meta.Families), []string{features.CorridorFamily, "rw", "rw_f"}) {
		t.Fatalf("answer %+v, families %v", a, famNames(a.Meta.Families))
	}
	// a key that may not read the junctions' register places none, and credits none
	a, err = s.MotorwayRoadWeather(ctx, key("commercial", []access.Scope{"weather"}, "rw", "rw_f"), "A3")
	if err != nil || len(a.Stations) != 2 || a.Stations[0].Junction != nil || slices.Contains(famNames(a.Meta.Families), features.CorridorFamily) {
		t.Fatalf("no register: %+v %v", a, err)
	}
	// nothing along the road: nothing credited, as the page states nothing
	m.roadWeather = roads.RoadWeatherRead{}
	a, err = s.MotorwayRoadWeather(ctx, k, "A3")
	if err != nil || len(a.Stations) != 0 || len(a.Meta.Families) != 0 {
		t.Fatalf("quiet: %+v %v", famNames(a.Meta.Families), err)
	}
	m.err = errStore
	if _, err = s.MotorwayRoadWeather(ctx, k, "A3"); !errors.Is(err, errStore) {
		t.Fatalf("store: %v", err)
	}
	m.err, r.roadErr = nil, roads.ErrUnknownRoad
	if _, err = s.MotorwayRoadWeather(ctx, k, "A999"); !errors.Is(err, roads.ErrUnknownRoad) {
		t.Fatalf("unknown road: %v", err)
	}
}

// crossingsOf3 is one interchange of the A3 meeting the A5 at its named
// point 7 and the A66 at an unnamed point 8.
func crossingsOf3() roads.CrossingsRead {
	km := 12.5
	return roads.CrossingsRead{
		Crossings: []roads.Crossing{{Junction: roads.Junction{ID: "58:1:1", Name: "Frankfurter Kreuz"}, Km: &km, Roads: []roads.CrossingRoad{
			{Road: "A5", Code: 7, At: roads.Junction{ID: "58:1:7", Name: "Frankfurter Kreuz"}},
			{Road: "A66", Code: 8, At: roads.Junction{ID: "58:1:8"}},
		}}},
		Pages: map[roads.JunctionRef]roads.Page{{Road: "A5", Code: 7}: {Messages: []roads.Message{msg(roads.KindClosure, "Vollsperrung")}}},
	}
}

func TestTheCrossingsCardLightsEachMeetingMotorwayAtItsOwnPoint(t *testing.T) {
	r, m := &roadFake{road: roads.Road{Ref: "A3"}}, &motorwaysFake{crossings: crossingsOf3()}
	s := motorwayViews(r, m)
	ctx := context.Background()
	k := key("commercial", []access.Scope{"weather", "roads"}, roads.MotorwayFamily, "r1", "w1", features.CorridorFamily)
	a, err := s.MotorwayCrossings(ctx, k, "a3")
	if err != nil || m.gotRoad != "A3" || !m.gotNow.Equal(now) || !slices.Equal(m.gotFams, []string{roads.MotorwayFamily, features.CorridorFamily, "r1"}) || !slices.Equal(m.gotWeather, []string{"w1"}) {
		t.Fatalf("asked %+v: %v", m, err)
	}
	if a.Road != "A3" || len(a.Crossings) != 1 || *a.Crossings[0].Km != 12.5 || a.Meta.Partial || !a.Meta.At.Equal(now) {
		t.Fatalf("answer %+v", a)
	}
	five, six := a.Crossings[0].Roads[0], a.Crossings[0].Roads[1]
	if five.Lamp == nil || *five.Lamp != roads.LampRed || six.Lamp != nil || !five.Stale {
		t.Fatalf("lamps %+v %+v", five, six)
	}
	// the road operator's reading of the other motorway fresh: not stale
	ref := roads.JunctionRef{Road: "A5", Code: 7}
	p := m.crossings.Pages[ref]
	p.Sources = []provenance.Family{{Source: access.Source{Family: "r1"}}, {Source: access.Source{Family: roads.MotorwayFamily}, NeverStale: true, DataAsOf: &now}}
	m.crossings.Pages[ref] = p
	if a, err = s.MotorwayCrossings(ctx, k, "A3"); err != nil || a.Crossings[0].Roads[0].Stale {
		t.Fatalf("fresh: %+v %v", a.Crossings[0].Roads[0], err)
	}
	// a key that may not read the road operator: never stale
	if a, err = s.MotorwayCrossings(ctx, key("commercial", []access.Scope{"weather", "roads"}, "r1", "w1", features.CorridorFamily), "A3"); err != nil || a.Crossings[0].Roads[0].Stale {
		t.Fatalf("unread operator: %+v %v", a.Crossings[0].Roads[0], err)
	}
	m.crossings = crossingsOf3()
	a, _ = s.MotorwayCrossings(ctx, k, "A3")
	if !slices.Equal(famNames(a.Meta.Families), []string{roads.MotorwayFamily, features.CorridorFamily, "r1", "w1"}) {
		t.Fatalf("families %v", famNames(a.Meta.Families))
	}
	// a quiet point of a family read: its own page, not another's
	m.crossings.Pages = map[roads.JunctionRef]roads.Page{{Road: "A5", Code: 8}: m.crossings.Pages[roads.JunctionRef{Road: "A5", Code: 7}]}
	if a, err = s.MotorwayCrossings(ctx, k, "A3"); err != nil || *a.Crossings[0].Roads[0].Lamp == roads.LampRed {
		t.Fatalf("another point's page: %+v %v", a.Crossings[0].Roads[0], err)
	}
	// no point judged: only the list is credited
	m.crossings = crossingsOf3()
	m.crossings.Crossings[0].Roads = m.crossings.Crossings[0].Roads[1:]
	if a, err = s.MotorwayCrossings(ctx, k, "A3"); err != nil || !slices.Equal(famNames(a.Meta.Families), []string{features.CorridorFamily}) {
		t.Fatalf("unjudged: %v %v", famNames(a.Meta.Families), err)
	}
	// no crossing: nothing credited
	m.crossings = roads.CrossingsRead{}
	if a, err = s.MotorwayCrossings(ctx, k, "A3"); err != nil || len(a.Crossings) != 0 || len(a.Meta.Families) != 0 {
		t.Fatalf("none: %+v %v", a, err)
	}
	// related motorways alone: each judged one lit at its junction there,
	// and the list credited
	m.crossings = roads.CrossingsRead{Related: []roads.Related{{Road: "A5", There: &roads.RelatedJunction{Code: 7}}, {Road: "A6"}},
		Pages: crossingsOf3().Pages}
	if a, err = s.MotorwayCrossings(ctx, k, "A3"); err != nil || len(a.Related) != 2 || a.Related[0].Lamp == nil || *a.Related[0].Lamp != roads.LampRed ||
		!a.Related[0].Stale || a.Related[1].Lamp != nil || !slices.Contains(famNames(a.Meta.Families), features.CorridorFamily) {
		t.Fatalf("related: %+v %v %v", a.Related, famNames(a.Meta.Families), err)
	}
	// a partial key's lamp says so
	m.crossings = crossingsOf3()
	if a, err = s.MotorwayCrossings(ctx, key("commercial", []access.Scope{"roads"}, features.CorridorFamily), "A3"); err != nil || !a.Meta.Partial || len(m.gotWeather) != 0 {
		t.Fatalf("partial: %+v %v", a.Meta, err)
	}
	// a key that may not read the list reads none, and the store is not asked
	m.crossingsHit = 0
	if _, err = s.MotorwayCrossings(ctx, key("commercial", []access.Scope{"roads", "weather"}, "r1", "w1"), "A3"); !errors.Is(err, access.ErrNonePermitted) || m.crossingsHit != 0 {
		t.Fatalf("no list: %v, %d reads", err, m.crossingsHit)
	}
	m.err = errStore
	if _, err = s.MotorwayCrossings(ctx, k, "A3"); !errors.Is(err, errStore) {
		t.Fatalf("store: %v", err)
	}
	m.err = nil
	for _, d := range []provenance.Dataset{provenance.DatasetRoadEvents, provenance.DatasetWarnings} {
		r.feedErr, r.feedErrOn = errStore, d
		if _, err = s.MotorwayCrossings(ctx, k, "A3"); !errors.Is(err, errStore) {
			t.Fatalf("feeding %v: %v", d, err)
		}
	}
	r.feedErr, r.provErr = nil, errStore
	if _, err = s.MotorwayCrossings(ctx, k, "A3"); !errors.Is(err, errStore) {
		t.Fatalf("provenance: %v", err)
	}
	r.provErr, r.regErr = nil, errStore
	if _, err = s.MotorwayCrossings(ctx, k, "A3"); !errors.Is(err, errStore) {
		t.Fatalf("register: %v", err)
	}
	// a register whose list answers no roads question: no roads family to read
	r.regErr = nil
	r.reg = []access.Terms{{Family: features.CorridorFamily, Domain: "places", UseClasses: all, Version: "v1"}}
	if _, err = s.MotorwayCrossings(ctx, key("commercial", []access.Scope{"roads", "places"}, features.CorridorFamily), "A3"); err == nil || m.crossingsHit != 4 {
		t.Fatalf("no roads family: %v, %d reads", err, m.crossingsHit)
	}
	r.reg = motorwayRegister
	r.roadErr = roads.ErrUnknownRoad
	if _, err = s.MotorwayCrossings(ctx, k, "A999"); !errors.Is(err, roads.ErrUnknownRoad) || m.crossingsHit != 4 {
		t.Fatalf("unknown road: %v, %d reads", err, m.crossingsHit)
	}
}

// The weather and road-weather cards fail when the register of terms
// cannot be read.
func TestTheWeatherCardsFailWithoutTheRegister(t *testing.T) {
	r, m := &roadFake{road: roads.Road{Ref: "A3"}}, &motorwaysFake{}
	s := motorwayViews(r, m)
	r.regErr = errStore
	k := key("commercial", []access.Scope{"weather", "roads"}, "w1", "rw", "rw_f")
	if _, err := s.MotorwayWeather(context.Background(), k, "A3"); !errors.Is(err, errStore) {
		t.Fatalf("weather: %v", err)
	}
	if _, err := s.MotorwayRoadWeather(context.Background(), k, "A3"); !errors.Is(err, errStore) {
		t.Fatalf("road weather: %v", err)
	}
}

// The crossings and towns cards answered from a kept read are as of that
// read, not of the request.
func TestTheMotorwayCardsAreAsOfTheirKeptRead(t *testing.T) {
	r, m := &roadFake{road: roads.Road{Ref: "A3"}}, &motorwaysFake{crossings: crossingsOf3(), along: alongOf3(), keptAt: now.Add(-3 * time.Minute)}
	s := motorwayViews(r, m)
	r.reg = append(slices.Clone(motorwayRegister), access.Terms{Family: places.KreisFamily, Domain: "places", UseClasses: all, Version: "v1"})
	k := key("commercial", []access.Scope{"places", "roads", "weather"}, places.KreisFamily, roads.MotorwayFamily, features.CorridorFamily, "r1", "w1")
	c, err := s.MotorwayCrossings(context.Background(), k, "A3")
	if err != nil || !c.Meta.At.Equal(m.keptAt) {
		t.Fatalf("crossings as of %v, want %v (%v)", c.Meta.At, m.keptAt, err)
	}
	a, err := s.MotorwayPlaces(context.Background(), k, "A3")
	if err != nil || !a.Meta.At.Equal(m.keptAt) {
		t.Fatalf("towns as of %v, want %v (%v)", a.Meta.At, m.keptAt, err)
	}
}
