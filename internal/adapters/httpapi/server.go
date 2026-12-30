// Package httpapi is the HTTP adapter: the router, the operations, the
// envelope, problem details and the OpenAPI document generated from code.
package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/go-chi/chi/v5"

	"github.com/mavrovde/viafrei-api/internal/app/health"
	"github.com/mavrovde/viafrei-api/internal/buildinfo"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/invariant"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
)

// Title and InterfaceVersion describe the OpenAPI document. The interface
// version is the version of the v1 description, not of the build: it stays
// fixed across builds so the committed document is byte-stable (FR-SVC-005).
const (
	Title            = "ViaFrei API"
	InterfaceVersion = "1.0.0-draft"
	OpenAPIMediaType = "application/vnd.oai.openapi+json;version=3.1"
)

// Readiness is the port the readiness operation calls.
type Readiness interface {
	Check(ctx context.Context) health.Result
}

// Deps are the collaborators of the HTTP adapter.
type Deps struct {
	Config          *config.Config
	Readiness       Readiness
	Logger          *slog.Logger
	Build           buildinfo.Info
	ContractVersion string
	// Now is the wall clock of deadlines, caching and the access log
	// (time.Now when nil).
	Now func() time.Time
	// At is the clock the answers are computed at: what is in force, ages,
	// freshness and the generated time (#165). Nil means Now.
	At func() time.Time
	// Auth checks keys; nil switches keyed operations off.
	Auth Authenticator
	// Sources reads the source register for the licence gate.
	Sources SourceReader
	// Features answers the feature operations; nil switches them off.
	Features Features
	// Addresses is gate 1, the per-address bucket; nil switches it off.
	Addresses AddressGate
	// Keys is gates 2 and 3, the per-key bucket and quotas; nil switches
	// them off.
	Keys KeyGate
	// Meter records each keyed request's usage; nil records nothing.
	Meter Meter
	// Versions reads the source families' freshness versions, so the cache
	// answers a matching If-None-Match before the operation runs; nil
	// validates only after it.
	Versions VersionReader
	// Pressure says whether the reads are saturated; nil answers ok.
	Pressure Pressure
	// Statements answers the per-statement plan statistics; nil switches
	// the operation off.
	Statements StatementStats
	// SpotGuard says whether the reader session writes no bound value to
	// the server log (health.Unlogged); locateSpot is switched off while it
	// does not, or when SpotGuard is nil.
	SpotGuard SpotGuard
}

// SpotGuard is the check locateSpot is served under: a precise position is
// a bound value of its read, so it is read only by a session that logs
// none.
type SpotGuard interface {
	BoundValuesUnlogged() bool
}

type server struct {
	cfg *config.Config
	// cards serves the cards of listPlaceCards (cardsRouter).
	cards           http.Handler
	ready           Readiness
	log             *slog.Logger
	build           buildinfo.Info
	contractVersion string
	now             func() time.Time
	at              func() time.Time
	auth            Authenticator
	sources         SourceReader
	features        Features
	keyGate         KeyGate
	metering        Meter
	results         *resultCache
	versions        *versionCache
	fuelAreas       *areaCeiling
	pressure        Pressure
	statements      StatementStats
	spotGuard       SpotGuard
}

// surface names the listeners an operation is served on (#92): the public
// one, behind the caller allow-list, or the health listener, which the edge
// never routes, or both.
type surface uint8

const (
	onPublic surface = 1 << iota
	onHealth
)

// operation is one registered API operation.
type operation struct {
	id      string
	method  string
	path    string
	tag     string
	surface surface // zero means the public listener only
	keyed   bool    // needs a key (SEC-001)
	// legacy: served on the public listener only as a deprecated alias of
	// the health listener's answer, with a Deprecation header (0.2 clients
	// probed the public listener).
	legacy bool
	scope  access.Scope // the scope a keyed operation needs (SEC-020); empty for none
	// bare: the operation takes no parameter at all, not even lang (its
	// strings are German or unlocalised values).
	bare     bool
	register func(api huma.API, s *server, op huma.Operation)
}

func operations() []operation {
	return []operation{
		{id: "getHealth", method: http.MethodGet, path: "/healthz", surface: onPublic | onHealth, legacy: true, register: registerHealth},
		{id: "getReadiness", method: http.MethodGet, path: "/readyz", surface: onPublic | onHealth, legacy: true, register: registerReadiness},
		{id: "getMeta", method: http.MethodGet, path: "/v1/meta", surface: onPublic | onHealth, register: registerMeta},
		{id: "getPressure", method: http.MethodGet, path: "/v1/pressure", surface: onPublic | onHealth, register: registerPressure},
		{id: "getKey", method: http.MethodGet, path: "/v1/key", tag: "access", keyed: true, register: registerKey},
		{id: "getPlacesCoverage", method: http.MethodGet, path: "/v1/places/coverage", tag: "places", keyed: true, scope: "places", register: registerPlacesCoverage},
		{id: "listAffectedStations", method: http.MethodGet, path: "/v1/affected-stations", tag: "transit", keyed: true, scope: "transit", register: registerAffected},
		{id: "getNationalSummary", method: http.MethodGet, path: "/v1/germany", tag: "meta", keyed: true, register: registerNational},
		{id: "getGermanyNow", method: http.MethodGet, path: "/v1/germany/now", tag: "meta", keyed: true, scope: "site", register: registerGermanyNow},
		{id: "listCatalogue", method: http.MethodGet, path: "/v1/catalogue/{kind}", tag: "meta", keyed: true, scope: "site", register: registerCatalogue},
		{id: "listSources", method: http.MethodGet, path: "/v1/sources", tag: "meta", keyed: true, register: registerSources},
		{id: "listChargingOptions", method: http.MethodGet, path: "/v1/charging-options", tag: "energy", keyed: true, scope: "energy", register: registerCharging},
		{id: "listParkingBays", method: http.MethodGet, path: "/v1/parking-bays", tag: "parking", keyed: true, scope: "parking", register: registerParkingBays},
		{id: "listParkingOptions", method: http.MethodGet, path: "/v1/parking-options", tag: "parking", keyed: true, scope: "parking", register: registerParking},
		{id: "listPlaces", method: http.MethodGet, path: "/v1/places", tag: "places", keyed: true, scope: "places", register: registerPlaces},
		{id: "resolvePlace", method: http.MethodGet, path: "/v1/places/resolve", tag: "places", keyed: true, scope: "places", register: registerResolvePlace},
		{id: "getPlaceOverview", method: http.MethodGet, path: "/v1/places/{placeId}/overview", tag: "places", keyed: true, scope: "places", register: registerOverview},
		{id: "listMotorwayParking", method: http.MethodGet, path: "/v1/motorways/{road}/parking-options", tag: "parking", keyed: true, scope: "parking", register: registerMotorwayParking},
		{id: "getMotorwayConditions", method: http.MethodGet, path: "/v1/motorways/{road}/conditions", tag: "roads", keyed: true, scope: "roads", register: registerMotorwayConditions},
		{id: "getMotorwayTimeline", method: http.MethodGet, path: "/v1/motorways/{road}/timeline", tag: "roads", keyed: true, scope: "roads", register: registerMotorwayTimeline},
		{id: "listMotorwayWeatherWarnings", method: http.MethodGet, path: "/v1/motorways/{road}/weather", tag: "weather", keyed: true, scope: "weather", register: registerMotorwayWeather},
		{id: "listMotorwayCrossings", method: http.MethodGet, path: "/v1/motorways/{road}/crossings", tag: "roads", keyed: true, scope: "roads", register: registerMotorwayCrossings},
		{id: "listRoadSituations", method: http.MethodGet, path: "/v1/roads/{road}/situations", tag: "roads", keyed: true, scope: "roads", register: registerRoadSituations},
		{id: "getRoadFacts", method: http.MethodGet, path: "/v1/roads/{road}/facts", tag: "roads", keyed: true, scope: "roads", register: registerRoadFacts},
		{id: "listMotorwayPlans", method: http.MethodGet, path: "/v1/motorways/{road}/plans", tag: "roads", keyed: true, scope: "roads", register: registerMotorwayPlans},
		{id: "listMotorwayAlong", method: http.MethodGet, path: "/v1/motorways/{road}/along", tag: "roads", keyed: true, scope: "roads", register: registerMotorwayAlong},
		{id: "listMotorwayPlaces", method: http.MethodGet, path: "/v1/motorways/{road}/places", tag: "roads", keyed: true, scope: "roads", register: registerMotorwayPlaces},
		{id: "listMotorwayRoadWeather", method: http.MethodGet, path: "/v1/motorways/{road}/road-weather", tag: "weather", keyed: true, scope: "weather", register: registerMotorwayRoadWeather},
		{id: "listMotorwaySpeedCameras", method: http.MethodGet, path: "/v1/motorways/{road}/speed-cameras", tag: "roads", keyed: true, scope: "roads", register: registerMotorwaySpeed},
		{id: "listMotorwayCarParks", method: http.MethodGet, path: "/v1/motorways/{road}/car-parks", tag: "parking", keyed: true, scope: "parking", register: registerMotorwayCarParks},
		{id: "getMotorwayExit", method: http.MethodGet, path: "/v1/motorways/{road}/exits/{exitId}", tag: "roads", keyed: true, scope: "roads", register: registerMotorwayExit},
		{id: "getMotorwayAround", method: http.MethodGet, path: "/v1/motorways/{road}/around", tag: "roads", keyed: true, scope: "roads", register: registerMotorwayAround},
		{id: "listMotorwayCharging", method: http.MethodGet, path: "/v1/motorways/{road}/charging", tag: "energy", keyed: true, scope: "energy", register: registerMotorwayCharging},
		{id: "listMotorwayFuelOptions", method: http.MethodGet, path: "/v1/motorways/{road}/fuel-options", tag: "energy", keyed: true, scope: "energy", register: registerMotorwayFuel},
		{id: "getMapMotorways", method: http.MethodGet, path: "/v1/map/layers/motorways", tag: "roads", keyed: true, scope: "roads", register: registerMapMotorways},
		{id: "listMotorwayStates", method: http.MethodGet, path: "/v1/map/motorway-states", tag: "roads", keyed: true, scope: "roads", register: registerMotorwayStates},
		{id: "getMapRailStations", method: http.MethodGet, path: "/v1/map/layers/rail-stations", tag: "transit", keyed: true, scope: "transit", register: registerMapRailStations},
		{id: "getMapRailDelays", method: http.MethodGet, path: "/v1/map/layers/rail-delays", tag: "transit", keyed: true, scope: "transit", register: registerMapRailDelays},
		{id: "getMapStreets", method: http.MethodGet, path: "/v1/map/layers/streets", tag: "places", keyed: true, scope: "site", register: registerMapStreets},
		{id: "getMapTowns", method: http.MethodGet, path: "/v1/map/layers/towns", tag: "places", keyed: true, scope: "places", register: registerMapTowns},
		{id: "getMapWeatherDistricts", method: http.MethodGet, path: "/v1/map/layers/weather-districts", tag: "weather", keyed: true, scope: "weather", register: registerMapWeatherDistricts},
		{id: "listRoadConditions", method: http.MethodGet, path: "/v1/road-conditions", tag: "roads", keyed: true, scope: "roads", register: registerRoadConditions},
		{id: "listCityTraffic", method: http.MethodGet, path: "/v1/city-traffic", tag: "roads", keyed: true, scope: "roads", register: registerCityTraffic},
		{id: "listRoadContext", method: http.MethodGet, path: "/v1/road-context", tag: "roads", keyed: true, scope: "roads", register: registerRoadContext},
		{id: "listCoachDepartures", method: http.MethodGet, path: "/v1/coach-departures", tag: "transit", keyed: true, scope: "transit", register: registerCoaches},
		{id: "listStateRoadConditions", method: http.MethodGet, path: "/v1/states/{state}/road-conditions", tag: "roads", keyed: true, scope: "roads", register: registerStateConditions},
		{id: "listStateWeatherWarnings", method: http.MethodGet, path: "/v1/states/{state}/weather", tag: "weather", keyed: true, scope: "weather", register: registerStateWarnings},
		{id: "listStateServiceAlerts", method: http.MethodGet, path: "/v1/states/{state}/service-alerts", tag: "transit", keyed: true, scope: "transit", register: registerStateAlerts},
		{id: "listNeighbouringPlaces", method: http.MethodGet, path: "/v1/places/{placeId}/neighbours", tag: "places", keyed: true, scope: "places", register: registerNeighbours},
		{id: "listNeighbouringPlacesAround", method: http.MethodGet, path: "/v1/neighbours", tag: "places", keyed: true, scope: "places", register: registerNeighboursAt},
		{id: "getStateFacts", method: http.MethodGet, path: "/v1/states/{state}/facts", tag: "places", keyed: true, scope: "places", register: registerStateFacts},
		{id: "getStateTimeline", method: http.MethodGet, path: "/v1/states/{state}/timeline", tag: "roads", keyed: true, scope: "roads", register: registerStateTimeline},
		{id: "listLorryRules", method: http.MethodGet, path: "/v1/lorry-rules", tag: "roads", keyed: true, scope: "roads", register: registerLorry},
		{id: "listMotorways", method: http.MethodGet, path: "/v1/motorways", tag: "roads", keyed: true, scope: "roads", register: registerMotorways},
		{id: "getRoadSituation", method: http.MethodGet, path: "/v1/road-situations/{situationId}", tag: "roads", keyed: true, scope: "roads", register: registerRoadSituation},
		{id: "getWatch", method: http.MethodGet, path: "/v1/watch", tag: "roads", keyed: true, scope: "roads", register: registerWatch},
		{id: "getWeatherRisk", method: http.MethodGet, path: "/v1/weather-risk", tag: "weather", keyed: true, scope: "weather", register: registerWeatherRisk},
		{id: "getDrivingRules", method: http.MethodGet, path: "/v1/driving-rules", tag: "rules", keyed: true, scope: "rules", register: registerDrivingRules},
		{id: "getLorryBanOutlook", method: http.MethodGet, path: "/v1/lorry-rules/outlook", tag: "rules", keyed: true, scope: "rules", register: registerLorryBanOutlook},
		{id: "getFuelStation", method: http.MethodGet, path: "/v1/fuel-options/{fuelId}", tag: "energy", keyed: true, scope: "energy", register: registerFuelStation},
		{id: "getChargingSite", method: http.MethodGet, path: "/v1/charging-options/{chargingId}", tag: "energy", keyed: true, scope: "energy", register: registerChargingSite},
		{id: "getFuelBoard", method: http.MethodGet, path: "/v1/fuel/board", tag: "energy", keyed: true, bare: true, register: registerFuelBoard},
		{id: "getFuelNational", method: http.MethodGet, path: "/v1/fuel/national", tag: "energy", keyed: true, bare: true, register: registerFuelNational},
		{id: "listFuelOptions", method: http.MethodGet, path: "/v1/fuel-options", tag: "energy", keyed: true, scope: "energy", register: registerFuel},
		{id: "listHydrogenOptions", method: http.MethodGet, path: "/v1/hydrogen-options", tag: "energy", keyed: true, scope: "energy", register: registerHydrogen},
		{id: "listSpeedCameras", method: http.MethodGet, path: "/v1/speed-cameras", tag: "roads", keyed: true, scope: "roads", register: registerSpeed},
		{id: "listSharingOptions", method: http.MethodGet, path: "/v1/sharing-options", tag: "transit", keyed: true, scope: "transit", register: registerSharing},
		{id: "listTransitDisruptions", method: http.MethodGet, path: "/v1/transit-disruptions", tag: "transit", keyed: true, scope: "transit", register: registerDisruptions},
		{id: "listPlaceCards", method: http.MethodGet, path: "/v1/place-cards", tag: "places", keyed: true, scope: access.ScopeSite, register: registerPlaceCards},
		{id: "locateSpot", method: http.MethodPost, path: "/v1/spot", tag: "places", keyed: true, scope: access.ScopeSite, register: registerSpot},
		{id: "listNearby", method: http.MethodGet, path: "/v1/nearby", tag: "places", keyed: true, scope: "places", register: registerNearby},
		{id: "listAddresses", method: http.MethodGet, path: "/v1/addresses", tag: "places", keyed: true, scope: "places", register: registerAddress},
		{id: "listPois", method: http.MethodGet, path: "/v1/pois", tag: "places", keyed: true, scope: "places", register: registerPois},
		{id: "getPlaceByAgs", method: http.MethodGet, path: "/v1/places/by-ags/{ags}", tag: "places", keyed: true, scope: "places", register: registerGemeindeByAGS},
		{id: "getPoi", method: http.MethodGet, path: "/v1/pois/{poiId}", tag: "places", keyed: true, scope: "places", register: registerPoi},
		{id: "describeLocation", method: http.MethodGet, path: "/v1/location", tag: "places", keyed: true, scope: "places", register: registerLocation},
		{id: "listStations", method: http.MethodGet, path: "/v1/stations", tag: "transit", keyed: true, scope: "transit", register: registerStations},
		{id: "listStationDepartures", method: http.MethodGet, path: "/v1/stations/{stationId}/departures", tag: "transit", keyed: true, scope: "transit", register: registerDepartures},
		{id: "getStationPage", method: http.MethodGet, path: "/v1/stations/{stationId}/page", tag: "transit", keyed: true, scope: "transit", register: registerStationPage},
		{id: "listStopBoards", method: http.MethodGet, path: "/v1/stop-boards", tag: "transit", keyed: true, scope: "transit", register: registerStopBoards},
		{id: "getTrainBoard", method: http.MethodGet, path: "/v1/train-boards/{eva}", tag: "transit", keyed: true, scope: "transit", register: registerTrainBoard},
		{id: "createRefresh", method: http.MethodPost, path: "/v1/refreshes", tag: "live", keyed: true, register: registerCreateRefresh},
		{id: "getRefresh", method: http.MethodGet, path: "/v1/refreshes/{id}", tag: "live", keyed: true, register: registerGetRefresh},
		{id: "listStatementStats", method: http.MethodGet, path: "/v1/ops/statements", tag: "ops", keyed: true, scope: access.ScopeOps, register: registerStatementStats},
		{id: "listStationFacilities", method: http.MethodGet, path: "/v1/stations/{stationId}/facilities", tag: "transit", keyed: true, scope: "transit", register: registerFacilities},
	}
}

// OperationIDs lists the ids accepted by endpoints.disabled.
func OperationIDs() []string {
	ops := operations()
	ids := make([]string, len(ops))
	for i, op := range ops {
		ids[i] = op.id
	}
	return ids
}

// NewHandler builds the handler of the public operations, without the
// caller allow-list: what an admitted caller reaches.
func NewHandler(d Deps) (http.Handler, error) {
	h, _, err := build(d, nil, onPublic)
	return h, err
}

// NewPublicHandler is the public listener's handler: NewHandler behind the
// caller allow-list (#92), which refuses every caller outside
// callers.allow_cidr, and every caller when the list is empty.
func NewPublicHandler(d Deps) (http.Handler, error) {
	h, err := NewHandler(d)
	if err != nil {
		return nil, err
	}
	return newCallerGate(d.Config.Callers, logger(d)).wrap(h), nil
}

// NewHealthHandler is the health listener's handler: liveness, readiness
// and the service metadata, and nothing else. It has no caller allow-list
// and no per-address limit: the edge never routes it, and a probe of the
// platform must never be refused.
func NewHealthHandler(d Deps) (http.Handler, error) {
	d.Addresses = nil
	h, _, err := build(d, nil, onHealth)
	return h, err
}

// OpenAPI returns the OpenAPI document the public handler built from cfg
// would serve. `viafrei-api openapi` writes it to api/openapi.json.
func OpenAPI(cfg *config.Config) ([]byte, error) {
	_, doc, err := build(Deps{Config: cfg}, nil, onPublic)
	if err != nil {
		return nil, err
	}
	return doc(), nil
}

// NewServer builds the public http.Server, behind the caller allow-list,
// with every server.* limit applied.
func NewServer(d Deps) (*http.Server, error) {
	h, err := NewPublicHandler(d)
	if err != nil {
		return nil, err
	}
	return newHTTPServer(d, d.Config.Server.ListenAddr, h), nil
}

// NewHealthServer builds the health listener's http.Server on
// health.listen_addr, with the same server.* limits.
func NewHealthServer(d Deps) (*http.Server, error) {
	h, err := NewHealthHandler(d)
	if err != nil {
		return nil, err
	}
	return newHTTPServer(d, d.Config.Health.ListenAddr, h), nil
}

func newHTTPServer(d Deps, addr string, h http.Handler) *http.Server {
	sc := d.Config.Server
	return &http.Server{
		Addr:              addr,
		Handler:           h,
		ReadHeaderTimeout: sc.ReadHeaderTimeout,
		ReadTimeout:       sc.ReadTimeout,
		WriteTimeout:      sc.WriteTimeout,
		IdleTimeout:       sc.IdleTimeout,
		MaxHeaderBytes:    sc.MaxHeaderBytes,
		ErrorLog:          slog.NewLogLogger(logger(d).Handler(), slog.LevelWarn),
	}
}

func logger(d Deps) *slog.Logger {
	if d.Logger != nil {
		return d.Logger
	}
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// build makes the handler of the operations served on surf and the document
// it serves; extra operations are registered after the catalogue (tests
// only; one without a surface is public). The document is marshalled on
// first use, once: it is ~0.9 MB with its examples, and a handler built for
// a request path that never asks for it (every test, most processes until
// the first /v1/openapi.json) should not pay for it.
func build(d Deps, extra []operation, surf surface) (http.Handler, func() []byte, error) {
	h, _, doc, err := buildServer(d, extra, surf)
	return h, doc, err
}

// buildServer is build that also hands back the server behind the handler
// (tests watch its caches through it).
func buildServer(d Deps, extra []operation, surf surface) (http.Handler, *server, func() []byte, error) {
	if d.Config == nil {
		return nil, nil, nil, errors.New("httpapi: no configuration")
	}
	hookHumaErrors()
	s := &server{
		cfg:             d.Config,
		ready:           d.Readiness,
		log:             logger(d),
		build:           d.Build,
		contractVersion: d.ContractVersion,
		now:             d.Now,
		at:              d.At,
		auth:            d.Auth,
		sources:         d.Sources,
		features:        d.Features,
		keyGate:         d.Keys,
		metering:        d.Meter,
		pressure:        d.Pressure,
		statements:      d.Statements,
		spotGuard:       d.SpotGuard,
	}
	if s.now == nil {
		s.now = time.Now
	}
	if s.at == nil {
		s.at = s.now
	}
	s.results = newResultCache(d.Config.Cache)
	s.fuelAreas = newAreaCeiling(d.Config.Fuel.SiteAreasPerMinute)
	s.versions = &versionCache{reader: d.Versions, ttl: d.Config.Cache.VersionsTTL, now: s.now}
	ops := append(operations(), extra...)
	disabled := map[string]bool{}
	for _, id := range d.Config.Endpoints.Disabled {
		if !slices.Contains(OperationIDs(), id) {
			return nil, nil, nil, fmt.Errorf("endpoints.disabled: %q is not an operation id (known: %s)", id, strings.Join(OperationIDs(), ", "))
		}
		disabled[id] = true
	}

	base := strings.TrimRight(d.Config.Server.PublicBaseURL, "/")
	router := chi.NewRouter()
	// keyedRoutes are the routes whose operation checks a key: a keyed
	// operation that is not disabled, on an instance with an access store.
	// Gate 1 spares a request that presents a key only on them.
	keyedRoutes := map[string]bool{}
	keyed := func(r *http.Request) bool {
		path := r.URL.RawPath
		if path == "" {
			path = r.URL.Path
		}
		return keyedRoutes[r.Method+" "+router.Find(chi.NewRouteContext(), r.Method, path)]
	}
	// serviceRoutes are the service operations (liveness, readiness, the
	// metadata and the pressure word): gate 1 never refuses them (#155).
	serviceRoutes := map[string]bool{}
	service := func(r *http.Request) bool {
		path := r.URL.RawPath
		if path == "" {
			path = r.URL.Path
		}
		return serviceRoutes[r.Method+" "+router.Find(chi.NewRouteContext(), r.Method, path)]
	}
	// recoverPanics runs inside withRequest, so a panic's problem and log
	// line carry the request id, the instance and the absolute type, and
	// inside accessLog, so the 500 it writes is logged like any answer.
	router.Use(
		securityHeaders(d.Config.HTTP.HSTSMaxAge),
		withRequest(base),
		withClient(TrustedProxies(d.Config.Server.TrustedProxies)),
		accessLog(s.log, s.now),
		headAsGet,
		compress(d.Config.HTTP.CompressMinBytes, d.Config.HTTP.CompressLevel),
		sniffProblems,
		recoverPanics(s.log),
		refuseKeyInQuery(access.Prefixes{Live: d.Config.Auth.KeyPrefixLive, Test: d.Config.Auth.KeyPrefixTest}),
		limitURI(d.Config.Server.MaxURIBytes),
		limitAddress(d.Addresses, keyed, service, s.chargeKey),
		withDeadline(d.Config.Deadline.Request),
		withoutRemainingOnShed,
	)
	router.NotFound(func(w http.ResponseWriter, r *http.Request) {
		writeProblem(w, newProblem(r.Context(), SlugNotFound, "Nothing exists at this path.", 0))
	})
	router.MethodNotAllowed(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.RawPath
		if path == "" {
			path = r.URL.Path
		}
		w.Header().Set("Allow", allowed(router, path))
		writeProblem(w, newProblem(r.Context(), SlugMethodNotAllowed, "This method is not supported on this path.", 0))
	})

	hc := huma.Config{
		OpenAPI: &huma.OpenAPI{
			OpenAPI: "3.1.0",
			Info: &huma.Info{
				Title:       Title,
				Version:     InterfaceVersion,
				Description: "Keyed, read-only access to live German mobility context. HEAD mirrors every GET operation without a body, and a 405 names the methods its path serves in Allow. This document is generated from the code.",
				License:     &huma.License{Name: "Terms of use", URL: "https://viafrei.de/"},
				Contact:     &huma.Contact{Name: "ViaFrei API maintainers", URL: "https://github.com/mavrovde/viafrei-api/issues"},
			},
			Servers: []*huma.Server{{URL: base}},
			Components: &huma.Components{
				Schemas: huma.NewMapRegistry("#/components/schemas/", huma.DefaultSchemaNamer),
				SecuritySchemes: map[string]*huma.SecurityScheme{
					schemeBearer: {Type: "http", Scheme: "bearer", Description: "An API key as a bearer token (RFC 6750)."},
					schemeHeader: {Type: "apiKey", In: "header", Name: APIKeyHeader, Description: "An API key in the X-API-Key header."},
				},
			},
			Tags: []*huma.Tag{
				{Name: "service", Description: "Health, readiness and service metadata."},
				{Name: "access", Description: "The presenting key and what it may read."},
				{Name: "meta", Description: "The sources behind the answers, and the national summary."},
				{Name: "energy", Description: "Where to charge and to fill up."},
				{Name: "parking", Description: "Where to park."},
				{Name: "places", Description: "Places, and what is around them."},
				{Name: "roads", Description: "What is happening on the roads."},
				{Name: "weather", Description: "The official weather warnings."},
				{Name: "rules", Description: "The German driving rules."},
				{Name: "transit", Description: "Stations, their departures, lifts and escalators."},
				{Name: "live", Description: "On-demand refreshes of live sources, for ViaFrei's own callers."},
				{Name: "ops", Description: "The service's own operational figures, for its operators."},
			},
		},
		Formats:       huma.DefaultFormats,
		DefaultFormat: "application/json",
	}
	api := humachi.New(router, hc)
	api.UseMiddleware(strictQuery(api), s.authenticate(api), s.cache)

	for _, op := range ops {
		if op.surface == 0 {
			op.surface = onPublic
		}
		if op.surface&surf == 0 {
			continue
		}
		if disabled[op.id] {
			router.Method(op.method, op.path, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				writeProblem(w, newProblem(r.Context(), SlugFeatureDisabled, "This operation is switched off.", 0))
			}))
			continue
		}
		hop := huma.Operation{OperationID: op.id, Method: op.method, Path: op.path, Tags: []string{"service"}}
		if op.tag != "" {
			hop.Tags = []string{op.tag}
		}
		if op.surface&onHealth != 0 {
			serviceRoutes[op.method+" "+op.path] = true
		}
		if op.keyed {
			keyedRoutes[op.method+" "+op.path] = d.Auth != nil
			hop.Security = []map[string][]string{{schemeBearer: {}}, {schemeHeader: {}}}
			hop.Responses = keyedResponses(api)
			if op.method == http.MethodGet {
				hop.Middlewares = append(hop.Middlewares, languageMiddleware(api, op.id))
			}
		}
		if op.legacy && surf == onPublic {
			hop.Deprecated = true
			hop.Middlewares = huma.Middlewares{deprecationHeader}
		}
		if op.scope != "" {
			hop.Metadata = map[string]any{scopeExtension: op.scope}
			hop.Extensions = map[string]any{scopeExtension: string(op.scope)}
		}
		op.register(api, s, hop)
		if op.keyed && op.method == http.MethodGet && !op.bare {
			documentLanguage(api.OpenAPI().Paths[op.path].Get, op.id)
		}
		if op.legacy && surf == onPublic {
			documentDeprecation(api.OpenAPI().Paths[op.path].Get)
		}
	}
	if surf == onPublic {
		// A card runs on a goroutine of its own (readCards), which
		// recovers its panic.
		s.cards = s.cardsRouter(ops, disabled, hc)
	}
	// The document describes the public listener; the health listener
	// serves none.
	documentSharedHeaders(api)
	if surf == onPublic {
		amendNullableObjects(api)
		if err := documentExamples(api.OpenAPI(), base); err != nil {
			return nil, nil, nil, err
		}
		if d.Config.RateLimit.Headers {
			documentRateLimit(api)
		}
		if d.Config.Cache.Enabled {
			documentCaching(api)
		}
		documentPersonal(api)
		if err := everySchemaReached(api.OpenAPI()); err != nil {
			return nil, nil, nil, err
		}
	}

	// The document is a value of huma's own fixed types: marshalling it
	// cannot fail for any configuration. Nothing changes it after build.
	served := sync.OnceValue(func() []byte {
		raw := invariant.Must(documentJSON(api.OpenAPI()))
		var doc bytes.Buffer
		_ = json.Indent(&doc, raw, "", "  ") // raw is the output of json.Marshal
		doc.WriteByte('\n')
		return doc.Bytes()
	})

	if d.Config.Docs.Enabled && surf == onPublic {
		router.Get("/v1/openapi.json", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", OpenAPIMediaType)
			_, _ = w.Write(served())
		})
		router.Get("/openapi.json", func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/v1/openapi.json", http.StatusFound)
		})
	}
	return router, s, served, nil
}

// deprecationHeader marks an answer of a deprecated alias (RFC 9745): the
// public listener's /healthz and /readyz, which the health listener serves.
func deprecationHeader(ctx huma.Context, next func(huma.Context)) {
	ctx.SetHeader("Deprecation", "true")
	next(ctx)
}

// documentDeprecation documents the Deprecation header on every answer of a
// deprecated alias.
func documentDeprecation(o *huma.Operation) {
	for _, r := range o.Responses {
		if r.Headers == nil {
			r.Headers = map[string]*huma.Param{}
		}
		r.Headers["Deprecation"] = &huma.Param{
			Description: "Always true: this public alias is deprecated; probe the health listener (health.listen_addr), which answers the same.",
			Schema:      &huma.Schema{Type: "string", Enum: []any{"true"}},
		}
	}
}
