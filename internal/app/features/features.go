// Package features holds the feature use cases: the questions a client asks
// (where to charge near here, where to park, what is around a place), each
// answered under the licence gate from the repositories behind its ports.
package features

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"slices"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/answers"
	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/spot"
	"github.com/mavrovde/viafrei-api/internal/domain/translation"
)

// Register is the port to the source register.
type Register interface {
	// Register returns every family's licence terms.
	Register(ctx context.Context) ([]access.Terms, error)
	// Provenance returns the attribution, notes in lang and freshness of
	// the given families only.
	Provenance(ctx context.Context, families []string, lang string) ([]provenance.Family, error)
	// Feeding returns which of families hold rows in dataset: those an
	// answer of that dataset consulted.
	Feeding(ctx context.Context, dataset provenance.Dataset, families []string) ([]string, error)
	// TermsTexts returns the texts of the given terms gates, every
	// language.
	TermsTexts(ctx context.Context, gates []string) ([]access.TermsText, error)
	// SourceLegal returns what is held of the terms of the given families
	// beside their credit.
	SourceLegal(ctx context.Context, families []string) ([]provenance.Legal, error)
}

// Charging is the port to the charging store.
type Charging interface {
	// ChargingNear returns up to q.Limit sites of the given families, by
	// distance then id, whether there are more, and the earliest
	// availability report of their points dated after now, if any.
	// Availability reports are read from the given families only and never
	// after now.
	ChargingNear(ctx context.Context, q energy.Query, families []string, now time.Time) ([]energy.Site, bool, *time.Time, *int, error)
	// ChargingInRadius counts the sites of the given families within q's
	// radius of q's position, every filter of q dropped.
	ChargingInRadius(ctx context.Context, q energy.Query, families []string) (int, error)
	// ChargingSiteOfSlug is the id of the site a charging page slug names,
	// the record its place's page stands for; "" when it names none.
	ChargingSiteOfSlug(ctx context.Context, slug string) (string, error)
	// FormerChargingSite is the site of the given families slug named before
	// it was retired, or names, the record its place's page stands for, with
	// its closing time; none when nobody had the slug, or when the site is one
	// no read of these families may give. A site of a source that answers no
	// more at at is told whatever the families.
	FormerChargingSite(ctx context.Context, slug string, families []string, at time.Time) (energy.Former, error)
	// ChargingSiteContext reads what a charging site's page names beside
	// it at at: its town candidates, of the gazetteer families towns, and
	// its nearest named motorway junction, of the families exits; nil for
	// none.
	ChargingSiteContext(ctx context.Context, at geo.Point, towns, exits []string) ([]energy.TownCandidate, *energy.SiteExit, error)
}

// Parking is the port to the parking store.
type Parking interface {
	// ParkingNear returns up to q.Limit sites of the listed families, by
	// distance then id, whether there are more, and the earliest occupancy
	// report dated after now of any listed site within the radius, before
	// the free-space filter, if any. Occupancy is read from the occupancy
	// families only and never after now.
	ParkingNear(ctx context.Context, q parking.Query, listed, occupancy []string, now time.Time) ([]parking.Site, bool, *time.Time, error)
	// ParkingCircles returns the lists of qs, circles around one position
	// (parking.Query.Circle), each as ParkingNear answers it alone, from one
	// read.
	ParkingCircles(ctx context.Context, qs []parking.Query, listed, occupancy []string, now time.Time) ([]parking.Near, error)
	// ParkingSitePoints returns where every site of the families lies, whatever
	// keeps it out of a list; known is false where nothing holds them, and a
	// caller then asks for the sites it wants.
	ParkingSitePoints(ctx context.Context, families []string) (at []geo.Point, known bool, err error)
	// ParkingFamilies returns the family of each site of the listed families
	// that q's circle holds of its kind, by distance then id, at most
	// q.Limit, whatever its report or amenities.
	ParkingFamilies(ctx context.Context, q parking.Query, listed []string) ([]string, error)
	// LandsAt reads the Land each point lies in by the platform's one
	// point-to-Land rule, "" where it names none.
	LandsAt(ctx context.Context, at []geo.Point) ([]string, error)
	// ParkingAround reads what q asks beside a parking list: the amenities
	// near each site, OpenStreetMap's car parks and the road context.
	ParkingAround(ctx context.Context, q parking.AroundQuery) (parking.AroundRead, error)
	// ParkingForecast returns the forecast bands of the sites ids for the
	// forecast day type, of the given families, in force at now.
	ParkingForecast(ctx context.Context, ids []string, dayType string, families []string, now time.Time) ([]parking.ForecastRow, error)
	// ParkingRoadScope counts the sites q's road list keeps over every
	// page: of the listed families, with occupancy read from the occupancy
	// families only and never after now.
	ParkingRoadScope(ctx context.Context, q parking.Query, listed, occupancy []string, now time.Time) (parking.Scope, error)
	// CarParksAlong reads the junctions of road and, at each, OpenStreetMap's
	// car parks of the families given (roads.CarParksAlong).
	CarParksAlong(ctx context.Context, road string, families []string) (roads.CarParksAlong, error)
	// NearStreets returns the street nearest each point, within
	// parking.NearStreetM, by the addresses of the families; nil for none.
	NearStreets(ctx context.Context, at []geo.Point, families []string) ([]*string, error)
	// CarParkDetails returns what OpenStreetMap's car parks with the keys state
	// of themselves, and the street nearest each point as NearStreets.
	CarParkDetails(ctx context.Context, keys []int64, at []geo.Point, families []string) (parking.Details, error)
}

// Places is the port to the places store.
type Places interface {
	// Place returns the place of one of the given families, or
	// places.ErrNotFound.
	Place(ctx context.Context, id string, families, stops []string) (places.Place, error)
	// FormerPlace returns the Gemeinde a place page slug is stored for that
	// the gazetteer lists no more, and when it was closed; known is false for
	// a slug nobody has, and the place has no id when no row of it is held.
	FormerPlace(ctx context.Context, slug string) (place places.Place, closed *time.Time, known bool, err error)
	// Places returns the places of the given families and the stops of the
	// stop families and the motorway places of the roads families that answer
	// q, best match first, and whether more answer.
	Places(ctx context.Context, q places.Query, families, stops, roads []string) ([]places.Place, bool, error)
	// Postcode returns the one postcode of the given families that q names,
	// nil when no address of theirs carries it.
	Postcode(ctx context.Context, q places.PostcodeQuery, families []string) (*places.Postcode, error)
	// GemeindeByAGS returns the Gemeinde of the given families whose
	// official key is ags, or places.ErrNotFound.
	GemeindeByAGS(ctx context.Context, ags string, families []string) (places.AgsGemeinde, error)
}

// Repositories are the ports a Service reads through.
type Repositories struct {
	Register Register
	// Translations reads the translation cache; nil: no message is
	// translated.
	Translations TranslationCache
	// TranslationFill is the background fill; nil: none runs here, a
	// message not cached is answered German-only (state none).
	TranslationFill TranslationFill
	// TranslationService is the translation service; nil: the messages are
	// translated here, by the cache and the fill.
	TranslationService TranslationService
	Charging           Charging
	// ChargingPlaces is the place-grouped charging read.
	ChargingPlaces ChargingPlaces
	Parking        Parking
	Places         Places
	// Resolver is the place resolver's reads.
	Resolver Resolver
	Roads    Roads
	Weather  Weather
	Rules    Rules
	Transit  Transit
	Fuel     Fuel
	// EnergyIndex is the index of the charging places and filling stations.
	EnergyIndex EnergyIndex
	// FuelBoards is the national fuel board's read.
	FuelBoards  FuelBoards
	Hydrogen    Hydrogen
	Speed       Speed
	Sharing     Sharing
	Addresses   Addresses
	Pois        Pois
	Locations   Locations
	Disruptions Disruptions
	Nearby      Nearby
	Lorry       Lorry
	Catalogue   Catalogue
	National    National
	Affected    Affected
	Coverage    Coverage
	States      States
	TrainBoards TrainBoards
	Bays        Bays
	// CityTraffic, RoadContext and Coaches are the place page's reads beside
	// its road status and its stop boards.
	CityTraffic CityTraffic
	RoadContext RoadContext
	Coaches     Coaches
	Pages       Pages
	Now         Now
	// Motorways are the motorway page's own reads beside its conditions.
	Motorways Motorways
	// MapLayers are the live map's reads.
	MapLayers MapLayers
	// Spots is "use my location" at an object.
	Spots Spots
}

// MotorwayPlanning are the motorway planning families (planned_for motorway),
// as set states them: a row of theirs counts as a works in a list of what is
// planned, whatever its record type (roads.Families.MotorwayPlans).
func MotorwayPlanning(set *answers.Set) []string {
	return set.Which(func(f answers.Facts) bool { return slices.Contains(f.PlannedFor, answers.PlannedMotorway) })
}

// Settings are the tunables of the use cases.
type Settings struct {
	// Language is the language of the texts of every answer.
	Language string
	// ContextOthers are the radii and counts of the kinds of places the
	// sources state themselves (roads.context_other_*).
	ContextOthers roads.ContextOthers
	// PlacesLargest caps the place catalogue above a population floor
	// (pagination.places_largest).
	PlacesLargest int
	// MunicipalityNearM is how far the centre of a municipality may lie from a
	// road situation's point and still name it (roads.municipality_near_m).
	// MunicipalityReads is how many points of one answer are asked for it
	// (roads.municipality_reads).
	MunicipalityNearM float64
	MunicipalityReads int
	// StreetNearM is how far a street may lie from a message's point and
	// still name it (translation.street_near_m); StreetReads how many
	// messages of one answer get a street read (translation.street_reads).
	StreetNearM float64
	// StreetLookups is how many streets one list of car parks looks up
	// (parking.street_lookups).
	StreetLookups int
	StreetReads   int
	// FurtherTextsOff leaves the further texts of an answer in German
	// (translation.further_texts).
	FurtherTextsOff bool
	// Length is how long a translation may be (translation.length_factor,
	// translation.length_extra): a stored one that is longer is not shown.
	Length translation.Length
	// Early is the translation of new messages before an answer shows them
	// (translation.early_*).
	Early EarlySettings
	// PartDeadline bounds each part of a composed answer.
	PartDeadline time.Duration
	// AlongPartDeadline bounds each part of what lies along a motorway;
	// the parts run side by side.
	AlongPartDeadline time.Duration
	// EndedRetention is how long an ended road situation still answers.
	EndedRetention time.Duration
	// MotorwaySummaryFresh is how old the motorway summary may be and still
	// count the motorways' situations now (roads.motorway_summary_fresh).
	MotorwaySummaryFresh time.Duration
	// MotorwaySearch are the limits of the motorway index's search
	// (roads.motorway_search_*).
	MotorwaySearch roads.SearchLimits
	// MapDelayChunk is how many stations one read of the rail delay layer
	// counts (transit.map_delay_chunk).
	MapDelayChunk int
	// AlertsRead is how many alert rows a station page or the stops around
	// a position read, those naming a stop first (transit.alerts_read).
	AlertsRead int
	// PageLiftLimit and PageBoardLimit bound a station page's reads of its
	// lift units and of its hour's departures (transit.page_lift_limit,
	// transit.page_board_limit).
	PageLiftLimit, PageBoardLimit int
	// GoneAfter is how long what a page slug names must have been closed
	// for the slug to be gone, not only not found (pages.gone_after).
	GoneAfter time.Duration
	// PriceBlock is in how many sites of an order by price, block by block,
	// those with no free point yield (charging.price_block).
	PriceBlock int
	// FuelTownMax is the most filling stations a question about a town reads
	// (fuel.town_max).
	FuelTownMax int
	// CoverageScan is how many sites a parking coverage read takes
	// (parking.coverage_scan).
	CoverageScan int
	// Around are the bounds of what lies around a position on a motorway
	// (roads.around_*).
	Around roads.AroundSettings
	// Spot is the reach of each kind of object locateSpot finds (spot.*).
	Spot spot.Rules
	// MotorwayFuelMax is the most filling stations the motorway fuel card
	// lists (fuel.motorway_max).
	MotorwayFuelMax int
	// MaxWarnings is the most warnings a weather answer lists.
	MaxWarnings int
	// LookAhead is how far ahead a weather answer lists the warnings
	// starting later (weather.lookahead).
	LookAhead time.Duration
	// MotorwayLookAhead is how far ahead a motorway's weather card lists
	// the warnings starting later (weather.motorway_lookahead).
	MotorwayLookAhead time.Duration
	// MotorwayRuns are the run ages a motorway's road weather judges.
	MotorwayRuns roads.RoadWeatherRuns
	// Road is the reach of the road-surface forecast of a weather answer
	// (weather.road_*).
	Road RoadReach
	// Disabled are the families the licence gate always denies.
	Disabled []string
	// TermsGatedOff also denies every family whose terms a person must
	// accept (sources.terms_gated_off).
	TermsGatedOff bool
	// IsTimeout reports whether a repository error means the time ran out.
	IsTimeout func(error) bool
	// RequestID is the id of the request ctx answers, for a log line the
	// use cases write themselves; nil logs none.
	RequestID func(context.Context) string
	// NowCadence is how often a tile of Germany now can change, and
	// NowStale the age past which its transit figures are stale.
	NowCadence, NowStale time.Duration
	// ReadsAtOnce is the most reads one answer runs at the same time: no
	// more than the admission permits one key may hold (RATE-016). 0 runs
	// them all at once.
	ReadsAtOnce int
}

// Service answers the feature questions.
type Service struct {
	repos     Repositories
	set       Settings
	now       func() time.Time
	refreshes *Refreshes
	// gates keeps the licence gate of each key profile for the register
	// it was decided on.
	gates *access.Gates
	// log takes the panics of the reads an answer runs on goroutines of
	// their own (partPanics); slog's default until WithLogger.
	log *slog.Logger
	// readers are the languages the answers were asked in, and settled the
	// new messages known to be translated (EarlyPass).
	readers *readers
	settled map[string]bool
}

// New returns the service.
func New(repos Repositories, set Settings, now func() time.Time) *Service {
	return &Service{repos: repos, set: set, now: now, gates: access.NewGates(set.Disabled).TermsGatedOff(set.TermsGatedOff), log: slog.Default(),
		readers: newReaders(set.Early, now)}
}

// WithLogger has the service log to log.
func (s *Service) WithLogger(log *slog.Logger) *Service {
	s.log = log
	return s
}

// Answer is a gated list answer.
type Answer[T any] struct {
	Items   []T
	HasMore bool
	// Families are the families that contributed, or the families that were
	// consulted when nothing was found (ENV-003).
	Families []provenance.Family
	// Partial is set when a family that could answer was withheld from the
	// key.
	Partial bool
	// Unanswered is set when a source the key may read did not answer, or
	// its data is unavailable on this instance: the answer may lack its rows,
	// for a cause that is not the key's.
	Unanswered bool
	// Withheld are the families listed with their gated data withheld (a
	// parking family whose terms are not accepted). Their conditions are
	// withheld with that data: Families carries none of them, and a composed
	// answer that reads the families again must drop them too.
	Withheld []string
	// Terms are the texts of the terms the withheld families need accepted,
	// verbatim, for the caller to show its user before it accepts them.
	Terms []access.TermsText
	// Unavailable are the families that could answer and are switched off
	// on this instance (sources.disabled, sources.terms_gated_off): the answer says that their data
	// is unavailable, never that there is none (a parking answer).
	Unavailable []string
	// Unnoted are the families whose figures the answer does not give
	// because the register lacks a note they may only be given beside (a
	// parking answer, api#111 K5 B5): their data is unavailable too, for
	// that reason and not for a switch.
	Unnoted []string
	// At is the instant the answer is computed at.
	At time.Time
	// NextReport is the earliest report the read considered that is dated
	// after At, if any: the answer may change when it takes effect.
	NextReport *time.Time
	// ChangesAt is the earliest instant after At at which the answer changes
	// with the clock alone besides its families turning stale: a situation
	// starting or ending, a confirmation lapsing, an ended situation leaving
	// the retention. Nil when nothing else does.
	ChangesAt *time.Time
	// Dropped counts the sites an only-available charging answer left out.
	Dropped *energy.Dropped
	// Around is, for a parking answer, what it carries beside its list; nil
	// when nothing beside it was asked.
	Around *parking.Around
	// Scope is, for a parking answer along a road, what its list keeps over
	// every page; nil for a parking answer around a position.
	Scope *parking.Scope
	// InRadius is, for a charging answer that lists no site, how many sites
	// the key may read within the radius, every filter dropped; nil otherwise.
	InRadius *int
	// InRadiusAll is, for a charging answer, how many sites the key may read
	// within the radius, every filter dropped, whether or not it lists any.
	InRadiusAll int
	// Area is, for a charging answer from the index, the whole town or circle.
	Area *ChargingArea
}

// ErrGateViolation wraps access.ErrForbiddenItem: storage returned an item
// of a family outside the allowed set and the answer must be aborted.
var ErrGateViolation = access.ErrForbiddenItem

func (s *Service) gate(ctx context.Context, key access.Record) ([]access.Terms, access.Gate, error) {
	reg, err := s.repos.Register.Register(ctx)
	if err != nil {
		return nil, access.Gate{}, err
	}
	return reg, s.gates.For(reg, key.Plan, key.Audience, access.AcceptedFrom(ctx)), nil
}

// checkAll is the post-check over a set: every family must be in allowed.
func checkAll(families, allowed []string) error {
	for _, f := range families {
		if !slices.Contains(allowed, f) {
			return ErrGateViolation
		}
	}
	return nil
}

// provenanceOf reads the families that contributed, or the consulted ones
// when none did.
func (s *Service) provenanceOf(ctx context.Context, contributed, consulted []string) ([]provenance.Family, error) {
	fams := contributed
	if len(fams) == 0 {
		fams = consulted
	}
	fams = slices.Clone(fams)
	slices.Sort(fams)
	return s.attributedUsing(ctx, slices.Compact(fams), contributed)
}

// consultedIn narrows the families an answer was permitted to those that
// hold rows of dataset, which an empty answer credits.
func (s *Service) consultedIn(ctx context.Context, dataset provenance.Dataset, permitted []string) ([]string, error) {
	return s.repos.Register.Feeding(ctx, dataset, permitted)
}

// creditsOf reads the provenance of the families that contributed, and of
// none when none did: the platform's searches credit the registers whose
// rows they state, so an empty answer credits nothing.
func (s *Service) creditsOf(ctx context.Context, contributed []string) ([]provenance.Family, error) {
	if len(contributed) == 0 {
		return nil, nil
	}
	return s.provenanceOf(ctx, contributed, nil)
}

// sight reads every permitted family's provenance once: for a lamp, whether
// one is missing (no provenance row) or stale, which limits the sight, and
// the earliest instant after now at which one that is fresh turns stale (nil
// when none is fresh); for the attribution, those that contributed, or all of
// them when none did. The gate's post-check keeps contributed inside
// permitted.
func (s *Service) sight(ctx context.Context, permitted, contributed []string, now time.Time) ([]provenance.Family, bool, *time.Time, error) {
	consulted := slices.Clone(permitted)
	slices.Sort(consulted)
	consulted = slices.Compact(consulted)
	all, err := s.attributedUsing(ctx, consulted, contributed)
	if err != nil {
		return nil, false, nil, err
	}
	stale, fams := len(all) < len(consulted), []provenance.Family{}
	var turns *time.Time
	for _, f := range all {
		if f.Assess(now).Stale {
			stale = true
		} else if t, ok := f.TurnsStale(); ok && (turns == nil || t.Before(*turns)) {
			turns = &t
		}
		if len(contributed) == 0 || slices.Contains(contributed, f.Source.Family) {
			fams = append(fams, f)
		}
	}
	return fams, stale, turns, nil
}

// withholdConditions drops the condition notes of the withheld families. A
// condition note is stated only for a family whose data the answer shows
// under it: a pending family's occupancy is withheld, so its conditions are
// too, as the MCP capability does (docs/parity.md).
func withholdConditions(fams []provenance.Family, withheld []string) []provenance.Family {
	for i, f := range fams {
		if slices.Contains(withheld, f.Source.Family) {
			fams[i] = f.Without(provenance.Condition)
		}
	}
	return fams
}

// Charging answers "where can I charge near here" for key (FR-ENERGY).
func (s *Service) Charging(ctx context.Context, key access.Record, q energy.Query) (Answer[energy.Site], error) {
	reg, gate, err := s.gate(ctx, key)
	if err != nil {
		return Answer[energy.Site]{}, err
	}
	permitted, partial, err := gate.Answer(access.Answering(reg, "energy"))
	if err != nil {
		return Answer[energy.Site]{}, err
	}
	if q.Indexed() {
		return s.chargingIndexed(ctx, key, reg, gate, permitted, partial, q)
	}
	a, counted, err := s.chargingCounted(ctx, reg, gate, permitted, partial, q)
	if err != nil {
		return a, err
	}
	// Every answer states the sites of the circle without its filters
	// (mcp #292: "5 of 37"); an empty one also as inRadius, as the
	// platform's charging search says how many it knows there. The list's
	// own statement carries the count; only a read that listed no site
	// counts apart.
	n := 0
	if counted != nil {
		n = *counted
	} else if n, err = s.repos.Charging.ChargingInRadius(ctx, q, permitted); err != nil {
		return Answer[energy.Site]{}, err
	}
	a.InRadiusAll = n
	if len(a.Items) == 0 {
		a.InRadius = &n
	}
	return a, nil
}

// charging answers Charging under a register and gate already read.
func (s *Service) charging(ctx context.Context, reg []access.Terms, gate access.Gate, q energy.Query) (Answer[energy.Site], error) {
	permitted, partial, err := gate.Answer(access.Answering(reg, "energy"))
	if err != nil {
		return Answer[energy.Site]{}, err
	}
	a, _, err := s.chargingCounted(ctx, reg, gate, permitted, partial, q)
	return a, err
}

// chargingCounted is chargingOf with the read's count of the circle
// (ChargingNear's inRadius).
func (s *Service) chargingCounted(ctx context.Context, reg []access.Terms, gate access.Gate, permitted []string, partial bool, q energy.Query) (Answer[energy.Site], *int, error) {
	now := s.now()
	read := q
	if q.Filter.OnlyAvailable {
		// The platform examines its nearest sites and keeps the free ones.
		read.Limit = energy.OnlyAvailableScan
	}
	sites, more, next, counted, err := s.repos.Charging.ChargingNear(ctx, read, permitted, now)
	if err != nil {
		return Answer[energy.Site]{}, nil, err
	}
	if err := s.endedSources(ctx, sites, now, energy.EndSources); err != nil {
		return Answer[energy.Site]{}, nil, err
	}
	contributed := siteFamilies(sites)
	if err := gate.Check(contributed); err != nil {
		return Answer[energy.Site]{}, nil, err
	}
	fams, err := s.creditsOf(ctx, contributed)
	if err != nil {
		return Answer[energy.Site]{}, nil, err
	}
	out := Answer[energy.Site]{Items: sites, HasMore: more, Families: fams, Partial: partial, At: now, NextReport: next}
	if q.Filter.OnlyAvailable {
		onlyAvailable(&out, q)
	}
	if err := s.chargingBeside(ctx, reg, gate, &out, q); err != nil {
		return Answer[energy.Site]{}, nil, err
	}
	return out, counted, nil
}

// chargingBeside completes the sites out answers: their fees' sentences
// translated, the EV bays beside them, and which of the sources answered live.
func (s *Service) chargingBeside(ctx context.Context, reg []access.Terms, gate access.Gate, out *Answer[energy.Site], q energy.Query) error {
	var fees []freeText
	for _, site := range out.Items {
		for _, p := range site.Points {
			fees = feeTexts(ctx, fees, site.Family, p.Prices)
		}
	}
	s.translateTexts(ctx, out.Families, fees)
	// The EV bays beside the sites answered, credited when one is tallied.
	bays, err := s.chargingBays(ctx, reg, gate, out.Items, out.At)
	if err != nil {
		return err
	}
	if len(bays) > 0 {
		if err := gate.Check(bays); err != nil {
			return err
		}
		credits, err := s.creditsOf(ctx, bays)
		if err != nil {
			return err
		}
		out.Families = append(out.Families, credits...)
	}
	// Live are the families of the reports the answer states, not of the
	// sites only examined (#305).
	out.Families = provenance.MarkLive(out.Families, liveStatusFamilies(out.Items, out.At, StatusLimits(q.Filter.StatusMaxAge, out.Families)))
	return nil
}

// liveStatusFamilies are the families of the point reports the sites state
// live at now (a report that says something, within its limit): meta.asOf
// is taken over them, as a board's over its realtime source (#305).
func liveStatusFamilies(sites []energy.Site, now time.Time, limit func(family string) time.Duration) []string {
	var out []string
	for _, site := range sites {
		for _, p := range site.Points {
			if a := p.Availability; a != nil && a.Says() && a.Live(now, limit(a.Family)) {
				out = append(out, a.Family)
			}
		}
	}
	return out
}

func siteFamilies(sites []energy.Site) []string {
	var out []string
	for _, site := range sites {
		out = append(out, site.Families()...)
	}
	return out
}

// StatusLimits is how old each family's charge point report may be and still
// count: the status age limit, or the family's own threshold when shorter
// (energy.StatusLimit); a family with no fixed interval has the limit alone.
func StatusLimits(maxAge time.Duration, fams []provenance.Family) func(family string) time.Duration {
	thresholds := map[string]time.Duration{}
	for _, f := range fams {
		thresholds[f.Source.Family] = f.StaleAfter
		if f.NeverStale {
			thresholds[f.Source.Family] = maxAge
		}
	}
	return func(family string) time.Duration { return energy.StatusLimit(maxAge, thresholds[family]) }
}

// onlyAvailable keeps the examined sites with a point reported free now,
// at most q.Limit, counts the others by reason, and credits the families of
// the kept sites only.
func onlyAvailable(a *Answer[energy.Site], q energy.Query) {
	limit := StatusLimits(q.Filter.StatusMaxAge, a.Families)
	kept := []energy.Site{}
	d := energy.Dropped{}
	for _, site := range a.Items {
		switch site.FreeNow(a.At, limit) {
		case energy.Free:
			kept = append(kept, site)
		case energy.NotFree:
			d.NotFree++
		case energy.Stale:
			d.Stale++
		default:
			d.NoStatus++
		}
	}
	a.HasMore = len(kept) > q.Limit
	a.Items = kept[:min(len(kept), q.Limit)]
	a.Dropped = &d
	if len(a.Items) > 0 {
		credited := siteFamilies(a.Items)
		a.Families = slices.DeleteFunc(a.Families, func(f provenance.Family) bool { return !slices.Contains(credited, f.Source.Family) })
	}
}

// Parking answers "where can I park near here" for key (FR-PARK). A family
// refused only because its terms are not accepted is listed without its
// occupancy and marked; the answer is then partial (SEC-030), also when every
// family that could answer is such a family.
func (s *Service) Parking(ctx context.Context, key access.Record, q parking.Query) (Answer[parking.Site], error) {
	reg, gate, err := s.gate(ctx, key)
	if err == nil {
		err = s.acceptance(ctx, reg)
	}
	if err != nil {
		return Answer[parking.Site]{}, err
	}
	return s.parking(ctx, reg, gate, q)
}

// TermsRefusal refuses a request that accepted terms which are not the
// current terms of a family that needs accepting; it carries the current
// texts (access.ErrTermsVersion).
type TermsRefusal struct {
	Texts []access.TermsText
}

func (e *TermsRefusal) Error() string { return access.ErrTermsVersion.Error() }

// Unwrap makes errors.Is(err, access.ErrTermsVersion) hold.
func (e *TermsRefusal) Unwrap() error { return access.ErrTermsVersion }

// acceptance checks the terms the request accepted (accept_terms) against
// the current terms of the register, in an operation whose data they gate:
// a wrong or old version is refused with the current texts.
func (s *Service) acceptance(ctx context.Context, reg []access.Terms) error {
	err := access.CheckAcceptance(reg, access.AcceptedFrom(ctx))
	var tv *access.TermsVersionError
	if !errors.As(err, &tv) {
		return nil
	}
	texts, terr := s.repos.Register.TermsTexts(ctx, tv.Current)
	if terr != nil {
		return terr
	}
	return &TermsRefusal{Texts: texts}
}

// termsOf returns the texts of the terms the pending families need.
func (s *Service) termsOf(ctx context.Context, reg []access.Terms, pending []string) ([]access.TermsText, error) {
	var gates []string
	for _, t := range reg {
		if slices.Contains(pending, t.Family) && !slices.Contains(gates, t.Version) {
			gates = append(gates, t.Version)
		}
	}
	if len(gates) == 0 {
		return nil, nil
	}
	slices.Sort(gates)
	return s.repos.Register.TermsTexts(ctx, gates)
}

// CorridorFamily is the family of the location-code points (the read
// contract's junctions) a motorway's parking corridor is drawn from.
const CorridorFamily = "bast_lcl"

// parkingCoverage are the families of the sites in q's scope of its kind,
// else of any kind, before the free-space and amenity filters, gated
// families left out; empty when the scope holds none. whole, when not nil,
// are the families of every site of q's kind in the scope, which the list's
// own read already named: they are not read again.
func (s *Service) parkingCoverage(ctx context.Context, q parking.Query, whole, permitted []string, gated map[string]bool, now time.Time) ([]string, error) {
	q.FreeMin, q.Amenities, q.Limit = 0, nil, s.set.CoverageScan
	var out []string
	var err error
	if whole != nil {
		out = ungated(whole[:min(len(whole), q.Limit)], gated)
	} else {
		out, err = s.coverageOfKind(ctx, q, permitted, gated, now)
	}
	// A kind no source stores (parking.FilterKind) was read as every kind.
	if err != nil || len(out) > 0 || parking.FilterKind(q.Kind) == "" {
		return out, err
	}
	q.Kind = ""
	return s.coverageOfKind(ctx, q, permitted, gated, now)
}

// ungated are the families of fams that need no terms accepted.
func ungated(fams []string, gated map[string]bool) []string {
	var out []string
	for _, f := range fams {
		if !gated[f] {
			out = append(out, f)
		}
	}
	return out
}

// coverageOfKind are the families of the sites of q, gated families left out.
func (s *Service) coverageOfKind(ctx context.Context, q parking.Query, permitted []string, gated map[string]bool, now time.Time) ([]string, error) {
	if q.Road == "" {
		fams, err := s.repos.Parking.ParkingFamilies(ctx, q, permitted)
		return ungated(fams, gated), err
	}
	sites, _, _, err := s.repos.Parking.ParkingNear(ctx, q, permitted, permitted, now)
	return ungated(parkingFamiliesOf(sites), gated), err
}

// parkingLots are the sites of a read that may be listed, and each lot of them
// once, as the list answers it (parking.FoldSites); with the families whose terms
// have no note (withholdUnnoted).
func (s *Service) parkingLots(ctx context.Context, read []parking.Site, gated map[string]bool, pending []string, now time.Time) (sites, lots []parking.Site, unnoted []string, err error) {
	if sites, err = s.insideRegisterLand(ctx, read); err != nil {
		return nil, nil, nil, err
	}
	if sites, unnoted, err = s.withholdUnnoted(ctx, sites, gated, pending); err != nil {
		return nil, nil, nil, err
	}
	return sites, parking.FoldSites(withholdPending(slices.Clone(sites), pending), now), unnoted, nil
}

// insideRegisterLand keeps a regional register's sites where they belong,
// inside its own Land, as the platform's parking search does
// (parking.OutsideRegisterLand): only the sites of a register that has a
// Land are placed, in one read.
func (s *Service) insideRegisterLand(ctx context.Context, sites []parking.Site) ([]parking.Site, error) {
	var at []geo.Point
	var which []int
	for i, site := range sites {
		if _, regional := parking.RegisterLandOf(site.Family); regional {
			at, which = append(at, site.Location), append(which, i)
		}
	}
	if len(at) == 0 {
		return sites, nil
	}
	lands, err := s.repos.Parking.LandsAt(ctx, at)
	if err != nil {
		return nil, err
	}
	outside := map[int]bool{}
	for j, i := range which {
		outside[i] = parking.OutsideRegisterLand(sites[i].Family, lands[j])
	}
	kept := sites[:0:0]
	for i, site := range sites {
		if !outside[i] {
			kept = append(kept, site)
		}
	}
	return kept, nil
}

// parking answers Parking under a register and gate already read.
func (s *Service) parking(ctx context.Context, reg []access.Terms, gate access.Gate, q parking.Query) (Answer[parking.Site], error) {
	answering := access.Answering(reg, "parking")
	pending := gate.Pending(answering)
	permitted, partial, err := gate.Answer(answering)
	if err != nil {
		if len(pending) == 0 {
			return Answer[parking.Site]{}, err
		}
		// Nothing is permitted, but the pending families' terms may be
		// offered.
		permitted, partial = []string{}, true
	}
	// A family switched off on the instance is not withheld from the key.
	off := gate.SwitchedOff(answering)
	partial = partial && len(permitted)+len(off) < len(answering)
	listed := slices.Sorted(slices.Values(append(slices.Clone(permitted), pending...)))
	now := s.now()
	// Twins are folded within the rows read, so twice the limit is read and
	// the folded list cut to it (parking.FoldSites).
	fq := q
	fq.Limit, fq.From = (q.From+q.Limit)*parking.TwinFetch, 0
	fq.Withheld = pending
	apart := q.ShareAlikeApart && q.Road == ""
	if apart {
		fq.Tables = parking.TablesOwn
	}
	// A site whose terms are not accepted is not listed, as the platform's
	// parking search lists no Toll Collect site before its terms are
	// accepted: the answer offers the terms (Terms) instead. Such a site is
	// not read with the list, so it takes no row of its limit and the page
	// and its cut are the same whether there is one or not.
	//
	// A site's report is read from every listed family, the pending ones
	// too, so the site's newest report is the one it is listed with: one
	// of a family whose terms are not accepted is then withheld (below),
	// never replaced by an older report of another family. The store
	// discloses nothing of such a report beyond its family: a free-space
	// filter keeps no such site and the next report reads none of them
	// (parking.Query.Withheld), so the page, its cut and its clock are the
	// same whatever the withheld report says.
	gated := map[string]bool{}
	for _, t := range reg {
		gated[t.Family] = t.AcceptanceRequired
	}
	read, err := s.parkingList(ctx, q, fq, permitted, listed, now)
	if err != nil {
		return Answer[parking.Site]{}, err
	}
	sites, folded, unnoted, err := s.parkingLots(ctx, read.Sites, gated, pending, now)
	// Rows that are twins, or lie outside their register's Land, may leave the
	// page short though the store has more: a page is short only where the list
	// ends, for the next one begins where this one was to end.
	for ask := fq; err == nil && q.Limit > 0 && read.More && len(folded) < q.From+q.Limit && len(read.Sites) >= ask.Limit; {
		ask.Limit *= 2
		if read.Sites, read.More, read.Next, err = s.repos.Parking.ParkingNear(ctx, ask, permitted, listed, now); err == nil {
			sites, folded, unnoted, err = s.parkingLots(ctx, read.Sites, gated, pending, now)
		}
	}
	if err != nil {
		return Answer[parking.Site]{}, err
	}
	more, next := read.More, read.Next
	// whole are the families of every site of the kind asked in the circle,
	// when the list read them all.
	var whole []string
	if fq.Circle() && fq.Limit > 0 && !more {
		whole = parkingFamiliesOf(read.Sites)
	}
	offered, err := s.parkingOffered(ctx, q, fq, sites, listed, pending, now)
	if err != nil {
		return Answer[parking.Site]{}, err
	}
	var contributed, occupancy []string
	// A query without a limit (0) is cut by its store alone.
	sites = folded
	if to := q.From + q.Limit; q.Limit > 0 && len(sites) > to {
		sites, more = sites[:to], true
	}
	before := sites[:min(q.From, len(sites))]
	sites = sites[len(before):]
	for i, site := range sites {
		contributed = append(append(contributed, site.Family), site.Also...)
		sites[i].Unranged = q.Road != "" || gated[site.Family]
		if site.Occupancy != nil {
			// The report may come from another family than the site's: it is
			// checked and attributed as its own family.
			occupancy = append(occupancy, site.Occupancy.Family)
			contributed = append(contributed, site.Occupancy.Family)
		}
	}
	var shared []parking.Site
	if apart {
		// The share-alike databases' sites, read apart with their own
		// limit: never folded, compared or counted with the list.
		sq := q
		sq.Tables = parking.TablesShareAlike
		if shared, _, _, err = s.repos.Parking.ParkingNear(ctx, sq, permitted, permitted, now); err == nil {
			shared, err = s.insideRegisterLand(ctx, shared)
		}
		if err != nil {
			return Answer[parking.Site]{}, err
		}
		for _, site := range shared {
			contributed = append(contributed, site.Family)
			if site.Occupancy != nil {
				occupancy = append(occupancy, site.Occupancy.Family)
				contributed = append(contributed, site.Occupancy.Family)
			}
		}
	}
	if err := errors.Join(checkAll(contributed, permitted), gate.Check(occupancy)); err != nil {
		return Answer[parking.Site]{}, ErrGateViolation
	}
	credited := contributed
	if len(sites)+len(shared) == 0 {
		// An empty answer credits the families of the sites the circle
		// holds of the kind asked, else of any kind, before the other
		// filters, as the platform's parking search counts its coverage;
		// a gated family is never counted.
		if credited, err = s.parkingCoverage(ctx, q, whole, permitted, gated, now); err != nil {
			return Answer[parking.Site]{}, err
		}
	}
	// The nearest charging site of each listed site is read under the
	// energy families the gate permits; a key permitted none is answered
	// without it, as the list is.
	var charging []string
	if q.NearestCharging {
		if fams, chargingPartial, err := gate.Answer(access.Answering(reg, "energy")); err == nil {
			charging, partial = fams, partial || chargingPartial
		}
	}
	around, aroundFams, err := s.parkingAround(ctx, reg, gate, permitted, charging, q, sites, append(slices.Clone(before), shared...), now)
	if err != nil {
		return Answer[parking.Site]{}, err
	}
	if apart {
		if around == nil {
			around = &parking.Around{}
		}
		around.ShareAlike = parking.ShareAlikeBlocks(shared, q.Limit)
	}
	credited = append(slices.Clone(credited), aroundFams...)
	if q.Forecast && len(sites) > 0 {
		if around == nil {
			around = &parking.Around{}
		}
		forecasts, fams, err := s.parkingForecasts(ctx, gate, permitted, sites, now)
		switch {
		case errors.Is(err, ErrGateViolation):
			return Answer[parking.Site]{}, err
		case err != nil:
			// The list stands without what its sites are expected to hold.
			s.log.WarnContext(ctx, "features: the forecast beside a parking list was not read; the list is answered without it", "error", err)
			around.ForecastUnread = true
		default:
			around.Forecasts, credited = forecasts, append(credited, fams...)
		}
	}
	if q.Road != "" && gate.Permits(CorridorFamily) {
		// The corridor is a use of the location-code points, whatever it
		// found: the platform credits their register on every road search.
		credited = append(slices.Clone(credited), CorridorFamily)
	}
	fams, err := s.attributed(ctx, slices.Compact(slices.Sorted(slices.Values(credited))))
	if err != nil {
		return Answer[parking.Site]{}, err
	}
	if around != nil {
		texts := make([]freeText, len(around.Context))
		for i := range around.Context {
			e := &around.Context[i]
			texts[i] = contextText(e.Kind, []string{e.Family}, e.Detail, &e.At, &e.DetailTranslation)
		}
		s.translateTexts(ctx, fams, texts)
	}
	terms, err := s.termsOf(ctx, reg, offered)
	if err != nil {
		return Answer[parking.Site]{}, err
	}
	scope, err := s.parkingScope(ctx, q, permitted, listed, pending, now)
	if err != nil {
		return Answer[parking.Site]{}, err
	}
	// A publisher's warning about its live figures goes with a figure of
	// its: without one, its condition is not shown.
	unshown := slices.DeleteFunc(slices.Clone(permitted), func(f string) bool { return !parking.HasOccupancyCaveat(f) || slices.Contains(occupancy, f) })
	fams = withholdConditions(withholdConditions(fams, pending), unshown)
	return Answer[parking.Site]{Items: sites, HasMore: more, Families: fams, Partial: partial, Withheld: pending, Terms: terms, Unavailable: off, Unnoted: unnoted, Unanswered: len(off)+len(unnoted) > 0, At: now, NextReport: next, Around: around, Scope: scope}, nil
}

// termsNotes are the kinds of register note a figure of a family whose
// terms a person must accept is given beside (api#111 K5, B5): the
// condition under which it is given and the purpose it may be used for.
var termsNotes = []provenance.NoteKind{provenance.Condition, provenance.Purpose}

// withholdUnnoted takes the report off every site whose newest report is of
// a family whose terms a person must accept (gated) and has accepted (not
// pending), when its source states no condition in the answer's language or
// no German purpose note (api#111 K5, B5; the steward's ruling of
// 2026-12-22: the purpose is the provider's own German clause). The text of
// another language, which the answer to an open family tells in its place,
// does not stand in here: a figure never goes out without both notes beside
// it, so a missing note refuses the figure rather than leaving the answer
// without the note. The families refused are returned, for the answer to
// say that their data is unavailable for want of a register note, which is
// not "no data"; a refused report is neither shown nor credited. The register is read only when such a
// report was read, and it runs before the twins are folded, as
// withholdPending does.
func (s *Service) withholdUnnoted(ctx context.Context, sites []parking.Site, gated map[string]bool, pending []string) ([]parking.Site, []string, error) {
	var fams []string
	for _, site := range sites {
		if o := site.Occupancy; o != nil && gated[o.Family] && !slices.Contains(pending, o.Family) && !slices.Contains(fams, o.Family) {
			fams = append(fams, o.Family)
		}
	}
	if len(fams) == 0 {
		return sites, nil, nil
	}
	slices.Sort(fams)
	read, err := s.repos.Register.Provenance(ctx, fams, s.lang(ctx))
	if err != nil {
		return nil, nil, err
	}
	in := map[provenance.NoteKind]string{provenance.Condition: s.lang(ctx), provenance.Purpose: "de"}
	unnoted := slices.DeleteFunc(fams, func(fam string) bool {
		i := slices.IndexFunc(read, func(f provenance.Family) bool { return f.Source.Family == fam })
		return i >= 0 && !slices.ContainsFunc(termsNotes, func(kind provenance.NoteKind) bool {
			return !slices.ContainsFunc(read[i].Notes, func(n provenance.Note) bool {
				return n.Kind == kind && n.Lang == in[kind]
			})
		})
	})
	for i, site := range sites {
		if site.Occupancy != nil && slices.Contains(unnoted, site.Occupancy.Family) {
			sites[i].Occupancy = nil
		}
	}
	return sites, unnoted, nil
}

// parkingOffered are the families of pending whose terms the answer offers:
// those a yes brings something of, q as asked and fq as the list was read.
// They are the families whose report was withheld from a site just read, and
// those of the sites in q's scope that the list leaves out, read apart from
// it. Neither the list's limit nor its free-space filter, which keeps no site
// whose report is withheld, decides it.
func (s *Service) parkingOffered(ctx context.Context, q, fq parking.Query, sites []parking.Site, listed, pending []string, now time.Time) ([]string, error) {
	scopes := [][]string{pending}
	if fq.FreeMin > 0 {
		// The filter may have left out a listed family's site for its
		// withheld report.
		scopes = append(scopes, listed)
	}
	fq.FreeMin, fq.Limit = 0, s.set.CoverageScan
	offered := pendingOf(sites, pending)
	// The sites whose terms wait for a yes are a few in the country: most
	// circles hold none, which their places alone tell.
	if len(offered) < len(pending) {
		if none, err := s.noSiteNear(ctx, fq, pending); err != nil {
			return nil, err
		} else if none {
			scopes = scopes[1:]
		}
	}
	for _, families := range scopes {
		if len(offered) == len(pending) {
			break
		}
		read, err := s.parkingWhole(ctx, q, fq, families, listed, now)
		held := read.Sites
		if err == nil {
			held, err = s.insideRegisterLand(ctx, held)
		}
		if err != nil {
			return nil, err
		}
		sites = append(slices.Clone(sites), held...)
		offered = pendingOf(sites, pending)
	}
	return offered, nil
}

// noSiteNear is whether no site of the families lies in q's circle, as far as
// the places of all of them tell it: false where they are not known, for a road's
// list, and for a site so near the circle's edge that only the read decides.
func (s *Service) noSiteNear(ctx context.Context, q parking.Query, families []string) (bool, error) {
	if len(families) == 0 || !q.Circle() {
		return false, nil
	}
	at, known, err := s.repos.Parking.ParkingSitePoints(ctx, families)
	// The sphere's distance and the ellipsoid's differ by less than a hundredth.
	reach := 1.01*float64(q.RadiusM) + 100
	return known && !slices.ContainsFunc(at, func(p geo.Point) bool { return geo.MetresBetween(q.At, p) <= reach }), err
}

// pendingOf are the families of pending that a site of sites is of, or that
// its newest report is of.
func pendingOf(sites []parking.Site, pending []string) []string {
	var out []string
	for _, f := range pending {
		if slices.ContainsFunc(sites, func(v parking.Site) bool { return v.Family == f || v.Occupancy != nil && v.Occupancy.Family == f }) {
			out = append(out, f)
		}
	}
	return out
}

// withholdPending marks a site whose newest report is of a family whose
// terms are not accepted (a Toll Collect SID report of a site of the
// national lorry-parking table) as needing the terms, without that report
// (parking.Site.Withheld, SEC-030). It runs before the twins are folded,
// so the fold reads only what may be shown: whether a twin stands in, and
// whose report is lent, never turns on a withheld report.
func withholdPending(sites []parking.Site, pending []string) []parking.Site {
	for i, site := range sites {
		if site.Occupancy != nil && slices.Contains(pending, site.Occupancy.Family) {
			sites[i] = site.Withheld()
		}
	}
	return sites
}

// parkingScope counts what a road's list keeps over every page (#319), as
// the list keeps it: the sites of the permitted families only (a site whose
// terms are not accepted is not listed), each with its newest report read as
// the list reads it, from every listed family, and a newest report of a
// pending family counted as none, so a figure the terms hold back tells
// nothing. Nil for a read around a position.
func (s *Service) parkingScope(ctx context.Context, q parking.Query, permitted, listed, pending []string, now time.Time) (*parking.Scope, error) {
	if q.Road == "" {
		return nil, nil
	}
	// Each site's newest report is read as the list reads it, a withheld
	// one counted as none (parking.Query.Withheld).
	q.Withheld = pending
	v, err := s.repos.Parking.ParkingRoadScope(ctx, q, permitted, listed, now)
	if err != nil {
		return nil, err
	}
	return &v, nil
}

// parkingKinds are the kinds the sources state that a parking question names.
var parkingKinds = []string{roads.ContextMotorhome, roads.ContextBikeParking}

// osmCarParks is the page of limit from offset on of OpenStreetMap's car parks
// that are none of the known sites, of the rows read for aq. Many rows may be few
// entries (the spaces along one street), so where they leave the page short and
// the radius holds more, more are read until it is full or all are read.
func (s *Service) osmCarParks(ctx context.Context, aq parking.AroundQuery, read []parking.OSMCarPark, known []parking.Site, offset, limit int) ([]parking.OSMCarPark, parking.OSMPage, error) {
	aq = parking.AroundQuery{At: aq.At, Now: aq.Now, CarParks: true, CarParkRadiusM: aq.CarParkRadiusM, Pattern: aq.Pattern, OSMFamilies: aq.OSMFamilies}
	streets := map[geo.Point]*string{}
	look := func(at []geo.Point) ([]*string, error) {
		missing := slices.DeleteFunc(slices.Clone(at), func(p geo.Point) bool { _, held := streets[p]; return held })
		if len(missing) > 0 {
			near, err := s.repos.Parking.NearStreets(ctx, missing, aq.OSMFamilies)
			if err != nil {
				return nil, err
			}
			for i, p := range missing {
				streets[p] = near[i]
			}
		}
		out := make([]*string, len(at))
		for i, p := range at {
			out[i] = streets[p]
		}
		return out, nil
	}
	for {
		folded, err := parking.OfStreets(parking.FoldOSM(read, known), offset, limit, s.set.StreetLookups, look)
		if err != nil {
			return nil, parking.OSMPage{}, err
		}
		if aq.CarParkFetch = parking.ReadOn(folded, read, offset+limit); aq.CarParkFetch == 0 {
			page, of := parking.PageOSM(folded, read, offset, limit)
			return page, of, nil
		}
		more, err := s.repos.Parking.ParkingAround(ctx, aq)
		if err != nil {
			return nil, parking.OSMPage{}, err
		}
		if len(more.CarParks) <= len(read) {
			// Fewer than the count said: they changed since.
			page, of := parking.PageOSM(folded, read, offset, limit)
			return page, of, nil
		}
		read = more.CarParks
	}
}

// streetsOfAmenities sets the street nearest each amenity that has neither a
// name nor a street of its own, of at most as many as a list looks up.
func (s *Service) streetsOfAmenities(ctx context.Context, sites [][]parking.Nearby, families []string) error {
	var (
		at     []geo.Point
		wanted []*parking.Nearby
	)
	for _, site := range sites {
		for i := range site {
			if n := &site[i]; parking.Unnamed(n.Name) && parking.Unnamed(n.Street) && len(at) < s.set.StreetLookups {
				at, wanted = append(at, n.At), append(wanted, n)
			}
		}
	}
	if len(at) == 0 {
		return nil
	}
	near, err := s.repos.Parking.NearStreets(ctx, at, families)
	if err != nil {
		return err
	}
	for i, n := range wanted {
		n.NearStreet = near[i]
	}
	return nil
}

// parkingAround reads and composes what q asks beside the listed sites:
// the amenities near each (none its publisher states), OpenStreetMap's car
// parks that are no listed site, and the road context near the place; with
// the families of the rows it names, each checked against the gate.
func (s *Service) parkingAround(ctx context.Context, reg []access.Terms, gate access.Gate, permitted, charging []string, q parking.Query, sites, known []parking.Site, now time.Time) (*parking.Around, []string, error) {
	pattern, carParks := parking.OSMQuery(q)
	carParks = carParks && q.CarParks
	nearby := q.Around && len(sites) > 0
	roadContext := q.Around && parking.ContextAsked(q)
	nearestCharging := q.NearestCharging && len(sites) > 0
	if !carParks && !nearby && !roadContext && !nearestCharging {
		return nil, nil, nil
	}
	aq := parking.AroundQuery{At: q.At, Now: now, CarParks: carParks, CarParkRadiusM: float64(q.RadiusM), Pattern: pattern,
		CarParkFetch: (q.CarParksFrom + q.Limit) * parking.OSMOverfetch, Context: roadContext, ContextFamilies: permitted,
		ChargingFamilies: charging, ChargingRadiusM: float64(q.ChargingRadiusM)}
	set := answers.Current()
	var stated map[string][]answers.PlaceKind
	if roadContext {
		stated = kindsStated(reg, set)
		// A source of such a kind may be registered under another scope than
		// parking; one the key may not read is left out as in every list.
		if fams, _, err := gate.Answer(slices.Sorted(maps.Keys(stated))); err == nil {
			rules, _ := otherRules(s.set.ContextOthers, stated, fams, parkingKinds, set)
			for _, r := range rules {
				aq.ContextOthers = append(aq.ContextOthers, parking.ContextRule{Kind: r.Kind, RadiusM: r.RadiusM, Limit: parking.ContextOthersLimit})
			}
			aq.ContextFamilies = append(slices.Clone(permitted), fams...)
			slices.Sort(aq.ContextFamilies)
			aq.ContextFamilies = slices.Compact(aq.ContextFamilies)
		}
	}
	if nearestCharging {
		for _, site := range sites {
			aq.ChargingSites = append(aq.ChargingSites, site.Location)
		}
	}
	if gate.Permits(parking.OSMFamily) {
		aq.OSMFamilies = []string{parking.OSMFamily}
	}
	if nearby {
		for _, site := range sites {
			aq.Sites = append(aq.Sites, site.Location)
			aq.Radii = append(aq.Radii, float64(parking.NearbyRadiusM(site.Kind, q.Road != "")))
		}
	}
	read, err := s.repos.Parking.ParkingAround(ctx, aq)
	if err != nil {
		return nil, nil, err
	}
	out := &parking.Around{OSMAsked: carParks && len(aq.OSMFamilies) > 0, ContextRead: roadContext, Context: read.Context}
	var fams []string
	if nearby {
		out.Nearby = make([][]parking.Nearby, len(sites))
		for i, site := range sites {
			out.Nearby[i] = parking.NearbyOf(read.Nearby, i+1, site.Amenities)
			if len(out.Nearby[i]) > 0 {
				fams = append(fams, parking.OSMFamily)
			}
		}
		if err := s.streetsOfAmenities(ctx, out.Nearby, aq.OSMFamilies); err != nil {
			return nil, nil, err
		}
	}
	if out.OSMAsked {
		// A car park OpenStreetMap maps where a listed site lies, of the
		// list or of what else is known (the pages before it, a share-alike
		// block), is that site.
		known = append(slices.Clone(sites), known...)
		if out.OSMCarParks, out.OSMPage, err = s.osmCarParks(ctx, aq, read.CarParks, known, q.CarParksFrom, q.Limit); err != nil {
			return nil, nil, err
		}
		if len(out.OSMCarParks) > 0 {
			fams = append(fams, parking.OSMFamily)
		}
	}
	lang := s.kindLanguage(ctx)
	for i := range read.Context {
		r := &read.Context[i]
		r.KindName, r.KindLanguage = kindName(r.Kind, []string{r.Family}, stated, lang)
		fams = append(fams, r.Family)
	}
	if nearestCharging {
		out.Charging = parking.ChargingOf(read.Charging, len(sites))
		for _, c := range out.Charging {
			if c != nil {
				fams = append(fams, c.Family)
			}
		}
	}
	if err := gate.Check(fams); err != nil {
		return nil, nil, ErrGateViolation
	}
	return out, fams, nil
}

// parkingForecasts reads the publisher's forecast of each listed site for
// the hour of now, nil for a site it forecasts nothing of, with the families
// of those stated. The read has half of what is left of the request, so a
// slow one leaves the list its time.
func (s *Service) parkingForecasts(ctx context.Context, gate access.Gate, permitted []string, sites []parking.Site, now time.Time) ([]*parking.Forecast, []string, error) {
	if end, ok := ctx.Deadline(); ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Until(end)/2)
		defer cancel()
	}
	ids := make([]string, len(sites))
	for i, site := range sites {
		ids[i] = site.ID
	}
	dayType, hour := parking.ForecastDay(now)
	rows, err := s.repos.Parking.ParkingForecast(ctx, ids, dayType, permitted, now)
	if err != nil {
		return nil, nil, err
	}
	bySite := parking.ForecastsOf(rows, dayType, hour)
	out := make([]*parking.Forecast, len(sites))
	var fams []string
	for i, id := range ids {
		if out[i] = bySite[id]; out[i] != nil {
			fams = append(fams, out[i].Family)
		}
	}
	if err := gate.Check(fams); err != nil {
		return nil, nil, ErrGateViolation
	}
	return out, fams, nil
}

// RoadReach is the reach of the road-surface forecast of a weather answer:
// the nearest Stations within RadiusM, their hours from Current before the
// answer to LookAhead after it.
type RoadReach struct {
	Stations           int
	RadiusM            float64
	Current, LookAhead time.Duration
}
