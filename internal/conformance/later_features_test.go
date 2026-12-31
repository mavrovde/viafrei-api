package conformance_test

import (
	"context"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/catalogue"
	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/now"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/refresh"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/rules"
	"github.com/mavrovde/viafrei-api/internal/domain/spot"
	"github.com/mavrovde/viafrei-api/internal/domain/streets"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
	"github.com/mavrovde/viafrei-api/internal/domain/translation"
	"github.com/mavrovde/viafrei-api/internal/domain/weather"
)

// laterFeatures answers every operation of 0.3.0's inventory mapping with an
// empty answer: the conformance fakes embed it, their tests read the
// operations they name.
type laterFeatures struct{}

func (laterFeatures) ChargingPlaces(context.Context, access.Record, features.PlaceQuery) (features.PlacesAnswer, error) {
	return features.PlacesAnswer{}, nil
}

func (laterFeatures) SpeedCameras(context.Context, access.Record, roads.SpeedQuery) (features.SpeedAnswer, error) {
	return features.SpeedAnswer{}, nil
}

func (laterFeatures) Sharing(context.Context, access.Record, transit.SharingQuery) (features.SharingAnswer, error) {
	return features.SharingAnswer{}, nil
}

func (laterFeatures) RequestRefresh(context.Context, access.Record, refresh.Ask) (refresh.Request, error) {
	return refresh.Request{State: refresh.NoneDue}, nil
}

func (laterFeatures) Refresh(context.Context, access.Record, string) (refresh.Request, error) {
	return refresh.Request{State: refresh.NoneDue}, nil
}

func (laterFeatures) TrainBoard(context.Context, access.Record, features.TrainBoardQuery) (features.TrainBoardAnswer, error) {
	return features.TrainBoardAnswer{}, nil
}

func (laterFeatures) CityTraffic(context.Context, access.Record, roads.CityTrafficQuery) (features.CityTrafficAnswer, error) {
	return features.CityTrafficAnswer{}, nil
}

func (laterFeatures) RoadContext(context.Context, access.Record, roads.ContextQuery) (features.RoadContextAnswer, error) {
	return features.RoadContextAnswer{}, nil
}

func (laterFeatures) CoachDepartures(context.Context, access.Record, transit.CoachQuery) (features.CoachesAnswer, error) {
	return features.CoachesAnswer{}, nil
}

func (laterFeatures) ParkingBays(context.Context, access.Record, parking.BayQuery) (features.BaysAnswer, error) {
	return features.BaysAnswer{}, nil
}

func (laterFeatures) Addresses(context.Context, access.Record, places.AddressQuery) (features.AddressAnswer, error) {
	return features.AddressAnswer{}, nil
}

func (laterFeatures) Pois(context.Context, access.Record, places.PoiQuery) (features.PoiAnswer, error) {
	return features.PoiAnswer{}, nil
}

func (laterFeatures) Poi(context.Context, access.Record, int64) (features.PoiPickAnswer, error) {
	return features.PoiPickAnswer{}, nil
}

func (laterFeatures) GemeindeByAGS(context.Context, access.Record, string) (places.AgsGemeinde, features.Answer[struct{}], error) {
	return places.AgsGemeinde{}, features.Answer[struct{}]{}, nil
}

func (laterFeatures) Location(context.Context, access.Record, places.LocationQuery) (features.LocationAnswer, error) {
	return features.LocationAnswer{}, nil
}

func (laterFeatures) PageLocation(_ context.Context, _ access.Record, _ geo.Point, fams []provenance.Family) (*features.LocationAnswer, []provenance.Family, error) {
	return nil, fams, nil
}

func (laterFeatures) Disruptions(context.Context, access.Record, transit.DisruptionQuery) (features.DisruptionAnswer, error) {
	return features.DisruptionAnswer{}, nil
}

func (laterFeatures) Nearby(context.Context, access.Record, features.NearbyQuery) (features.NearbyAnswer, error) {
	return features.NearbyAnswer{}, nil
}

func (laterFeatures) LowEmissionZones(context.Context, access.Record, rules.ZoneQuery) (features.ZonesAnswer, error) {
	return features.ZonesAnswer{}, nil
}

func (laterFeatures) LorryRules(context.Context, access.Record, roads.LorryQuery) (features.LorryAnswer, error) {
	return features.LorryAnswer{}, nil
}

func (laterFeatures) PlaceLorry(context.Context, access.Record, geo.Point) (features.PlaceLorryAnswer, error) {
	return features.PlaceLorryAnswer{}, nil
}

func (laterFeatures) Sources(context.Context, access.Record, string) ([]features.ListedSource, features.Answer[struct{}], error) {
	return nil, features.Answer[struct{}]{}, nil
}

func (laterFeatures) Motorways(context.Context, access.Record, roads.CatalogueQuery) (features.MotorwaysAnswer, error) {
	return features.MotorwaysAnswer{}, nil
}

func (laterFeatures) MotorwayRoadWeather(context.Context, access.Record, string) (features.MotorwayRoadWeatherAnswer, error) {
	return features.MotorwayRoadWeatherAnswer{}, nil
}

func (laterFeatures) MotorwayCrossings(context.Context, access.Record, string) (features.CrossingsAnswer, error) {
	return features.CrossingsAnswer{}, nil
}

func (laterFeatures) MotorwayPlans(context.Context, access.Record, string) (features.PlansAnswer, error) {
	return features.PlansAnswer{}, nil
}

func (laterFeatures) MotorwayAlong(context.Context, access.Record, string, features.AlongQuery) (features.AlongAnswer, error) {
	return features.AlongAnswer{}, nil
}

func (laterFeatures) MotorwayPlaces(context.Context, access.Record, string) (features.PlacesAlongAnswer, error) {
	return features.PlacesAlongAnswer{}, nil
}

func (laterFeatures) MotorwayWeather(context.Context, access.Record, string) (features.MotorwayWeatherAnswer, error) {
	return features.MotorwayWeatherAnswer{}, nil
}

func (laterFeatures) StateTimeline(context.Context, access.Record, string) (features.TimelineAnswer, error) {
	return features.TimelineAnswer{}, nil
}

func (laterFeatures) MotorwayTimeline(context.Context, access.Record, string) (features.TimelineAnswer, error) {
	return features.TimelineAnswer{}, nil
}

func (laterFeatures) FuelBoard(context.Context, access.Record, time.Duration) (energy.FuelBoard, error) {
	return energy.FuelBoard{}, nil
}

func (laterFeatures) RoadFacts(context.Context, access.Record, catalogue.RoadPage) (features.RoadFactsAnswer, error) {
	return features.RoadFactsAnswer{}, nil
}

func (laterFeatures) RoadSituations(context.Context, access.Record, catalogue.RoadPage, int) (features.RoadSituationsAnswer, error) {
	return features.RoadSituationsAnswer{}, nil
}

func (laterFeatures) MotorwayFuel(context.Context, access.Record, string, *roads.StretchQuery, time.Duration) (features.MotorwayFuelAnswer, error) {
	return features.MotorwayFuelAnswer{}, nil
}

func (laterFeatures) FuelNational(context.Context, access.Record, time.Duration, int) (energy.FuelNational, error) {
	return energy.FuelNational{}, nil
}

func (laterFeatures) FuelStation(context.Context, access.Record, string, time.Duration) (energy.FuelStationPage, features.Answer[struct{}], error) {
	return energy.FuelStationPage{}, features.Answer[struct{}]{}, nil
}

func (laterFeatures) ChargingSite(context.Context, access.Record, string, time.Duration) (features.Answer[energy.Site], error) {
	return features.Answer[energy.Site]{}, nil
}

func (laterFeatures) ChargingSitePlaces(_ context.Context, _ access.Record, _ energy.Site, fams []provenance.Family) (energy.SiteContext, []provenance.Family, error) {
	return energy.SiteContext{}, fams, nil
}

func (laterFeatures) National(context.Context, access.Record, time.Duration) (features.NationalAnswer, error) {
	return features.NationalAnswer{}, nil
}

func (laterFeatures) AffectedStations(context.Context, access.Record, int, string) ([]transit.Affected, features.Answer[struct{}], error) {
	return nil, features.Answer[struct{}]{}, nil
}

func (laterFeatures) Now(context.Context, access.Record, []now.Topic) (features.NowAnswer, error) {
	return features.NowAnswer{}, nil
}

func (laterFeatures) CataloguePage(context.Context, access.Record, catalogue.Query) (catalogue.Page, features.Answer[struct{}], error) {
	return catalogue.Page{Items: []catalogue.Entry{}}, features.Answer[struct{}]{}, nil
}

func (laterFeatures) Spot(context.Context, access.Record, spot.Ask) (spot.Hit, bool, features.Answer[struct{}], error) {
	return spot.Hit{}, false, features.Answer[struct{}]{}, nil
}

func (laterFeatures) PlacesCoverage(context.Context, access.Record) (places.Coverage, features.Answer[struct{}], error) {
	return places.Coverage{}, features.Answer[struct{}]{}, nil
}

func (laterFeatures) WeatherCell(context.Context, access.Record, string, *geo.Point, int) (features.CellAnswer, error) {
	return features.CellAnswer{}, nil
}

func (laterFeatures) StateWarnings(context.Context, access.Record, string) ([]weather.StateWarning, features.Answer[struct{}], error) {
	return nil, features.Answer[struct{}]{}, nil
}

func (laterFeatures) PlaceNeighbours(context.Context, access.Record, string, roads.NeighboursQuery) (features.NeighboursAnswer, error) {
	return features.NeighboursAnswer{}, nil
}

func (laterFeatures) PlaceNeighboursAt(context.Context, access.Record, geo.Point, roads.NeighboursQuery) (features.NeighboursAnswer, error) {
	return features.NeighboursAnswer{}, nil
}

func (laterFeatures) StateFacts(context.Context, access.Record, string) (features.StateFactsAnswer, error) {
	return features.StateFactsAnswer{}, nil
}

func (laterFeatures) StateAlerts(context.Context, access.Record, string, int) (features.StateAlertsAnswer, error) {
	return features.StateAlertsAnswer{}, nil
}

func (laterFeatures) ResolvePlace(context.Context, access.Record, string) (features.ResolveAnswer, error) {
	return features.ResolveAnswer{}, nil
}

func (laterFeatures) CarParkPage(_ context.Context, list []roads.PlacedCarPark, from, to int) ([]roads.PlacedCarPark, error) {
	return list[from:to], nil
}

func (laterFeatures) CarParksAlong(context.Context, access.Record, string) (features.CarParksAlongAnswer, error) {
	return features.CarParksAlongAnswer{}, nil
}

func (laterFeatures) MotorwayCharging(context.Context, access.Record, string, energy.HeldFilter) (features.MotorwayChargingAnswer, error) {
	return features.MotorwayChargingAnswer{}, nil
}

func (laterFeatures) MotorwayExit(context.Context, access.Record, string, string) (features.MotorwayExitAnswer, error) {
	return features.MotorwayExitAnswer{}, nil
}

func (laterFeatures) MotorwayAround(context.Context, access.Record, features.AroundQuery) (features.MotorwayAroundAnswer, error) {
	return features.MotorwayAroundAnswer{}, nil
}

func (laterFeatures) MapMotorways(context.Context, access.Record) (features.MapMotorwaysAnswer, error) {
	return features.MapMotorwaysAnswer{}, nil
}

func (laterFeatures) MapMotorwayStates(context.Context, access.Record, *int) (features.MapMotorwayStatesAnswer, error) {
	return features.MapMotorwayStatesAnswer{}, nil
}

func (laterFeatures) MapRailStations(context.Context, access.Record) (features.MapRailStationsAnswer, error) {
	return features.MapRailStationsAnswer{}, nil
}

func (laterFeatures) MapStreets(context.Context, access.Record, streets.Frame) (features.MapStreetsAnswer, error) {
	return features.MapStreetsAnswer{}, nil
}

func (laterFeatures) MapTowns(context.Context, access.Record, places.MapTownsQuery) (features.MapTownsAnswer, error) {
	return features.MapTownsAnswer{}, nil
}

func (laterFeatures) MapWeatherDistricts(context.Context, access.Record, *int) (features.MapWeatherDistrictsAnswer, error) {
	return features.MapWeatherDistrictsAnswer{}, nil
}

func (laterFeatures) SpeedAlong(context.Context, access.Record, roads.SpeedAlongQuery) (features.SpeedAlongAnswer, error) {
	return features.SpeedAlongAnswer{}, nil
}

func (laterFeatures) MapRailDelays(context.Context, access.Record, string) (features.MapRailDelaysAnswer, error) {
	return features.MapRailDelaysAnswer{}, nil
}

func (laterFeatures) CardTexts(context.Context, []features.CardText) ([]*translation.Result, []provenance.Family, error) {
	return nil, nil, nil
}
