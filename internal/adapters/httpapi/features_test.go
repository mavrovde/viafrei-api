package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/httpapi"
	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/app/auth"
	"github.com/mavrovde/viafrei-api/internal/app/breaker"
	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/buildinfo"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	pagecat "github.com/mavrovde/viafrei-api/internal/domain/catalogue"
	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/refresh"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/rules"
	"github.com/mavrovde/viafrei-api/internal/domain/streets"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
	"github.com/mavrovde/viafrei-api/internal/domain/weather"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
	"github.com/mavrovde/viafrei-api/internal/runtime/logging"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// fakeFeatures answers every feature operation from fixed values and
// records what it was asked.
type fakeFeatures struct {
	city        cityAnswers
	sources     []features.ListedSource
	sourcesMeta features.Answer[struct{}]
	motorways   features.MotorwaysAnswer
	timeline    features.TimelineAnswer
	mwWeather   features.MotorwayWeatherAnswer
	mwRoad      features.MotorwayRoadWeatherAnswer
	mwCrossings features.CrossingsAnswer
	mwPlans     features.PlansAnswer
	mwAlong     features.AlongAnswer
	gotNeeds    features.AlongQuery
	mwPlaces    features.PlacesAlongAnswer
	gotMotorway string
	gotCat      roads.CatalogueQuery
	trainBoard  features.TrainBoardAnswer
	lorry       features.LorryAnswer
	placeLorry  features.PlaceLorryAnswer
	facilErr    map[string]error
	// facilBy answers a station's facilities in place of facilities, and
	// facilDelay holds a station's answer back, so the stops' reads end in
	// another order than the stops'.
	facilBy       map[string]features.StationFacilities
	facilDelay    map[string]time.Duration
	facilCalls    int
	facilReads    int // the reads of a list of stops
	fuelBoard     energy.FuelBoard
	fuelBoardErr  error
	fbWindow      time.Duration
	fuelNational  energy.FuelNational
	fuelNatErr    error
	mwFuel        features.MotorwayFuelAnswer
	mwFuelErr     error
	roadSits      features.RoadSituationsAnswer
	roadFacts     features.RoadFactsAnswer
	roadFactsErr  error
	roadSitsErr   error
	gotRoadPage   pagecat.RoadPage
	gotLimit      int
	gotStretch    *roads.StretchQuery
	gotWindow     time.Duration
	fnWindow      time.Duration
	fnMin         int
	sharingErr    error
	placeLorryErr error
	zonesErr      error
	refresh       refresh.Request
	refreshErr    error
	gotRefresh    refresh.Ask
	gotRefID      string
	gotEVA        string
	gotTrainBoard features.TrainBoardQuery
	gotLang       string
	gotMsgLang    string
	bays          features.BaysAnswer
	gotBays       parking.BayQuery
	objects       objectsFake
	spot          spotFake
	states        statesFake
	neighbours    neighboursFake
	charging      features.Answer[energy.Site]
	chargePlaces  features.PlacesAnswer
	gotPlaceQ     features.PlaceQuery
	parking       features.Answer[parking.Site]
	overview      features.Overview
	conditions    features.Conditions
	situation     features.Answer[roads.Situation]
	risk          features.WeatherRisk
	topic         rules.Topic
	// topicErrAfter fails every read of the topic after so many; 0 for none.
	topicReads, topicErrAfter int
	zones                     features.ZonesAnswer
	gotZones                  *rules.ZoneQuery
	gotRisk                   weather.Query
	cell                      features.CellAnswer
	cellErr                   error
	gotCell                   weather.CellQuery
	gotTopic                  string
	gotStates                 []string
	gotDays                   int
	outlookAt                 time.Time
	err                       error
	gotRoad                   roads.CorridorQuery
	gotArea                   roads.AreaQuery
	gotSitID                  string
	gotCharge                 energy.Query
	gotPark                   parking.Query
	gotOver                   features.OverviewQuery
	gotKey                    access.Record
	chargeCall                int
	stations                  features.Answer[transit.Station]
	gotStation                transit.Query
	board                     features.Board
	gotBoard                  transit.DepartureQuery
	stops                     features.StopBoards
	// stopsPanic, when set, is what StopBoards panics with.
	stopsPanic  any
	gotStops    transit.StopBoardsQuery
	page        features.StationPage
	pageErr     error
	gotPage     features.StationPageQuery
	fuel        features.FuelStations
	gotFuel     energy.FuelQuery
	places      features.Answer[places.Place]
	gotPlaces   places.Query
	resolved    features.ResolveAnswer
	gotResolve  string
	facilities  features.StationFacilities
	gotFacil    transit.FacilityQuery
	hydrogen    features.HydrogenStations
	gotHydro    energy.HydrogenQuery
	speed       features.SpeedAnswer
	gotSpeed    roads.SpeedQuery
	speedAlong  features.SpeedAlongAnswer
	carParks    features.CarParksAlongAnswer
	mapLines    features.MapMotorwaysAnswer
	mapStates   features.MapMotorwayStatesAnswer
	mapStations features.MapRailStationsAnswer
	mapDelays   features.MapRailDelaysAnswer
	mapTowns    features.MapTownsAnswer
	mapStreets  features.MapStreetsAnswer
	gotFrame    streets.Frame
	gotTowns    places.MapTownsQuery
	mapWeather  features.MapWeatherDistrictsAnswer
	gotHour     *int
	mcharging   features.MotorwayChargingAnswer
	gotHeld     energy.HeldFilter
	mexit       features.MotorwayExitAnswer
	maround     features.MotorwayAroundAnswer
	gotAround   features.AroundQuery
	gotExitID   string
	gotCarRoad  string
	gotAlong    roads.SpeedAlongQuery
	disruption  features.DisruptionAnswer
	gotDisrupt  transit.DisruptionQuery
	nearby      features.NearbyAnswer
	gotNearby   features.NearbyQuery
	sharing     features.SharingAnswer
	gotSharing  transit.SharingQuery
	addresses   features.AddressAnswer
	gotAddress  places.AddressQuery
	pois        features.PoiAnswer
	gotPoi      places.PoiQuery
	poiPick     features.PoiPickAnswer
	gemeinde    places.AgsGemeinde
	gotAGS      string
	gotPoiKey   int64
	location    features.LocationAnswer
	// pageLocation is what PageLocation answers (nil: none), with
	// pageLocationFams added to the page's families; gotPageAt the point it
	// was asked.
	pageLocation     *features.LocationAnswer
	pageLocationFams []provenance.Family
	pageLocationErr  error
	gotPageAt        *geo.Point
	gotLoc           places.LocationQuery
	gotAccept        []string
	// mu guards the fields a call records: a bundled read (listPlaceCards)
	// asks its cards side by side.
	mu sync.Mutex

	gotCardTexts [][]features.CardText
	cardTextsErr error
}

// record runs set, the recording of one call, under the fake's lock.
func (f *fakeFeatures) record(set func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	set()
}

func (f *fakeFeatures) Charging(_ context.Context, key access.Record, q energy.Query) (features.Answer[energy.Site], error) {
	f.record(func() { f.gotKey, f.gotCharge = key, q })
	f.record(func() { f.chargeCall++ })
	return f.charging, f.err
}

func (f *fakeFeatures) ChargingPlaces(_ context.Context, key access.Record, q features.PlaceQuery) (features.PlacesAnswer, error) {
	f.record(func() { f.gotKey, f.gotPlaceQ = key, q })
	return f.chargePlaces, f.err
}

func (f *fakeFeatures) Parking(ctx context.Context, key access.Record, q parking.Query) (features.Answer[parking.Site], error) {
	f.record(func() { f.gotKey, f.gotPark, f.gotAccept = key, q, access.AcceptedFrom(ctx) })
	return f.parking, f.err
}

func (f *fakeFeatures) Overview(ctx context.Context, key access.Record, q features.OverviewQuery) (features.Overview, error) {
	f.record(func() { f.gotKey, f.gotOver, f.gotAccept = key, q, access.AcceptedFrom(ctx) })
	return f.overview, f.err
}

func sp(s string) *string { return &s }

func fp(v float64) *float64 { return &v }

func ip(v int) *int { return &v }

func tp(t time.Time) *time.Time { return &t }

var (
	fresh = provenance.Family{
		Source:     access.Source{Family: "src-alpha-energy", Domain: "energy", Publisher: "P", AttributionText: "T", Licence: "L", LicenceURL: "https://licences.example/a"},
		StaleAfter: time.Hour, DataAsOf: tp(fixedNow.Add(-5 * time.Minute)),
	}
	purpose = provenance.Family{
		Source:     access.Source{Family: "src-gamma-energy", Domain: "energy", Publisher: "P", AttributionText: "T", Licence: "L", LicenceURL: "https://licences.example/g"},
		StaleAfter: time.Hour, DataAsOf: tp(fixedNow.Add(-2 * time.Hour)),
		Notes: []provenance.Note{{Kind: provenance.Purpose, Text: "For consumer information only (synthetic)."}},
	}
	terms = provenance.Family{
		Source:     access.Source{Family: "src-delta-parking", Domain: "parking", Publisher: "P", AttributionText: "T", Licence: "L", LicenceURL: "https://licences.example/d"},
		StaleAfter: 30 * time.Minute, DataAsOf: tp(fixedNow.Add(-time.Minute)),
		Notes: []provenance.Note{{Kind: provenance.Condition, Text: "Use only after accepting the terms (synthetic)."}},
	}
	place = provenance.Family{
		Source:     access.Source{Family: "src-zeta-places", Domain: "places", Publisher: "P", AttributionText: "T", Licence: "L", LicenceURL: "https://licences.example/z"},
		StaleAfter: 7 * 24 * time.Hour,
	}
	ac = energy.CurrentAC
)

func chargingAnswer() features.Answer[energy.Site] {
	return features.Answer[energy.Site]{
		Items: []energy.Site{{
			ID: "cs-01-0000", Family: "src-alpha-energy", Name: sp("Laden"), Access: energy.AccessPublic,
			Location: geo.Point{Lat: 52.5200004, Lon: 13.4049996}, DistanceM: 12,
			Points: []energy.ChargePoint{
				{ID: "cp-1", Current: &ac, MaxPowerKw: fp(22), Availability: &energy.Availability{State: energy.StateAvailable, ObservedAt: fixedNow.Add(-time.Minute).In(time.FixedZone("CET", 3600)), Family: "src-alpha-energy"},
					Terms: []string{"card"}, TermsSaid: []string{"card", "open247"}, FurtherFee: true},
				{ID: "cp-2"},
			},
		}},
		HasMore: true, Families: []provenance.Family{fresh}, At: fixedNow,
	}
}

func parkingAnswer() features.Answer[parking.Site] {
	return features.Answer[parking.Site]{
		Items: []parking.Site{
			{ID: "pk-01-0000", Family: "src-alpha-parking", Kind: parking.KindGarage, DistanceM: 350, Occupancy: &parking.Occupancy{Free: ip(3), Total: ip(40), State: parking.StateFree, ObservedAt: fixedNow.Add(-time.Minute)},
				Amenities: parking.Stated{Present: []string{"toilet", "shower"}, Absent: []string{"wifi"}}},
			// An accepted Toll Collect site: the platform names it without a
			// distance (Unranged), the /v1 answers around a position state it.
			{ID: "pk-01-0001", Family: "src-delta-parking", Kind: parking.KindTruckParking, TermsRequired: true, DistanceM: 1840, Unranged: true},
		},
		Families: []provenance.Family{terms}, Partial: true, At: fixedNow,
	}
}

func overviewAnswer() features.Overview {
	c, p := chargingAnswer(), parkingAnswer()
	return features.Overview{
		Place:    places.Place{ID: "pl-01-0001", Name: "Berlin", Kind: "locality", Location: geo.Point{Lat: 52.52, Lon: 13.405}, Family: "src-zeta-places"},
		Charging: &c, Parking: &p,
		Parts:    []features.PartResult{{Part: features.PartCharging, Status: features.StatusOK}, {Part: features.PartParking, Status: features.StatusOK}},
		Families: []provenance.Family{fresh, terms, place}, Partial: true,
	}
}

func everyAnswer() *fakeFeatures {
	return &fakeFeatures{charging: chargingAnswer(), parking: parkingAnswer(), overview: overviewAnswer(), conditions: conditionsAnswer(), situation: situationAnswer(), risk: riskAnswer(), topic: topicAnswer(), stations: stationsAnswer(), page: pageAnswer(),
		refresh: refresh.Request{ID: "42", Source: "fuel-prices-de", State: refresh.NoneDue}, timeline: timelineAnswer(), mwWeather: motorwayWeatherAnswer(), mexit: exitAnswer(),
		states: statesFake{facts: features.StateFactsAnswer{State: "09", Situations: features.TownSituationsRead}}, mapStreets: features.MapStreetsAnswer{Band: streets.Bands[0], Classes: []streets.Class{}},
		fuelBoard: boardAnswer(), fuelNational: nationalAnswer(), poiPick: features.PoiPickAnswer{Poi: places.PoiPick{Poi: places.Poi{Key: 418230, Category: "amenity", Family: "src-alpha-places"}}},
		gemeinde: places.AgsGemeinde{AGS: "05315000", Name: "Köln", Family: "src-alpha-places"}}
}

// motorwayWeatherAnswer is a warning over a stretch of two junctions.
func motorwayWeatherAnswer() features.MotorwayWeatherAnswer {
	no := "12"
	from, to := roads.Junction{ID: "58:1:100", Name: "Köln-Ost", Kind: "junction", Number: &no, Lat: 50.95, Lon: 7.05}, roads.Junction{ID: "58:1:101", Name: "Kreuz Köln-Ost", Kind: "interchange", Lat: 50.97, Lon: 7.07}
	at := geo.Point{Lat: 50.96, Lon: 7.06}
	return features.MotorwayWeatherAnswer{Road: "A3", Warnings: []roads.PlacedWarning{{
		Warning: weather.Warning{ID: "dwd:1", Family: "dwd_warnings", Hazard: weather.MapHazard("ice"), Level: 2, LevelName: "Markantes Wetter", Issuer: "Deutscher Wetterdienst",
			Headline: "Amtliche WARNUNG vor GLÄTTE", TextLanguage: "de", From: time.Date(2026, 3, 29, 3, 0, 0, 0, time.UTC), AreaName: "Stadt Köln"},
		From: &from, To: &to, At: &at}}}
}

// timelineAnswer is a day of one hour observed, the next not.
func timelineAnswer() features.TimelineAnswer {
	start := time.Date(2026, 3, 28, 23, 0, 0, 0, time.UTC)
	return features.TimelineAnswer{Timeline: roads.Timeline{Road: "A3", Day: "2026-03-29", Hours: []roads.TimelineHour{
		{Start: start, Hour: 0, Reached: true, Observed: true, Jams: 1, Items: []roads.TimelineJam{{Headline: "A3 | Stau"}}},
		{Start: start.Add(time.Hour), Hour: 1, Reached: true, Items: []roads.TimelineJam{}},
	}}}
}

func featureScopes() auth.Principal {
	p := principal("commercial")
	p.Key.Plan.Scopes = []access.Scope{"places", "energy", "parking", "roads", "weather", "rules", "transit", access.ScopeSite, access.ScopeOps}
	return p
}

func featureHandler(t *testing.T, cfg *config.Config, f httpapi.Features, log *bytes.Buffer) http.Handler {
	t.Helper()
	return featureHandlerAs(t, cfg, f, log, featureScopes())
}

// noSiteScopes is featureScopes without the scope site: the MCP's and every
// other key but the site's.
func noSiteScopes() auth.Principal {
	p := featureScopes()
	p.Key.Plan.Scopes = slices.DeleteFunc(slices.Clone(p.Key.Plan.Scopes), func(s access.Scope) bool { return s == access.ScopeSite })
	return p
}

// featureHandlerAs is featureHandler for the key of p.
func featureHandlerAs(t *testing.T, cfg *config.Config, f httpapi.Features, log *bytes.Buffer, p auth.Principal) http.Handler {
	t.Helper()
	return featureHandlerGuarded(t, cfg, f, log, p, unloggedGuard(true))
}

// built is a handler of a test and what it was built from.
type built struct {
	h     http.Handler
	cfg   *config.Config
	was   config.Config // what cfg said then
	f     httpapi.Features
	p     auth.Principal
	guard httpapi.SpotGuard
}

// builtFor are the handlers each running test has built.
var builtFor sync.Map

// featureHandlerGuarded is featureHandlerAs with locateSpot's guard. A test
// that asks for the handler of the same features, settings, key and guard again
// is given the one it has: building one registers every operation twice (a
// tenth of a second under the race detector), and it holds no answer between
// two requests, as it reads no freshness versions.
func featureHandlerGuarded(t *testing.T, cfg *config.Config, f httpapi.Features, log *bytes.Buffer, p auth.Principal, guard httpapi.SpotGuard) http.Handler {
	t.Helper()
	if log != nil {
		return buildFeatureHandler(t, cfg, f, log, p, guard)
	}
	held, _ := builtFor.LoadOrStore(t, &[]built{})
	have := held.(*[]built)
	if len(*have) == 0 {
		t.Cleanup(func() { builtFor.Delete(t) })
	}
	for _, b := range *have {
		if b.f == f && b.guard == guard && reflect.DeepEqual(b.p, p) && reflect.DeepEqual(b.was, *cfg) && reflect.DeepEqual(b.was, *b.cfg) {
			return b.h
		}
	}
	h := buildFeatureHandler(t, cfg, f, nil, p, guard)
	*have = append(*have, built{h, cfg, *cfg, f, p, guard})
	return h
}

func buildFeatureHandler(t *testing.T, cfg *config.Config, f httpapi.Features, log *bytes.Buffer, p auth.Principal, guard httpapi.SpotGuard) http.Handler {
	t.Helper()
	d := httpapi.Deps{
		Config: cfg, Build: buildinfo.Info{Version: "t", Commit: "c"}, ContractVersion: "0.1",
		// The wall clock is a day off the answers' clock, so every instant an
		// answer states proves it was computed at At (clock.fixed_now, #165).
		Now: func() time.Time { return fixedNow.Add(24 * time.Hour) }, At: func() time.Time { return fixedNow },
		Auth: &fakeAuth{p: p}, Sources: &fakeSources{register: fixtureRegister},
		SpotGuard: guard,
	}
	if f != nil {
		d.Features = f
	}
	if log != nil {
		d.Logger = logging.New(config.Log{Level: "debug", Format: "json"}, log)
	}
	h, err := httpapi.NewHandler(d)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func meta(t *testing.T, body map[string]any) map[string]any {
	t.Helper()
	m, _ := body["meta"].(map[string]any)
	if m == nil {
		t.Fatalf("no meta in %v", body)
	}
	return m
}

func warningCodes(m map[string]any) []string {
	var out []string
	ws, _ := m["warnings"].([]any)
	for _, w := range ws {
		e, _ := w.(map[string]any)
		c, _ := e["code"].(string)
		out = append(out, c)
	}
	return out
}

// chargeFilter is the filter of a question that asks for none.
var chargeFilter = energy.Filter{StatusMaxAge: config.Defaults().Charging.StatusMaxAge}

func TestChargingOptionsAnswer(t *testing.T) {
	req.Covers(t, "FR-ENERGY-004", "FR-ENERGY-005", "ENV-003", "ENV-004", "ENV-011", "ENV-040", "ENV-041")
	f := everyAnswer()
	w := do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/charging-options?at=52.52,13.405", bearer)
	// This handler reads no freshness versions, so nothing tells when the
	// answer changes and no one may keep it (the versioned max-age is
	// TestARepeatedRequestIsANotModified's).
	if w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("status %d, cache %q: %s", w.Code, w.Header().Get("Cache-Control"), w.Body)
	}
	if !reflect.DeepEqual(f.gotCharge, energy.Query{At: geo.Point{Lat: 52.52, Lon: 13.405}, RadiusM: 2000, Access: energy.FilterPublic, Limit: 20, Filter: chargeFilter, PageSlugs: true}) || f.gotKey.ID != "abcdefghij" {
		t.Errorf("asked %+v for %q", f.gotCharge, f.gotKey.ID)
	}
	body := decode(t, w)
	data, _ := body["data"].([]any)
	site, _ := data[0].(map[string]any)
	loc, _ := site["location"].(map[string]any)
	if loc["lat"] != 52.52 || loc["lon"] != 13.405 || site["sourceFamily"] != "src-alpha-energy" || site["operator"] != nil {
		t.Errorf("site %v", site)
	}
	sum, _ := site["summary"].(map[string]any)
	if sum["chargePoints"] != 2.0 || sum["availableNow"] != 1.0 || sum["maxPowerKw"] != 22.0 {
		t.Errorf("summary %v", sum)
	}
	pts, _ := site["chargePoints"].([]any)
	p0, _ := pts[0].(map[string]any)
	p1, _ := pts[1].(map[string]any)
	av, _ := p0["availability"].(map[string]any)
	if p0["current"] != "ac" || av["state"] != "available" || av["observedAt"] != "2026-03-29T01:29:00Z" {
		t.Errorf("point %v", p0)
	}
	if p1["current"] != nil || p1["maxPowerKw"] != nil || p1["availability"] != nil {
		t.Errorf("unpublished point %v", p1)
	}
	// The terms as the register states them: true, false, or null when not
	// stated; and no brand key without an operator.
	if tm := p0["terms"].(map[string]any); tm["card"] != true || tm["open247"] != false || tm["free"] != nil || tm["public"] != nil {
		t.Errorf("terms %v", tm)
	}
	if tm := p1["terms"].(map[string]any); tm["card"] != nil || len(tm) != 4 || site["operatorKey"] != nil {
		t.Errorf("unstated terms %v, key %v", tm, site["operatorKey"])
	}
	// The site's terms, judged by its points: card held by one, open247
	// stated false by one and held by none, free and public stated by none.
	if tm := site["terms"].(map[string]any); tm["card"] != true || tm["open247"] != false || tm["free"] != nil || tm["public"] != nil || len(tm) != 4 {
		t.Errorf("site terms %v", tm)
	}
	// no EV bay near and a current source: null
	for _, k := range []string{"bay", "sourceEnded"} {
		if v, ok := site[k]; !ok || v != nil {
			t.Errorf("%s %v %v", k, v, ok)
		}
	}
	m := meta(t, body)
	page, _ := m["page"].(map[string]any)
	if page["limit"] != 20.0 || page["hasMore"] != true || m["asOf"] != "2026-03-29T01:25:00Z" || len(warningCodes(m)) != 0 {
		t.Errorf("meta %v", m)
	}
	fr, _ := m["freshness"].([]any)
	f0, _ := fr[0].(map[string]any)
	if f0["family"] != "src-alpha-energy" || f0["ageS"] != 300.0 || f0["staleAfterS"] != 3600.0 || f0["stale"] != false {
		t.Errorf("freshness %v", f0)
	}
	if attr, _ := m["attribution"].([]any); len(attr) != 1 {
		t.Errorf("attribution %v", m["attribution"])
	}
	q, _ := m["query"].(map[string]any)
	if q["radiusM"] != 2000.0 || q["access"] != "public" || q["minKw"] != 0.0 {
		t.Errorf("query %v", q)
	}

	// an ended source: the day it last published, or null when none is known
	last := fixedNow.Add(-48 * time.Hour)
	f.charging.Items = slices.Clone(f.charging.Items)
	f.charging.Items[0].Ended = &energy.SourceEnded{LastBodyAt: &last}
	f.charging.Items = append(f.charging.Items, energy.Site{ID: "x", Family: f.charging.Items[0].Family, Access: f.charging.Items[0].Access, Ended: &energy.SourceEnded{}})
	ended, _ := decode(t, do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/charging-options?at=52.52,13.405", bearer))["data"].([]any)
	e0, _ := ended[0].(map[string]any)["sourceEnded"].(map[string]any)
	e1, _ := ended[len(ended)-1].(map[string]any)["sourceEnded"].(map[string]any)
	if e0["lastPublishedAt"] != "2026-03-27T01:30:00Z" || e1 == nil || e1["lastPublishedAt"] != nil {
		t.Errorf("ended %v %v", e0, e1)
	}
	do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/charging-options?at=-1.5,-2&radius_m=500&limit=3&min_kw=50&access=all", bearer)
	if !reflect.DeepEqual(f.gotCharge, energy.Query{At: geo.Point{Lat: -1.5, Lon: -2}, RadiusM: 500, MinKw: 50, Access: energy.FilterAll, Limit: 3, Filter: chargeFilter, PageSlugs: true}) {
		t.Errorf("asked %+v", f.gotCharge)
	}
}

// TestChargingOptionsReadSlugsForTheSiteAlone: the site's key asks the read
// with the page slugs, every other key without them, so no other key's read
// pays for the site's pages.
func TestChargingOptionsReadSlugsForTheSiteAlone(t *testing.T) {
	for _, c := range []struct {
		name string
		p    auth.Principal
		want bool
	}{{"site", featureScopes(), true}, {"no site", noSiteScopes(), false}} {
		f := everyAnswer()
		if w := do(t, featureHandlerAs(t, config.Defaults(), f, nil, c.p), http.MethodGet, "/v1/charging-options?at=50.1,8.6", bearer); w.Code != http.StatusOK || f.gotCharge.PageSlugs != c.want {
			t.Errorf("%s: %d, slugs %v", c.name, w.Code, f.gotCharge.PageSlugs)
		}
	}
}

func TestChargingOptionsWarnsOfStaleAndWithheldData(t *testing.T) {
	req.Covers(t, "ENV-004", "SEC-033", "FR-ENERGY-004")
	f := everyAnswer()
	f.charging.Families = []provenance.Family{fresh, purpose}
	f.charging.Partial = true
	w := do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/charging-options?at=52.52,13.405", bearer)
	m := meta(t, decode(t, w))
	if got := warningCodes(m); !slices.Equal(got, []string{"withheld", "data_stale"}) {
		t.Errorf("warnings %v", got)
	}
	notes, _ := m["notes"].(map[string]any)
	if p, _ := notes["purpose"].([]any); len(p) != 1 || p[0] != "For consumer information only (synthetic)." {
		t.Errorf("notes %v", notes)
	}
	if m["asOf"] != "2026-03-28T23:30:00Z" {
		t.Errorf("asOf %v is not the oldest", m["asOf"])
	}
	f.charging.Families = []provenance.Family{place}
	m = meta(t, decode(t, do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/charging-options?at=52.52,13.405", bearer)))
	fr, _ := m["freshness"].([]any)
	f0, _ := fr[0].(map[string]any)
	if m["asOf"] != nil || f0["dataAsOf"] != nil || f0["ageS"] != nil || f0["stale"] != true || f0["lastCheckedAt"] != nil {
		t.Errorf("a family that published nothing: %v", m)
	}
}

func TestParkingOptionsAnswer(t *testing.T) {
	req.Covers(t, "FR-PARK-002", "FR-PARK-003", "SEC-030", "ENV-003")
	f := everyAnswer()
	w := do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/parking-options?at=52.52,13.405&free_min=2&limit=5&kind=truck&facilities=shower,toilet", bearer)
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	if !reflect.DeepEqual(f.gotPark, parking.Query{At: geo.Point{Lat: 52.52, Lon: 13.405}, RadiusM: 2000, FreeMin: 2, Kind: "truck", Amenities: []string{"shower", "toilet"}, Limit: 5, CarParks: true, Around: true,
		ChargingRadiusM: config.Defaults().Charging.ParkingNearestM}) {
		t.Errorf("asked %+v", f.gotPark)
	}
	body := decode(t, w)
	data, _ := body["data"].([]any)
	open, _ := data[0].(map[string]any)
	held, _ := data[1].(map[string]any)
	occ, _ := open["occupancy"].(map[string]any)
	if occ["free"] != 3.0 || occ["total"] != 40.0 || occ["state"] != "free" || open["termsRequired"] != false {
		t.Errorf("site %v", open)
	}
	if held["occupancy"] != nil || held["termsRequired"] != true || held["kind"] != "truck_parking" {
		t.Errorf("withheld site %v", held)
	}
	// Each site states its publisher's amenities, a site stating none two
	// empty lists (the platform's find_parking amenities).
	if a, _ := json.Marshal(open["amenities"]); string(a) != `{"absent":["wifi"],"present":["toilet","shower"]}` {
		t.Errorf("amenities %s", a)
	}
	if a, _ := json.Marshal(held["amenities"]); string(a) != `{"absent":[],"present":[]}` {
		t.Errorf("no amenities %s", a)
	}
	// The /v1 contract states every site's whole-metre distance (VER-001),
	// the Toll Collect site's too, which the platform names without one.
	if open["distanceM"] != 350.0 || held["distanceM"] != 1840.0 {
		t.Errorf("distances %v, %v", open["distanceM"], held["distanceM"])
	}
	m := meta(t, body)
	ws, _ := m["warnings"].([]any)
	w0, _ := ws[0].(map[string]any)
	if d, _ := w0["detail"].(string); w0["code"] != "withheld" || !strings.Contains(d, "termsRequired") {
		t.Errorf("warning %v", w0)
	}
	notes, _ := m["notes"].(map[string]any)
	if c, _ := notes["condition"].([]any); len(c) != 1 {
		t.Errorf("condition notes %v", notes)
	}
	// The same note, split by its family: only a family with a note.
	by, _ := m["notesByFamily"].(map[string]any)
	own, _ := by[terms.Source.Family].(map[string]any)
	if c, _ := own["condition"].([]any); len(by) != 1 || len(c) != 1 || c[0] != terms.Notes[0].Text {
		t.Errorf("notes by family %v", by)
	}
	q, _ := m["query"].(map[string]any)
	if fs, _ := q["facilities"].([]any); q["freeMin"] != 2.0 || q["kind"] != "truck" || len(fs) != 2 {
		t.Errorf("query %v", q)
	}

	f.parking.Items = f.parking.Items[:1]
	m = meta(t, decode(t, do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/parking-options?at=52.52,13.405", bearer)))
	ws, _ = m["warnings"].([]any)
	w0, _ = ws[0].(map[string]any)
	if d, _ := w0["detail"].(string); strings.Contains(d, "termsRequired") {
		t.Errorf("a partial answer with nothing withheld names termsRequired: %v", w0)
	}
}

func TestPlaceOverviewAnswer(t *testing.T) {
	req.Covers(t, "FR-BRIEF-008", "FR-BRIEF-002", "FR-BRIEF-004")
	f := everyAnswer()
	w := do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/places/pl-01-0001/overview?needs=parking,charging,parking", bearer)
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	if f.gotOver.PlaceID != "pl-01-0001" || f.gotOver.RadiusM != 2000 || f.gotOver.PerPartLimit != 5 ||
		!slices.Equal(f.gotOver.Needs, []features.Part{features.PartParking, features.PartCharging}) {
		t.Errorf("asked %+v", f.gotOver)
	}
	body := decode(t, w)
	data, _ := body["data"].(map[string]any)
	pl, _ := data["place"].(map[string]any)
	if pl["id"] != "pl-01-0001" || pl["kind"] != "locality" || data["charging"] == nil || data["parking"] == nil {
		t.Errorf("data %v", data)
	}
	pk, _ := data["parking"].(map[string]any)
	if sites, _ := pk["sites"].([]any); len(sites) != 2 || sites[0].(map[string]any)["distanceM"] != 350.0 || sites[1].(map[string]any)["distanceM"] != 1840.0 {
		t.Errorf("an overview states every site's distance, a Toll Collect site's too: %v", pk)
	}
	m := meta(t, body)
	parts, _ := m["parts"].([]any)
	p0, _ := parts[0].(map[string]any)
	if len(parts) != 2 || p0["status"] != "ok" || p0["problemType"] != nil {
		t.Errorf("parts %v", parts)
	}
	if fr, _ := m["freshness"].([]any); len(fr) != 3 || !slices.Contains(warningCodes(m), "withheld") || slices.Contains(warningCodes(m), "partial") {
		t.Errorf("meta %v", m)
	}

	f.overview.Parking, f.overview.Partial = nil, false
	f.overview.Parts = []features.PartResult{
		{Part: features.PartCharging, Status: features.StatusOK},
		{Part: features.PartParking, Status: features.StatusTimeout, Err: context.DeadlineExceeded},
	}
	w = do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/places/pl-01-0001/overview?radius_m=900&per_part_limit=2", bearer)
	body = decode(t, w)
	data, _ = body["data"].(map[string]any)
	if _, ok := data["parking"]; ok || w.Code != http.StatusOK || f.gotOver.RadiusM != 900 || f.gotOver.PerPartLimit != 2 || len(f.gotOver.Needs) != 0 {
		t.Errorf("a part that is not ok is absent: %d %v, asked %+v", w.Code, data, f.gotOver)
	}
	parts, _ = meta(t, body)["parts"].([]any)
	p1, _ := parts[1].(map[string]any)
	if p1["status"] != "timeout" || !strings.HasSuffix(p1["problemType"].(string), "/problems/deadline-exhausted") {
		t.Errorf("parts %v", parts)
	}
}

// needs=none asks the place alone: no part is read, each says so, and the
// answer is whole. Beside a part it is refused.
func TestAnOverviewOfThePlaceAlone(t *testing.T) {
	req.Covers(t, "FR-BRIEF-008")
	f := everyAnswer()
	f.overview.Charging, f.overview.Parking, f.overview.Partial = nil, nil, false
	f.overview.Parts = []features.PartResult{{Part: features.PartCharging, Status: features.StatusNotRequested}, {Part: features.PartParking, Status: features.StatusNotRequested}}
	h := featureHandler(t, config.Defaults(), f, nil)
	w := do(t, h, http.MethodGet, "/v1/places/pl-01-0001/overview?needs=none", bearer)
	if w.Code != http.StatusOK || !f.gotOver.PlaceOnly || len(f.gotOver.Needs) != 0 {
		t.Fatalf("%d %s, asked %+v", w.Code, w.Body, f.gotOver)
	}
	body := decode(t, w)
	data, _ := body["data"].(map[string]any)
	if pl, _ := data["place"].(map[string]any); len(data) != 1 || pl["id"] != "pl-01-0001" || slices.Contains(warningCodes(meta(t, body)), "partial") {
		t.Errorf("body %v", body)
	}
	assertProblem(t, do(t, h, http.MethodGet, "/v1/places/pl-01-0001/overview?needs=none,parking", bearer), 400, "invalid-parameter")
}

func TestPartProblemTypes(t *testing.T) {
	req.Covers(t, "FR-BRIEF-005")
	for err, slug := range map[error]string{
		features.ErrScopeDenied:    "scope-denied",
		access.ErrTermsNotAccepted: "terms-not-accepted",
		access.ErrNonePermitted:    "source-not-permitted",
	} {
		f := everyAnswer()
		f.overview.Parts[1] = features.PartResult{Part: features.PartParking, Status: features.StatusNotPermitted, Err: err}
		parts, _ := meta(t, decode(t, do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/places/pl-01-0001/overview", bearer)))["parts"].([]any)
		p1, _ := parts[1].(map[string]any)
		if p1["status"] != "not_permitted" || !strings.HasSuffix(p1["problemType"].(string), "/problems/"+slug) {
			t.Errorf("%v: %v", err, p1)
		}
	}
	f := everyAnswer()
	f.overview.Parts = []features.PartResult{
		{Part: features.PartCharging, Status: features.StatusUnavailable, Err: errors.New("down")},
		{Part: features.PartParking, Status: features.StatusNotRequested},
	}
	parts, _ := meta(t, decode(t, do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/places/pl-01-0001/overview", bearer)))["parts"].([]any)
	p0, _ := parts[0].(map[string]any)
	p1, _ := parts[1].(map[string]any)
	if !strings.HasSuffix(p0["problemType"].(string), "/problems/upstream-unavailable") || p1["problemType"] != nil {
		t.Errorf("parts %v", parts)
	}
}

func TestNoPartIsAProblem(t *testing.T) {
	req.Covers(t, "FR-BRIEF-005", "FR-BRIEF-003")
	part := func(p features.Part, s features.Status) features.PartResult {
		return features.PartResult{Part: p, Status: s}
	}
	cases := []struct {
		parts  []features.PartResult
		status int
		slug   string
	}{
		{[]features.PartResult{part(features.PartCharging, features.StatusNotPermitted), part(features.PartParking, features.StatusNotRequested)}, 403, "source-not-permitted"},
		{[]features.PartResult{part(features.PartCharging, features.StatusTimeout), part(features.PartParking, features.StatusNotPermitted)}, 503, "deadline-exhausted"},
		{[]features.PartResult{part(features.PartCharging, features.StatusUnavailable), part(features.PartParking, features.StatusNotPermitted)}, 503, "upstream-unavailable"},
	}
	for _, c := range cases {
		f := &fakeFeatures{overview: features.Overview{Parts: c.parts}, err: features.ErrNoPart}
		assertProblem(t, do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/places/pl-01-0001/overview", bearer), c.status, c.slug)
	}
}

func TestFeatureRefusals(t *testing.T) {
	req.Covers(t, "SEC-030", "SEC-033", "ERR-001")
	targets := []string{
		"/v1/charging-options?at=52.52,13.405", "/v1/parking-options?at=52.52,13.405", "/v1/places/pl-01-0001/overview",
		"/v1/motorways/A8/conditions", "/v1/road-conditions?at=52.52,13.405", "/v1/road-situations/ev-1",
		"/v1/weather-risk?at=52.52,13.405", "/v1/driving-rules?topic=winter_tyres", "/v1/stations?q=koeln",
		"/v1/motorways", "/v1/motorways/A8/parking-options",
	}
	cases := []struct {
		err    error
		status int
		slug   string
	}{
		{access.ErrTermsNotAccepted, 403, "terms-not-accepted"},
		{access.ErrNonePermitted, 403, "source-not-permitted"},
		{store.ErrDeadlineExhausted, 503, "deadline-exhausted"},
		{store.ErrUnavailable, 503, "upstream-unavailable"},
	}
	// One handler per case, shared by the three targets: building a handler
	// registers the whole contract and is the cost of this test (TST-012's 2 s
	// bound was crossed under -race and coverage with fifteen builds).
	for _, c := range cases {
		h := featureHandler(t, config.Defaults(), &fakeFeatures{err: c.err}, nil)
		for _, target := range targets {
			assertProblem(t, do(t, h, http.MethodGet, target, bearer), c.status, c.slug)
		}
	}
	disabled := featureHandler(t, config.Defaults(), nil, nil)
	for _, target := range targets {
		assertProblem(t, do(t, disabled, http.MethodGet, target, bearer), 404, "feature-disabled")
	}
	assertProblem(t, do(t, featureHandler(t, config.Defaults(), &fakeFeatures{err: places.ErrNotFound}, nil), http.MethodGet, targets[2], bearer), 404, "not-found")
}

func TestFeaturePostCheckAbortsTheAnswer(t *testing.T) {
	req.Covers(t, "SEC-033")
	var log bytes.Buffer
	before := httpapi.GateViolations()
	w := do(t, featureHandler(t, config.Defaults(), &fakeFeatures{err: features.ErrGateViolation}, &log), http.MethodGet, "/v1/charging-options?at=52.52,13.405", bearer)
	assertProblem(t, w, 500, "internal")
	if httpapi.GateViolations() != before+1 || !strings.Contains(log.String(), "licence gate post-check aborted an answer") {
		t.Errorf("violations %d, log %s", httpapi.GateViolations()-before, log.String())
	}
}

func TestAWarningLevelOutsideTheScaleIsLoggedByID(t *testing.T) {
	req.Covers(t, "FR-WEATHER-002")
	var log bytes.Buffer
	err := fmt.Errorf("weather warning ww-x, level 7: %w", weather.ErrLevel)
	w := do(t, featureHandler(t, config.Defaults(), &fakeFeatures{err: err}, &log), http.MethodGet, "/v1/weather-risk?at=52.52,13.405", bearer)
	assertProblem(t, w, 500, "internal")
	if !strings.Contains(log.String(), "outside 1 to 4") || !strings.Contains(log.String(), "ww-x") {
		t.Errorf("log %s", log.String())
	}
}

func TestFeatureInputsAreChecked(t *testing.T) {
	req.Covers(t, "NFR-SEC-002", "ERR-005")
	h := featureHandler(t, config.Defaults(), everyAnswer(), nil)
	for _, target := range []string{
		"/v1/charging-options?at=91,0", "/v1/charging-options?at=0,181", "/v1/parking-options?at=999,0",
	} {
		p := assertProblem(t, do(t, h, http.MethodGet, target, bearer), 400, "invalid-parameter")
		errs, _ := p["errors"].([]any)
		e, _ := errs[0].(map[string]any)
		if e["parameter"] != "query.at" {
			t.Errorf("%s: %v", target, p)
		}
	}
	assertProblem(t, do(t, h, http.MethodGet, "/v1/places/pl-01-0001/overview?needs=fuel", bearer), 400, "invalid-parameter")
}

func TestFeatureDefaultsComeFromTheConfiguration(t *testing.T) {
	req.Covers(t, "FR-GEN-002")
	cfg := config.Defaults()
	cfg.Geo.DefaultRadiusM, cfg.Pagination.DefaultLimit, cfg.Compose.PerPartLimit = 750, 7, 3
	f := everyAnswer()
	h := featureHandler(t, cfg, f, nil)
	do(t, h, http.MethodGet, "/v1/charging-options?at=1,2", bearer)
	do(t, h, http.MethodGet, "/v1/parking-options?at=1,2", bearer)
	do(t, h, http.MethodGet, "/v1/places/pl-1/overview", bearer)
	if f.gotCharge.RadiusM != 750 || f.gotCharge.Limit != 7 || f.gotPark.RadiusM != 750 || f.gotPark.Limit != 7 || f.gotOver.RadiusM != 750 || f.gotOver.PerPartLimit != 3 {
		t.Errorf("charging %+v, parking %+v, overview %+v", f.gotCharge, f.gotPark, f.gotOver)
	}
}

func TestFeatureOperationsNameTheirMCPCounterpart(t *testing.T) {
	req.Covers(t, "TEST-009")
	var d struct {
		Paths map[string]map[string]map[string]any `json:"paths"`
	}
	if err := json.Unmarshal(contractBytes(t), &d); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{"/v1/charging-options": "charging station search", "/v1/parking-options": "parking search"} {
		if got := d.Paths[path]["get"]["x-mcp-counterpart"]; got != want {
			t.Errorf("%s: counterpart %v", path, got)
		}
	}
}

func TestChargingSummaryJudgesEachReportByItsOwnFamily(t *testing.T) {
	req.Covers(t, "ENV-041", "FR-ENERGY-004")
	// A site of one family with two reports of the same age, each from a
	// family with its own threshold: only the report within its own
	// family's threshold counts as available now.
	slow, quick := fresh, terms
	slow.Source.Family, slow.StaleAfter = "src-alpha-energy", time.Hour
	quick.Source.Family, quick.StaleAfter = "src-beta-energy", 10*time.Minute
	report := func(fam string) *energy.Availability {
		return &energy.Availability{State: energy.StateAvailable, ObservedAt: fixedNow.Add(-20 * time.Minute), Family: fam}
	}
	f := everyAnswer()
	f.charging.Items[0].Family = "src-gamma-energy"
	f.charging.Items[0].Points = []energy.ChargePoint{{ID: "cp-1", Availability: report("src-alpha-energy")}, {ID: "cp-2", Availability: report("src-beta-energy")}}
	f.charging.Families = []provenance.Family{slow, quick}
	data, _ := decode(t, do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/charging-options?at=52.52,13.405", bearer))["data"].([]any)
	site, _ := data[0].(map[string]any)
	if sum, _ := site["summary"].(map[string]any); sum["availableNow"] != 1.0 {
		t.Errorf("summary %v: each report must use its own family's threshold", sum)
	}
}

// A point's status carries its source's time, not the service's receipt; a
// report whose source states none says so. Whether it counts is judged by the
// receipt, as before, and the site names the publication it was read from.
func TestAChargePointStatusCarriesItsSourcesTime(t *testing.T) {
	req.Covers(t, "FR-ENERGY-004")
	received, stated, version := fixedNow.Add(-time.Minute), fixedNow.Add(-2*time.Hour), "2026-07-01T00:00:16Z"
	f := everyAnswer()
	fam := f.charging.Items[0].Points[0].Availability.Family
	f.charging.Items[0].SourceVersion = &version
	f.charging.Items[0].Points = []energy.ChargePoint{
		{ID: "cp-1", Availability: &energy.Availability{State: energy.StateAvailable, ObservedAt: received, StatedAt: &stated, Family: fam}},
		{ID: "cp-2", Availability: &energy.Availability{State: energy.StateAvailable, ObservedAt: received, Family: fam}},
	}
	data, _ := decode(t, do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/charging-options?at=52.52,13.405", bearer))["data"].([]any)
	site, _ := data[0].(map[string]any)
	points, _ := site["chargePoints"].([]any)
	for i, want := range []map[string]any{
		{"state": "available", "observedAt": stated.UTC().Format(time.RFC3339Nano)},
		{"state": "available", "observedAt": received.UTC().Format(time.RFC3339Nano), "received": true},
	} {
		p, _ := points[i].(map[string]any)
		if !reflect.DeepEqual(p["availability"], any(want)) {
			t.Errorf("point %d: %v, want %v", i+1, p["availability"], want)
		}
	}
	if site["sourceVersion"] != version {
		t.Errorf("sourceVersion %v", site["sourceVersion"])
	}
}

func TestOverviewWithAMissingPartIsPartial(t *testing.T) {
	req.Covers(t, "FR-BRIEF-005", "NFR-RES-003")
	f := everyAnswer()
	f.overview.Parking, f.overview.Partial, f.overview.Charging.Partial = nil, false, false
	f.overview.Parts = []features.PartResult{
		{Part: features.PartCharging, Status: features.StatusOK},
		{Part: features.PartParking, Status: features.StatusTimeout, Err: context.DeadlineExceeded},
	}
	w := do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/places/pl-01-0001/overview", bearer)
	m := meta(t, decode(t, w))
	ws, _ := m["warnings"].([]any)
	if w.Code != http.StatusOK || slices.Contains(warningCodes(m), "withheld") || !strings.Contains(fmt.Sprint(ws), "code:partial detail:At least one asked part is not ok; meta.parts") {
		t.Errorf("status %d, warnings %v", w.Code, ws)
	}
	// A part that was not asked for is no reason to warn.
	f.overview.Parts[1] = features.PartResult{Part: features.PartParking, Status: features.StatusNotRequested}
	m = meta(t, decode(t, do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/places/pl-01-0001/overview?needs=charging", bearer)))
	if slices.Contains(warningCodes(m), "partial") {
		t.Errorf("warnings %v for an answer with every asked part ok", warningCodes(m))
	}
}

func TestFeatureOperationsListTheirRefusals(t *testing.T) {
	req.Covers(t, "ERR-001")
	var d struct {
		Paths map[string]map[string]struct {
			Responses map[string]struct {
				Content map[string]any `json:"content"`
			} `json:"responses"`
		} `json:"paths"`
	}
	if err := json.Unmarshal(contractBytes(t), &d); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{
		"/v1/charging-options", "/v1/parking-options", "/v1/places/{placeId}/overview",
		"/v1/motorways/{road}/conditions", "/v1/road-conditions", "/v1/road-situations/{situationId}",
		"/v1/weather-risk", "/v1/driving-rules",
	} {
		for _, status := range []string{"403", "404", "503"} {
			if _, ok := d.Paths[path]["get"].Responses[status].Content["application/problem+json"]; !ok {
				t.Errorf("%s does not list its %s problem", path, status)
			}
		}
	}
}

// An open storage breaker is 503 upstream-unavailable at once, with
// Retry-After the whole seconds left of its open period (NFR-RES-002).
func TestAnOpenBreakerIsUpstreamUnavailableWithItsRetryAfter(t *testing.T) {
	req.Covers(t, "NFR-RES-002")
	open := fmt.Errorf("%w: %w", store.ErrUnavailable, &breaker.Refusal{State: breaker.Open, RetryAfter: 7200 * time.Millisecond})
	w := do(t, featureHandler(t, config.Defaults(), &fakeFeatures{err: open}, nil), http.MethodGet, "/v1/charging-options?at=52.52,13.405", bearer)
	assertProblem(t, w, 503, "upstream-unavailable")
	if got := w.Header().Get("Retry-After"); got != "8" {
		t.Fatalf("Retry-After %q, want 8", got)
	}
	if !strings.Contains(w.Body.String(), "not asked again until the time given") {
		t.Fatalf("detail does not say the breaker is open: %s", w.Body.String())
	}
	trial := fmt.Errorf("%w: %w", store.ErrUnavailable, &breaker.Refusal{State: breaker.HalfOpen})
	w = do(t, featureHandler(t, config.Defaults(), &fakeFeatures{err: trial}, nil), http.MethodGet, "/v1/charging-options?at=52.52,13.405", bearer)
	if got := w.Header().Get("Retry-After"); got != "1" {
		t.Fatalf("Retry-After %q while the trials run, want 1", got)
	}
}

// TestTermsAreAcceptedPerRequest (owner 2026-11-16): without accept_terms a
// gated site is listed without its occupancy and meta.terms carries the
// terms' text and the parameter that accepts them; with it, the request's
// acceptance reaches the licence gate; terms that are not current are
// refused with the current text; a malformed value is an invalid parameter;
// and an operation whose data no terms gate ignores the parameter.
func TestTermsAreAcceptedPerRequest(t *testing.T) {
	req.Covers(t, "FR-PARK-003", "SEC-030", "FR-BRIEF-008")
	texts := []access.TermsText{
		{Gate: "sid-terms-1", ID: "sid-terms", Version: "1", EffectiveOn: time.Date(2026, 10, 27, 0, 0, 0, 0, time.UTC), Lang: "de", Binding: true, Heading: "2. Lkw", Body: "Angaben ...", URL: "https://viafrei.de/nutzungsbedingungen", ProviderURL: "https://provider.example/terms"},
		{Gate: "sid-terms-1", ID: "sid-terms", Version: "1", EffectiveOn: time.Date(2026, 10, 27, 0, 0, 0, 0, time.UTC), Lang: "en", Heading: "2. Truck", Body: "Figures ...", URL: "https://viafrei.de/en/terms", ProviderURL: "https://provider.example/terms"},
	}
	f := everyAnswer()
	f.parking.Terms = texts
	h := featureHandler(t, config.Defaults(), f, nil)
	w := do(t, h, http.MethodGet, "/v1/parking-options?at=52.52,13.405", bearer)
	meta, _ := decode(t, w)["meta"].(map[string]any)
	terms, _ := meta["terms"].([]any)
	if w.Code != 200 || len(terms) != 1 || f.gotAccept != nil {
		t.Fatalf("without the parameter: %d, accepted %v, %s", w.Code, f.gotAccept, w.Body)
	}
	offer := terms[0].(map[string]any)
	bodies, _ := offer["texts"].([]any)
	de, _ := bodies[0].(map[string]any)
	if offer["parameter"] != "accept_terms" || offer["accept"] != "sid-terms-1" || offer["inForceFrom"] != "2026-10-27" || len(bodies) != 2 || de["binding"] != true || de["body"] != "Angaben ..." {
		t.Errorf("meta.terms %v", offer)
	}

	if w := do(t, h, http.MethodGet, "/v1/parking-options?at=52.52,13.405&accept_terms=sid-terms-1", bearer); w.Code != 200 || !slices.Equal(f.gotAccept, []string{"sid-terms-1"}) {
		t.Errorf("with the parameter: %d, accepted %v", w.Code, f.gotAccept)
	}
	if w := do(t, h, http.MethodGet, "/v1/places/pl-1/overview?accept_terms=sid-terms-1", bearer); w.Code != 200 || !slices.Equal(f.gotAccept, []string{"sid-terms-1"}) {
		t.Errorf("the overview with the parameter: %d, accepted %v", w.Code, f.gotAccept)
	}
	for _, bad := range []string{"sid", "sid-terms-1,sid-terms-1", "SID-1"} {
		assertProblem(t, do(t, h, http.MethodGet, "/v1/parking-options?at=52.52,13.405&accept_terms="+bad, bearer), 400, "invalid-parameter")
	}

	stale := featureHandler(t, config.Defaults(), &fakeFeatures{err: &features.TermsRefusal{Texts: texts}}, nil)
	for _, target := range []string{"/v1/parking-options?at=52.52,13.405&accept_terms=sid-terms-0", "/v1/places/pl-1/overview?accept_terms=sid-terms-0"} {
		p := assertProblem(t, do(t, stale, http.MethodGet, target, bearer), 403, "terms-not-accepted")
		if terms, _ := p["terms"].([]any); len(terms) != 1 || terms[0].(map[string]any)["accept"] != "sid-terms-1" {
			t.Errorf("%s: %v", target, p)
		}
	}

	if w := do(t, h, http.MethodGet, "/v1/charging-options?at=52.52,13.405&accept_terms=not-even%20a-gate", bearer); w.Code != 200 {
		t.Errorf("charging with the parameter: %d %s", w.Code, w.Body)
	}
}

func TestChargingFilters(t *testing.T) {
	req.Covers(t, "FR-ENERGY-004", "ENV-040")
	f := everyAnswer()
	f.charging.Dropped = &energy.Dropped{NotFree: 2, Stale: 1}
	h := featureHandler(t, config.Defaults(), f, nil)
	w := do(t, h, http.MethodGet, "/v1/charging-options?at=52.52,13.405&min_kw=50&max_kw=149&connector=ccs2&operator=EnBW%20mobility%2B%20AG&conditions=open247,card&only_available=true", bearer)
	body := w.Body.String()
	want := energy.Filter{Connector: "ccs2", MaxKw: 149, OperatorKey: "enbw", Terms: []string{"open247", "card"}, OnlyAvailable: true,
		StatusMaxAge: config.Defaults().Charging.StatusMaxAge}
	if w.Code != http.StatusOK || !reflect.DeepEqual(f.gotCharge.Filter, want) {
		t.Fatalf("%d asked %+v: %s", w.Code, f.gotCharge.Filter, body)
	}
	for _, s := range []string{`"maxKw":149`, `"connector":"ccs2"`, `"operator":"enbw"`, `"conditions":["open247","card"]`, `"onlyAvailable":true`, `"dropped":{"notFree":2,"stale":1,"noStatus":0}`} {
		if !strings.Contains(body, s) {
			t.Errorf("answer lacks %s: %s", s, body)
		}
	}
	if strings.Contains(body, `"inRadius"`) {
		t.Errorf("an answer without inRadius states it: %s", body)
	}
	// The page counts the circle's sites (mcp #292).
	f.charging.InRadiusAll = 37
	if body = do(t, h, http.MethodGet, "/v1/charging-options?at=52.52,13.405&min_kw=350", bearer).Body.String(); !strings.Contains(body, `"total":37`) {
		t.Errorf("no page total: %s", body)
	}
	n := 7
	f.charging.InRadius = &n
	if body = do(t, h, http.MethodGet, "/v1/charging-options?at=52.52,13.405&min_kw=350", bearer).Body.String(); !strings.Contains(body, `"inRadius":7`) {
		t.Errorf("an empty answer lacks its circle's count: %s", body)
	}
	f.charging.InRadius = nil
	assertProblem(t, do(t, h, http.MethodGet, "/v1/charging-options?at=52.52,13.405&min_kw=150&max_kw=50", bearer), 400, "invalid-parameter")
	assertProblem(t, do(t, h, http.MethodGet, "/v1/charging-options?at=52.52,13.405&operator=GmbH", bearer), 400, "invalid-parameter")
	assertProblem(t, do(t, h, http.MethodGet, "/v1/charging-options?at=52.52,13.405&conditions=cheap", bearer), 400, "invalid-parameter")
}

func TestMotorwayParkingAnswer(t *testing.T) {
	req.Covers(t, "FR-PARK-002", "SEC-030")
	f := everyAnswer()
	f.parking.Scope = &parking.Scope{Sites: 9, WithoutOccupancy: 4}
	h := featureHandler(t, config.Defaults(), f, nil)
	w := do(t, h, http.MethodGet, "/v1/motorways/a%207/parking-options?kind=rest_area&facilities=shower&limit=3", bearer)
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	if !reflect.DeepEqual(f.gotPark, parking.Query{Road: "A7", Kind: "rest_area", Amenities: []string{"shower"}, Limit: 3, Around: true}) {
		t.Errorf("asked %+v", f.gotPark)
	}
	body := decode(t, w)
	m := meta(t, body)
	q, _ := m["query"].(map[string]any)
	if q["road"] != "A7" || q["kind"] != "rest_area" || q["freeMin"] != 0.0 {
		t.Errorf("query %v", q)
	}
	// The scope is over every page, whatever limit asks (#319).
	if sc, _ := m["scope"].(map[string]any); sc["sites"] != 9.0 || sc["withoutOccupancy"] != 4.0 || len(sc) != 2 {
		t.Errorf("scope %v", m["scope"])
	}
	data, _ := body["data"].([]any)
	if len(data) != 2 {
		t.Fatalf("data %v", data)
	}
	// A site stated without a distance (Unranged) has distanceM null.
	if d, ok := data[1].(map[string]any)["distanceM"]; !ok || d != nil {
		t.Errorf("the Toll Collect site's distance %v (stated %v)", d, ok)
	}
	if w := do(t, h, http.MethodGet, "/v1/motorways/B7/parking-options", bearer); w.Code != http.StatusBadRequest {
		t.Errorf("a federal road: %d", w.Code)
	}
	f.err = errors.New("down")
	if w := do(t, h, http.MethodGet, "/v1/motorways/A7/parking-options", bearer); w.Code < 500 {
		t.Errorf("a failed read: %d", w.Code)
	}
}
