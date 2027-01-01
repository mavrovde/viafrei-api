package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/answers"
	refs "github.com/mavrovde/viafrei-api/internal/domain/catalogue"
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

// Features is the port to the feature use cases.
type Features interface {
	Charging(ctx context.Context, key access.Record, q energy.Query) (features.Answer[energy.Site], error)
	ChargingPlaces(ctx context.Context, key access.Record, q features.PlaceQuery) (features.PlacesAnswer, error)
	Parking(ctx context.Context, key access.Record, q parking.Query) (features.Answer[parking.Site], error)
	Overview(ctx context.Context, key access.Record, q features.OverviewQuery) (features.Overview, error)
	MotorwayConditions(ctx context.Context, key access.Record, q roads.CorridorQuery) (features.Conditions, error)
	RoadConditions(ctx context.Context, key access.Record, q roads.AreaQuery) (features.Conditions, error)
	RoadSituation(ctx context.Context, key access.Record, id string) (features.Answer[roads.Situation], error)
	WeatherRisk(ctx context.Context, key access.Record, q weather.Query) (features.WeatherRisk, error)
	DrivingRules(ctx context.Context, key access.Record, topic string) (rules.Topic, features.Answer[rules.Rule], error)
	LorryBanOutlook(ctx context.Context, key access.Record, states []string, days int) (rules.BanOutlook, features.Answer[struct{}], error)
	LowEmissionZones(ctx context.Context, key access.Record, q rules.ZoneQuery) (features.ZonesAnswer, error)
	LorryRules(ctx context.Context, key access.Record, q roads.LorryQuery) (features.LorryAnswer, error)
	PlaceLorry(ctx context.Context, key access.Record, at geo.Point) (features.PlaceLorryAnswer, error)
	Motorways(ctx context.Context, key access.Record, q roads.CatalogueQuery) (features.MotorwaysAnswer, error)
	MotorwayTimeline(ctx context.Context, key access.Record, road string) (features.TimelineAnswer, error)
	MotorwayWeather(ctx context.Context, key access.Record, road string) (features.MotorwayWeatherAnswer, error)
	MotorwayRoadWeather(ctx context.Context, key access.Record, road string) (features.MotorwayRoadWeatherAnswer, error)
	MotorwayCrossings(ctx context.Context, key access.Record, road string) (features.CrossingsAnswer, error)
	MotorwayPlans(ctx context.Context, key access.Record, road string) (features.PlansAnswer, error)
	MotorwayAlong(ctx context.Context, key access.Record, road string, q features.AlongQuery) (features.AlongAnswer, error)
	MotorwayPlaces(ctx context.Context, key access.Record, road string) (features.PlacesAlongAnswer, error)
	Sources(ctx context.Context, key access.Record, domain string) ([]features.ListedSource, features.Answer[struct{}], error)
	Stations(ctx context.Context, key access.Record, q transit.Query) (features.Answer[transit.Station], error)
	Departures(ctx context.Context, key access.Record, q transit.DepartureQuery) (features.Board, error)
	StopBoards(ctx context.Context, key access.Record, q transit.StopBoardsQuery) (features.StopBoards, error)
	CardTexts(ctx context.Context, asks []features.CardText) ([]*translation.Result, []provenance.Family, error)
	StationPage(ctx context.Context, key access.Record, q features.StationPageQuery) (features.StationPage, error)
	Facilities(ctx context.Context, key access.Record, q transit.FacilityQuery) (features.StationFacilities, error)
	StopFacilities(ctx context.Context, key access.Record, ids []string, limit int) ([]*features.StationFacilities, error)
	RequestRefresh(ctx context.Context, key access.Record, a refresh.Ask) (refresh.Request, error)
	Refresh(ctx context.Context, key access.Record, id string) (refresh.Request, error)
	CityTraffic(ctx context.Context, key access.Record, q roads.CityTrafficQuery) (features.CityTrafficAnswer, error)
	RoadContext(ctx context.Context, key access.Record, q roads.ContextQuery) (features.RoadContextAnswer, error)
	CoachDepartures(ctx context.Context, key access.Record, q transit.CoachQuery) (features.CoachesAnswer, error)
	ParkingBays(ctx context.Context, key access.Record, q parking.BayQuery) (features.BaysAnswer, error)
	TrainBoard(ctx context.Context, key access.Record, q features.TrainBoardQuery) (features.TrainBoardAnswer, error)
	Places(ctx context.Context, key access.Record, q places.Query) (features.Answer[places.Place], error)
	ResolvePlace(ctx context.Context, key access.Record, text string) (features.ResolveAnswer, error)
	FuelStations(ctx context.Context, key access.Record, q energy.FuelQuery) (features.FuelStations, error)
	FuelBoard(ctx context.Context, key access.Record, window time.Duration) (energy.FuelBoard, error)
	// FuelNational answers the national fuel figure for key over window
	// (fuel.national_window), stating each grade sampled over minStations or more.
	FuelNational(ctx context.Context, key access.Record, window time.Duration, minStations int) (energy.FuelNational, error)
	FuelStation(ctx context.Context, key access.Record, id string, held time.Duration) (energy.FuelStationPage, features.Answer[struct{}], error)
	ChargingSite(ctx context.Context, key access.Record, id string, statusMaxAge time.Duration) (features.Answer[energy.Site], error)
	ChargingSitePlaces(ctx context.Context, key access.Record, site energy.Site, fams []provenance.Family) (energy.SiteContext, []provenance.Family, error)
	HydrogenStations(ctx context.Context, key access.Record, q energy.HydrogenQuery) (features.HydrogenStations, error)
	SpeedCameras(ctx context.Context, key access.Record, q roads.SpeedQuery) (features.SpeedAnswer, error)
	SpeedAlong(ctx context.Context, key access.Record, q roads.SpeedAlongQuery) (features.SpeedAlongAnswer, error)
	CarParksAlong(ctx context.Context, key access.Record, road string) (features.CarParksAlongAnswer, error)
	CarParkPage(ctx context.Context, list []roads.PlacedCarPark, from, to int) ([]roads.PlacedCarPark, error)
	MotorwayCharging(ctx context.Context, key access.Record, road string, f energy.HeldFilter) (features.MotorwayChargingAnswer, error)
	MotorwayFuel(ctx context.Context, key access.Record, road string, q *roads.StretchQuery, window time.Duration) (features.MotorwayFuelAnswer, error)
	RoadSituations(ctx context.Context, key access.Record, p refs.RoadPage, limit int) (features.RoadSituationsAnswer, error)
	RoadFacts(ctx context.Context, key access.Record, p refs.RoadPage) (features.RoadFactsAnswer, error)
	MotorwayExit(ctx context.Context, key access.Record, road, exitID string) (features.MotorwayExitAnswer, error)
	MotorwayAround(ctx context.Context, key access.Record, q features.AroundQuery) (features.MotorwayAroundAnswer, error)
	MapMotorways(ctx context.Context, key access.Record) (features.MapMotorwaysAnswer, error)
	MapMotorwayStates(ctx context.Context, key access.Record, hour *int) (features.MapMotorwayStatesAnswer, error)
	MapRailStations(ctx context.Context, key access.Record) (features.MapRailStationsAnswer, error)
	MapRailDelays(ctx context.Context, key access.Record, lang string) (features.MapRailDelaysAnswer, error)
	MapTowns(ctx context.Context, key access.Record, q places.MapTownsQuery) (features.MapTownsAnswer, error)
	MapStreets(ctx context.Context, key access.Record, f streets.Frame) (features.MapStreetsAnswer, error)
	MapWeatherDistricts(ctx context.Context, key access.Record, hour *int) (features.MapWeatherDistrictsAnswer, error)
	Disruptions(ctx context.Context, key access.Record, q transit.DisruptionQuery) (features.DisruptionAnswer, error)
	Nearby(ctx context.Context, key access.Record, q features.NearbyQuery) (features.NearbyAnswer, error)
	Sharing(ctx context.Context, key access.Record, q transit.SharingQuery) (features.SharingAnswer, error)
	Addresses(ctx context.Context, key access.Record, q places.AddressQuery) (features.AddressAnswer, error)
	Pois(ctx context.Context, key access.Record, q places.PoiQuery) (features.PoiAnswer, error)
	Poi(ctx context.Context, key access.Record, poiKey int64) (features.PoiPickAnswer, error)
	GemeindeByAGS(ctx context.Context, key access.Record, ags string) (places.AgsGemeinde, features.Answer[struct{}], error)
	Location(ctx context.Context, key access.Record, q places.LocationQuery) (features.LocationAnswer, error)
	PageLocation(ctx context.Context, key access.Record, at geo.Point, fams []provenance.Family) (*features.LocationAnswer, []provenance.Family, error)
	National(ctx context.Context, key access.Record, fuelWindow time.Duration) (features.NationalAnswer, error)
	AffectedStations(ctx context.Context, key access.Record, limit int, state string) ([]transit.Affected, features.Answer[struct{}], error)
	CataloguePage(ctx context.Context, key access.Record, q refs.Query) (refs.Page, features.Answer[struct{}], error)
	Spot(ctx context.Context, key access.Record, a spot.Ask) (spot.Hit, bool, features.Answer[struct{}], error)
	Now(ctx context.Context, key access.Record, topics []now.Topic) (features.NowAnswer, error)
	StateWarnings(ctx context.Context, key access.Record, land string) ([]weather.StateWarning, features.Answer[struct{}], error)
	StateAlerts(ctx context.Context, key access.Record, land string, limit int) (features.StateAlertsAnswer, error)
	StateFacts(ctx context.Context, key access.Record, state string) (features.StateFactsAnswer, error)
	StateTimeline(ctx context.Context, key access.Record, state string) (features.TimelineAnswer, error)
	PlaceNeighbours(ctx context.Context, key access.Record, id string, q roads.NeighboursQuery) (features.NeighboursAnswer, error)
	PlaceNeighboursAt(ctx context.Context, key access.Record, at geo.Point, q roads.NeighboursQuery) (features.NeighboursAnswer, error)
	PlacesCoverage(ctx context.Context, key access.Record) (places.Coverage, features.Answer[struct{}], error)
	WeatherCell(ctx context.Context, key access.Record, target string, at *geo.Point, minLevel int) (features.CellAnswer, error)
}

// counterpartExtension names the MCP capability an operation answers the
// same facts as (TEST-009): the parity harness compares the two.
const counterpartExtension = "x-mcp-counterpart"

// Position is a WGS 84 position, rounded to six decimals.
type Position struct {
	Lat float64 `json:"lat" minimum:"-90" maximum:"90" doc:"Latitude in decimal degrees."`
	Lon float64 `json:"lon" minimum:"-180" maximum:"180" doc:"Longitude in decimal degrees."`
}

// nullableObjects are the object members that are null when unknown
// (ENV-040). huma cannot mark a referenced schema nullable, so the document is
// amended once every operation is registered.
const schemaPrefix = "#/components/schemas/"

var nullableObjects = []struct{ schema, member string }{
	{"FuelStationEnvelope", "data"},
	{"ChargePoint", "availability"},
	{"LorryOutlookData", "now"},
	{"BoardChoices", "dropped"},
	{"BoardWindow", "choices"},
	{"MotorwayWarning", "stretch"},
	{"MotorwayWarning", "location"},
	{"MotorwayRoadStation", "junction"},
	{"MotorwaySpeedCamera", "counts"},
	{"MotorwaySpeedCamera", "junction"},
	{"MotorwayCarPark", "junction"},
	{"MotorwayChargingSite", "junction"},
	{"MotorwayChargingSite", "status"},
	{"ExitWay", "towards"},
	{"MotorwayExitData", "interchange"},
	{"ExitWay", "next"},
	{"MotorwaySpeedCamera", "location"},
	{"MotorwaySpeedCamera", "office"},
	{"NowArea", "seen"},
	{"NowReport", "direction"},
	{"NowReport", "location"},
	{"ChargingPlace", "address"},
	{"FuelStation", "address"},
	{"ChargingSite", "bay"},
	{"CityCount", "usual"},
	{"ChargingSite", "sourceEnded"},
	{"ChargingSitePage", "bay"},
	{"ChargingSitePage", "sourceEnded"},
	{"ChargingSitePage", "town"},
	{"ChargingSitePage", "nearestExit"},
	{"ChargingPlace", "status"},
	{"ChargingPlace", "price"},
	{"MotorwayRow", "counts"},
	{"MotorwayState", "counts"},
	{"MotorwayRow", "ends"},
	{"StateTown", "counts"},
	{"StateFactsData", "extent"},
	{"MotorwayData", "motorway"},
	{"MotorwayData", "roadStatus"},
	{"MotorwayBlock", "measured"},
	{"MotorwayData", "roadWide"},
	{"RoadWide", "measured"},
	{"MotorwayEntryView", "jam"},
	{"MotorwayJam", "trend"},
	{"MotorwayJam", "usual"},
	{"MotorwayJam", "howLong"},
	{"RefreshData", "queue"},
	{"HydrogenData", "nearest"},
	{"DisruptionData", "punctuality"},
	{"DisruptionData", "alertsCoverage"},
	{"DisruptionPunctuality", "previous"},
	{"LocationData", "gemeinde"},
	{"LocationData", "junction"},
	{"LocationData", "borderGemeinde"},
	{"StationFacilitiesData", "platforms"},
	{"StationPageEnvelope", "data"},
	{"PageFacilities", "location"},
	{"StationStaff", "openingHours"},
	{"PlatformsStation", "station"},
	{"PlatformAccess", "heightCm"},
	{"DisruptionData", "line"},
	{"SpeedCamera", "counts"},
	{"SpeedCamera", "location"},
	{"SpeedCamera", "office"},
	{"LocationZone", "plaque"},
	{"LocationData", "address"},
	{"LocationData", "municipality"},
	{"LocationData", "district"},
	{"LocationData", "state"},
	{"LocationData", "lowEmissionZone"},
	{"MotorwayData", "coverage"},
	{"ParkingSite", "occupancy"},
	{"ParkingListing", "occupancy"},
	{"ParkingSite", "address"}, {"ParkingListing", "address"},
	{"ResolvePlaceEnvelope", "data"}, {"ResolvedPlace", "poi"}, {"SuggestedPlace", "poi"},
	{"ParkingMeta", "around"},
	{"TrainBoardData", "capped"},
	{"TrainBoardData", "interchange"},
	{"RoadSituation", "location"},
	{"RoadSituation", "lanes"},
	{"RoadSection", "lanes"},
	{"RoadSituation", "position"},
	{"RoadSituation", "jamEnd"},
	{"RoadSituation", "town"},
	{"MotorwayPlanEntry", "location"}, {"MotorwayPlanEntry", "mapPoint"},
	{"MotorwayAlongData", "webcams"}, {"AlongWebcam", "junction"},
	{"MotorwayAlongData", "messages"}, {"MotorwayAlongData", "bridges"}, {"AlongMessage", "location"}, {"AlongMessage", "junction"},
	{"AlongDetour", "location"}, {"AlongDetour", "junction"},
	{"MotorwayAlongData", "borders"}, {"MotorwayAlongData", "detours"}, {"AlongContextItem", "junction"},
	{"AlongStandingDetour", "fromJunction"}, {"AlongStandingDetour", "toJunction"}, {"AlongStandingDetour", "junction"}, {"AlongBridge", "location"}, {"AlongBridge", "junction"},
	{"MotorwayAlongData", "lorryNetwork"}, {"AlongLorryRestriction", "location"}, {"AlongLorryRestriction", "junctionFrom"}, {"AlongLorryRestriction", "junctionTo"},
	{"AlongLorryStretch", "junctionFrom"}, {"AlongLorryStretch", "junctionTo"},
	{"MotorwayPlanEntry", "facts"},
	{"MotorwayPlanEntry", "place"},
	{"MotorwayPlanPlace", "town"},
	{"FuelBoardStation", "town"},
	{"FuelStation", "openingHours"}, {"FuelStationData", "openingHours"}, {"MotorwayFuelStation", "openingHours"},
	{"StationsQuery", "at"},
	{"WarningArea", "geometry"},
	{"WeatherWarning", "english"},
	{"ChargePoint", "prices"}, {"ChargingPlace", "priceWithFees"}, {"ChargePrices", "perKwh"}, {"ChargePrices", "perMinute"}, {"ChargePrices", "perSession"},
	{"ChargingClassPrice", "lowest"},
	{"ZoneVerdict", "plaque"},
	{"MotorwayAroundData", "entry"}, {"MotorwayAroundData", "near"}, {"MotorwayAroundData", "next"}, {"MotorwayAroundData", "piece"},
	{"MotorwayAroundData", "other"}, {"MotorwayAroundData", "stretch"}, {"MotorwayAroundData", "trip"},
	{"AroundItemOut", "jam"}, {"AroundItemOut", "situation"}, {"AroundJam", "weather"}, {"AroundCrossingOut", "otherExit"}, {"AroundRelated", "otherExit"},
	{"AroundMap", "context"}, {"AroundContextOut", "streets"},
}

func amendNullableObjects(api huma.API) {
	reg := api.OpenAPI().Components.Schemas.Map()
	// A nullable enumeration must list null, or null fails it.
	for _, s := range reg {
		for _, p := range s.Properties {
			if p.Nullable && len(p.Enum) > 0 && !slices.Contains(p.Enum, nil) {
				p.Enum = append(p.Enum, nil)
			}
		}
	}
	inlined := []string{}
	nullable := slices.Clone(nullableObjects)
	for name, s := range reg {
		if s.Properties["factsStatedOn"] != nil { // it states a place's facts
			for _, member := range []string{"openingHours", "fee", "maxStay", "payment", "maxHeight"} {
				if s.Properties[member] != nil {
					nullable = append(nullable, struct{ schema, member string }{name, member})
				}
			}
		}
	}
	for _, n := range nullable {
		// A schema exists only while an operation that answers it is
		// registered: an operation endpoints.disabled names is not, and
		// its schemas are not in the document, so nothing is inlined. The
		// referenced object is written inline, typed object or null.
		s, ok := reg[n.schema]
		if !ok {
			continue
		}
		ref := s.Properties[n.member]
		name := strings.TrimPrefix(ref.Ref, schemaPrefix)
		inline := *reg[name]
		inline.Nullable, inline.Description = true, ref.Description
		s.Properties[n.member] = &inline
		inlined = append(inlined, name)
	}
	// An inlined object that no operation reaches by reference any more
	// leaves components.schemas. Left registered, it makes huma marshal the
	// whole document twice, once to find the unused schemas and once
	// without them: most of what the first /v1/openapi.json costs (TST-012).
	reached := reachedSchemas(api.OpenAPI())
	for _, name := range inlined {
		if !reached[name] {
			delete(reg, name)
		}
	}
}

// documentJSON is what huma's own MarshalJSON writes for a document whose
// schemas are all reached (everySchemaReached), without its second half: huma
// parses the whole document again to look for schemas no operation reaches,
// more than half of what the first /v1/openapi.json cost (TST-012).
func documentJSON(o *huma.OpenAPI) ([]byte, error) {
	doc := map[string]any{"openapi": o.OpenAPI, "info": o.Info}
	for _, f := range []struct {
		name  string
		value any
		set   bool
	}{
		{"jsonSchemaDialect", o.JSONSchemaDialect, o.JSONSchemaDialect != ""},
		{"servers", o.Servers, len(o.Servers) > 0},
		{"paths", o.Paths, len(o.Paths) > 0},
		{"webhooks", o.Webhooks, len(o.Webhooks) > 0},
		{"components", o.Components, o.Components != nil},
		{"security", o.Security, o.Security != nil},
		{"tags", o.Tags, len(o.Tags) > 0},
		{"externalDocs", o.ExternalDocs, o.ExternalDocs != nil},
	} {
		if f.set {
			doc[f.name] = f.value
		}
	}
	maps.Copy(doc, o.Extensions)
	return json.Marshal(doc)
}

// everySchemaReached refuses a document whose components.schemas holds a
// schema no operation reaches: huma would marshal the whole document twice
// on every first /v1/openapi.json to leave it out (TST-012).
func everySchemaReached(o *huma.OpenAPI) error {
	reached := reachedSchemas(o)
	var unreached []string
	for name := range o.Components.Schemas.Map() {
		if !reached[name] {
			unreached = append(unreached, name)
		}
	}
	if len(unreached) > 0 {
		slices.Sort(unreached)
		return fmt.Errorf("httpapi: no operation reaches the schemas %v; huma would marshal the document twice to leave them out", unreached)
	}
	return nil
}

// reachedSchemas is the set of components.schemas names the operations
// reach by reference, directly or through other schemas.
func reachedSchemas(o *huma.OpenAPI) map[string]bool {
	reg := o.Components.Schemas.Map()
	reached := map[string]bool{}
	var walk func(s *huma.Schema)
	walk = func(s *huma.Schema) {
		if s == nil {
			return
		}
		if s.Ref != "" {
			name := strings.TrimPrefix(s.Ref, schemaPrefix)
			if !reached[name] {
				reached[name] = true
				walk(reg[name])
			}
			return
		}
		for _, p := range s.Properties {
			walk(p)
		}
		walk(s.Items)
		if a, ok := s.AdditionalProperties.(*huma.Schema); ok {
			walk(a)
		}
		for _, l := range [][]*huma.Schema{s.OneOf, s.AnyOf, s.AllOf} {
			for _, x := range l {
				walk(x)
			}
		}
		walk(s.Not)
	}
	content := func(c map[string]*huma.MediaType) {
		for _, m := range c {
			walk(m.Schema)
		}
	}
	params := func(ps []*huma.Param) {
		for _, p := range ps {
			walk(p.Schema)
		}
	}
	body := func(b *huma.RequestBody) {
		if b != nil {
			content(b.Content)
		}
	}
	response := func(r *huma.Response) {
		content(r.Content)
		for _, h := range r.Headers {
			walk(h.Schema)
		}
	}
	for _, item := range o.Paths {
		params(item.Parameters)
		for _, op := range []*huma.Operation{item.Get, item.Put, item.Post, item.Delete, item.Options, item.Head, item.Patch, item.Trace} {
			if op == nil {
				continue
			}
			params(op.Parameters)
			body(op.RequestBody)
			for _, r := range op.Responses {
				response(r)
			}
		}
	}
	// The shared definitions answers refer to (the shared headers among
	// them): huma counts every reference of the document, these too.
	for _, h := range o.Components.Headers {
		walk(h.Schema)
	}
	for _, p := range o.Components.Parameters {
		walk(p.Schema)
	}
	for _, b := range o.Components.RequestBodies {
		body(b)
	}
	for _, r := range o.Components.Responses {
		response(r)
	}
	return reached
}

func position(p geo.Point) Position {
	r := p.Rounded()
	return Position{Lat: r.Lat, Lon: r.Lon}
}

// FreshnessEntry is one entry of meta.freshness.
type FreshnessEntry struct {
	Family      string     `json:"family" doc:"The source family."`
	DataAsOf    *time.Time `json:"dataAsOf" nullable:"true" doc:"The instant up to which the family's data was last known current. It advances when the data is confirmed unchanged, so it is not the instant of the last change in the data. Null when the family's data has never been known current."`
	AgeS        *int64     `json:"ageS" nullable:"true" doc:"The data's age in whole seconds when the answer's rows were read; 0 for data dated later, null when dataAsOf is. That read may lie before generatedAt, so generatedAt minus dataAsOf can be more."`
	StaleAfterS int64      `json:"staleAfterS" doc:"The family's design threshold: data older than this is stale. A family with no fixed interval, which is never stale, has 9007199254740991 (2^53 - 1, the largest integer every JSON reader holds exactly), which no age passes: its age is shown only."`
	Stale       bool       `json:"stale" doc:"True when ageS is above staleAfterS, or dataAsOf is unknown; never for a family with no fixed interval."`
	// LastCheckedAt is the family's newest read: when its source was last
	// asked and its data found current, a new or a confirmed unchanged copy.
	LastCheckedAt *time.Time `json:"lastCheckedAt" nullable:"true" doc:"When the family's source was last asked and its data found current, whether it brought a new copy or confirmed the data unchanged (UTC); null when it never was. Beside dataAsOf it says how recently an unchanged answer was confirmed."`
	// Role is what the family is in the answer.
	Role string `json:"role" enum:"sweep,warnings,reference,source" doc:"What the family is in an answer: sweep, the motorway operator's own reading of every motorway; warnings, the official weather warnings; reference, a register or another source with no fixed interval; source, any other. Open enumeration."`
}

// neverStaleS is staleAfterS of a family with no fixed interval: the /v1
// contract states a threshold for every family (VER-001), and no age passes
// this one, so ageS > staleAfterS still says whether the family is stale.
const neverStaleS int64 = 1<<53 - 1

// staleAfterS is the threshold of a freshness entry: its own, or
// neverStaleS for a family that is never stale.
func staleAfterS(fr provenance.Freshness) int64 {
	if fr.StaleAfterS == nil {
		return neverStaleS
	}
	return *fr.StaleAfterS
}

// Notes are the verbatim licence notes of the contributing families.
type Notes struct {
	Condition []string `json:"condition" doc:"Conditions the data may only be used under, and what a publisher says of its data (where it records little, so that no entry is no all-clear); show them with the data. A dated condition names the Europe/Berlin day its data was read."`
	Purpose   []string `json:"purpose" doc:"Purposes the data may only be used for; show them with the data."`
}

// notesByFamily are the families' licence notes, each family's own, for
// every family with one; never nil.
func notesByFamily(fams []provenance.Family) map[string]Notes {
	out := map[string]Notes{}
	for _, f := range fams {
		one := []provenance.Family{f}
		n := Notes{Condition: conditionNotes(one), Purpose: provenance.Notes(one, provenance.Purpose)}
		if len(n.Condition)+len(n.Purpose) > 0 {
			out[f.Source.Family] = n
		}
	}
	return out
}

// conditionNotes are the conditions of fams, then what their sources say of
// their data.
func conditionNotes(fams []provenance.Family) []string {
	return append(provenance.Notes(fams, provenance.Condition), provenance.Notes(fams, provenance.Statement)...)
}

// SourceStatement is one entry of meta.statements: what a source says of its
// own data.
type SourceStatement struct {
	Family       string  `json:"family" doc:"The source family whose data the text is about, as in meta.attribution."`
	Text         string  `json:"text" doc:"What the source says of its data; the same text as in the family's notes.condition."`
	TextLanguage string  `json:"textLanguage" doc:"The language of text (BCP 47): the one asked, or de where no translation is held."`
	Area         *string `json:"area" nullable:"true" doc:"The official key of the Land, the Kreis or the Gemeinde the text speaks of (2, 5 or 8 digits); null when it is of none."`
}

// statementsOf are what the sources of fams say of their data, in their
// order; nil when none says anything.
func statementsOf(fams []provenance.Family) []SourceStatement {
	var out []SourceStatement
	for _, f := range fams {
		for _, n := range f.Notes {
			if n.Kind == provenance.Statement {
				out = append(out, SourceStatement{Family: f.Source.Family, Text: n.Text, TextLanguage: n.Lang, Area: optional(n.Area)})
			}
		}
	}
	return out
}

// DataWarning is one entry of meta.warnings of a data answer.
type DataWarning struct {
	Code   string `json:"code" enum:"partial,withheld,data_stale,served_stale,unknown_kind,kinds_left_out" doc:"Stable warning code; clients tolerate codes they do not know. partial: a source or a part that could answer did not, or its data is unavailable on this instance, so rows may be missing. withheld: a source family that could answer was left out, or its gated values were, under the key's licence terms."`
	Detail string `json:"detail" doc:"What the warning means for this answer."`
}

// DataMeta is the meta member of every data answer (ENV-001 to ENV-006).
type DataMeta struct {
	ResponseMeta
	AsOf        *time.Time       `json:"asOf" nullable:"true" doc:"The oldest dataAsOf of the live families of meta.freshness: those with a staleAfterS of at most 10800 (a source read at least hourly), and those whose live figures the answer carries (a departure's realtime source, a recorded train board, a charge point's fresh status); when none is live, of the families whose rows the answer lists, not of one that only names or places them (a district's gazetteer, the station register's name). A register (a daily or rarer load, the timetable, OpenStreetMap) states its instant in its own freshness entry only. Null when one of those is unknown."`
	Freshness   []FreshnessEntry `json:"freshness" doc:"One entry per contributing source family."`
	Attribution []Attribution    `json:"attribution" doc:"One entry per contributing source family; clients displaying the data must show its text."`
	Notes       Notes            `json:"notes"`
	// LampFamilies is additive: the families a lamp rests on.
	LampFamilies []string `json:"lampFamilies,omitempty" doc:"The families of the answer that a lamp rests on (role sweep or warnings in meta.freshness): while one of them is stale, the absence of reports is no green. Absent when the answer has none."`
	// NotesByFamily is additive: notes as before, split by family.
	NotesByFamily map[string]Notes `json:"notesByFamily" doc:"The licence notes of meta.notes split by the source family each belongs to, so a client prints a note beside that family's attribution; one entry per family that has a note, empty when none has. A note the answer itself adds (a dated caveat of the answer) is in meta.notes only."`
	// Statements is additive: which of the notes are what a source says of its
	// data, and no condition of its licence.
	Statements []SourceStatement `json:"statements,omitempty" doc:"What the sources of the answer say of their own data (where one records little, so that no entry is no all-clear): show each beside its family's rows, and where the answer lists none. Each text also stands in meta.notes.condition and in the family's notesByFamily. Absent when no source says anything."`
	Warnings   []DataWarning     `json:"warnings" doc:"Warnings about this answer; empty when there is none."`
}

// Page is the paging member of a list answer.
type Page struct {
	Limit   int  `json:"limit" doc:"The limit applied."`
	HasMore bool `json:"hasMore" doc:"True when more items lie within the radius than were returned."`
}

func attribution(r access.Source) Attribution {
	return Attribution{
		Family: r.Family, Domain: r.Domain, Publisher: r.Publisher, Text: r.AttributionText,
		Licence: r.Licence, LicenceURL: r.LicenceURL, ShareAlike: r.ShareAlike,
		ShareAlikeOffer: r.ShareAlikeOffer, TermsURL: r.TermsURL, SourceURL: r.SourceURL,
		CreditPlacement: optional(answers.Of(r.Family).CreditPlacement),
	}
}

const (
	// partialDetail is the text of the withheld warning.
	partialDetail = "A source family that could answer was withheld under the key's licence terms."
	termsDetail   = "Sites marked termsRequired are listed without their occupancy until their terms are accepted."
	// unavailableDetail says that a family is switched off (sources.disabled
	// or sources.terms_gated_off, api#111 K5, B9): its data is unavailable,
	// which is not "no data".
	unavailableDetail = "A source family that answers this question is switched off on this instance: its data is unavailable, which is not the same as no data."
	// unnotedDetail says that a family's figures are not given because the
	// register lacks a note they may only be given beside (api#111 K5, B5):
	// unavailable as well, for a cause of its own, and not "no data".
	unnotedDetail = "A source family that answers this question may only be given beside its register notes, and one of them is missing: its data is unavailable, which is not the same as no data."
	// unansweredDetail is the text of the partial warning of an answer that
	// names no cause of its own.
	unansweredDetail = "A source that could answer did not answer: its data is unavailable, which is not the same as no data."
	partDetail       = "At least one asked part is not ok; meta.parts says why."
	staleDetail      = "The data of at least one family is older than its design threshold; see meta.freshness."
)

// dataMeta is the meta of an answer that credits fams; withheld warns, with
// withheldText, that something was left out under the key's licence terms.
// What did not answer is warned of by unanswered.
func (s *server) dataMeta(ctx context.Context, fams []provenance.Family, at time.Time, withheld bool, withheldText string) DataMeta {
	m := DataMeta{ResponseMeta: s.envelopeMeta(ctx), Freshness: []FreshnessEntry{}, Attribution: []Attribution{}, Warnings: []DataWarning{},
		NotesByFamily: notesByFamily(fams), Statements: statementsOf(fams)}
	noteFamilies(ctx, fams)
	var fs []provenance.Freshness
	for _, f := range fams {
		fr := f.Assess(at)
		noteFreshness(ctx, f, fr, at)
		fs = append(fs, fr)
		m.Freshness = append(m.Freshness, FreshnessEntry{Family: fr.Family, DataAsOf: utc(fr.DataAsOf), AgeS: fr.AgeS, StaleAfterS: staleAfterS(fr), Stale: fr.Stale,
			LastCheckedAt: utcOrNil(f.ReadAt), Role: roleOf(f)})
		if answers.LampRole(roleOf(f)) {
			m.LampFamilies = append(m.LampFamilies, fr.Family)
		}
		m.Attribution = append(m.Attribution, attribution(f.Source))
		if !f.FilledUntil.IsZero() {
			// A filled year is wrong from the next new year on: no stored
			// answer states it past then, nor validates one that does not.
			noteBound(ctx, f.FilledUntil)
			noteShown(ctx, "filled "+f.Source.Family+" until "+f.FilledUntil.Format(time.RFC3339))
		}
	}
	m.AsOf = utc(provenance.AsOf(fs))
	m.Notes = Notes{Condition: conditionNotes(fams), Purpose: provenance.Notes(fams, provenance.Purpose)}
	if withheld {
		m.Warnings = append(m.Warnings, DataWarning{Code: "withheld", Detail: withheldText})
	}
	if provenance.AnyStale(fs) {
		m.Warnings = append(m.Warnings, DataWarning{Code: "data_stale", Detail: staleDetail})
	}
	return m
}

// answerMeta is the meta of the answer a, with what was withheld from the key
// and what did not answer.
func (s *server) answerMeta(ctx context.Context, a features.Answer[struct{}]) DataMeta {
	m := s.dataMeta(ctx, a.Families, a.At, a.Partial, partialDetail)
	if a.Unanswered {
		return unanswered(m, unansweredDetail)
	}
	return m
}

// unanswered is m with the warning that something did not answer, for the
// causes details; m itself when there are none.
func unanswered(m DataMeta, details ...string) DataMeta {
	if len(details) > 0 {
		m.Warnings = append(m.Warnings, DataWarning{Code: "partial", Detail: strings.Join(details, " ")})
	}
	return m
}

// withoutSources is m with the warning that the answer may lack the entries
// of missing (features.Conditions.Missing); m itself when there are none.
func withoutSources(ctx context.Context, m DataMeta, missing []string) DataMeta {
	if len(missing) == 0 {
		return m
	}
	names := strings.Join(missing, ", ")
	noteShown(ctx, "without "+names)
	return unanswered(m, "The entries of these sources may be missing, because how they are answered cannot be read at the moment: "+names+".")
}

// roleOf is the role the source states, else what its interval says.
func roleOf(f provenance.Family) string {
	switch how := answers.Of(f.Source.Family); {
	case how.Role != "":
		return how.Role
	case f.NeverStale:
		return answers.RoleReference
	}
	return answers.RoleSource
}

// noteFreshness tells the cache how the family's freshness entry changes with
// the clock: its stale flag is part of the ETag, and a family not yet stale
// turns stale once its age passes staleAfterS whole seconds. Data dated after
// at counts from its own instant (Assess gives it the age zero until then).
func noteFreshness(ctx context.Context, f provenance.Family, fr provenance.Freshness, at time.Time) {
	noteShown(ctx, "freshness "+fr.Family+" stale="+strconv.FormatBool(fr.Stale))
	known := f.KnownCurrent()
	if fr.Stale || known == nil {
		return
	}
	if known.After(at) {
		noteChangesAt(ctx, *known)
	}
	if t, ok := f.TurnsStale(); ok {
		noteChangesAt(ctx, t)
	}
}

// featureProblem maps a refusal of the feature use cases to its problem.
func (s *server) featureProblem(ctx context.Context, err error) *Problem {
	if p := termsProblem(ctx, err); p != nil {
		return p
	}
	switch {
	case errors.Is(err, access.ErrTermsNotAccepted):
		return newProblem(ctx, SlugTermsNotAccepted, "Every source family that could answer needs its terms accepted first.", 0)
	case errors.Is(err, access.ErrNonePermitted):
		return newProblem(ctx, SlugSourceNotPermitted, "No source family that could answer is permitted to this key.", 0)
	case errors.Is(err, access.ErrForbiddenItem):
		gateViolations.Add(1)
		s.log.ErrorContext(ctx, "licence gate post-check aborted an answer", "requestId", RequestIDFrom(ctx), "error", err)
		return newProblem(ctx, SlugInternal, "An unexpected fault occurred; quote the request id.", 0)
	case errors.Is(err, features.ErrUnsure), errors.Is(err, roads.ErrNoRegister):
		return newProblem(ctx, SlugNotReady, "The address is known, but its source is not up to date: whether the page has ended cannot be told now.", max(1, int(s.cfg.Pages.UnsureRetry.Seconds())))
	case errors.Is(err, places.ErrGone):
		return newProblem(ctx, SlugGone, "The place of this page no longer exists.", 0)
	case errors.Is(err, transit.ErrGone):
		return newProblem(ctx, SlugGone, "The station of this page is closed.", 0)
	case errors.Is(err, transit.ErrNotFound):
		return newProblem(ctx, SlugNotFound, "No station with this id.", 0)
	case errors.Is(err, energy.ErrGone):
		return newProblem(ctx, SlugGone, "The charging site of this page is closed.", 0)
	case errors.Is(err, energy.ErrNotFound):
		return newProblem(ctx, SlugNotFound, "No filling station or charging site with this id.", 0)
	case errors.Is(err, places.ErrOutsideGermany):
		return newProblem(ctx, SlugNotFound, "No German place at this position.", 0)
	case errors.Is(err, places.ErrNotFound):
		return newProblem(ctx, SlugNotFound, "No place with this id.", 0)
	case errors.Is(err, roads.ErrUnknownRoad):
		return newProblem(ctx, SlugNotFound, "No road with this reference.", 0)
	case errors.Is(err, energy.ErrIndexNotComputed):
		// The keeper reads the index at its next tick.
		return newProblem(ctx, SlugNotReady, "The index of charging sites and filling stations is not computed yet after a start.", max(1, int(s.cfg.DB.KeptTick.Seconds())))
	case errors.Is(err, energy.ErrUnknownTown):
		return newProblem(ctx, SlugNotFound, "No Gemeinde with this key.", 0)
	case errors.Is(err, features.ErrCommercialUse):
		return newProblem(ctx, SlugSourceNotPermitted, "Charging prices are compared for consumer answers alone; the key's plan is for commercial use.", 0)
	case errors.Is(err, refs.ErrNotComputed):
		// The keeper reads the lasting roads at its next tick.
		return newProblem(ctx, SlugNotReady, "Which roads hold something lasting is not computed yet after a start.", max(1, int(s.cfg.DB.KeptTick.Seconds())))
	case errors.Is(err, roads.ErrUnknownExit):
		return newProblem(ctx, SlugInvalidParameter, "from_exit or to_exit names no junction of this motorway; listMotorways gives a road's exits.", 0)
	case errors.Is(err, roads.ErrNoSuchHour):
		return newProblem(ctx, SlugNotFound, "This hour is not a past full hour of the current Berlin day.", 0)
	case errors.Is(err, roads.ErrUnknownSituation):
		return newProblem(ctx, SlugNotFound, "No situation with this id.", 0)
	case errors.Is(err, rules.ErrUnknownTopic):
		return newProblem(ctx, SlugNotFound, "No rule topic with this code.", 0)
	case errors.Is(err, weather.ErrNoCell):
		return newProblem(ctx, SlugNotFound, "No DWD warn cell is held at this place or under this name.", 0)
	case errors.Is(err, features.ErrAreaNotCell):
		return newProblem(ctx, SlugInvalidParameter, "A Land, Regierungsbezirk or Kreis takes no single warn cell: name a town in it, or give a warn cell.", 0)
	case errors.Is(err, weather.ErrLevel):
		// A stored level outside 1 to 4 is never re-graded (FR-WEATHER-002):
		// the answer fails and the log names the warning.
		s.log.ErrorContext(ctx, "a stored weather warning level is outside 1 to 4", "requestId", RequestIDFrom(ctx), "error", err)
		return newProblem(ctx, SlugInternal, "An unexpected fault occurred; quote the request id.", 0)
	default:
		return s.storageProblem(ctx, err)
	}
}

// featureResponses adds the answers every feature operation can give to the
// keyed ones, so the document lists them by status (ERR-001): notFound says
// what a 404 means for the operation.
func featureResponses(api huma.API, op *huma.Operation, notFound string) {
	problem := map[string]*huma.MediaType{ProblemContentType: {
		Schema: api.OpenAPI().Components.Schemas.Schema(reflect.TypeFor[Problem](), true, "Problem"),
	}}
	op.Responses["403"] = &huma.Response{
		Description: "The key's plan lacks the operation's scope (scope-denied), or no source family that could answer is permitted to it (source-not-permitted, or terms-not-accepted when only the acceptance of terms is missing).",
		Content:     problem,
	}
	op.Responses["404"] = &huma.Response{Description: notFound, Content: problem}
	op.Responses["503"] = &huma.Response{
		Description: "Storage did not answer in time (deadline-exhausted) or is unavailable (upstream-unavailable), or the admission refused the request under load (overloaded, when admission.shed_status is 503); retryable, with Retry-After. While storage cannot answer, a stored answer of the same request read no longer than the stale allowance of its domain (cache.stale_if_error) ago is sent instead, as a 200 with the served_stale warning and its Age.",
		Headers:     map[string]*huma.Param{"Retry-After": {Schema: &huma.Schema{Type: huma.TypeInteger}}},
		Content:     problem,
	}
}

// goneResponse adds the answer to a page slug whose page is gone to op,
// after featureResponses: gone says when it is given.
func goneResponse(op *huma.Operation, gone string) {
	op.Responses["410"] = &huma.Response{Description: gone, Content: op.Responses["404"].Content}
}

const featureOffDoc = "The operation is switched off on this instance (feature-disabled)."

// featuresOff answers a feature operation of an instance without storage.
func (s *server) featuresOff(ctx context.Context) error {
	if s.features == nil {
		return newProblem(ctx, SlugFeatureDisabled, "Feature operations are switched off on this instance.", 0)
	}
	return nil
}

// AtPosition is the at query parameter every position operation shares.
type AtPosition struct {
	At    string `query:"at" required:"true" pattern:"^-?[0-9]{1,3}(\\.[0-9]+)?,-?[0-9]{1,3}(\\.[0-9]+)?$" example:"52.52,13.405" doc:"The position: lat,lon in decimal degrees (WGS 84)."`
	point geo.Point
}

// Resolve reads the position (huma calls it after the schema checks).
func (a *AtPosition) Resolve(huma.Context) []error {
	p, err := geo.ParsePoint(a.At)
	if err != nil {
		return []error{&huma.ErrorDetail{Location: "query.at", Message: err.Error(), Value: a.At}}
	}
	a.point = p
	return nil
}

// Near is the near-a-position input of the list operations.
type Near struct {
	AtPosition
	RadiusM int `query:"radius_m" minimum:"1" maximum:"50000" doc:"Search radius in metres. Default: geo.default_radius_m."`
	Limit   int `query:"limit" minimum:"1" maximum:"100" doc:"Most items to return. Default: pagination.default_limit."`
}

func (s *server) radius(r int) int {
	if r == 0 {
		return s.cfg.Geo.DefaultRadiusM
	}
	return r
}

func (s *server) limit(l int) int {
	if l == 0 {
		return s.cfg.Pagination.DefaultLimit
	}
	return l
}

// NearQuery is meta.query of a near search: the input actually answered.
type NearQuery struct {
	At      Position `json:"at"`
	RadiusM int      `json:"radiusM" doc:"The radius applied, in metres."`
}

// ----------------------------------------------------------------- charging

// ChargingInput is the input of listChargingOptions.
type ChargingInput struct {
	TownOrPosition
	RadiusM       int      `query:"radius_m" minimum:"1" maximum:"50000" doc:"Search radius in metres, with at. Default: geo.default_radius_m."`
	Limit         int      `query:"limit" minimum:"1" maximum:"100" doc:"Most items to return. Default: pagination.default_limit."`
	Sort          string   `query:"sort" enum:"distance,price,power" doc:"distance (default, nearest first), power (the highest power of the points kept first) or price (the lowest price per kWh first, as chargePoints[].ranking compares it; then the sites whose price is shown and not compared; then those that publish none). price needs power_class, since slow charging is always cheaper than fast, and is for consumer answers alone (403 for a key of commercial use). Within blocks of the order by price (charging.price_block, 50 sites) a site whose live status says that no point is free yields to the others."`
	PowerClass    string   `query:"power_class" enum:"ac,dc_below_150,from_150" doc:"Only points of this class, whose prices are compared with one another: ac, dc_below_150 (direct current below 150 kW) or from_150 (150 kW and more). A point whose source does not state enough to tell is in none."`
	Cursor        string   `query:"cursor" pattern:"^[0-9]{1,7}$" doc:"Pages of the list: 0 for the first, then the meta.page.nextCursor of the page before. Not with only_available."`
	MinKw         float64  `query:"min_kw" minimum:"0" maximum:"1000" doc:"Only sites with at least one point of at least this power, in kW, and of each only those points. Default 0."`
	MaxKw         float64  `query:"max_kw" minimum:"0" maximum:"1000" doc:"Only points of at most this power, in kW, with a stated power; never below min_kw. Default 0, no upper limit."`
	Connector     string   `query:"connector" enum:"ccs2,type2,chademo,mcs" doc:"Only points with this plug: ccs2 (CCS Combo 2), type2 (Typ 2, AC), chademo or mcs (Megawatt Charging System, for lorries)."`
	Operator      string   `query:"operator" minLength:"1" maxLength:"80" doc:"Only sites of this operator brand, as a person names it. Spellings of one brand match together: the brand key is the first word of three letters or more that is not a legal-form or generic word (GmbH, Stadtwerke, Mobility, ...). Sites whose source names no operator are left out."`
	Conditions    []string `query:"conditions" enum:"open247,card,free,public" doc:"Only sites with one point that meets every listed term: open247 (open around the clock), card (pay by card at the charger), free (free of charge; a zero ad-hoc price counts for 90 days after its update), public (open to the public, not customers only). With group=place the point may be that of any record of the place, one record that states all of them, where the listed point itself states the opposite of none: the item's terms then say them and alsoFamilies names the source (the register, mostly)."`
	OnlyAvailable bool     `query:"only_available" doc:"Only sites with a point reported available now. The nearest 100 sites are examined; meta.dropped counts the others by reason, so a site whose status is unknown is never silently hidden. Default false."`
	Access        string   `query:"access" enum:"public,restricted,all" default:"public" doc:"Who may use the site."`
	Group         string   `query:"group" enum:"place" doc:"place: one item a place, as the MCP charging search answers: the records of one place (an operator's site, the Bundesnetzagentur register's rows of it, one building listed per charging unit) folded into one item named by its name and address, with item.place. Takes every filter of the points (min_kw, max_kw, connector, operator, conditions, only_available), each asked of the points before the records are folded; not access other than public. Default: one item a site record."`
	operatorKey   string
}

// Resolve reads the position, refuses a lower power limit above the upper
// one and an operator that names no brand, and keeps the operator's key.
func (in *ChargingInput) Resolve(ctx huma.Context) []error {
	errs := append(in.TownOrPosition.Resolve(ctx), in.refusedWithGroup()...)
	errs = append(errs, in.refusedIndexed()...)
	if in.MaxKw > 0 && in.MinKw > in.MaxKw {
		errs = append(errs, &huma.ErrorDetail{Location: "query.max_kw", Message: "the upper power limit is below min_kw", Value: in.MaxKw})
	}
	if u := ctx.URL(); in.Operator != "" || u.Query().Has("operator") {
		k, ok := energy.OperatorKey(in.Operator)
		if !ok {
			errs = append(errs, &huma.ErrorDetail{Location: "query.operator", Message: "names no operator, only legal-form or generic words: name the brand", Value: in.Operator})
		}
		in.operatorKey = k
	}
	return errs
}

// indexed is whether the question is one of the index (energy.Query.Indexed).
func (in *ChargingInput) indexed() bool {
	return energy.Query{AGS: in.AGS, Sort: in.Sort, Class: energy.PowerClass(in.PowerClass), Paged: in.Cursor != ""}.Indexed()
}

// refusedIndexed are the inputs a question of the index does not take.
func (in *ChargingInput) refusedIndexed() []error {
	var errs []error
	refuse := func(name, why string, value any) {
		errs = append(errs, &huma.ErrorDetail{Location: "query." + name, Message: why, Value: value})
	}
	if in.Sort == energy.SortPrice && in.PowerClass == "" {
		refuse("power_class", "power_class is required with sort=price: prices of slow and fast charging are not compared", nil)
	}
	if in.Cursor != "" && in.OnlyAvailable {
		refuse("cursor", "not with only_available, which examines the first sites alone", in.Cursor)
	}
	if !in.indexed() {
		return errs
	}
	if in.Group != "" {
		refuse("group", "not with ags, sort, power_class or cursor, whose items are one a place already", in.Group)
	}
	if in.Access != "" && in.Access != string(energy.FilterPublic) {
		refuse("access", "ags, sort, power_class and cursor list public sites alone", in.Access)
	}
	return errs
}

// Availability is the last reported state of a charge point.
type Availability struct {
	State      string    `json:"state" enum:"available,occupied,reserved,out_of_order,unknown,other,stale" doc:"Open enumeration; treat an unknown value as other. reserved is never sent: a point reported reserved is answered occupied, as the MCP capability answers it. stale: the report is older than the status age limit (30 minutes by default) or than its family's freshness threshold, and is not counted in summary.availableNow."`
	ObservedAt time.Time `json:"observedAt" doc:"When the state was reported, as its source states it (its publication's time, else the record's), never later than the service received it; under group=place, when it was last confirmed. The age limits of state are measured from the receipt, so a current state may carry an older time."`
	Received   bool      `json:"received,omitempty" doc:"True when the source states no time of its own: observedAt is then when the service received the report; absent otherwise."`
}

// ChargePoint is one point of a charging site.
type ChargePoint struct {
	ID           string              `json:"id"`
	RecordID     *string             `json:"recordId,omitempty" doc:"Only with group=place: the id of the record the point belongs to, as getWatch takes it (kind charger, target). A place may be several records, and only some of them may report a state: to watch the place, watch the record of a point whose availability is not null, not the place's first."`
	Current      *string             `json:"current" nullable:"true" enum:"ac,dc,other" doc:"The current delivered; null when not published."`
	MaxPowerKw   *float64            `json:"maxPowerKw" nullable:"true" doc:"The point's highest power in kW; null when not published."`
	Availability *Availability       `json:"availability" doc:"The last report; null when none is published, or when the last one says nothing (its state unknown or not a known code)."`
	Connectors   []ChargingConnector `json:"connectors" doc:"The point's plugs as its source publishes them, each named in the answer's language, with the point's power and a count of 1; empty when none is published (never inferred from the power)."`
	Terms        ChargeTerms         `json:"terms" doc:"The point's terms of use as its register states them (the terms the conditions filter keeps by): true or false as stated, null when not stated."`
	FurtherFee   bool                `json:"furtherFee" doc:"The operator publishes a fee above zero beside the price per kWh: a minute, a charging session, or for the time the point is taken (a blocking fee). false: none is published, which does not say that there is none."`
	Prices       *ChargePrices       `json:"prices" doc:"Every price the operator publishes for the point; null when it publishes none."`
	Ranking      *PointRanking       `json:"ranking,omitempty" doc:"Only with sort=price: whether and how the point's price is compared."`
}

// ChargeTerms are a charge point's terms of use, each true, false, or null
// when its register does not state it.
type ChargeTerms struct {
	Open247 *bool `json:"open247" nullable:"true" doc:"Open around the clock (the register's opening hours: always, or restricted)."`
	Card    *bool `json:"card" nullable:"true" doc:"Payment by card at the point."`
	Free    *bool `json:"free" nullable:"true" doc:"Free of charge: false where a further fee is published (furtherFee), else as the register states it, else false for a price above zero, else true for an ad-hoc price of zero dated within the last 90 days."`
	Public  *bool `json:"public" nullable:"true" doc:"Parking open to the public (false: for customers only)."`
}

// chargeTermsOf are the terms of a point that meets held of the terms said.
func chargeTermsOf(held, said []string) ChargeTerms {
	of := func(k string) *bool {
		if !slices.Contains(said, k) {
			return nil
		}
		v := slices.Contains(held, k)
		return &v
	}
	return ChargeTerms{Open247: of("open247"), Card: of("card"), Free: of("free"), Public: of("public")}
}

// siteTerms are the terms of use of a site with the points pts: a term is
// held when one point holds it, stated when one point states it (the
// platform's charging card facets: a site keeps a term when some point
// holds it, and is counted as stating none when no point states it).
func siteTerms(pts []ChargePoint) ChargeTerms {
	var out ChargeTerms
	join := func(site **bool, point *bool) {
		if point != nil && (*site == nil || *point) {
			v := *point
			*site = &v
		}
	}
	for _, p := range pts {
		join(&out.Open247, p.Terms.Open247)
		join(&out.Card, p.Terms.Card)
		join(&out.Free, p.Terms.Free)
		join(&out.Public, p.Terms.Public)
	}
	return out
}

// operatorKeyOf is an operator name's brand key (energy.OperatorKey), nil
// when it names none or there is no name.
func operatorKeyOf(name *string) *string {
	if name == nil {
		return nil
	}
	if k, ok := energy.OperatorKey(*name); ok {
		return &k
	}
	return nil
}

// ChargingSummary sums up a site.
type ChargingSummary struct {
	ChargePoints int      `json:"chargePoints" doc:"How many points are listed: every point of the site, or under min_kw those of at least that power."`
	AvailableNow *int     `json:"availableNow" nullable:"true" doc:"Listed points whose report is available and not stale; null when no listed point has a report that says something and is not stale."`
	MaxPowerKw   *float64 `json:"maxPowerKw" nullable:"true" doc:"The highest power of any point, in kW; null when none is published."`
}

// ChargingSite is one item of listChargingOptions.
type ChargingSite struct {
	ID            string               `json:"id"`
	Name          *string              `json:"name" nullable:"true"`
	Operator      *string              `json:"operator" nullable:"true"`
	OperatorKey   *string              `json:"operatorKey" nullable:"true" example:"enbw" doc:"The operator's brand key: the first word of three letters or more (or a short brand) that is not a legal-form or generic word, lower case, as the operator filter matches by; null when the operator names no brand or none is published."`
	Location      Position             `json:"location"`
	DistanceM     int                  `json:"distanceM" doc:"Distance from the asked position, in metres."`
	Access        string               `json:"access" enum:"public,restricted,unknown,other" doc:"Open enumeration; treat an unknown value as other."`
	Summary       ChargingSummary      `json:"summary"`
	ChargePoints  []ChargePoint        `json:"chargePoints"`
	SourceFamily  string               `json:"sourceFamily" doc:"The source family of the item; its attribution is in meta.attribution."`
	AlsoFamilies  []string             `json:"alsoFamilies" doc:"The other families the item credits: the status sources whose reports its points state, the sources of the bays in bay and, under group=place, the sources of the place's other records; their attribution is in meta.attribution. Empty when sourceFamily states everything."`
	Place         *ChargingPlace       `json:"place,omitempty" doc:"Only with group=place: the place this item stands for. The item is then its first record, name is the place's label (its name and address, never a record id), and chargePoints are every record's points."`
	Slug          *string              `json:"slug" nullable:"true" doc:"The slug of the site's charging page (operator, town, street, and a key where two pages would share them): the page of its place, one source's records at one coordinate, which stands for the least of their ids. getChargingSite takes it as chargingId and answers that record. Filled for every key in group=place (the place's lead site); otherwise, on every other operation that returns a charging site (listChargingOptions, getChargingSite, listNearby, getPlaceOverview and the charger watch), only for a key with the scope site, since the slug is read for the site's pages alone, and null for every other key. null too when no page slug is assigned."`
	Address       ChargingAddress      `json:"address" doc:"The site's postal address as its operator publishes it; each part null when not published."`
	SourceEnded   *ChargingSourceEnded `json:"sourceEnded" doc:"Set when the publisher has ended the site's source and the site still answers in the source's grace window, as the site's charging card marks it: such a site states no availability (its points carry none, not even from another source), carries no slug and yields 100 m in the order; a client says the source ended in its place. null for a current source, and under group=place, where place.sourceEnded says it."`
	Bay           *ChargingBay         `json:"bay" doc:"The on-street EV bays beside the site whose sensors report (within 25 m, each bay counted at the site it is nearest to), as the site's charging card tallies them; null when no such bay is near, when the key may read no bay source, and under group=place."`
	SourceVersion *string              `json:"sourceVersion" nullable:"true" example:"2026-07-01T00:00:16Z" doc:"The publication the site's own data (name, address, points) was last read from, as its source states it: a time, or a date alone; null when the source states none. It is the publisher's time of these standing data: never the time of a status (chargePoints[].availability.observedAt) nor of the service's own reading. Under group=place that of the place's first record, whose family sourceFamily names."`
	FromRegister  bool                 `json:"fromRegister" doc:"True when the site is stated by the official charging register (sourceFamily or alsoFamilies names it), not by an operator's own data alone."`
	BestPrice     *ChargingBestPrice   `json:"bestPrice,omitempty" doc:"Only with sort=price: the lowest compared price of the site's points, which the site stands in the order with; absent when none of its prices is compared: such a site is never called cheap."`
	StatedHours
	SharedFacts
	Terms ChargeTerms `json:"terms" doc:"The site's terms of use, as the site's charging card and its conditions filter judge a site by its points (chargePoints[].terms): true when one point states the term true, false when a point states it and none states it true, null when no point states it."`
}

// fromRegister reports whether the official register is among a site's sources.
func fromRegister(family string, also []string) bool {
	return family == energy.RegisterFamily || slices.Contains(also, energy.RegisterFamily)
}

// ChargingSourceEnded is an ended source's mark on a charging site.
type ChargingSourceEnded struct {
	LastPublishedAt *time.Time `json:"lastPublishedAt" nullable:"true" doc:"When the source last published a body; null when none is known."`
}

// ChargingBay is the tally of the on-street EV bays beside a charging site.
type ChargingBay struct {
	Sensors  int        `json:"sensors" minimum:"1" doc:"The bays whose sensors report."`
	Free     int        `json:"free" doc:"Free by a current reading."`
	Occupied int        `json:"occupied" doc:"Occupied by a current reading."`
	Unknown  int        `json:"unknown" doc:"Without a current reading (one younger than three hours): unknown, never free."`
	AsOf     *time.Time `json:"asOf" nullable:"true" doc:"The newest current reading; null when none is current."`
}

// ChargingQuery is meta.query of listChargingOptions.
type ChargingQuery struct {
	NearQuery
	AGS           string   `json:"ags,omitempty" doc:"The town asked for; at is then its point and radiusM 0."`
	Sort          string   `json:"sort,omitempty" enum:"distance,price,power" doc:"The order; absent for the default, by distance."`
	PowerClass    string   `json:"powerClass,omitempty" enum:"ac,dc_below_150,from_150"`
	MinKw         float64  `json:"minKw"`
	MaxKw         *float64 `json:"maxKw,omitempty"`
	Connector     string   `json:"connector,omitempty"`
	Operator      string   `json:"operator,omitempty" doc:"The asked operator's brand key."`
	Conditions    []string `json:"conditions,omitempty"`
	OnlyAvailable bool     `json:"onlyAvailable"`
	Access        string   `json:"access" enum:"public,restricted,all"`
	Group         string   `json:"group,omitempty" enum:"place"`
}

// ChargingDropped counts the examined sites an only-available answer left
// out, by reason.
type ChargingDropped struct {
	NotFree  int `json:"notFree" doc:"Every live report says occupied or out of order."`
	Stale    int `json:"stale" doc:"Reports only older than their limit."`
	NoStatus int `json:"noStatus" doc:"No report at all."`
}

// ChargingMeta is the meta member of listChargingOptions.
type ChargingMeta struct {
	DataMeta
	Page     ChargingPage             `json:"page"`
	Query    ChargingQuery            `json:"query"`
	Dropped  *ChargingDropped         `json:"dropped,omitempty" doc:"With only_available: the examined sites left out."`
	InRadius *int                     `json:"inRadius,omitempty" doc:"Only when data is empty: how many charging sites the key may read within the radius, every filter dropped (the platform's \"I know N charging sites in that circle\")."`
	Area     *ChargingArea            `json:"area,omitempty" doc:"With ags, sort=price, sort=power, power_class or cursor: the whole town or circle, whatever the filters, whose items are then one a place (the records of one source at one position are one item, with the points of all of them)."`
	Prices   *ChargingPricesPublished `json:"pricesPublished,omitempty" doc:"Only with group=place: how many of the places listed publish a price per kWh (\"published for 3 of 5 only\")."`
}

// ChargingPage is the page of listChargingOptions: the limit, whether more
// match, and the sites in the circle.
type ChargingPage struct {
	Page
	NextCursor *string `json:"nextCursor" nullable:"true" doc:"The cursor of the next page, with ags, sort=price, sort=power, power_class or cursor; null when there is none, and for every other question: ask it with cursor=0 to read it by pages."`
	Total      int     `json:"total" minimum:"0" doc:"How many charging sites the key may read within the radius, every filter dropped (the platform's \"N charging sites in that circle\"), so an answer can say how many of them it lists; with group=place too, it counts sites, not places. Where meta.area is given, its sites."`
}

// ChargingEnvelope is the enveloped answer of listChargingOptions.
type ChargingEnvelope struct {
	Data  []ChargingSite `json:"data"`
	Meta  ChargingMeta   `json:"meta"`
	Links Links          `json:"links"`
}

// ChargingOutput is the response of listChargingOptions.
type ChargingOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         ChargingEnvelope
}

func chargingSites(ctx context.Context, a features.Answer[energy.Site], maxAge time.Duration) []ChargingSite {
	noteNextReport(ctx, a.NextReport)
	// Each report is judged by the status age limit and its own family's
	// threshold, whichever is shorter (energy.StatusLimit); every family that
	// contributed is in a.Families (ENV-003).
	limit := features.StatusLimits(maxAge, a.Families)
	out := make([]ChargingSite, len(a.Items))
	for i, v := range a.Items {
		sum := v.Summarise(a.At, limit)
		item := ChargingSite{
			ID: v.ID, Name: v.Name, Operator: v.Operator, OperatorKey: operatorKeyOf(v.Operator), Location: position(v.Location), DistanceM: v.DistanceM,
			Access: string(v.Access), ChargePoints: []ChargePoint{}, SourceFamily: v.Family, AlsoFamilies: alsoFamilies(v.Family, siteFamilies(v)),
			Summary: ChargingSummary{ChargePoints: sum.ChargePoints, AvailableNow: sum.AvailableNow, MaxPowerKw: sum.MaxPowerKw},
			Slug:    v.Slug, SourceVersion: v.SourceVersion,
			Address:      ChargingAddress{Street: v.Address.Street, Number: v.Address.HouseNumber, Postcode: v.Address.Postcode, City: v.Address.City},
			FromRegister: fromRegister(v.Family, siteFamilies(v)),
			StatedHours:  statedHours(ctx, v.ID, v.Facts.Hours, a.At), SharedFacts: sharedFacts(v.Facts),
		}
		lang := answerLanguage(ctx)
		for _, p := range v.Points {
			cp := ChargePoint{ID: p.ID, MaxPowerKw: p.MaxPowerKw, Connectors: pointConnectors(p, lang), Terms: chargeTermsOf(p.Terms, p.TermsSaid), FurtherFee: p.FurtherFee, Prices: chargePrices(p.Prices), Ranking: pointRanking(p.Ranking)}
			if p.Current != nil {
				c := string(*p.Current)
				cp.Current = &c
			}
			if r := p.Availability; r != nil && r.Says() {
				cp.Availability = &Availability{State: string(r.Shown(a.At, limit(r.Family))), ObservedAt: r.ReportedAt().UTC(), Received: r.StatedAt == nil}
				// A live report is shown as stale once it is older than its
				// limit: the cached answer ends then, and the shown state is
				// part of its ETag.
				noteShown(ctx, "charging "+v.ID+"/"+p.ID+"="+cp.Availability.State)
				if r.Live(a.At, limit(r.Family)) {
					noteChangesAt(ctx, r.ObservedAt.Add(limit(r.Family)+time.Nanosecond))
				}
			}
			item.ChargePoints = append(item.ChargePoints, cp)
		}
		item.Terms = siteTerms(item.ChargePoints)
		item.Bay, item.BestPrice = chargingBay(ctx, v), bestPrice(v.Best)
		if v.Ended != nil {
			item.SourceEnded = &ChargingSourceEnded{LastPublishedAt: utc(v.Ended.LastBodyAt)}
		}
		out[i] = item
	}
	return out
}

// siteFamilies are the families of what a site states: its own, its
// reports' and its bays'.
func siteFamilies(v energy.Site) []string {
	fams := v.Families()
	if v.Bay != nil {
		fams = append(fams, v.Bay.Families...)
	}
	return fams
}

// alsoFamilies are fams without own, each once, in their order; never nil.
func alsoFamilies(own string, fams []string) []string {
	out := []string{}
	for _, f := range fams {
		if f != own && !slices.Contains(out, f) {
			out = append(out, f)
		}
	}
	return out
}

// chargingBay is a site's bay tally; nil when none. The answer is cached
// until its oldest current reading stops being current, and the tally is
// part of its ETag.
func chargingBay(ctx context.Context, v energy.Site) *ChargingBay {
	b := v.Bay
	if b == nil {
		return nil
	}
	noteShown(ctx, fmt.Sprintf("bay %s=%d/%d/%d", v.ID, b.Sensors, b.Free, b.Occupied))
	if b.Until != nil {
		noteChangesAt(ctx, b.Until.Add(time.Nanosecond))
	}
	return &ChargingBay{Sensors: b.Sensors, Free: b.Free, Occupied: b.Occupied, Unknown: b.Unknown(), AsOf: utc(b.AsOf)}
}

// pointConnectors are a point's plugs, each named once in lang, with the
// point's power.
func pointConnectors(p energy.ChargePoint, lang string) []ChargingConnector {
	out := []ChargingConnector{}
	for _, c := range p.ConnectorTypes {
		l := energy.ConnectorLabel(c, lang)
		if connectorIndex(out, l) < 0 {
			out = append(out, ChargingConnector{Type: l, PowerKw: p.MaxPowerKw, Count: 1})
		}
	}
	return out
}

func positive(v float64) *float64 {
	if v <= 0 {
		return nil
	}
	return &v
}

func chargingDropped(d *energy.Dropped) *ChargingDropped {
	if d == nil {
		return nil
	}
	return &ChargingDropped{NotFree: d.NotFree, Stale: d.Stale, NoStatus: d.NoStatus}
}

func registerCharging(api huma.API, s *server, op huma.Operation) {
	op.Summary = "Where to charge near a position"
	op.Description = "Charging sites within the radius of a position, nearest first, then by id, each with its points and their last reported availability; or, with ags, in a whole town. With ags, another order (sort), a class of points (power_class) or cursor, the list is chosen from an index of all charging places kept in the background, one item a place, its sites, points, prices and availability read now; meta.area then states the whole town or circle, whatever the filters. While that index is not computed yet after a start, these questions answer 503 not-ready with a Retry-After. Needs the scope energy."
	op.Extensions[counterpartExtension] = "charging station search" // a keyed operation carries its scope extension already
	featureResponses(api, &op, "No Gemeinde has the key ags, or the operation is switched off on this instance (feature-disabled).")
	huma.Register(api, op, func(ctx context.Context, in *ChargingInput) (*ChargingOutput, error) {
		if err := s.featuresOff(ctx); err != nil {
			return nil, err
		}
		if in.Group == groupPlace {
			return s.chargingByPlace(ctx, in)
		}
		offset, _ := strconv.Atoi(in.Cursor)
		q := energy.Query{At: in.point, RadiusM: s.radius(in.RadiusM), AGS: in.AGS, Sort: in.Sort, Class: energy.PowerClass(in.PowerClass), Paged: in.Cursor != "", Offset: offset, MinKw: in.MinKw, Access: energy.AccessFilter(in.Access), Limit: s.limit(in.Limit),
			Filter: energy.Filter{Connector: in.Connector, MaxKw: in.MaxKw, OperatorKey: in.operatorKey, Terms: in.Conditions,
				OnlyAvailable: in.OnlyAvailable, StatusMaxAge: s.cfg.Charging.StatusMaxAge}}
		key := principalFrom(ctx).Key
		q.PageSlugs = key.Plan.Has(access.ScopeSite)
		a, err := s.features.Charging(ctx, key, q)
		if err != nil {
			return nil, s.featureProblem(ctx, err)
		}
		if a.Area != nil && a.Area.Town != nil {
			q.At, q.RadiusM = a.Area.Town.At, 0
		}
		data, area := chargingSites(ctx, a, s.cfg.Charging.StatusMaxAge), chargingArea(a.Area)
		if area != nil {
			// The places and the totals are the index's, whose reads no family's
			// version tells.
			noteContent(ctx, []any{data, area})
		}
		return &ChargingOutput{CacheControl: noStore, Body: ChargingEnvelope{
			Data: data,
			Meta: ChargingMeta{
				DataMeta: s.dataMeta(ctx, a.Families, a.At, a.Partial, partialDetail),
				Page:     chargingPage(a, q),
				Area:     area,
				Query: ChargingQuery{NearQuery: NearQuery{At: position(q.At), RadiusM: q.RadiusM}, AGS: q.AGS, Sort: q.Sort, PowerClass: string(q.Class), MinKw: q.MinKw, Access: string(q.Access),
					MaxKw: positive(q.Filter.MaxKw), Connector: q.Filter.Connector, Operator: q.Filter.OperatorKey, Conditions: q.Filter.Terms,
					OnlyAvailable: q.Filter.OnlyAvailable},
				Dropped:  chargingDropped(a.Dropped),
				InRadius: a.InRadius,
			},
			Links: s.selfLink(ctx),
		}}, nil
	})
}

// chargingByPlace answers listChargingOptions with group=place.
func (s *server) chargingByPlace(ctx context.Context, in *ChargingInput) (*ChargingOutput, error) {
	q := features.PlaceQuery{At: in.point, RadiusM: s.radius(in.RadiusM), Limit: s.limit(in.Limit), MinKw: in.MinKw,
		Connector: in.Connector, OnlyAvailable: in.OnlyAvailable, MaxKw: in.MaxKw, OperatorKey: in.operatorKey, Terms: in.Conditions}
	a, err := s.features.ChargingPlaces(ctx, principalFrom(ctx).Key, q)
	if err != nil {
		return nil, s.featureProblem(ctx, err)
	}
	data, prices := chargingPlaces(ctx, a)
	return &ChargingOutput{CacheControl: noStore, Body: ChargingEnvelope{
		Data: data,
		Meta: ChargingMeta{
			DataMeta: s.dataMeta(ctx, a.Families, a.At, a.Partial, partialDetail),
			Page:     ChargingPage{Page: Page{Limit: q.Limit, HasMore: a.HasMore}, Total: a.InRadiusAll},
			Query: ChargingQuery{NearQuery: NearQuery{At: position(q.At), RadiusM: q.RadiusM}, MinKw: q.MinKw, Access: string(energy.FilterPublic),
				MaxKw: positive(q.MaxKw), Connector: q.Connector, Operator: q.OperatorKey, Conditions: q.Terms, OnlyAvailable: q.OnlyAvailable, Group: groupPlace},
			Dropped:  chargingDropped(a.Dropped),
			InRadius: a.InRadius,
			Prices:   &prices,
		},
		Links: s.selfLink(ctx),
	}}, nil
}

// ------------------------------------------------------------------ parking

// ParkingFilters are the filters a parking search takes, near a position
// or along a motorway.
type ParkingFilters struct {
	FreeMin    int      `query:"free_min" minimum:"0" maximum:"10000" doc:"Only sites whose live report has at least this many free spaces. Default 0, every site."`
	Kind       string   `query:"kind" enum:"car_park,park_and_ride,truck,rest_area" doc:"Only sites of this kind as their source stores it: car_park, park_and_ride or truck. rest_area is accepted and answered with every kind, because no source classifies a rest area. Default: every kind."`
	Facilities []string `query:"facilities" maxItems:"5" uniqueItems:"true" enum:"toilet,accessible_toilet,shower,restaurant,snack,cafe,shop,fuel,charging,drinking_water,picnic,playground,wifi,security" doc:"Only sites whose own publisher states every one of these amenities, comma-separated. An amenity nobody stated is unknown, and such a site is left out."`
}

// query is the parking query of the filters.
func (f ParkingFilters) query(q parking.Query) parking.Query {
	q.FreeMin, q.Kind, q.Amenities = f.FreeMin, f.Kind, f.Facilities
	return q
}

// ParkingInput is the input of listParkingOptions.
type ParkingInput struct {
	Near
	TermsAcceptance
	ParkingFilters
	Include    []string `query:"include" uniqueItems:"true" enum:"disabled_bays,nearest_charging,forecast" doc:"What else to answer, comma-separated: disabled_bays (in meta.around: the on-street bays reserved for a disabled parking permit within 1000 m, the three nearest, as listParkingBays answers kind=disabled; the platform's parking search shows them beside its list), nearest_charging (data[].nearestCharging: the charging site nearest each listed site within charging.parking_nearest_m, 500 m by default, as the platform's place page names it under a car park; its family credited in meta.attribution), forecast (data[].forecast: how full the site's publisher forecasts it to be at this hour, where one does; its family credited in meta.attribution)."`
	Cursor     string   `query:"cursor" pattern:"^[0-9]{1,3}$" doc:"The meta.page.nextCursor of the answer before: the next sites of the list, the question otherwise the same."`
	OSMCursor  string   `query:"osm_cursor" pattern:"^[0-9]{1,4}$" doc:"The meta.around.osmPage.nextCursor of the answer before: the next of OpenStreetMap's car parks, the question otherwise the same; the list itself is answered as before. Omit for the first ones."`
	ShareAlike string   `query:"share_alike" enum:"listed,apart" doc:"Where the sites of the share-alike databases (CC BY-SA, ODbL; their meta.attribution entries say shareAlike) go. listed (the default): in the list, by distance, as before. apart: not in the list but in meta.around.shareAlike, one block per family with its own limit, never folded, compared or counted with the list, as the platform's place page keeps them in blocks of their own under their own credit."`
}

// Resolve reads the position and the accepted terms: both embedded inputs
// resolve, and a promoted method would name only one of them.
func (in *ParkingInput) Resolve(ctx huma.Context) []error {
	return append(in.AtPosition.Resolve(ctx), in.TermsAcceptance.Resolve(ctx)...)
}

// Occupancy is the last reported occupancy of a parking site.
type Occupancy struct {
	Free         *int      `json:"free" nullable:"true" doc:"Free spaces; null when not published, never 0 for unknown. Always null in a report of the Toll Collect SID: the source publishes no free-space count, and none is derived from the percentage (the SID's terms: no reliable prediction of free spaces)."`
	Total        *int      `json:"total" nullable:"true" doc:"Spaces in total as the report itself states them; null when not published. Always null in a report of the Toll Collect SID, which publishes no total: a lorry park's capacity is the site's capacityTruck, static data of the site's own source."`
	Percent      *float64  `json:"percent" nullable:"true" minimum:"0" doc:"The occupancy in per cent, as the source publishes it (the Toll Collect SID in steps of 5), never computed from free and total; above 100 where a source reports more vehicles than marked spaces. null when the report states none. Part of the report: withheld with it while the terms are not accepted."`
	State        string    `json:"state" enum:"free,filling,full,closed,unknown,other" doc:"Open enumeration; treat an unknown value as other."`
	ObservedAt   time.Time `json:"observedAt" doc:"When the occupancy was reported, as its publisher states it, else when the service received it, and never later: a figure the source only repeats keeps its age."`
	SourceFamily string    `json:"sourceFamily" doc:"The source family of the report, which may be another than the site's: a city's static list and its live counts are two sources. Its attribution is in meta.attribution."`
	// UnchangedSince is absent for a source that stamps every reading.
	UnchangedSince *time.Time `json:"unchangedSince,omitempty" doc:"The publisher's last stamp, from a source that stamps its changes alone: the figure is the same at least since then, and observedAt is the last reading of the source. Absent for every other report."`
}

// ParkingListing is one parking site as the platform states it, with or
// without a distance: an item of listMotorwayParking and of the nearby
// answer.
type ParkingListing struct {
	ID                 string           `json:"id"`
	Name               *string          `json:"name" nullable:"true"`
	Operator           *string          `json:"operator" nullable:"true"`
	Kind               string           `json:"kind" enum:"garage,lot,park_and_ride,on_street,rest_area,truck_parking,other" doc:"Open enumeration; treat an unknown value as other."`
	Location           Position         `json:"location"`
	DistanceM          *int             `json:"distanceM" nullable:"true" doc:"Distance from the asked position, in metres; null along a motorway (no point was asked) and for a site whose terms need accepting (a Toll Collect site), which the platform names without a distance."`
	Occupancy          *Occupancy       `json:"occupancy" doc:"The last report; null when none is published, or while the terms are not accepted."`
	TermsRequired      bool             `json:"termsRequired" doc:"True when the occupancy is withheld until the family's terms are accepted."`
	SourceFamily       string           `json:"sourceFamily" doc:"The source family of the item; its attribution is in meta.attribution."`
	Amenities          ParkingAmenities `json:"amenities" doc:"The amenities the site's own publisher states it has and states it lacks; an amenity in neither is unknown, never absent."`
	NearbyAmenities    []NearbyAmenity  `json:"nearbyAmenities" nullable:"true" doc:"What OpenStreetMap maps near the site (500 m around a city car park, park and ride or other site, else 300 m; along a motorway 300 m): the nearest named entry of each amenity, none the site's publisher states, nearest first, five at most; null when not read (a nearby search, a place overview)."`
	AlsoSourceFamilies []string         `json:"alsoSourceFamilies" doc:"The families of the other sources that publish this same site (its twins, by the platform's twin rule: the registry's edges between an operator's table and a broader one, and the bundles that yield to a publisher's own row near them), folded into this one item and credited in meta.attribution; empty when none. The occupancy is then this item's own while it is current, else a twin's current one (its family in occupancy is credited), and none when every source's report is stale."`
	Road               *string          `json:"road" nullable:"true" doc:"The road the publisher files the site under (A 7, B 27); null when it names none."`
	CapacityTruck      *int             `json:"capacityTruck" nullable:"true" doc:"The site's static capacity in lorry spaces, as its publisher's static site data states it (sourceFamily, credited in meta.attribution): a fixed figure of the site, not a live count, and never taken from an occupancy report. null when it states none or 0."`
	NearestCharging    *NearestCharging `json:"nearestCharging,omitempty" doc:"With include=nearest_charging: the charging site nearest the site; absent when not asked or when none is in reach."`
	Forecast           *ParkingForecast `json:"forecast,omitempty" doc:"With include=forecast: how full the site's publisher forecasts it to be at this hour; absent when not asked or when none is published for the site."`
	ParkingFacts
}

// NearestCharging is the charging site nearest a parking site.
type NearestCharging struct {
	Name         *string  `json:"name" nullable:"true" doc:"The site's name as published; null when none is."`
	Operator     *string  `json:"operator" nullable:"true" doc:"The operator as published; null when none is."`
	Location     Position `json:"location" doc:"The charging site's point."`
	MaxPowerKw   *float64 `json:"maxPowerKw" nullable:"true" doc:"The highest power of its charge points, in kW; null when none states one."`
	DistanceM    int      `json:"distanceM" doc:"Its distance from the parking site, in metres."`
	SourceFamily string   `json:"sourceFamily" doc:"The source family of the charging site; its attribution is in meta.attribution."`
}

// nearestCharging is the charging site nearest listed site i, nil when not
// read or none is in reach.
func nearestCharging(a *parking.Around, i int) *NearestCharging {
	if a == nil || a.Charging == nil || a.Charging[i] == nil {
		return nil
	}
	c := a.Charging[i]
	return &NearestCharging{Name: c.Name, Operator: c.Operator, Location: position(c.At), MaxPowerKw: c.MaxPowerKw, DistanceM: c.Metres, SourceFamily: c.Family}
}

// ParkingAmenities are a site's stated amenities, in the platform's order.
type ParkingAmenities struct {
	Present []string `json:"present" doc:"Stated present."`
	Absent  []string `json:"absent" doc:"Stated absent."`
}

// parkingAmenities states a site's amenities.
func parkingAmenities(s parking.Stated) ParkingAmenities {
	out := ParkingAmenities{Present: s.Present, Absent: s.Absent}
	if out.Present == nil {
		out.Present = []string{}
	}
	if out.Absent == nil {
		out.Absent = []string{}
	}
	return out
}

// ParkingQuery is meta.query of listParkingOptions.
type ParkingQuery struct {
	NearQuery
	ParkingFilterQuery
}

// ParkingFilterQuery is the part of meta.query the parking filters fill.
type ParkingFilterQuery struct {
	FreeMin    int      `json:"freeMin"`
	Kind       string   `json:"kind,omitempty" doc:"The kind asked for; absent for every kind."`
	Facilities []string `json:"facilities,omitempty" doc:"The amenities asked for; absent for none."`
}

func parkingFilterQuery(q parking.Query) ParkingFilterQuery {
	return ParkingFilterQuery{FreeMin: q.FreeMin, Kind: q.Kind, Facilities: q.Amenities}
}

// ParkingMeta is the meta member of listParkingOptions.
type ParkingMeta struct {
	DataMeta
	Page  CursorPage   `json:"page"`
	Query ParkingQuery `json:"query"`
	Terms []TermsOffer `json:"terms,omitempty" doc:"The terms of the sites this answer leaves out because the request does not accept them, with their text: show it to the end user, and pass accept_terms only once the user accepts. Absent when no such site would follow."`
	// Around is what the platform's parking search shows beside its list.
	Around *ParkingAround `json:"around"`
}

// ParkingEnvelope is the enveloped answer of listParkingOptions.
type ParkingEnvelope struct {
	Data  []ParkingSite `json:"data"`
	Meta  ParkingMeta   `json:"meta"`
	Links Links         `json:"links"`
}

// ParkingOutput is the response of listParkingOptions.
type ParkingOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         ParkingEnvelope
}

func parkingSites(ctx context.Context, a features.Answer[parking.Site]) ([]ParkingListing, bool) {
	out := make([]ParkingListing, len(a.Items))
	withheld := false
	for i, v := range a.Items {
		item := ParkingListing{
			ID: v.ID, Name: v.Name, Operator: v.Operator, Kind: string(v.Kind), Location: position(v.Location),
			TermsRequired: v.TermsRequired, SourceFamily: v.Family, Amenities: parkingAmenities(v.Amenities), NearbyAmenities: siteNearby(a.Around, i),
			AlsoSourceFamilies: nonNil(v.Also), Road: v.Road, CapacityTruck: v.CapacityTruck, NearestCharging: nearestCharging(a.Around, i), Forecast: siteForecast(a.Around, i),
			ParkingFacts: parkingFacts(ctx, v.ID, v.Facts, a.At),
		}
		if !v.Unranged {
			d := v.DistanceM
			item.DistanceM = &d
		}
		if o := v.Occupancy; o != nil {
			item.Occupancy = &Occupancy{Free: o.Free, Total: o.Total, Percent: o.Percent, State: string(o.State), ObservedAt: o.ObservedAt.UTC(), SourceFamily: o.Family, UnchangedSince: utc(o.UnchangedSince)}
		}
		withheld = withheld || v.TermsRequired
		out[i] = item
	}
	return out, withheld
}

// parkingLastFrom is the farthest a page of the parking list may begin: every
// page reads the list up to its own end.
const parkingLastFrom = 999

// parkingPage is the page of q's list: the next one begins where it ends, none
// after the last or beyond parkingLastFrom.
func parkingPage(q parking.Query, more bool) CursorPage {
	out := CursorPage{Page: Page{Limit: q.Limit, HasMore: more}}
	if next := q.From + q.Limit; more && next <= parkingLastFrom {
		cursor := strconv.Itoa(next)
		out.NextCursor = &cursor
	}
	return out
}

// noteNextReport tells the cache that the answer may change when a report
// dated after the read takes effect: storage reads no report dated after now.
func noteNextReport(ctx context.Context, next *time.Time) {
	if next != nil {
		noteChangesAt(ctx, *next)
	}
}

// noteFreeMin tells the cache how a free_min answer changes with the clock:
// a site is kept only while its report is no older than its family's
// threshold, so each kept site leaves the answer once its report passes it
// (storage compares at microsecond precision). The kept sites are part of
// the ETag.
func noteFreeMin(ctx context.Context, a features.Answer[parking.Site], freeMin int) {
	if freeMin <= 0 {
		return
	}
	thresholds := map[string]*time.Duration{}
	for _, f := range a.Families {
		if !f.NeverStale {
			thresholds[f.Source.Family] = &f.StaleAfter
		}
	}
	for _, v := range a.Items {
		noteShown(ctx, "parking "+v.ID)
		if o := v.Occupancy; o != nil && thresholds[o.Family] != nil {
			noteChangesAt(ctx, o.ObservedAt.Add(*thresholds[o.Family]+time.Microsecond))
		}
	}
}

func registerParking(api huma.API, s *server, op huma.Operation) {
	op.Summary = "Where to park near a position"
	op.Description = "Parking sites within the radius of a position, nearest first, then by id, each with its last reported occupancy. A site whose terms are not accepted (accept_terms) is not listed; meta.terms offers its terms. The sites are those the parking publishers report, so the list can be empty where none covers the area (the centre of a city whose publishers report only park-and-ride sites on its edge); OpenStreetMap's car parks there are in meta.around.osmCarParks. Needs the scope parking."
	op.Extensions[counterpartExtension] = "parking search"
	featureResponses(api, &op, featureOffDoc)
	huma.Register(api, op, func(ctx context.Context, in *ParkingInput) (*ParkingOutput, error) {
		if err := s.featuresOff(ctx); err != nil {
			return nil, err
		}
		carParksFrom, _ := strconv.Atoi(in.OSMCursor)
		from, _ := strconv.Atoi(in.Cursor)
		q := in.query(parking.Query{At: in.point, RadiusM: s.radius(in.RadiusM), Limit: s.limit(in.Limit), From: from, CarParks: true, CarParksFrom: carParksFrom, Around: true,
			ShareAlikeApart: in.ShareAlike == "apart", NearestCharging: slices.Contains(in.Include, "nearest_charging"), ChargingRadiusM: s.cfg.Charging.ParkingNearestM,
			Forecast: slices.Contains(in.Include, "forecast")})
		var bays *features.BaysAnswer
		bq := parking.BayQuery{At: q.At, Kind: parking.BayKinds[0], RadiusM: parkingDisabledBaysRadiusM, Limit: parkingDisabledBaysLimit}
		if slices.Contains(in.Include, "disabled_bays") {
			b, err := s.features.ParkingBays(ctx, principalFrom(ctx).Key, bq)
			if err != nil {
				return nil, s.featureProblem(ctx, err)
			}
			bays = &b
		}
		a, meta, err := s.parkingAnswer(in.with(ctx), q, bays)
		if err != nil {
			return nil, err
		}
		meta.Query = ParkingQuery{NearQuery: NearQuery{At: position(q.At), RadiusM: q.RadiusM}, ParkingFilterQuery: parkingFilterQuery(q)}
		meta.Around = parkingAround(ctx, a.Around, a.Families, answerLanguage(ctx), a.At)
		s.noteForecast(ctx, a.Around, a.At, &meta.DataMeta)
		if bays != nil {
			if meta.Around == nil {
				meta.Around = &ParkingAround{}
			}
			d := baysData(*bays, bq)
			meta.Around.DisabledBays = &d
		}
		data, _ := rangedParkingSites(ctx, a)
		return &ParkingOutput{CacheControl: noStore, Body: ParkingEnvelope{Data: data, Meta: meta, Links: s.selfLink(ctx)}}, nil
	})
}

// The disabled-badge bays listParkingOptions answers with
// include=disabled_bays, as the platform's parking search reads them.
const (
	parkingDisabledBaysRadiusM = 1000
	parkingDisabledBaysLimit   = 3
)

// parkingUnanswered are the causes a parking answer lacks a family's data
// for that are not the key's.
func parkingUnanswered(a features.Answer[parking.Site]) []string {
	var out []string
	if len(a.Unavailable) > 0 {
		out = append(out, unavailableDetail)
	}
	if len(a.Unnoted) > 0 {
		out = append(out, unnotedDetail)
	}
	return out
}

// parkingAnswer asks the parking search and builds its data and meta, but
// for meta.query; bays, when read beside it, credit the families of the
// bays they list and their own partial answer.
func (s *server) parkingAnswer(ctx context.Context, q parking.Query, bays *features.BaysAnswer) (features.Answer[parking.Site], ParkingMeta, error) {
	a, err := s.features.Parking(ctx, principalFrom(ctx).Key, q)
	if err != nil {
		return a, ParkingMeta{}, s.featureProblem(ctx, err)
	}
	withheld := slices.ContainsFunc(a.Items, func(v parking.Site) bool { return v.TermsRequired })
	noteNextReport(ctx, a.NextReport)
	noteFreeMin(ctx, a, q.FreeMin)
	detail := partialDetail
	if withheld {
		detail += " " + termsDetail
	}
	fams, partial := a.Families, a.Partial
	if bays != nil {
		fams, partial = withBayFamilies(fams, *bays), partial || bays.Meta.Partial
	}
	return a, ParkingMeta{
		DataMeta: unanswered(s.dataMeta(ctx, fams, a.At, partial, detail), parkingUnanswered(a)...),
		Page:     parkingPage(q, a.HasMore),
		Terms:    termsOffers(a.Terms),
	}, nil
}

// MotorwayParkingInput is the input of listMotorwayParking.
type MotorwayParkingInput struct {
	Road string `path:"road" maxLength:"5" pattern:"^[Aa] ?[0-9]{1,3}$" example:"A7" doc:"The motorway, case-insensitive, with an optional space (A7, a 7)."`
	TermsAcceptance
	ParkingFilters
	Limit int `query:"limit" minimum:"1" maximum:"100" doc:"Most items to return. Default: pagination.default_limit."`
	road  string
}

// Resolve reads the road into its canonical form and the accepted terms.
func (in *MotorwayParkingInput) Resolve(ctx huma.Context) []error {
	in.road = roads.Canonical(in.Road)
	return in.TermsAcceptance.Resolve(ctx)
}

// MotorwayParkingQuery is meta.query of listMotorwayParking.
type MotorwayParkingQuery struct {
	Road string `json:"road" doc:"The motorway without spaces."`
	ParkingFilterQuery
}

// MotorwayParkingMeta is the meta member of listMotorwayParking.
type MotorwayParkingMeta struct {
	DataMeta
	Page  Page                 `json:"page"`
	Query MotorwayParkingQuery `json:"query"`
	Scope ParkingScope         `json:"scope" doc:"What the list keeps over every page, whatever limit asks."`
	Terms []TermsOffer         `json:"terms,omitempty" doc:"The terms of the sites this answer leaves out because the request does not accept them, with their text: show it to the end user, and pass accept_terms only once the user accepts. Absent when no such site would follow."`
}

// ParkingScope counts the sites a motorway's parking list keeps over every
// page (#319).
type ParkingScope struct {
	Sites            int `json:"sites" minimum:"0" doc:"The sites the list keeps over every page, for the same filters. The count is over every page, while one page is judged alone: a page whose sites are all of a family that needs terms is answered empty, and its sites are still counted here (none at all when the whole road holds no other). It is read just after the list, so a report arriving between the two reads can make it differ from the pages by one tick."`
	WithoutOccupancy int `json:"withoutOccupancy" minimum:"0" doc:"Those of the sites whose occupancy is null or states no free spaces (occupancy.free null). A site whose terms are not accepted is not listed, so it is not counted; a report held back until terms are accepted counts as none."`
}

// parkingScope is meta.scope of a road's parking answer.
func parkingScope(v *parking.Scope) ParkingScope {
	if v == nil {
		return ParkingScope{}
	}
	return ParkingScope{Sites: v.Sites, WithoutOccupancy: v.WithoutOccupancy}
}

// MotorwayParkingEnvelope is the enveloped answer of listMotorwayParking.
type MotorwayParkingEnvelope struct {
	Data  []ParkingListing    `json:"data"`
	Meta  MotorwayParkingMeta `json:"meta"`
	Links Links               `json:"links"`
}

// MotorwayParkingOutput is the response of listMotorwayParking.
type MotorwayParkingOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         MotorwayParkingEnvelope
}

func registerMotorwayParking(api huma.API, s *server, op huma.Operation) {
	op.Summary = "Where to park along a motorway"
	op.Description = "Parking sites along a motorway, in name order (unnamed last), then by id, each with its last reported occupancy: the sites within 1 500 m of one of the motorway's location-code points, and those their source files under the motorway. distanceM is null: no point was asked. A site whose terms are not accepted (accept_terms) is not listed; meta.terms offers its terms. Needs the scope parking."
	op.Extensions[counterpartExtension] = "parking search"
	featureResponses(api, &op, featureOffDoc)
	huma.Register(api, op, func(ctx context.Context, in *MotorwayParkingInput) (*MotorwayParkingOutput, error) {
		if err := s.featuresOff(ctx); err != nil {
			return nil, err
		}
		q := in.query(parking.Query{Road: in.road, Limit: s.limit(in.Limit), Around: true})
		a, meta, err := s.parkingAnswer(in.with(ctx), q, nil)
		if err != nil {
			return nil, err
		}
		data, _ := parkingSites(ctx, a)
		return &MotorwayParkingOutput{CacheControl: noStore, Body: MotorwayParkingEnvelope{
			Data:  data,
			Meta:  MotorwayParkingMeta{DataMeta: meta.DataMeta, Page: meta.Page.Page, Terms: meta.Terms, Scope: parkingScope(a.Scope), Query: MotorwayParkingQuery{Road: q.Road, ParkingFilterQuery: parkingFilterQuery(q)}},
			Links: s.selfLink(ctx),
		}}, nil
	})
}

// ----------------------------------------------------------------- overview

// OverviewInput is the input of getPlaceOverview.
type OverviewInput struct {
	TermsAcceptance
	PlaceID      string   `path:"placeId" maxLength:"80" pattern:"^[A-Za-z0-9_.-]+$" example:"100001" doc:"The place's id, as listPlaces answers it, or a Gemeinde's place page slug (koeln), as listPlaces and listCatalogue kind=places name it."`
	Needs        []string `query:"needs" enum:"charging,parking,none" doc:"The parts to compute, comma-separated. Default: every part. none, given alone, computes none: the answer is the place by itself (its id, name, kind and position, meta.page and its own credit), every part is not_requested in meta.parts, and no scope but places is needed."`
	RadiusM      int      `query:"radius_m" minimum:"1" maximum:"50000" doc:"Radius around the place, in metres. Default: geo.default_radius_m."`
	PerPartLimit int      `query:"per_part_limit" minimum:"1" maximum:"20" doc:"Most items per part. Default: compose.per_part_limit."`
}

// needsNone is the need that asks the place without any part.
const needsNone = "none"

// Resolve reads the accepted terms and refuses none beside a part (huma calls it after the schema checks).
func (in *OverviewInput) Resolve(ctx huma.Context) []error {
	errs := in.TermsAcceptance.Resolve(ctx)
	if slices.Contains(in.Needs, needsNone) && len(in.Needs) > 1 {
		errs = append(errs, &huma.ErrorDetail{Location: "query.needs", Message: "none is given alone", Value: strings.Join(in.Needs, ",")})
	}
	return errs
}

// PlaceSummary is the place an overview is about.
type PlaceSummary struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Kind         string   `json:"kind" enum:"municipality,district,locality,region,state,station_area,postcode,other" doc:"Open enumeration; treat an unknown value as other."`
	Location     Position `json:"location"`
	SourceFamily string   `json:"sourceFamily"`
}

// ChargingPart is the charging part of an overview.
type ChargingPart struct {
	Sites []ChargingSite `json:"sites"`
}

// ParkingPart is the parking part of an overview.
type ParkingPart struct {
	Sites []ParkingSite `json:"sites"`
}

// ParkingSite is one item of listParkingOptions and of an overview's
// parking part. Both are asked around a position, so every site has its
// distance: the /v1 contract states one for each (VER-001), a Toll Collect
// site's too, which the platform names without one.
type ParkingSite struct {
	ID                 string           `json:"id"`
	Name               *string          `json:"name" nullable:"true"`
	Operator           *string          `json:"operator" nullable:"true"`
	Kind               string           `json:"kind" enum:"garage,lot,park_and_ride,on_street,rest_area,truck_parking,other" doc:"Open enumeration; treat an unknown value as other."`
	Location           Position         `json:"location"`
	DistanceM          int              `json:"distanceM" doc:"Distance from the asked position, in metres."`
	Occupancy          *Occupancy       `json:"occupancy" doc:"The last report; null when none is published, or while the terms are not accepted."`
	TermsRequired      bool             `json:"termsRequired" doc:"True when the occupancy is withheld until the family's terms are accepted."`
	SourceFamily       string           `json:"sourceFamily" doc:"The source family of the item; its attribution is in meta.attribution."`
	Amenities          ParkingAmenities `json:"amenities" doc:"The amenities the site's own publisher states it has and states it lacks; an amenity in neither is unknown, never absent."`
	NearbyAmenities    []NearbyAmenity  `json:"nearbyAmenities" nullable:"true" doc:"What OpenStreetMap maps near the site (500 m around a city car park, park and ride or other site, else 300 m; along a motorway 300 m): the nearest named entry of each amenity, none the site's publisher states, nearest first, five at most; null when not read (a nearby search, a place overview)."`
	AlsoSourceFamilies []string         `json:"alsoSourceFamilies" doc:"The families of the other sources that publish this same site (its twins, by the platform's twin rule: the registry's edges between an operator's table and a broader one, and the bundles that yield to a publisher's own row near them), folded into this one item and credited in meta.attribution; empty when none. The occupancy is then this item's own while it is current, else a twin's current one (its family in occupancy is credited), and none when every source's report is stale."`
	Road               *string          `json:"road" nullable:"true" doc:"The road the publisher files the site under (A 7, B 27); null when it names none."`
	CapacityTruck      *int             `json:"capacityTruck" nullable:"true" doc:"The site's static capacity in lorry spaces, as its publisher's static site data states it (sourceFamily, credited in meta.attribution): a fixed figure of the site, not a live count, and never taken from an occupancy report. null when it states none or 0."`
	NearestCharging    *NearestCharging `json:"nearestCharging,omitempty" doc:"With include=nearest_charging: the charging site nearest the site; absent when not asked or when none is in reach."`
	Forecast           *ParkingForecast `json:"forecast,omitempty" doc:"With include=forecast: how full the site's publisher forecasts it to be at this hour; absent when not asked or when none is published for the site."`
	ParkingFacts
}

// rangedParkingSites are the sites of an answer around a position, each
// with its distance.
func rangedParkingSites(ctx context.Context, a features.Answer[parking.Site]) ([]ParkingSite, bool) {
	listed, withheld := parkingSites(ctx, a)
	out := make([]ParkingSite, len(listed))
	for i, v := range listed {
		out[i] = ParkingSite{ID: v.ID, Name: v.Name, Operator: v.Operator, Kind: v.Kind, Location: v.Location,
			DistanceM: a.Items[i].DistanceM, Occupancy: v.Occupancy, TermsRequired: v.TermsRequired, SourceFamily: v.SourceFamily, Amenities: v.Amenities,
			NearbyAmenities: v.NearbyAmenities, AlsoSourceFamilies: v.AlsoSourceFamilies,
			Road: v.Road, CapacityTruck: v.CapacityTruck, NearestCharging: v.NearestCharging, Forecast: v.Forecast, ParkingFacts: v.ParkingFacts}
	}
	return out, withheld
}

// OverviewData is the composed answer about a place. A part that is not ok
// is absent.
type OverviewData struct {
	Place    PlaceSummary  `json:"place"`
	Charging *ChargingPart `json:"charging,omitempty" doc:"Present when the part is ok."`
	Parking  *ParkingPart  `json:"parking,omitempty" doc:"Present when the part is ok."`
}

// PartStatus is one entry of meta.parts.
type PartStatus struct {
	Part        string `json:"part" enum:"charging,parking"`
	Status      string `json:"status" enum:"ok,timeout,not_permitted,unavailable,not_requested"`
	ProblemType string `json:"problemType,omitempty" format:"uri" doc:"The problem type of a part that is not ok, where one applies."`
}

// OverviewQuery is meta.query of getPlaceOverview.
type OverviewQuery struct {
	PlaceID      string `json:"placeId"`
	RadiusM      int    `json:"radiusM"`
	PerPartLimit int    `json:"perPartLimit"`
}

// OverviewMeta is the meta member of getPlaceOverview.
type OverviewMeta struct {
	DataMeta
	Page  *PageAddress  `json:"page,omitempty" doc:"The address of the place's page on viafrei.de; absent when the place has no page."`
	Parts []PartStatus  `json:"parts" doc:"One entry per part."`
	Query OverviewQuery `json:"query"`
	Terms []TermsOffer  `json:"terms,omitempty" doc:"The terms of the parking sites marked termsRequired, with their text: show it to the end user, and pass accept_terms only once the user accepts."`
}

// OverviewEnvelope is the enveloped answer of getPlaceOverview.
type OverviewEnvelope struct {
	Data  OverviewData `json:"data"`
	Meta  OverviewMeta `json:"meta"`
	Links Links        `json:"links"`
}

// OverviewOutput is the response of getPlaceOverview.
type OverviewOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         OverviewEnvelope
}

// partProblem is the problem a part's error stands for.
func (s *server) partProblem(ctx context.Context, r features.PartResult) string {
	switch r.Status {
	case features.StatusNotPermitted:
		slug := SlugSourceNotPermitted
		if errors.Is(r.Err, features.ErrScopeDenied) {
			slug = SlugScopeDenied
		} else if errors.Is(r.Err, access.ErrTermsNotAccepted) {
			slug = SlugTermsNotAccepted
		}
		return requestFrom(ctx).baseURL + "/problems/" + slug
	case features.StatusTimeout:
		return requestFrom(ctx).baseURL + "/problems/" + SlugDeadlineExhausted
	case features.StatusUnavailable:
		return requestFrom(ctx).baseURL + "/problems/" + SlugUpstreamUnavailable
	default:
		return ""
	}
}

// noPartProblem is the answer when no part is ok: 403 when every asked part
// is refused under the key's terms, else 503 (FR-BRIEF-005).
func noPartProblem(ctx context.Context, parts []features.PartResult) *Problem {
	refused, timeout := true, false
	for _, r := range parts {
		refused = refused && (r.Status == features.StatusNotPermitted || r.Status == features.StatusNotRequested)
		timeout = timeout || r.Status == features.StatusTimeout
	}
	switch {
	case refused:
		return newProblem(ctx, SlugSourceNotPermitted, "No asked part is permitted to this key.", 0)
	case timeout:
		return newProblem(ctx, SlugDeadlineExhausted, "No part of the answer finished in time.", 1)
	default:
		return newProblem(ctx, SlugUpstreamUnavailable, "No part of the answer is available.", 1)
	}
}

// missingPart reports whether a part that was asked for is not ok.
func missingPart(parts []features.PartResult) bool {
	for _, r := range parts {
		if r.Status != features.StatusOK && r.Status != features.StatusNotRequested {
			return true
		}
	}
	return false
}

func registerOverview(api huma.API, s *server, op huma.Operation) {
	op.Summary = "What is around a place"
	op.Description = "A composed answer: the place, then each asked part (charging, parking) around it, each under the licence gate on its own and within its own sub-deadline (compose.part_deadline). A part that is not ok is absent from data and named in meta.parts. 200 when at least one part is ok, or when none is asked (needs=none: the place alone, without the cost of a part). Needs the scope places; each part also needs its own scope."
	featureResponses(api, &op, "No place with this id (not-found), or the operation is switched off on this instance (feature-disabled).")
	op.Responses["403"].Description = "The key's plan lacks the scope places (scope-denied), no places family is permitted to it (source-not-permitted, terms-not-accepted), or no asked part is permitted (source-not-permitted)."
	goneResponse(&op, "The page slug of a Gemeinde that no longer exists, for longer than the service waits, 14 days by default (gone).")
	op.Responses["503"].Description = "Storage did not answer in time or is unavailable for the place, the place of a known page slug is missing while its source is stale or not loaded (not-ready), or no asked part is ok (deadline-exhausted, upstream-unavailable), or the admission refused the request under load (overloaded, when admission.shed_status is 503); retryable, with Retry-After."
	huma.Register(api, op, func(ctx context.Context, in *OverviewInput) (*OverviewOutput, error) {
		if err := s.featuresOff(ctx); err != nil {
			return nil, err
		}
		q := features.OverviewQuery{PlaceID: in.PlaceID, RadiusM: s.radius(in.RadiusM), PerPartLimit: in.PerPartLimit}
		if q.PerPartLimit == 0 {
			q.PerPartLimit = s.cfg.Compose.PerPartLimit
		}
		for _, n := range in.Needs {
			if n == needsNone {
				q.PlaceOnly = true
				continue
			}
			if p := features.Part(n); !slices.Contains(q.Needs, p) {
				q.Needs = append(q.Needs, p)
			}
		}
		o, err := s.features.Overview(in.with(ctx), principalFrom(ctx).Key, q)
		if errors.Is(err, features.ErrNoPart) {
			return nil, noPartProblem(ctx, o.Parts)
		}
		if err != nil {
			return nil, s.featureProblem(ctx, err)
		}
		data := OverviewData{Place: PlaceSummary{
			ID: o.Place.ID, Name: o.Place.Name, Kind: string(o.Place.Kind), Location: position(o.Place.Location), SourceFamily: o.Place.Family,
		}}
		withheld := false
		var terms []TermsOffer
		if o.Charging != nil {
			data.Charging = &ChargingPart{Sites: chargingSites(ctx, *o.Charging, s.cfg.Charging.StatusMaxAge)}
		}
		if o.Parking != nil {
			var sites []ParkingSite
			sites, withheld = rangedParkingSites(ctx, *o.Parking)
			terms = termsOffers(o.Parking.Terms)
			noteNextReport(ctx, o.Parking.NextReport)
			data.Parking = &ParkingPart{Sites: sites}
		}
		// A part asked for and not ok makes the answer partial as well
		// (FR-BRIEF-005, NFR-RES-003): it is 200 and says so in meta.warnings.
		var details, silent []string
		if o.Partial {
			details = append(details, partialDetail)
		}
		if withheld {
			details = append(details, termsDetail)
		}
		if o.Parking != nil {
			silent = parkingUnanswered(*o.Parking)
		}
		if missingPart(o.Parts) {
			silent = append(silent, partDetail)
			// A part that timed out or was unavailable may answer on the
			// next request: this answer is neither stored nor validated.
			noteDegraded(ctx)
		}
		meta := OverviewMeta{
			DataMeta: unanswered(s.dataMeta(ctx, o.Families, s.at(), len(details) > 0, strings.Join(details, " ")), silent...),
			Page:     notedPage(ctx, pageAddress(in.PlaceID, in.PlaceID != o.Place.ID, o.Place.Slug, o.Place.LastReported)),
			Parts:    []PartStatus{},
			Query:    OverviewQuery{PlaceID: q.PlaceID, RadiusM: q.RadiusM, PerPartLimit: q.PerPartLimit},
			Terms:    terms,
		}
		for _, r := range o.Parts {
			meta.Parts = append(meta.Parts, PartStatus{Part: string(r.Part), Status: string(r.Status), ProblemType: s.partProblem(ctx, r)})
		}
		return &OverviewOutput{CacheControl: noStore, Body: OverviewEnvelope{Data: data, Meta: meta, Links: s.selfLink(ctx)}}, nil
	})
}
