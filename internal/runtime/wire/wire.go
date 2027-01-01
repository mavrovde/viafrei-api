// Package wire translates the configuration into the settings of the use
// cases, which know no configuration package.
package wire

import (
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/httpapi"
	"github.com/mavrovde/viafrei-api/internal/adapters/livesources"
	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/app/warmup"

	"github.com/mavrovde/viafrei-api/internal/app/auth"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/refresh"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/spot"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
)

// AuthSettings reads the auth.* and audit.* settings.
func AuthSettings(cfg *config.Config) auth.Settings {
	a := cfg.Auth
	s := auth.Settings{
		Environment:           access.Environment(a.Environment),
		Prefixes:              access.Prefixes{Live: a.KeyPrefixLive, Test: a.KeyPrefixTest},
		Peppers:               access.Peppers{Current: []byte(a.Pepper.Reveal())},
		KeyCacheTTL:           a.KeyCacheTTL,
		NegativeCacheTTL:      a.NegativeCacheTTL,
		KeyCacheSize:          a.KeyCacheSize,
		ExpiryWarning:         time.Duration(a.ExpiryWarningDays) * config.Day,
		FailureLimit:          a.FailureLimit,
		FailureWindow:         a.FailureWindow,
		FailureTrackSize:      a.FailureTrackSize,
		RotationOverlap:       a.RotationOverlap,
		DefaultExpiry:         a.DefaultExpiry,
		RevocationPropagation: a.RevocationPropagation,
		MinExpiry:             config.Day,
		MaxExpiry:             config.MaxKeyLifetime,
		AuditRetention:        time.Duration(cfg.Audit.RetentionDays) * config.Day,
		UsageRetentionDays:    cfg.Metering.RetentionDays,
	}
	if a.PepperPrevious.IsSet() {
		s.Peppers.Previous = []byte(a.PepperPrevious.Reveal())
	}
	return s
}

// FeatureSettings reads the settings of the feature use cases.
func FeatureSettings(cfg *config.Config) features.Settings {
	return features.Settings{
		Language:          Language,
		PlacesLargest:     cfg.Pagination.PlacesLargest,
		FurtherTextsOff:   !cfg.Translation.FurtherTexts,
		Length:            translationLength(cfg),
		MunicipalityNearM: float64(cfg.Roads.MunicipalityNearM),
		MunicipalityReads: cfg.Roads.MunicipalityReads,
		StreetNearM:       float64(cfg.Translation.StreetNearM),
		StreetReads:       cfg.Translation.StreetReads,
		StreetLookups:     cfg.Parking.StreetLookups,
		Early: features.EarlySettings{Languages: cfg.Translation.EarlyLanguages, Every: cfg.Translation.EarlyEvery, Window: cfg.Translation.EarlyWindow,
			Messages: cfg.Translation.EarlyMessages, Memory: cfg.Translation.EarlyLanguageMemory},
		PartDeadline:         cfg.Compose.PartDeadline,
		AlongPartDeadline:    cfg.Compose.AlongPartDeadline,
		EndedRetention:       time.Duration(cfg.Roads.EndedRetentionH) * time.Hour,
		MotorwaySummaryFresh: cfg.Roads.MotorwaySummaryFresh,
		MapDelayChunk:        cfg.Transit.MapDelayChunk,
		AlertsRead:           cfg.Transit.AlertsRead,
		PageLiftLimit:        cfg.Transit.PageLiftLimit,
		PageBoardLimit:       cfg.Transit.PageBoardLimit,
		GoneAfter:            cfg.Pages.GoneAfter,
		PriceBlock:           cfg.Charging.PriceBlock,
		FuelTownMax:          cfg.Fuel.TownMax,
		CoverageScan:         cfg.Parking.CoverageScan,
		ContextOthers:        httpapi.ContextOthers(cfg.Roads),
		MotorwaySearch: roads.SearchLimits{
			NumberMax: cfg.Roads.SearchNumberMax, NameMax: cfg.Roads.SearchNameMax, QueryMax: cfg.Roads.SearchQueryMax,
			HitsPerRoad: cfg.Roads.SearchHitsPerRoad, Suggestions: cfg.Roads.SearchSuggestions,
		},
		Around: roads.AroundSettings{OnRoadM: float64(cfg.Roads.AroundOnRoadM), ReachM: float64(cfg.Roads.AroundReachM), IPAreaM: float64(cfg.Roads.AroundIPAreaM), ListMax: cfg.Roads.AroundListMax,
			LineMarginKm: float64(cfg.Roads.AroundLineMarginKm), VG250BelowKm: float64(cfg.Roads.AroundVG250BelowKm), TownsMax: cfg.Roads.AroundTownsMax},
		Spot:              SpotRules(cfg.Spot),
		MotorwayFuelMax:   cfg.Fuel.MotorwayMax,
		MaxWarnings:       cfg.Weather.MaxWarnings,
		LookAhead:         cfg.Weather.LookAhead,
		MotorwayLookAhead: cfg.Weather.MotorwayLookAhead,
		MotorwayRuns:      roads.RoadWeatherRuns{Stale: cfg.Weather.MotorwayRunStale, Unavailable: cfg.Weather.MotorwayRunUnavailable},
		Road: features.RoadReach{Stations: cfg.Weather.RoadStations, RadiusM: float64(cfg.Weather.RoadRadiusM),
			Current: cfg.Weather.RoadCurrent, LookAhead: cfg.Weather.RoadLookAhead},
		Disabled:      cfg.Sources.Disabled,
		TermsGatedOff: cfg.Sources.TermsGatedOff,
		IsTimeout:     isTimeout,
		RequestID:     httpapi.RequestIDFrom,
		ReadsAtOnce:   cfg.ReadsAtOnce(),
		NowCadence:    cfg.Compose.NowCadence,
		NowStale:      cfg.Compose.NowStale,
	}
}

// isTimeout is a part's read that ran out of time, or whose caller went away
// first (a part of an answer nobody reads, outcome timeout as before #105).
func isTimeout(err error) bool { return store.IsDeadline(err) || store.IsClientGone(err) }

// Language is the language of every answer's texts until language
// negotiation arrives.
const Language = features.DefaultLanguage

// SharedBudget reads the db.shared_budget.* settings (NFR-CAP-002).
func SharedBudget(cfg *config.Config) store.SharedBudget {
	b := cfg.DB.SharedBudget
	return store.SharedBudget{
		Slots:            b.Slots,
		LockSpace:        int32(b.LockSpace), // #nosec G115 -- bounded 1..2147483647 by the declaration
		CriticalReserved: b.CriticalReserved,
		MaxWait:          b.MaxWait,
		RetryInterval:    b.RetryInterval,
		RetryAfter:       b.RetryAfter,
	}
}

// Refreshes builds the on-demand refreshes (createRefresh) over store,
// resolving subject values through lookup: the registry of
// refresh.sources_file, else refresh.sources_json, waited on for up to
// refresh.wait.
func Refreshes(cfg *config.Config, store features.RefreshStore, lookup refresh.Lookup) (features.Refreshes, error) {
	reg, err := livesources.Load(cfg.Refresh.SourcesFile, cfg.Refresh.SourcesJSON)
	if err != nil {
		return features.Refreshes{}, err
	}
	return features.Refreshes{Sources: reg, Store: store, Lookup: lookup, Wait: cfg.Refresh.Wait}, nil
}

// RefreshPruneInterval is how often the refresh requests past their
// retention are pruned (refresh.prune_interval).
func RefreshPruneInterval(cfg *config.Config) time.Duration { return cfg.Refresh.PruneInterval }

// Kept are the keepers' settings (#365): how often each kept read is read
// again, how long it answers through failing reads, when nobody asking ends
// it, the bound of one read, and the keepers' tick.
type Kept struct {
	RefreshAt, StaleFor, Idle, Timeout, Tick time.Duration
	// ReadsAtOnce is how many kept reads the keepers run at once (#402).
	ReadsAtOnce int
	// MotorwayRefreshAt and MotorwayStaleFor are the cadence and the stale
	// bound of the kept reads of one motorway's page, in place of RefreshAt
	// and StaleFor.
	MotorwayRefreshAt, MotorwayStaleFor time.Duration
	// StopsRefreshAt, StopsStaleFor and StopsTimeout are the cadence, the
	// stale bound and the read bound of the kept stop catalogue, in place of
	// RefreshAt, StaleFor and Timeout.
	StopsRefreshAt, StopsStaleFor, StopsTimeout time.Duration
	// RoadsRefreshAt, RoadsStaleFor and RoadsTimeout are those of the kept
	// lasting roads.
	RoadsRefreshAt, RoadsStaleFor, RoadsTimeout time.Duration
	// RoadsLeastPercent is how many percent of the roads held a read of them
	// must give to replace them.
	RoadsLeastPercent int
	// RetryMax is how long the keepers wait at most after reads that failed.
	RetryMax time.Duration
	// Index is how the index of charging places and filling stations is kept.
	Index store.IndexKeeper
	// FamilyRulings is whether the outcome of the source rules is kept, and
	// NearRefreshAt the cadence of the kept near lists.
	FamilyRulings bool
	NearRefreshAt time.Duration
	// PlacesMaxEntries, PlacesMaxBytes and PlacesFor bound the held reads
	// around a place.
	PlacesMaxEntries int
	PlacesMaxBytes   int64
	PlacesFor        time.Duration
	// PlacesMovingFor is how long such a read answers as of its read where one
	// of its sources always moves.
	PlacesMovingFor time.Duration
	// PointsMaxEntries bounds the held municipalities of road messages' points.
	PointsMaxEntries int
	// MaxEntries and MaxBytes are what the keepers hold together at most,
	// ReservedPercent the part of them reserved, split over the keepers.
	MaxEntries      int
	MaxBytes        int64
	ReservedPercent int
}

// KeptSettings are the keepers' settings of cfg.
func KeptSettings(cfg *config.Config) Kept {
	return Kept{RefreshAt: cfg.DB.KeptRefreshAt, StaleFor: cfg.DB.KeptStaleFor, Idle: cfg.DB.KeptIdle, Timeout: cfg.DB.KeptTimeout, Tick: cfg.DB.KeptTick, RetryMax: cfg.DB.KeptRetryMax,
		ReadsAtOnce:       keptReadsAtOnce(cfg.DB.KeptReadsAtOnce, cfg.DB.PoolMax, cfg.DB.KeeperPoolMax),
		MotorwayRefreshAt: cfg.DB.KeptMotorwayRefreshAt, MotorwayStaleFor: cfg.DB.KeptMotorwayStaleFor,
		StopsRefreshAt: cfg.DB.KeptStopsRefreshAt, StopsStaleFor: cfg.DB.KeptStopsStaleFor, StopsTimeout: cfg.DB.KeptStopsTimeout,
		RoadsRefreshAt: cfg.DB.KeptRoadsRefreshAt, RoadsStaleFor: cfg.DB.KeptRoadsStaleFor, RoadsTimeout: cfg.DB.KeptRoadsTimeout, RoadsLeastPercent: cfg.DB.KeptRoadsLeastPercent,
		Index: store.IndexKeeper{RefreshAt: cfg.DB.KeptIndexRefreshAt, StaleFor: cfg.DB.KeptIndexStaleFor, Timeout: cfg.DB.KeptIndexTimeout,
			Spread: cfg.DB.KeptIndexSpread, MaxBytes: int64(cfg.DB.KeptIndexMaxBytes)},
		FamilyRulings: cfg.DB.KeptFamilyRulings, NearRefreshAt: cfg.DB.KeptNearRefreshAt,
		PlacesMaxEntries: cfg.DB.KeptPlacesMaxEntries, PlacesMaxBytes: int64(cfg.DB.KeptPlacesMaxBytes), PlacesFor: cfg.DB.KeptPlacesFor, PlacesMovingFor: cfg.DB.KeptPlacesMovingFor, PointsMaxEntries: cfg.DB.KeptPointsMaxEntries,
		MaxEntries: cfg.DB.KeptMaxEntries, MaxBytes: int64(cfg.DB.KeptMaxBytes), ReservedPercent: cfg.DB.KeptReservedPercent}
}

// keptReadsAtOnce is the keepers' slots (db.kept_reads_at_once): at most
// the keepers' own connections (db.keeper_pool_max, #338); without them,
// fewer than the pool's connections so a request always finds one the
// keepers do not hold. At least one: a pool of one shares its connection.
func keptReadsAtOnce(asked, poolMax, keeperPoolMax int) int {
	if keeperPoolMax > 0 {
		return min(asked, keeperPoolMax)
	}
	return max(1, min(asked, poolMax-1))
}

// WarmupSettings are the start lap's (#365): the site's key, the lap's
// bound, and the site's kept questions as the site asks them, with the
// national picture's fuel window and the affected stations' limit the site
// asks.
func WarmupSettings(cfg *config.Config) warmup.Settings {
	return warmup.Settings{
		KeyID:         cfg.DB.KeptKeyID,
		Deadline:      cfg.DB.KeptWarmDeadline,
		Land:          store.SiteLandQuestions(),
		National:      store.SiteNationalQuestions(),
		FuelWindow:    cfg.Fuel.PriceFresh,
		AffectedLimit: siteAffectedLimit,
		// The site's Land page asks the catalogue without a limit (#402).
		MotorwaysLimit: roads.CatalogueDefaultLimit,
	}
}

// siteAffectedLimit is the affected stations' limit the site's state page
// asks; any limit up to the kept read's is answered from it.
const siteAffectedLimit = 10

// SpotRules reads the reach of each kind of object locateSpot finds.
func SpotRules(c config.Spot) spot.Rules {
	rule := func(base, capM, acc int) spot.Rule {
		return spot.Rule{Base: float64(base), Cap: float64(capM), MaxAcc: float64(acc)}
	}
	return spot.Rules{
		Fuel:        rule(c.FuelBaseM, c.FuelCapM, c.FuelMaxAccM),
		Charging:    rule(c.ChargingBaseM, c.ChargingCapM, c.ChargingMaxAccM),
		StationHub:  rule(c.StationHubBaseM, c.StationHubCapM, c.StationHubMaxAccM),
		StationMid:  rule(c.StationMidBaseM, c.StationMidCapM, c.StationMidMaxAccM),
		StationHalt: rule(c.StationHaltBaseM, c.StationHaltCapM, c.StationHaltMaxAccM),
		Rest:        rule(c.RestBaseM, c.RestCapM, c.RestMaxAccM),
		PerKind:     c.PerKind,
	}
}
