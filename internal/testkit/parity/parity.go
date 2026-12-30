// Package parity compares the answers of this API with the facts the MCP
// capability gives for the same question on the same fixture rows (TEST-009,
// FR-GEN-002). A bundle holds the questions and the expected facts; it is
// pinned in a lock file under the platform version the MCP side answered it
// at, and verified by checksum before use. The projection rules turn a response body into facts both sides can
// state the same way. Nothing here touches the network.
package parity

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mavrovde/viafrei-api/internal/invariant"
)

// Format names the bundle layout this package reads.
const Format = "viafrei.parity/2"

// The producers a bundle can name.
const (
	ProducerAPI = "api"
	ProducerMCP = "mcp"
)

// LockFile is the name of the lock file in a parity directory.
const LockFile = "lock.tsv"

// Bundle is one platform version's parity questions and facts.
type Bundle struct {
	Format   string `json:"format"`
	Platform string `json:"platform"`
	// Producer names the side that recorded the facts: ProducerMCP for
	// facts the MCP capability gave, ProducerAPI for facts this API recorded
	// itself. An api bundle is a regression lock, not parity evidence: the
	// API agrees with it by construction.
	Producer string `json:"producer"`
	// Commit is the platform commit the MCP side answered from (40 hex
	// digits). It is required of an mcp bundle, because a platform version
	// alone does not name the code that answered, and absent from an api
	// bundle, which no platform code answered.
	Commit  string  `json:"commit,omitempty"`
	Rules   string  `json:"rules"`
	Fixture Fixture `json:"fixture"`
	Cases   []Case  `json:"cases"`
}

// Fixture names the generated seed rows the facts were taken on.
type Fixture struct {
	Profile string `json:"profile"`
	Seed    uint64 `json:"seed"`
	// SHA256 is the checksum of the generated SQL, so a bundle cannot be
	// compared against rows it was not recorded on.
	SHA256 string `json:"sha256"`
}

// Case is one question and the facts the capability answered.
type Case struct {
	ID          string    `json:"id"`
	Operation   string    `json:"operation"`
	Counterpart string    `json:"counterpart"`
	Request     string    `json:"request"`
	Key         Key       `json:"key"`
	Now         time.Time `json:"now"`
	Refresh     *Refresh  `json:"refresh,omitempty"`
	// Ruling is the lead's ruling on how the question is compared, kept
	// with it (docs/parity.md); it changes nothing the harness does.
	Ruling string `json:"ruling,omitempty"`
	// APIOnly, when set, is why the question has no MCP form: the API's
	// recording (the unsynced bundle) keeps it as a regression golden, and
	// a platform bundle neither answers it nor may state it.
	APIOnly string `json:"apiOnly,omitempty"`
	Facts   []Fact `json:"facts"`
}

// Refresh is the on-demand refresh a question asks before its read: the
// API is asked createRefresh (POST /v1/refreshes) with it, as the key, and
// the read is asked once the refresh has settled; the MCP side asks its
// tool with a refresh port that settles the same way (docs/parity.md). The
// read's answer is compared; the refresh's own answer is not, since the MCP
// tool states no refresh of its own.
type Refresh struct {
	Source  string         `json:"source"`
	Subject map[string]any `json:"subject"`
}

// Key is the caller the question is asked as.
type Key struct {
	UseClass string   `json:"useClass"`
	Scopes   []string `json:"scopes"`
	Sources  []string `json:"sources"`
	// Audience is the key's licence audience (own or public, empty: public),
	// what an own-keys-only family such as fuel is served to.
	Audience string `json:"audience,omitempty"`
	// Accepted is the acceptance a recorded bundle states with its key. It is
	// decoded so that pinned bundles still read, and never applied to a key:
	// terms are accepted per request (accept_terms), never by a key.
	Accepted []Acceptance `json:"accepted"`
}

// Acceptance is one accepted version of a family's terms, as a recorded
// bundle states it.
type Acceptance struct {
	Source  string `json:"source"`
	Version string `json:"version"`
}

// Fact is one named value of an answer.
type Fact struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// Rules are the projection rules. Both sides state their facts by them.
type Rules struct {
	// ID names the rule set; a bundle records the one it was made with.
	ID string
	// PositionDecimals rounds every member named in Positions.
	PositionDecimals int
	Positions        []string
	// Keys are the members that name an array element, first present wins;
	// their values, and those of Identifiers, are normalised.
	Keys        []string
	Identifiers []string
	// Meta are the members of meta that are facts; the rest describe the
	// request, not the answer.
	Meta []string
	// Excluded are the facts left out of the comparison, each with its
	// reason (docs/parity.md). Project drops them and Parse refuses a bundle
	// that states one, so neither side can compare them by accident.
	Excluded []Exclusion
	// OwnedNotes are the note kinds of meta.notes whose text is not
	// compared: each is stated per family that owns a note of it, as
	// meta.notes.<kind>[<family>] = how many distinct notes it owns, and as
	// meta.notes.<kind> = [] when the answer states none (docs/parity.md).
	// The count and the family are compared; the text is not.
	OwnedNotes []string
}

// Owners maps a note's text to the families whose notes carry it. The API's
// answer states its notes as texts only; the harness reads who owns each
// from the fixture rows.
type Owners map[string][]string

// Unowned is the owner of a note no family's row carries: the platform's own
// wording, which every answer of its operation states whatever it credits
// (the § 23 Abs. 1c StVO notice of the speed cameras). The MCP side states
// such a note as meta.notes.<kind>[unowned]; Owners names it so, and only a
// text Owners names so is unowned: any other text no family owns is an
// error (ErrUnownedNote).
const Unowned = "unowned"

// Exclusion is one fact, or family of facts, left out of the comparison.
// Pattern is a fact name in which [*] stands for any element key; it covers
// the name itself and every fact under it. When Asked names a request
// parameter, the exclusion holds only in a case that asks it (Asks). When
// Operation names an operation, it holds only in a case of that operation:
// a station's position is left out of a station answer, a charging site's
// is compared.
type Exclusion struct {
	Pattern   string
	Asked     string
	Operation string
	Reason    string
}

// Excludes reports whether the fact name falls under one of r's exclusions
// in a case of operation asking request.
func (r Rules) Excludes(operation, request, name string) bool {
	for _, e := range r.Excluded {
		// The operation and the pattern's literal start are compared first:
		// Excludes is asked for every fact against every exclusion, and the
		// pattern alone made loading the pinned bundle take 2 s under -race
		// (TST-012). The start before a [*] is a part every match begins with.
		if e.Operation != "" && e.Operation != operation {
			continue
		}
		if start, _, _ := strings.Cut(e.Pattern, "[*]"); !strings.HasPrefix(name, start) {
			continue
		}
		if exclusionPattern(e.Pattern).MatchString(name) && (e.Asked == "" || Asks(request, e.Asked)) {
			return true
		}
	}
	return false
}

// Asks reports whether request asks the parameter: it is present and its
// value is not a number of 0 or less, which filters nothing.
func Asks(request, param string) bool {
	u, err := url.Parse(request)
	if err != nil {
		return false
	}
	v, ok := u.Query()[param]
	if !ok {
		return false
	}
	n, err := strconv.ParseFloat(v[0], 64)
	return err != nil || n > 0
}

// exclusionPatterns holds each exclusion pattern compiled once: Excludes is
// asked for every fact of every case, and compiling the pattern per fact
// made loading a bundle take seconds (TST-012).
var exclusionPatterns sync.Map // pattern -> *regexp.Regexp

func exclusionPattern(p string) *regexp.Regexp {
	if re, ok := exclusionPatterns.Load(p); ok {
		return re.(*regexp.Regexp)
	}
	q := strings.ReplaceAll(regexp.QuoteMeta(p), `\[\*\]`, `\[[^\]]*\]`)
	re, _ := exclusionPatterns.LoadOrStore(p, regexp.MustCompile(`^`+q+`(?:$|[.\[])`))
	return re.(*regexp.Regexp)
}

// unprojectedReason is why a member the 0.5.0 parity units added is not
// compared yet: the MCP tool states it, but the pinned bundles predate it
// and the platform's producer does not project it. The exclusion goes when
// the producer states it and a bundle answered with it is pinned; Parse
// refuses that bundle until then, so the removal cannot be missed.
const unprojectedReason = "a 0.5.0 parity member the MCP tool states and the pinned bundles predate: the platform's producer does not project it yet"

// siteFieldsReason is why a field the site's pages read (the site-fields
// batches) is not compared: the /v1 contract states it for the site, and no
// bundle the MCP side produced holds it. The exclusion goes with the first
// pinned bundle that states it.
const siteFieldsReason = "Not compared until a bundle the MCP side produced carries it: a field the site's pages read, new in the /v1 contract; no bundle recorded so far holds it"

// roadsCursorReason is why a road conditions page's cursor is not compared:
// the platform's road status lists every message at once and has no cursor.
const roadsCursorReason = "API-only: the platform's road status lists every message at once and has no cursor"

// Default is the projection rule set of this format.
var Default = Rules{
	ID:               "viafrei.parity.rules/5",
	PositionDecimals: 5,
	Positions:        []string{"lat", "lon"},
	Keys:             []string{"id", "family", "code"},
	Identifiers:      []string{"sourceFamily"},
	Meta:             []string{"asOf", "attribution", "freshness", "notes", "page", "warnings"},
	Excluded: []Exclusion{
		{"data[*].access", "", "", "the MCP capability has no access concept: no charging source of the platform publishes who may use a site"},
		{"data[*].chargePoints[*].current", "", "", "the MCP capability states no current per point"},
		{"data.access", "", "getChargingSite", "the MCP capability has no access concept: no charging source of the platform publishes who may use a site"},
		{"data.chargePoints[*].current", "", "getChargingSite", "the MCP capability states no current per point"},
		{"meta.freshness", "", "", "API-only: the per-family freshness block of the read contract (ENV-003)"},
		{"meta.attribution[*].sourceUrl", "", "", sourceURLReason},
		{"meta.attribution[*].creditPlacement", "", "", placementReason},
		{"data[*].creditPlacement", "", "listSources", placementReason},
		{"data[*].creditPlacementBasis", "", "listSources", placementReason},
		{"data[*].sourceUrl", "", "listSources", sourceURLReason},
		{"meta.warnings", "", "", "API-only: the warnings follow from API keys and licence classes, which the MCP capability has not got"},
		{"meta.page.hasMore", "min_kw", "", "the MCP capability states no count of the sites a power filter keeps, so it cannot say whether there are more"},
		{"meta.page.state", "", "", siteFieldsReason},
		{"meta.page.slug", "", "", siteFieldsReason},
		{"meta.page.lastReportedAt", "", "", siteFieldsReason},
		{"data.expectedWaitMs", "", "getPressure", siteFieldsReason},
		{"meta.unresolved", "", "resolvePlace", siteFieldsReason},
		{"meta.suggestions", "", "resolvePlace", siteFieldsReason},
		{"data.state", "", "resolvePlace", siteFieldsReason},
		{"data.kreis", "", "resolvePlace", siteFieldsReason},
		{"data[*].match", "", "listPlaces", siteFieldsReason},
		{"meta.asOf", "", "", "each side defines it differently: the API the oldest live family dataAsOf (ENV-004), MCP the newest current status or its clock"},
		{"data.station.location", "", "listStationDepartures", siteReason("/internal/station/:slug")},
		{"data[*].location", "", "listStations", siteReason("/internal/station/:slug")},
		{"data[*].districtCode", "", "listStations", siteReason("/internal/station/:slug")},
		{"data[*].modes", "", "listStations", siteReason("/internal/station/:slug")},
		{"data[*].eva", "", "listStations", siteReason("/internal/station/:slug")},
		{"data[*].evaNumbers", "", "listStations", siteReason("/internal/station/:slug")},
		{"data.zones", "", "getDrivingRules", zoneRowsReason},
		{"data.lamp", "", "listRoadConditions", roadsLampReason},
		{"data.lampReason", "", "listRoadConditions", roadsLampReason},
		{"meta.attribution[dwd_alpha]", "", "listRoadConditions", roadsLampCreditReason},
		{"meta.attribution[dwd_eta]", "", "listRoadConditions", roadsLampCreditReason},
		{"data[*].distanceM", "accept_terms", "listParkingOptions", tollCollectDistanceReason},
		{"data.lamp", "", "getWeatherRisk", weatherLampReason},
		{"data.truncated", "", "getWeatherRisk", weatherLampReason},
		{"data.lamp", "", "listStateRoadConditions", siteReason("/internal/state/:slug")},
		{"data.lampReason", "", "listStateRoadConditions", siteReason("/internal/state/:slug")},
		{"data.lamp", "horizon_days", "getMotorwayConditions", siteReason("/internal/motorway/:road")},
		{"data.lamp", "from", "getMotorwayConditions", siteReason("/internal/motorway/:road")},
		{"data.lampReason", "horizon_days", "getMotorwayConditions", siteReason("/internal/motorway/:road")},
		{"data.lampReason", "from", "getMotorwayConditions", siteReason("/internal/motorway/:road")},
		{"data.corridor.states", "horizon_days", "getMotorwayConditions", siteReason("/internal/motorway/:road")},
		{"data.corridor.states", "from", "getMotorwayConditions", siteReason("/internal/motorway/:road")},
		{"data.lampReasons", "", "getMotorwayConditions", lampAccountReason},
		{"data.sight", "", "getMotorwayConditions", lampAccountReason},
		{"data.lampReasons", "", "listRoadConditions", lampAccountReason},
		{"data.sight", "", "listRoadConditions", lampAccountReason},
		{"data.lampReasons", "", "listStateRoadConditions", lampAccountReason},
		{"data.sight", "", "listStateRoadConditions", lampAccountReason},
		{"data.counts", "", "getMotorwayConditions", familyCountsReason},
		{"data.counts", "", "listRoadConditions", familyCountsReason},
		{"data.counts", "", "listStateRoadConditions", familyCountsReason},
		{"data.line", "", "listTransitDisruptions", lineCheckReason},
		{"data.roadForecast", "", "getWeatherRisk", roadForecastReason},
		{"data.roadForecastLoaded", "", "getWeatherRisk", roadForecastReason},
		{"data.facilities[*].equipmentNo", "", "listStationFacilities", equipmentNoReason},
		{"data[*].kilometres", "", "listMotorways", motorwayListReason},
		{"data[*].sourceFamily", "", "listMotorways", motorwayListReason},
		{"data.apiVersion", "", "getMeta", serviceMetaReason},
		{"data.buildSha", "", "getMeta", serviceMetaReason},
		{"data.contractVersion", "", "getMeta", serviceMetaReason},
		{"data.languages", "", "getMeta", serviceMetaReason},
		{"data.openapi", "", "getMeta", serviceMetaReason},
		{"data.platformVersion", "", "getMeta", serviceMetaReason},
		{"data.bays[*].distanceM", "", "listParkingBays", "the parking tool states a bay's distance in kilometres to two decimals, the API in metres, so they agree only to the tool's 10 m; the bay's point both measure from is compared"},
		{"data.departures[*].line", "", "getTrainBoard", trainLabelReason},
		{"data.departures[*].number", "", "getTrainBoard", trainLabelReason},
		{"data.fresh", "", "getTrainBoard", trainAgeReason},
		{"data.fetchedAt", "", "getTrainBoard", trainAgeReason},
		{"data.ageSeconds", "", "getTrainBoard", trainAgeReason},
		{"data.place.location", "", "getPlaceOverview", overviewReason},
		{"data.charging.sites[*].access", "", "getPlaceOverview", overviewReason},
		{"data.charging.sites[*].chargePoints", "", "getPlaceOverview", overviewReason},
		{"data.charging.sites[*].distanceM", "", "getPlaceOverview", overviewDistanceReason},
		{"data.parking.sites[*].distanceM", "", "getPlaceOverview", overviewDistanceReason},
		{"data.parking.sites[*].kind", "", "getPlaceOverview", overviewReason},
		{"data.parking.sites[*].operator", "", "getPlaceOverview", overviewReason},
		{"data.parking.sites[*].occupancy.total", "", "getPlaceOverview", overviewReason},
		{"data.parking.sites[*].occupancy.state", "", "getPlaceOverview", overviewReason},
		{"data.parking.sites[*].occupancy.observedAt", "", "getPlaceOverview", overviewReason},
		{"data[bast_lcl]", "", "listSources", sourcesReferenceReason},
		{"meta.attribution[bast_lcl]", "", "listSources", sourcesReferenceReason},
		{"data[bkg_gvisys]", "", "listSources", sourcesReferenceReason},
		{"meta.attribution[bkg_gvisys]", "", "listSources", sourcesReferenceReason},
		{"data[delfi_static]", "", "listSources", sourcesReferenceReason},
		{"meta.attribution[delfi_static]", "", "listSources", sourcesReferenceReason},
		{"data[geonames]", "", "listSources", sourcesReferenceReason},
		{"meta.attribution[geonames]", "", "listSources", sourcesReferenceReason},
		{"data[osm]", "", "listSources", sourcesReferenceReason},
		{"meta.attribution[osm]", "", "listSources", sourcesReferenceReason},
		{"data[osm_speed_cameras]", "", "listSources", sourcesReferenceReason},
		{"meta.attribution[osm_speed_cameras]", "", "listSources", sourcesReferenceReason},
		{"data[viafrei_rules]", "", "listSources", sourcesReferenceReason},
		{"meta.attribution[viafrei_rules]", "", "listSources", sourcesReferenceReason},
		{"data[*].domain", "", "listSources", sourcesReferenceReason},
		{"data[*].status", "", "listSources", sourcesLiveReason},
		{"data[*].dataAsOf", "", "listSources", sourcesLiveReason},
		{"data[*].attribution", "", "listSources", sourcesTextReason},
		{"data[*].licence", "", "listSources", sourcesTextReason},
		{"data[*].licenceUrl", "", "listSources", sourcesTextReason},
		{"data[*].publisher", "", "listSources", sourcesTextReason},
		{"data[*].termsUrl", "", "listSources", sourcesTextReason},
		{"meta.notes", "", "listSources", sourcesNotesReason},
		{"data.watchId", "", "getWatch", watchIDReason},
		{"data.uri", "", "getWatch", watchIDReason},
		{"meta.attribution[*].domain", "", "", attributionReason},
		{"meta.attribution[*].licence", "", "", attributionReason},
		{"meta.attribution[*].licenceUrl", "", "", attributionReason},
		{"meta.attribution[*].publisher", "", "", attributionReason},
		{"meta.attribution[*].shareAlike", "", "", attributionReason},
		{"meta.attribution[*].shareAlikeOffer", "", "", attributionReason},
		{"meta.attribution[*].termsUrl", "", "", attributionReason},
		{"meta.attribution[*].text", "", "", attributionReason},
		{"data.sourceStamps", "", "getMotorwayConditions", unprojectedReason},
		{"data.sourceStamps", "", "listRoadConditions", unprojectedReason},
		{"data.sourceStamps", "", "listStateRoadConditions", unprojectedReason},
		{"data.rules[*].basisNote", "", "getDrivingRules", unprojectedReason},
		{"data[*].amenities", "", "listParkingOptions", unprojectedReason},
		{"data[*].amenities", "", "listMotorwayParking", unprojectedReason},
		{"data.parking.sites[*].amenities", "", "getPlaceOverview", unprojectedReason},
		{"data[*].ags", "", "listPlaces", unprojectedReason},
		{"data[*].nameEn", "", "listPlaces", unprojectedReason},
		{"data.station.stopIds", "", "listStationDepartures", unprojectedReason},
		{"data.situations[*].subtitle", "", "getMotorwayConditions", unprojectedReason},
		{"data.situations[*].subtitle", "", "listRoadConditions", unprojectedReason},
		{"data.situations[*].subtitle", "", "listStateRoadConditions", unprojectedReason},
		{"data.situations[*].blocked", "", "getMotorwayConditions", unprojectedReason},
		{"data.situations[*].blocked", "", "listRoadConditions", unprojectedReason},
		{"data.situations[*].blocked", "", "listStateRoadConditions", unprojectedReason},
		{"meta.page.nextCursor", "", "listRoadConditions", roadsCursorReason},
		{"meta.page.nextCursor", "", "listChargingOptions", chargingCursorReason},
		{"meta.page.nextCursor", "", "listStateRoadConditions", roadsCursorReason},
		{"data[*].slug", "", "listStations", siteFieldsReason},
		{"data.station.slug", "", "listStationDepartures", siteFieldsReason},
		{"data.window.choices", "", "listStationDepartures", siteFieldsReason},
		{"data.stops[*].slug", "", "listStopBoards", siteFieldsReason},
		{"data.stops[*].pageKeys", "", "listStopBoards", siteFieldsReason},
		{"data.stops[*].survey", "", "listStopBoards", siteFieldsReason},
		{"data[*].nearestCharging", "", "listParkingOptions", siteFieldsReason},
		{"meta.related", "", "listMotorwayCrossings", siteFieldsReason},
		{"data[*].id", "", "listPois", siteFieldsReason},
		{"data.roads", "", "listStateRoadConditions", siteFieldsReason},
		{"data.situations[*].eventKey", "", "getMotorwayConditions", siteFieldsReason},
		{"data.situations[*].state", "", "getMotorwayConditions", siteFieldsReason},
		{"data.situations[*].eventKey", "", "listRoadConditions", siteFieldsReason},
		{"data.situations[*].state", "", "listRoadConditions", siteFieldsReason},
		{"data.situations[*].eventKey", "", "listStateRoadConditions", siteFieldsReason},
		{"data.situations[*].state", "", "listStateRoadConditions", siteFieldsReason},
		{"data.situations[*].jamEnd", "", "getMotorwayConditions", siteFieldsReason},
		{"data.borderGemeinde", "", "describeLocation", siteFieldsReason},
		{"data.borderCrossings", "", "describeLocation", siteFieldsReason},
		{"data.situations[*].autobahnList", "", "getMotorwayConditions", siteFieldsReason},
		{"data.situations[*].autobahnList", "", "listRoadConditions", siteFieldsReason},
		{"data.situations[*].autobahnList", "", "listStateRoadConditions", siteFieldsReason},
		{"data.situations[*].town", "", "getMotorwayConditions", siteFieldsReason},
		{"data.situations[*].jamEnd", "", "listRoadConditions", siteFieldsReason},
		{"data.situations[*].town", "", "listRoadConditions", siteFieldsReason},
		{"data.situations[*].jamEnd", "", "listStateRoadConditions", siteFieldsReason},
		{"data.situations[*].town", "", "listStateRoadConditions", siteFieldsReason},
		{"data[*].address", "", "listFuelOptions", siteFieldsReason},
		{"data[*].slug", "", "listFuelOptions", siteFieldsReason},
		{"data[*].bay", "", "listChargingOptions", siteFieldsReason},
		{"data[*].sourceEnded", "", "listChargingOptions", siteFieldsReason},
		{"data.bay", "", "getChargingSite", siteFieldsReason},
		{"data.sourceEnded", "", "getChargingSite", siteFieldsReason},
		{"data.charging.sites[*].bay", "", "getPlaceOverview", siteFieldsReason},
		{"data.charging.sites[*].sourceEnded", "", "getPlaceOverview", siteFieldsReason},
		{"data.charging[*].register", "", "getNationalSummary", siteFieldsReason},
	},
	// The fixture's condition and purpose notes are synthetic register texts
	// and the platform states its own register's (attributionReason): which
	// family a note belongs to and how many it has are compared, the text is
	// not. Purpose notes are owned since rules/5.
	OwnedNotes: []string{"condition", "purpose"},
}

// previousRules is the rule set before purpose notes were owned. A bundle
// projected with it is read under Default when it states no purpose note
// (every meta.notes.purpose fact is []): the two rule sets state such an
// answer alike. One that states a purpose text is refused.
const previousRules = "viafrei.parity.rules/4"

// purposeFree reports whether b states no purpose note.
func purposeFree(b Bundle) bool {
	for _, c := range b.Cases {
		for _, f := range c.Facts {
			if strings.HasPrefix(f.Name, "meta.notes.purpose") && (f.Name != "meta.notes.purpose" || f.Value != "[]") {
				return false
			}
		}
	}
	return true
}

// siteReason is why a fact the MCP capability does not state is answered
// and not compared: a digest route the site reads serves it (docs/parity.md).
func siteReason(route string) string {
	return "the MCP capability does not state it; the site reads it from the digest route " + route
}

// zoneRowsReason is why the zone rows of a rules answer are not compared.
const zoneRowsReason = "API-only: the MCP driving rules state the verdict at a position (zoneVerdict, compared) and a city's entry of the curated zone list, and no digest route the site reads lists the published zone rows"

// weatherLampReason is why the lamp and the truncation flag of the warnings
// at a position are not compared: the /v1 contract keeps both (VER-001).
const weatherLampReason = "API-only: the /v1 contract states the lamp over every warning at the position and whether the list was cut (VER-001); the platform's weather warnings check states neither, and no digest route the site reads serves a lamp for a position"

// familyCountsReason is why a roads answer's counts per family are not
// compared.
const familyCountsReason = "API-only until the platform's fold is in the read contract: the /v1 contract counts the situations the filters keep by source family, before the limit; the platform's road status states its counts in its head sentence, by its folded lines, which the producer does not project"

// lampAccountReason is why a lamp's account is not compared.
const lampAccountReason = "API-only: the /v1 contract states every reason of the lamp with its count and the sight of every group read; the platform's road status names one reason and no sight"

// placementReason is why the place of a credit is not compared.
const placementReason = "API-only: where a credit has to stand comes from the source's own facts in the register, which the MCP capability does not state"

// chargingCursorReason is why the next page of a charging list is not compared.
const chargingCursorReason = "API-only: the pages of a list of charging sites (cursor); the MCP capability states one list"

// sourceURLReason is why the source page of a credit is not compared yet.
const sourceURLReason = "Not compared until a bundle the MCP side produced carries it: the credit's source page (the register's page for the family) is new in the /v1 contract, and no bundle recorded so far holds that fact; remove this exclusion with the first bundle that does"

// lineCheckReason is why the timetable's word on a line asked is not
// compared.
const lineCheckReason = "API-only until a bundle the MCP side produced carries it: the /v1 contract states whether the static timetable knows the line asked; no bundle recorded so far holds that fact"

// roadForecastReason is why the issuer's road-surface forecast of a
// weather answer is not compared yet.
const roadForecastReason = "Not compared until a bundle the MCP side produced carries it: the issuer's road-surface forecast near the position and whether its station catalogue is loaded are new in the /v1 contract, and no bundle recorded so far holds those facts; remove this exclusion with the first bundle that does"

// equipmentNoReason is why a facility's DB equipment number is not compared
// yet.
const equipmentNoReason = "Not compared until a bundle the MCP side produced carries it: DB's equipment number of a unit is new in the /v1 contract, and no bundle recorded so far holds that fact; remove this exclusion with the first bundle that does"

// roadsLampReason is why the lamp of the conditions near a position is not
// compared: the /v1 contract keeps it (VER-001).
const roadsLampReason = "API-only: the /v1 contract states the lamp over every situation and weather warning within the radius and its reason (VER-001); the platform's road status states no lamp around a position, and no digest route the site reads serves one there"

// roadsLampCreditReason is why the weather families the lamp of the
// conditions near a position reads are not compared among its credits.
const roadsLampCreditReason = "API-only: the lamp the /v1 contract keeps (VER-001) reads the DWD weather warnings, so the API's answer credits the weather families read; the platform's road status around a position has no lamp and reads no DWD warning; every other credited family is compared" //nolint:gosec // G101: prose that names credits, no credential

// tollCollectDistanceReason is why the distances of a parking answer that
// accepts terms are not compared: an accepted Toll Collect site has one.
const tollCollectDistanceReason = "the /v1 contract states every site's distance from the asked position (VER-001), an accepted Toll Collect site's too, which the platform names beside its list without one; the distances of the same sites are compared in the cases that accept no terms"

// motorwayListReason is why a motorway's length and register family are
// not compared: the site's motorway list, index and pages show neither.
const motorwayListReason = "API-only: the site's motorway list, index and pages (the digest routes /internal/motorway/list, /internal/motorway/index and /internal/motorway/:road) show no length and no register family of a motorway"

// serviceMetaReason is why the members of the service description are not
// compared: they describe the running build, which the site shows none of.
const serviceMetaReason = "API-only: the versions and the document of the running service; the site reads only whether it is saturated (the digest route /internal/pressure), which the API states by answering at all"

// trainLabelReason is why a departure's line and train number are not
// compared: the train tool states one label, which cannot be split back.
const trainLabelReason = "the train tool states one label, what a person reads on the board (ICE 571, RE 1), the API the board's line and train number apart; a label of a category and a number cannot be split back into the two"

// trainAgeReason is why the age of a train board is not compared.
const trainAgeReason = "API-only: the age of the recorded board the API serves (fresh, fetchedAt, ageSeconds); the train tool asks the timetable provider at the time of the question"

// overviewReason is why a member of the place overview is not compared:
// the place page's cards, the site's form of the overview, do not show it.
const overviewReason = "API-only: the place page's cards (the digest route /internal/place/cards) show no position of the place, no access or charge points of a charging site, and no kind, operator, capacity, state or reading time of a car park"

// overviewDistanceReason is why a site's distance in the overview is not
// compared: the cards round it.
const overviewDistanceReason = "the place page's cards state a site's distance in kilometres to one decimal with a direction, the API in metres; the site's point, which both measure from, is compared"

// watchIDReason is why a watch's id is not compared: each side mints its own.
// sourcesLiveReason: a source's status and data age vary with when it last
// arrived; the MCP coverage resource reads them from the run ledger, the API
// from the family's newest dataAsOf (docs/parity.md).
const sourcesLiveReason = "live-varying: the API states a family's status and data age from its newest dataAsOf, the MCP coverage resource from the platform's run ledger, which the fixture rows hold none of"

// sourcesTextReason: the register texts of a source family, prose the
// fixture states synthetically (attributionReason).
// sourcesReferenceReason: the lead's ruling of 2026-11-17 on listSources.
const sourcesReferenceReason = "API-only (lead ruling 2026-11-17): viafrei://coverage lists the live sources of the deployment, not the reference families (places, the road register, timetables, rules), and states no domain; the live-source families it lists are compared"

const sourcesTextReason = "prose: the fixture's families carry synthetic register texts and the platform states its own register's; which families are listed, their domain, stale threshold and share-alike flag are compared"

const sourcesNotesReason = "register texts, lead ruling 2026-11-17: a source list's condition and purpose notes are the register's prose about its families, which the sources comparison leaves out; the platform's coverage resource states none"

const watchIDReason = "each side mints the id of a watch: the platform a number of its session, the API a token of kind, key and condition; the watch it names is compared"

// attributionReason is why only the credited family of an attribution entry
// is compared.
const attributionReason = "the fixture's families carry synthetic register texts, the platform credits its own register rows for the sources the families are stored as; which families are credited is compared"

// Errors of loading a bundle.
var (
	ErrNotPinned = errors.New("no parity bundle is pinned for this platform version")
	ErrChecksum  = errors.New("parity bundle checksum does not match the lock file")
	ErrEmpty     = errors.New("parity bundle has no cases")
	ErrMalformed = errors.New("parity bundle is malformed")
)

// ErrUnownedNote means an answer states a note no family owns, so it could
// not be stated by its family and would not be compared.
var ErrUnownedNote = errors.New("parity: a note no family owns")

// RegressionLock is the lock file's name of the API's own recording, the
// regression lock (docs/parity.md). It is a bundle name, no version.
const RegressionLock = "unsynced"

// Newest is the lock file's newest pinned platform version X.Y.Z, the bundle
// the parity run compares. The key is the version the MCP side answered the
// bundle at, which a later pin never changes, so the choice needs no build
// fact of the API (the API's own version is not the MCP side's).
func Newest(fsys fs.FS) (string, error) {
	lock, err := fs.ReadFile(fsys, LockFile)
	if err != nil {
		return "", err
	}
	best, bestKey := "", [3]int{}
	err = eachPin(lock, func(name, _, _ string) bool {
		m := releaseKey.FindStringSubmatch(name)
		if m == nil {
			return false
		}
		var k [3]int
		for i := range k {
			k[i], _ = strconv.Atoi(m[i+1])
		}
		if best == "" || slices.Compare(k[:], bestKey[:]) > 0 {
			best, bestKey = name, k
		}
		return false
	})
	if err != nil {
		return "", err
	}
	if best == "" {
		return "", fmt.Errorf("%w: no X.Y.Z version in %s", ErrNotPinned, LockFile)
	}
	return best, nil
}

var releaseKey = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)

// Load reads the bundle pinned for platform in the lock file of fsys, after
// verifying its checksum.
func Load(fsys fs.FS, platform string) (Bundle, error) {
	lock, err := fs.ReadFile(fsys, LockFile)
	if err != nil {
		return Bundle{}, err
	}
	path, sum, err := pinned(lock, platform)
	if err != nil {
		return Bundle{}, err
	}
	raw, err := fs.ReadFile(fsys, path)
	if err != nil {
		return Bundle{}, err
	}
	if got := Checksum(raw); got != sum {
		return Bundle{}, fmt.Errorf("%w: %s is %s, pinned %s", ErrChecksum, path, got, sum)
	}
	return Parse(raw, platform)
}

// Checksum is the hex SHA-256 of b.
func Checksum(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func pinned(lock []byte, platform string) (string, string, error) {
	var path, sum string
	err := eachPin(lock, func(name, p, s string) bool {
		if name == platform {
			path, sum = p, s
			return true
		}
		return false
	})
	switch {
	case err != nil:
		return "", "", err
	case path == "":
		return "", "", fmt.Errorf("%w: %q", ErrNotPinned, platform)
	}
	return path, sum, nil
}

// eachPin calls f with every pin of the lock file, in order, until f
// returns true; a malformed line stops it with ErrMalformed.
func eachPin(lock []byte, f func(name, path, sum string) bool) error {
	sc := bufio.NewScanner(bytes.NewReader(lock))
	for n := 1; sc.Scan(); n++ {
		line := sc.Text()
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		c := strings.Split(line, "\t")
		if len(c) != 3 {
			return fmt.Errorf("%w: %s:%d wants platform, bundle and sha256", ErrMalformed, LockFile, n)
		}
		if f(c[0], c[1], c[2]) {
			return nil
		}
	}
	return nil
}

// Parse decodes a bundle and checks it is one this package can compare.
func Parse(raw []byte, platform string) (Bundle, error) {
	var b Bundle
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&b); err != nil {
		return Bundle{}, fmt.Errorf("%w: %w", ErrMalformed, err)
	}
	switch {
	case b.Format != Format:
		return Bundle{}, fmt.Errorf("%w: format %q, want %q", ErrMalformed, b.Format, Format)
	case b.Platform != platform:
		return Bundle{}, fmt.Errorf("%w: platform %q, pinned for %q", ErrMalformed, b.Platform, platform)
	case b.Rules != Default.ID && (b.Rules != previousRules || !purposeFree(b)):
		return Bundle{}, fmt.Errorf("%w: rules %q, want %q (or %q with no purpose note)", ErrMalformed, b.Rules, Default.ID, previousRules)
	case b.Producer != ProducerAPI && b.Producer != ProducerMCP:
		return Bundle{}, fmt.Errorf("%w: producer %q, want %q or %q", ErrMalformed, b.Producer, ProducerAPI, ProducerMCP)
	case b.Producer == ProducerMCP && !commitPattern.MatchString(b.Commit):
		return Bundle{}, fmt.Errorf("%w: an mcp bundle names the platform commit it answered from, 40 hex digits; got %q", ErrMalformed, b.Commit)
	case b.Producer == ProducerAPI && b.Commit != "":
		return Bundle{}, fmt.Errorf("%w: an api bundle was answered by no platform commit, got %q", ErrMalformed, b.Commit)
	case len(b.Cases) == 0:
		return Bundle{}, ErrEmpty
	}
	seen := map[string]bool{}
	for _, c := range b.Cases {
		if c.ID == "" || seen[c.ID] || c.Operation == "" || c.Request == "" || len(c.Facts) == 0 {
			return Bundle{}, fmt.Errorf("%w: case %q needs a unique id, an operation, a request and facts", ErrMalformed, c.ID)
		}
		seen[c.ID] = true
		if n, ok := repeated(c.Facts); ok {
			return Bundle{}, fmt.Errorf("%w: case %q names the fact %q more than once", ErrMalformed, c.ID, n)
		}
		for _, f := range c.Facts {
			if Default.Excludes(c.Operation, c.Request, f.Name) {
				return Bundle{}, fmt.Errorf("%w: case %q states %q, which %s excludes from the comparison", ErrMalformed, c.ID, f.Name, Default.ID)
			}
			if !Default.ownedNoteFact(f) {
				return Bundle{}, fmt.Errorf("%w: case %q states %q as %q; %s states a note of that kind as [] or as a count per family, never its text", ErrMalformed, c.ID, f.Name, f.Value, Default.ID)
			}
		}
		if k, ok := Default.bothWays(c.Facts); ok {
			return Bundle{}, fmt.Errorf("%w: case %q states meta.notes.%s both as [] and per family", ErrMalformed, c.ID, k)
		}
	}
	return b, nil
}

var commitPattern = regexp.MustCompile(`^[0-9a-f]{40}$`)

var countPattern = regexp.MustCompile(`^[1-9][0-9]*$`)

// ownedNoteFact reports whether f, if it names a note kind of r.OwnedNotes,
// is stated the way r states that kind: [] for none, or a positive count
// under one family. Any other fact is not one and is accepted.
func (r Rules) ownedNoteFact(f Fact) bool {
	for _, k := range r.OwnedNotes {
		base := "meta.notes." + k
		switch {
		case f.Name == base:
			return f.Value == "[]"
		case strings.HasPrefix(f.Name, base+"["):
			fam, ok := strings.CutSuffix(strings.TrimPrefix(f.Name, base+"["), "]")
			return ok && fam != "" && fam == normalise(fam) && !strings.ContainsAny(fam, "[]") && countPattern.MatchString(f.Value)
		}
	}
	return true
}

// bothWays returns a note kind of r.OwnedNotes that facts state both as []
// (none) and as a count under a family (some): one of the two is false.
func (r Rules) bothWays(facts []Fact) (string, bool) {
	for _, k := range r.OwnedNotes {
		base := "meta.notes." + k
		none := slices.ContainsFunc(facts, func(f Fact) bool { return f.Name == base })
		some := slices.ContainsFunc(facts, func(f Fact) bool { return strings.HasPrefix(f.Name, base+"[") })
		if none && some {
			return k, true
		}
	}
	return "", false
}

// Question is a case without its answer: what both sides are asked.
type Question struct {
	ID          string    `json:"id"`
	Operation   string    `json:"operation"`
	Counterpart string    `json:"counterpart"`
	Request     string    `json:"request"`
	Key         Key       `json:"key"`
	Now         time.Time `json:"now"`
	Refresh     *Refresh  `json:"refresh,omitempty"`
	// Ruling is the lead's ruling on how the question is compared, kept
	// with it (docs/parity.md); it changes nothing the harness does.
	Ruling string `json:"ruling,omitempty"`
	// APIOnly, when set, is why the question has no MCP form: the API's
	// recording (the unsynced bundle) keeps it as a regression golden, and
	// a platform bundle neither answers it nor may state it.
	APIOnly string `json:"apiOnly,omitempty"`
}

// Questions are the parity questions and the fixture rows they are asked on.
// Both producers read them from one file (test/parity/questions.json): the
// API's recorder and the MCP side's producer.
type Questions struct {
	Fixture Fixture    `json:"fixture"`
	Cases   []Question `json:"cases"`
}

// QuestionsFile is the name of the questions file in a parity directory.
const QuestionsFile = "questions.json"

// LoadQuestions reads the questions file of fsys; it fails closed on an
// empty or malformed file.
func LoadQuestions(fsys fs.FS) (Questions, error) {
	raw, err := fs.ReadFile(fsys, QuestionsFile)
	if err != nil {
		return Questions{}, err
	}
	var q Questions
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&q); err != nil {
		return Questions{}, fmt.Errorf("%w: %s: %w", ErrMalformed, QuestionsFile, err)
	}
	if len(q.Cases) == 0 {
		return Questions{}, fmt.Errorf("%w: %s", ErrEmpty, QuestionsFile)
	}
	seen := map[string]bool{}
	for _, c := range q.Cases {
		if c.ID == "" || seen[c.ID] || c.Operation == "" || c.Request == "" || c.Now.IsZero() {
			return Questions{}, fmt.Errorf("%w: %s: question %q needs a unique id, an operation, a request and a now", ErrMalformed, QuestionsFile, c.ID)
		}
		if c.Refresh != nil && (c.Refresh.Source == "" || len(c.Refresh.Subject) == 0) {
			return Questions{}, fmt.Errorf("%w: %s: question %q asks a refresh without a source or a subject", ErrMalformed, QuestionsFile, c.ID)
		}
		seen[c.ID] = true
	}
	return q, nil
}

// QuestionOf is the question a case answers.
func QuestionOf(c Case) Question {
	return Question{ID: c.ID, Operation: c.Operation, Counterpart: c.Counterpart, Request: c.Request, Key: c.Key, Now: c.Now, Refresh: c.Refresh, Ruling: c.Ruling, APIOnly: c.APIOnly}
}

// Answers states every way in which b does not answer exactly q: a question
// it leaves out, one it adds, one it asks differently, or other fixture rows.
// None means the bundle answers the questions.
func Answers(b Bundle, q Questions) []string {
	var out []string
	if fx := b.Fixture; fx != q.Fixture {
		out = append(out, fmt.Sprintf("fixture: the bundle was answered on %+v, the questions are asked on %+v", fx, q.Fixture))
	}
	asked := map[string]Question{}
	for _, c := range q.Cases {
		asked[c.ID] = c
	}
	answered := map[string]bool{}
	for _, c := range b.Cases {
		answered[c.ID] = true
		want, ok := asked[c.ID]
		switch {
		case !ok:
			out = append(out, "case "+c.ID+": not a question")
		case want.APIOnly != "" && b.Producer == ProducerMCP:
			out = append(out, "case "+c.ID+": an api-only question, which an MCP bundle may not answer")
		case !sameQuestion(QuestionOf(c), want):
			out = append(out, "case "+c.ID+": asked differently from the question")
		}
	}
	for _, c := range q.Cases {
		if !answered[c.ID] && (c.APIOnly == "" || b.Producer != ProducerMCP) {
			out = append(out, "question "+c.ID+": no case answers it")
		}
	}
	sort.Strings(out)
	return out
}

func sameQuestion(a, b Question) bool {
	ja := invariant.Must(json.Marshal(a)) // a question always encodes
	jb := invariant.Must(json.Marshal(b))
	return bytes.Equal(ja, jb)
}

// Inventory states every operation of an OpenAPI document that declares an
// MCP counterpart and has no case in b, and every case whose counterpart is
// not the one its operation declares; none means the bundle covers the
// document.
func Inventory(doc []byte, b Bundle) ([]string, error) {
	var d struct {
		Paths map[string]map[string]struct {
			OperationID string `json:"operationId"`
			Counterpart string `json:"x-mcp-counterpart"`
		} `json:"paths"`
	}
	if err := json.Unmarshal(doc, &d); err != nil {
		return nil, err
	}
	declared := map[string]string{}
	for _, ops := range d.Paths {
		for _, op := range ops {
			if op.Counterpart != "" {
				declared[op.OperationID] = op.Counterpart
			}
		}
	}
	asked := map[string]bool{}
	var out []string
	for _, c := range b.Cases {
		asked[c.Operation] = true
		if want, ok := declared[c.Operation]; ok && c.Counterpart != want {
			out = append(out, fmt.Sprintf("case %s: counterpart %q, %s declares %q", c.ID, c.Counterpart, c.Operation, want))
		}
	}
	for op := range declared {
		if !asked[op] {
			out = append(out, op+": no case")
		}
	}
	sort.Strings(out)
	return out, nil
}

// ErrDuplicateFact means two values of an answer project onto one fact name,
// so one of them could not be compared.
var ErrDuplicateFact = errors.New("parity: two values project onto one fact name")

// Project turns the response body of a case of operation asking request into its facts
// under r, sorted by name. Two values under one name are an error: a
// comparison keeping either would hide a difference in the other. A note of
// a kind in r.OwnedNotes is stated by the families owners names for its text;
// a note owners names no family for is an error (ErrUnownedNote).
func Project(body []byte, r Rules, operation, request string, owners Owners) ([]Fact, error) {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var doc map[string]any
	if err := dec.Decode(&doc); err != nil {
		return nil, err
	}
	// A refusal (a problem document, RFC 9457) is one fact, as the MCP side
	// states a tool error: what was refused is compared, not its wording.
	if st, ok := doc["status"].(json.Number); ok && doc["data"] == nil {
		if n, err := st.Int64(); err == nil && n >= 400 {
			return []Fact{{Name: "error", Value: "true"}}, nil
		}
	}
	p := projector{r: r}
	p.walk("data", "data", doc["data"])
	meta, _ := doc["meta"].(map[string]any)
	for _, m := range r.Meta {
		v, ok := meta[m]
		if !ok {
			continue
		}
		if notes, isMap := v.(map[string]any); m == "notes" && isMap {
			if err := p.notes(notes, owners); err != nil {
				return nil, err
			}
			continue
		}
		p.walk("meta."+m, m, v)
	}
	sort.Slice(p.out, func(i, j int) bool { return p.out[i].Name < p.out[j].Name })
	if n, ok := repeated(p.out); ok {
		return nil, fmt.Errorf("%w: %q", ErrDuplicateFact, n)
	}
	kept := p.out[:0]
	dataFacts, dataKept := 0, 0
	for _, f := range p.out {
		isData := f.Name == "data" || strings.HasPrefix(f.Name, "data.") || strings.HasPrefix(f.Name, "data[")
		if isData {
			dataFacts++
		}
		if !r.Excludes(operation, request, f.Name) {
			kept = append(kept, f)
			if isData {
				dataKept++
			}
		}
	}
	// An answer whose every data fact is excluded states data = {}: it
	// answered, and none of what it answered is compared.
	if dataFacts > 0 && dataKept == 0 {
		kept = append(kept, Fact{"data", "{}"})
		sort.Slice(kept, func(i, j int) bool { return kept[i].Name < kept[j].Name })
	}
	return kept, nil
}

// repeated returns a fact name that occurs more than once in fs.
func repeated(fs []Fact) (string, bool) {
	seen := make(map[string]bool, len(fs))
	for _, f := range fs {
		if seen[f.Name] {
			return f.Name, true
		}
		seen[f.Name] = true
	}
	return "", false
}

type projector struct {
	r   Rules
	out []Fact
}

func (p *projector) add(name, value string) { p.out = append(p.out, Fact{name, value}) }

// credited are the families meta.attribution credits, as stated so far
// (attribution is walked before notes).
func (p *projector) credited() map[string]bool {
	out := map[string]bool{}
	for _, f := range p.out {
		if strings.HasPrefix(f.Name, "meta.attribution[") && strings.HasSuffix(f.Name, "].family") {
			out[normalise(f.Value)] = true
		}
	}
	return out
}

// notes states meta.notes: an owned kind per family as a count, every other
// member as walk states it.
func (p *projector) notes(notes map[string]any, owners Owners) error {
	if len(notes) == 0 {
		p.add("meta.notes", "{}")
	}
	for k, v := range notes {
		path := "meta.notes." + k
		if !slices.Contains(p.r.OwnedNotes, k) {
			p.walk(path, k, v)
			continue
		}
		xs, isList := v.([]any)
		texts, ok := stringList(xs)
		if !isList || !ok {
			return fmt.Errorf("%w: %s is not a list of texts", ErrMalformed, path)
		}
		count := map[string]map[string]bool{}
		credited := p.credited()
		for _, text := range texts {
			fams := owners[text]
			if len(credited) > 0 && !slices.Equal(fams, []string{Unowned}) {
				// A text two families own (a register's shared wording) is
				// the note of the one the answer credits: an answer's notes
				// are its credited families'.
				fams = slices.DeleteFunc(slices.Clone(fams), func(f string) bool { return !credited[normalise(f)] })
			}
			if len(fams) == 0 {
				return fmt.Errorf("%w: %s, %d character(s)", ErrUnownedNote, path, len(text))
			}
			for _, f := range fams {
				f = normalise(f)
				if count[f] == nil {
					count[f] = map[string]bool{}
				}
				count[f][text] = true
			}
		}
		if len(count) == 0 {
			p.add(path, "[]")
		}
		for f, ts := range count {
			p.add(path+"["+f+"]", strconv.Itoa(len(ts)))
		}
	}
	return nil
}

func (p *projector) walk(path, member string, v any) {
	switch x := v.(type) {
	case map[string]any:
		if len(x) == 0 {
			p.add(path, "{}")
		}
		for k, e := range x {
			p.walk(path+"."+k, k, e)
		}
	case []any:
		p.array(path, member, x)
	case json.Number:
		p.add(path, p.number(member, x))
	case string:
		p.add(path, p.text(member, x))
	case bool:
		p.add(path, strconv.FormatBool(x))
	default:
		p.add(path, "null")
	}
}

func (p *projector) array(path, member string, xs []any) {
	if len(xs) == 0 {
		p.add(path, "[]")
		return
	}
	if strs, ok := stringList(xs); ok {
		// A list of values is a set: families, codes, notes. It is stated
		// as a sorted JSON array, so no value can be mistaken for a
		// separator.
		slices.Sort(strs)
		p.add(path, string(invariant.Must(json.Marshal(strs)))) // a list of strings always encodes
		return
	}
	for i, e := range xs {
		p.walk(path+"["+p.key(i, e)+"]", member, e)
	}
}

func stringList(xs []any) ([]string, bool) {
	out := make([]string, 0, len(xs))
	for _, x := range xs {
		s, ok := x.(string)
		if !ok {
			return nil, false
		}
		out = append(out, s)
	}
	return out, true
}

func (p *projector) key(i int, e any) string {
	if o, ok := e.(map[string]any); ok {
		for _, k := range p.r.Keys {
			if s, ok := o[k].(string); ok {
				return normalise(s)
			}
		}
	}
	return strconv.Itoa(i)
}

func (p *projector) number(member string, n json.Number) string {
	f, err := n.Float64()
	if err != nil {
		return n.String()
	}
	if slices.Contains(p.r.Positions, member) {
		scale := math.Pow(10, float64(p.r.PositionDecimals))
		return strconv.FormatFloat(math.Round(f*scale)/scale, 'f', p.r.PositionDecimals, 64)
	}
	return strconv.FormatFloat(f, 'f', -1, 64)
}

func (p *projector) text(member, s string) string {
	if slices.Contains(p.r.Keys, member) || slices.Contains(p.r.Identifiers, member) {
		return normalise(s)
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t.UTC().Format(time.RFC3339Nano)
	}
	return s
}

func normalise(id string) string { return strings.ToLower(strings.TrimSpace(id)) }

// Diff states every difference between the expected and the projected facts,
// one line per fact, in name order; none means parity.
func Diff(want, got []Fact) []string {
	w, g := index(want), index(got)
	names := make([]string, 0, len(w)+len(g))
	for n := range w {
		names = append(names, n)
	}
	for n := range g {
		if _, ok := w[n]; !ok {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	var out []string
	for _, n := range names {
		wv, inW := w[n]
		gv, inG := g[n]
		switch {
		case !inG:
			out = append(out, fmt.Sprintf("missing %s: want %q", n, wv))
		case !inW:
			out = append(out, fmt.Sprintf("extra   %s: got %q", n, gv))
		case wv != gv:
			out = append(out, fmt.Sprintf("changed %s: want %q, got %q", n, wv, gv))
		}
	}
	return out
}

func index(fs []Fact) map[string]string {
	m := make(map[string]string, len(fs))
	for _, f := range fs {
		m[f.Name] = f.Value
	}
	return m
}
