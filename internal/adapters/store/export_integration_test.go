//go:build integration

package store

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/answers"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// HoldJunctionRead calls hold before each road's junction read of the
// background road read (WarmRoads, KeepRoads), so a test can hold that read
// part-way.
func (s *Store) HoldJunctionRead(hold func()) { s.landsRead = hold }

// StopsFolded reports what s last read of the stops' stored fold.
func StopsFolded(s *Store) bool { return s.facts.folded.Load() }

// PoisBigrams reports what s last read of the places' two-letter index.
func PoisBigrams(s *Store) bool { return s.facts.bigrams.Load() }

// PoiRef is poiRef: the answer's id of a place of interest.
func PoiRef(p string) string { return poiRef(p) }

// ForgetSchemaFacts makes s read the schema's facts again on its next read.
func ForgetSchemaFacts(s *Store) { s.facts.at.Store(0) }

// HoldingsKept reports what s last read of the families' holdings (#169).
func HoldingsKept(s *Store) bool { return s.facts.holdings.Load() }

// FeedingRows reads which families hold rows in each dataset as s answers
// it, each "dataset/family".
func FeedingRows(ctx context.Context, s *Store) ([]string, error) {
	items, err := s.readFeeding(ctx)
	out := make([]string, 0, len(items))
	for _, f := range items {
		out = append(out, string(f.dataset)+"/"+f.family)
	}
	return out, err
}

// FeedingTexts are the two reads of the families' holdings: from the rows
// and from control.family_holdings.
func FeedingTexts() (rows, holdings string) { return feedingRead.SQL, feedingHoldings.SQL }

// WithWarm replaces the warm-up of a trial read.
func (s *Store) WithWarm(f func(context.Context) (Warmth, error)) *Store { s.warm = f; return s }

// OnSlotWait calls wait each time a read found every slot of the shared
// budget held, before it pauses to try again: a test that releases a slot
// only then knows the read has waited for it.
func (s *Store) OnSlotWait(wait func()) *Store {
	sleep := s.pace.sleep
	s.pace.sleep = func(ctx context.Context, d time.Duration) error {
		wait()
		return sleep(ctx, d)
	}
	return s
}

// RanReads counts the named statements this process has run.
func RanReads() int { return len(ranList()) }

// JamShaped is whether a traffic message (aliased e) is a jam by its type.
const JamShaped = jamShaped

// PreparableReads counts the statements that ran which c's database can
// prepare: a twin over a newer release's object, run by a test on a
// private copy that carries it, is skipped by the warm-up here.
func PreparableReads(ctx context.Context, c *pgx.Conn) (int, error) {
	n := 0
	for _, st := range ranList() {
		if _, err := c.Prepare(ctx, "", st.SQL); err == nil {
			n++
		} else if _, server := errors.AsType[*pgconn.PgError](err); !server {
			return n, err
		}
	}
	return n, nil
}

// PrepareOne is prepareAll of one statement of the given text.
func PrepareOne(ctx context.Context, c *pgx.Conn, sql string) error {
	return prepareAll(ctx, c, []stmt{{Name: "api_warm_probe", SQL: sql}}, slog.Default())
}

// PrepareLogged prepares one statement, name and sql, on c the way a new
// connection prepares the hot statements, its refusal logged with log.
func PrepareLogged(ctx context.Context, c *pgx.Conn, name, sql string, log *slog.Logger) error {
	return prepareAll(ctx, c, []stmt{{Name: name, SQL: sql}}, log)
}

// RoadStatusAt and MotorwayAt read q at its own limit, as no keeper does:
// what a kept read cut to that limit must answer.
func (s *Store) RoadStatusAt(ctx context.Context, q roads.RoadStatusQuery) (roads.RoadStatusRead, error) {
	return s.roadStatusAt(ctx, q)
}

func (s *Store) MotorwayAt(ctx context.Context, q roads.MotorwayQuery) (roads.MotorwayRead, error) {
	return s.motorwayAt(ctx, q)
}

// WithReferenceVersions keeps the reference fingerprints of the versions read
// for ttl while their probe stays (db.reference_versions_ttl).
func (s *Store) WithReferenceVersions(ttl time.Duration) *Store { s.refs.ttl = ttl; return s }

// AgeProvenanceSnapshots makes every language's provenance snapshot of s
// older by d, as the clock moving on would.
func AgeProvenanceSnapshots(s *Store, d time.Duration) {
	s.provSnap.mu.Lock()
	defer s.provSnap.mu.Unlock()
	for _, sn := range s.provSnap.byLang {
		sn.mu.Lock()
		sn.at = sn.at.Add(-d)
		sn.mu.Unlock()
	}
}

// AgeStatusMemos makes every data-status read the memos of s keep
// (db.provenance_status_ttl) older by d, as the clock moving on would.
func AgeStatusMemos(s *Store, d time.Duration) {
	h := s.freshHeld
	h.mu.Lock()
	for f, e := range h.byFamily {
		e.at = e.at.Add(-d)
		h.byFamily[f] = e
	}
	h.lastAt = h.lastAt.Add(-d)
	h.mu.Unlock()
	ageMemo(&s.sourcesMemo, d)
}

// ageMemo makes every read m keeps older by d.
func ageMemo[V any](m *statusMemo[V], d time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for k, e := range m.byKey {
		e.at = e.at.Add(-d)
		m.byKey[k] = e
	}
}

// RenewProvenance is one step of KeepProvenance.
func RenewProvenance(ctx context.Context, s *Store) error { return s.renewProvenance(ctx) }

// ReadVersions reads the versions with the newest register fingerprint, not the
// one answers are tagged with (registerMoved).
func ReadVersions(ctx context.Context, s *Store) (provenance.Versions, error) {
	r, err := s.readFreshnessVersions(ctx)
	return r.vs, err
}

// RefreshRegister is one background read of the register, as KeepRegister
// runs it.
func RefreshRegister(ctx context.Context, s *Store) error {
	return errors.Join(s.refreshRegister(ctx), s.refreshRowKinds(ctx))
}

// PunctualityOfArea is the punctuality of the Land of the area $1 alone.
func PunctualityOfArea() string { return punctualityOfArea }

// PunctualityOfKreis is PunctualityOfArea narrowed to the Kreis $1.
func PunctualityOfKreis() string { return kreisOfArea(punctualityOfArea) }

// PunctualityDefinition is the area punctuality statement the API ran
// before the snapshot (#507), current or previous window, for the area $1
// and the families $2 (punctuality_definition_test.go).
func PunctualityDefinition(area string, previous bool) string { return punctualityOf(area, previous) }

// OpaqueRead is a statement opaque rewrote: as sent, as written, and the
// types it declares.
type OpaqueRead struct {
	Sent, SQL string
	Types     []string
}

// OpaqueReads lists every statement opaque rewrote when the package loaded.
func OpaqueReads() []OpaqueRead {
	opaqueMu.Lock()
	defer opaqueMu.Unlock()
	out := make([]OpaqueRead, 0, len(opaqueReads))
	for sent, r := range opaqueReads {
		out = append(out, OpaqueRead{Sent: sent, SQL: r.SQL, Types: r.Types})
	}
	return out
}

// NamedRead is a named statement of the store: its name, text and types.
type NamedRead struct {
	Name, SQL string
	Types     []string
}

// NamedReads lists every named statement of the store, by name.
func NamedReads() []NamedRead {
	out := []NamedRead{}
	for _, s := range namedList() {
		out = append(out, NamedRead(s))
	}
	return out
}

// takesNames is whether the last parameter of the named statement is the
// names the sources are answered by (Store.sourceNames), the only jsonb
// parameter, and how many parameters it has.
func takesNames(name string) (bool, int) {
	n := namesTakers()[name]
	return n > 0, n
}

// namesTakers are the statements that take the names, each by the count of
// its parameters: listed once, for a test asks for every case it runs.
var namesTakers = sync.OnceValue(func() map[string]int {
	out := map[string]int{}
	for _, s := range namedList() {
		if n := len(s.Types); n > 0 && s.Types[n-1] == "jsonb" {
			out[s.Name] = n
		}
	}
	return out
})

// WithNames are the arguments of a case of the named statement, with the
// sources' names behind them where it takes them and the case has none.
func WithNames(name string, args []any) []any {
	if takes, n := takesNames(name); takes && len(args) == n-1 {
		return append(slices.Clone(args), answers.Current().Names())
	}
	return args
}

// frozenParams are how many parameters the frozen statement of a named one
// has, where the named one takes, behind them, the sources the frozen one
// names in its text or looks for in its table.
var frozenParams = map[string]int{"api_road_forecast_near": 7, "api_road_stations_loaded": 1, "api_motorway_measured": 3, "api_motorway_webcams": 4, "api_road_status_planned": 13, "api_lorry_place_city": 6,
	"api_parking_near": 12, "api_parking_near_own": 12, "api_parking_near_share_alike": 12, "api_parking_road": 13, "api_parking_circles": 9,
	"api_motorway_plans_now": 4, "api_motorways": 6, "api_motorways_live_land": 6, "api_charging_places_near": 17,
	"api_poi_match": 8, "api_poi_match_bigrams": 8}

// behindFrozen are how many columns a named statement answers behind those of
// its frozen one: what the store keeps for its next read, no part of an answer,
// and what a place beside a car park is told by since it may have no name (its
// operator, brand, street and facts), and who states the asked terms of a
// charging place.
var behindFrozen = map[string]int{"api_road_status_autobahn": 1, "api_parking_nearby_osm": 4, "api_charging_places_near": 1}

// asFrozen are the rows of the named statement without the columns its frozen
// one has not.
func asFrozen(name string, rows []string) []string {
	for range behindFrozen[name] {
		for i, r := range rows {
			rows[i] = r[:strings.LastIndex(r, "\x1f")]
		}
	}
	return rows
}

// unknownToPlatform are the tests, by name, that answer from sources the
// platform never knew.
var unknownToPlatform sync.Map

// UnknownToThePlatform says that t and its subtests register a source the
// platform never knew, or rows it never listed (a place without a name, a
// works two sources number alike, one announced in words), or state how one is
// answered or dated otherwise than it did:
// the frozen statements name their sources in their text and their register
// reads no facts of a source, so there is nothing to compare; t asserts the
// rows itself.
func UnknownToThePlatform(t testing.TB) {
	unknownToPlatform.Store(t.Name(), true)
	t.Cleanup(func() { unknownToPlatform.Delete(t.Name()) })
}

func isUnknownToPlatform(t testing.TB) bool {
	parent, _, _ := strings.Cut(t.Name(), "/")
	_, ok := unknownToPlatform.Load(parent)
	return ok
}

// withoutNames are the arguments of the named statement as the frozen one it
// replaced takes them: that one has the names as text of its own.
func withoutNames(name string, args []any) []any {
	if n := frozenParams[name]; n > 0 && len(args) > n {
		return args[:n]
	}
	if takes, n := takesNames(name); takes && len(args) == n {
		return args[:n-1]
	}
	return args
}

// FrozenArgs are the arguments of a case of the named statement as the frozen
// one it replaced takes them.
func FrozenArgs(name string, args []any) []any { return withoutNames(name, args) }

// RunNamed runs sql as a named statement of the store called name, on tx.
func RunNamed(ctx context.Context, tx pgx.Tx, name, sql string) error {
	rows, err := run(ctx, tx, stmt{Name: name, SQL: sql}, nil...)
	if err == nil {
		rows.Close()
		err = rows.Err()
	}
	return err
}

// ParityMiss is a named statement that answered other rows than the view
// statement it replaced, with the same arguments, in the same transaction.
type ParityMiss struct {
	Name, Plan string
	Args       []any
	Got, Want  []string
}

var (
	parityMu     sync.Mutex
	parityMisses []ParityMiss
	parityRuns   = map[string]int{}
	parityRows   = map[string]int{}
)

// ParityResults are the misses, the runs and the rows compared per statement of every named
// statement the tests ran, each beside its frozen view statement.
func ParityResults() ([]ParityMiss, map[string]int, map[string]int) {
	parityMu.Lock()
	defer parityMu.Unlock()
	return slices.Clone(parityMisses), maps.Clone(parityRuns), maps.Clone(parityRows)
}

// parityCheck is a named statement a test ran, with its arguments and the
// key's own-audience setting, kept to be compared with its view statement
// after the tests (ReplayParity), outside the test's request budget.
type parityCheck struct {
	name, sql, legacy string
	args              []any
	own               string
	// url is the request connection's connection string: the database (a
	// test's private copy among them) and the role the read ran as, on a
	// dialer of its own (not a test's faulty one).
	url string
}

var (
	parityChecks []parityCheck
	parityKeys   = map[string]bool{}
)

// testKey carries, in a test's context, the test the reads under it belong to.
type testKey struct{}

// WithTest is ctx carrying t: a named statement read under it is compared
// with its view statement in a cleanup of t, registered at the read, so
// after the test's body but before the cleanups registered earlier (the
// rows the test planted before the read are still there; t.Cleanup is
// last in, first out).
func WithTest(ctx context.Context, t testing.TB) context.Context {
	return context.WithValue(ctx, testKey{}, t)
}

// batchKey carries, in a test's context, the batch its reads' checks join.
type batchKey struct{}

// parityBatch is the checks of reads under one WithBatch context.
type parityBatch struct {
	mu     sync.Mutex
	checks []parityCheck
}

// batchReplays is how many of a batch's checks replay side by side, each on
// a connection of its own.
const batchReplays = 4

// WithBatch is ctx carrying t, for a test that reads many statements after
// planting its rows: the checks of the reads under it are compared side by
// side, batchReplays at a time, in one cleanup of t registered now, so
// before the cleanups registered earlier (the rows planted before this
// call are still there). A read under it must come after every row it
// reads is planted and before t plants rows of another database.
func WithBatch(ctx context.Context, t testing.TB) context.Context {
	b := &parityBatch{}
	t.Cleanup(func() {
		b.mu.Lock()
		checks := slices.Clone(b.checks)
		b.mu.Unlock()
		next := make(chan parityCheck)
		var wg sync.WaitGroup
		for range batchReplays {
			wg.Go(func() {
				for c := range next {
					replayInTest(ctx, t, c)
				}
			})
		}
		for _, c := range checks {
			next <- c
		}
		close(next)
		wg.Wait()
	})
	return context.WithValue(WithTest(ctx, t), batchKey{}, b)
}

// replayBound is the ceiling on one check's replay: three reads, outside
// the request's budget.
const replayBound = time.Minute

// replayInTest compares c in t's cleanup, under a bound of its own (the
// request's context has ended by then): a miss fails t.
func replayInTest(ctx context.Context, t testing.TB, c parityCheck) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), replayBound)
	defer cancel()
	conn, err := pgx.Connect(ctx, c.url)
	if err != nil {
		t.Errorf("parity %s: connect: %v", c.name, err)
		return
	}
	defer func() { _ = conn.Close(context.WithoutCancel(ctx)) }()
	if err := replay(ctx, conn, c, func(m ParityMiss) {
		t.Errorf("parity %s (%s) %v:\n got %q\nwant %q", m.Name, m.Plan, m.Args, m.Got, m.Want)
	}); err != nil {
		t.Errorf("parity %s: the replay failed: %v", c.name, err)
	}
}

// parity turns on the parity of the named statements against the frozen
// view statements they replaced (-args -parity): a verification set of its
// own, as the benchmark set and internal/perf are, run by CI as a step of
// its own until the views are dropped. Without it no read is compared and
// no test pays for the comparison.
var parity = flag.Bool("parity", false, "compare every named statement with the frozen view statement it replaced")

// noPlatformRead are the named statements the platform has no statement
// of, so none to compare with, each with its reason.
var noPlatformRead = map[string]string{
	"api_station_towns":               "the stations DB's register holds in the towns a bare name may be, by rank and the towns' size; the platform took a stop of the name instead, and the outcome is asserted on its own (TestABareCityNameFindsItsMainStation)",
	"api_stations_of_dhid":            "the stations a town's bare name means, by their DHIDs; the platform read none for it, and the outcome is asserted on its own (TestABareCityNameFindsItsMainStation)",
	"api_stops_served":                "which stops have a call in the loaded timetable, as the station search orders by it; the platform asks it of one stop inside its resolver, and the outcome is asserted on its own (TestAStopsWholeNameStandsBeforeASmallTownsStation)",
	"api_town_near_each":              "the town of the nearest address of each situation of a page, as api_location_address chooses it; the platform names none beside a situation, and the outcome is asserted on its own (TestTheMunicipalityNearEachPoint)",
	"api_municipality_near_each":      "the municipality of each situation of a page, by the rule of api_location_gemeinde; the platform names none beside a situation, and the outcome is asserted on its own (TestTheMunicipalityNearEachPoint)",
	"api_parking_site_points":         "where the sites of some sources lie, which spares a list the read of them where none is near; the platform read them every time, and the outcome is asserted on its own (TestThePlacesOfSitesAreThoseAListGives)",
	"api_place_junction_of_names":     "the junction that bears another form of the name asked; the platform knew one form alone, and the outcome is asserted on its own (TestAJunctionIsFoundByEitherFormOfItsName)",
	"api_place_stop_of_names":         "the stop that bears the words asked in another order; the platform knew one order alone, and the outcome is asserted on its own (TestAStopIsFoundWithItsTownBehind)",
	"api_train_kinds":                 "how the railway's stored boards name a train by its number; the platform's boards name no kind the timetable lacks, and the outcome is asserted on its own (TestTrainKindsAreReadOffEveryStoredBoard)",
	"api_area_situations_sweeps":      "api_area_situations with the motorway rows of the roads the kept sweeps name near the point alone; its rows are asserted equal to that statement's (TestTheSituationsNearAreTheSameFromTheKeptSweeps), which is compared with its view statement",
	"api_area_messages_sweeps":        "api_area_messages with the motorway rows of the roads the kept sweeps name near the point alone; its rows are asserted equal to that statement's (TestTheSituationsNearAreTheSameFromTheKeptSweeps), which is compared with its view statement",
	"api_sweep_places":                "where the rows of the newest motorway sweeps lie, the API's own list that narrows its reads near a point; what it narrows is asserted equal without it (TestTheSituationsNearAreTheSameFromTheKeptSweeps)",
	"api_open_alert_names":            "the stops and lines the service alerts in force name, the API's own list that spares the reads of stops none names; the alerts are asserted equal without it (TestTheStationAlertsAreTheSameFromTheKeptNames)",
	"api_family_rulings":              "what the source rules say of each family, kept for the statements that ask them; asserted equal to the rules (TestTheKeptRulingsAreTheRules)",
	"api_register_unlisted":           "the API's own check of its register: the sources that fill the places and are missing from the list of sources; the platform has no such check, its outcome is asserted on its own (TestAPlacesSourceMissingFromTheListCostsItsFactsAlone)",
	"api_location_address_source":     "which source fills the addresses, asked by the API alone to call a description partial when that source is not permitted; its outcome is asserted on its own (TestAPlacesSourceMissingFromTheListCostsItsFactsAlone)",
	"api_recommendation_ids":          "the stored ids behind a recommendation's public id, which is the API's own; the platform gives no recommendation by id, and the outcome is asserted on its own (TestASwitchedStrategyIsARecommendation)",
	"api_national_roads":              "the national road situations by kind and Land, an Autobahn GmbH situation's section copies counted once by their site key (which the view does not carry) and on the motorways only the families of roads.national_motorway_families, as the platform's national read counted them; its rows differ from the view's by design and are asserted on their own (TestNationalReadsEveryDomainsPart, TestTheNationalCountsFoldTheAutobahnSectionCopies)",
	"api_national_parking":            "the national parking sites by kind of the platform's own parking table alone, the share-alike databases and the SID-only sites never aggregated, the lorry parks of every family that writes parking rows counted (the view carries other tables and fewer families); its rows differ from the view's by design and are asserted on their own (TestNationalReadsEveryDomainsPart, TestTheNationalPictureNeverReadsTheGatedParkingTables)",
	"api_line_colours":                "the line colours of a board's trips (their routes' colour and text colour), read beside the board for the answered rows; the platform's boards read no colour, so no platform statement states them",
	"api_provenance_static":           "the register half of api_provenance (db.provenance_snapshot_ttl): every family's attribution and notes without the data status; joined with api_provenance_fresh it answers api_provenance's rows (TestTheSplitProvenanceReadAnswersAsTheOneStatement), and api_provenance is compared with its view statement",
	"api_provenance_fresh":            "the data status half of api_provenance (db.provenance_snapshot_ttl): the data status of the families asked; joined with api_provenance_static it answers api_provenance's rows (TestTheSplitProvenanceReadAnswersAsTheOneStatement), and api_provenance is compared with its view statement",
	"api_town_slugs":                  "the stored page slug of the Gemeinden the fuel board and its summary name, by their keys; the platform links a place by the slug it renders with its page, never reading slugs for a list of keys",
	"api_gemeinde_by_ags":             "a read the site's pages added in this API (a Gemeinde by its official key, as the platform's GEMEINDE_BY_AGS_SQL reads it, not through a view); its rows are asserted equal to the platform's statement's (TestAGemeindeIsReadByItsKeyAsThePlatformReadsIt)",
	"api_fuel_slug_former":            "a read the site's pages added in this API (what an earlier fuel page slug names now, the present slug alone); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestAFormerFuelSlugNamesThePresentOneOfAnOpenStationWithAnAddressAsThePageListDoes)",
	"api_fuel_withdrawn":              "a read the site's pages added in this API (the last facts of a filling station its source lists no more, for its own page); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestAWithdrawnFuelStationGivesItsLastFactsAlone)",
	"api_fuel_slug_owner":             "a read the site's pages added in this API (the filling station a fuel page slug names); it replaced no view statement, so there is none to compare with; its rows are asserted equal to the platform's page read's (TestAFuelPageSlugNamesThePlatformsStation)",
	"api_poi_by_key":                  "a read the site's pages added in this API (a place of interest picked by its key, as the platform's pick reads it, POI_BY_ID_SQL, through a view api_reader does not read); its rows are asserted equal to the platform's statement's (TestAPoiIsPickedByItsKeyAsThePlatformPicksIt)",
	"api_fuel_summary":                "the national fuel summary the site's fuel board shows, as the platform's fuel tile reads it, but its cheapest station's town is the Gemeinden the station stores (as the board's are) and it adds the station's Land, so its rows differ from the platform's statement by design; its rows are asserted on their own (TestFuelSummaryReadsTheTilesFigures)",
	"api_spot_candidates":             "a read the site's \"use my location\" added in this API (locateSpot: the nearest objects with a page of each kind around one position, the platform's spot statement spelt over the base tables); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestSpotCandidatesReadEachKindOnItsRules)",
	"api_bound_value_log":             "the API's own read of the reader session's two bound-value log limits, which locateSpot is served under (health.Unlogged); it answers no question (TestTheReaderLogsNoBoundValue)",
	"api_schema_facts":                "the API's own read of the database's schema, of which reads it takes (stops.search_fold); it answers no question",
	"api_register_differences":        "the API's own check of the terms a source's facts and its register row state differently, for its log; it answers no question",
	"api_register_rows":               "the API's own read of which tables hold rows of a source, so that a new source is read by its rows (TestASourceNobodyKnowsAnswersByItsRowAlone); the platform holds that in its code",
	"api_source_legal":                "the legal details of the list of sources (publisher, licence text, conditions), new in this API; the platform lists none, and its rows are asserted on their own",
	"api_source_answers":              "the API's own read of how the sources are answered, as the database states it (TestTheRegisterAnswersTheOlderSourcesAsItsValuesState); the platform holds that in its code",
	"api_register_probe":              "the API's own probe of the row versions its register cache is read from; it answers no question",
	"api_provenance_static_probe":     "the API's own probe of the row versions the register half of its provenance (api_provenance_static) is read from; it answers no question",
	"api_charging_feed_register":      "the platform holds the charging feed register as code, not as a table it reads",
	"api_stop_surveys":                "the platform's stations card reads the step-free surveys by stop DHID on their table, with no view in between (BFRK_AT_STOPS_SQL); its rows are asserted on their own (TestStopSurveysReadTheOpenRowsOfTheStops)",
	"api_stations_by_ids":             "api_station_by_id for a list of stops (the stop boards' facilities), its text built from it; its rows are asserted equal to it stop by stop (TestAListOfStopsReadsEachStopAsTheReadOfOne), and api_station_by_id is compared with its view statement",
	"api_stops_facilities":            "api_station_facilities for a list of stops (the stop boards' facilities), its text built from it; its rows are asserted equal to it stop by stop (TestAListOfStopsReadsEachStopAsTheReadOfOne), and api_station_facilities is compared with its view statement",
	"api_stop_stations":               "the platform's route lists a station page's stops from the page, not the station pages around a stop; its rows are asserted on their own (TestStopStationIsTheStationThatListsIt)",
	"api_state_events_english":        "the platform names a Land's events in German only; the English names are the API's own (lang=en)",
	"api_address_objects":             "the platform reads what is mapped at an address in its own two OpenStreetMap statements, not through a view; its rows are asserted on their own (TestAnAddressFoldsOneDoorAndNamesWhatIsMappedAtIt)",
	"api_address_nearest_door":        "the platform reads what is mapped at an address in its own two OpenStreetMap statements, not through a view; its rows are asserted on their own (TestAnAddressFoldsOneDoorAndNamesWhatIsMappedAtIt)",
	"api_postcode_centre":             "the platform reads a typed postcode from the addresses that carry it in its own OpenStreetMap statement, not through a view (#364); its rows are asserted on their own (TestPostcodesAreReadFromTheAddressesThatCarryThem)",
	"api_postcode_town":               "the platform names a postcode's town by its nearest Gemeinde in its own statement, not through a view (#364); its rows are asserted on their own (TestPostcodesAreReadFromTheAddressesThatCarryThem)",
	"api_district_by_geoname":         "the platform resolves a picked district by its GeoNames id in its own place-pick statement, not through a view (#385); its rows are asserted on their own (TestPlacesReadACityDistrictByItsGeonameID)",
	"api_feeding_holdings":            "the platform reads each dataset's families from its rows, never from the holdings viafrei-database keeps (0363, #169); its rows are asserted equal to api_feeding's (TestTheHoldingsCreditAsTheRowsDo)",
	"api_parking_nearest_charging":    "the platform's place page names the charging site nearest a car park in its own statement over the charging sites, with no view in between; its rows are asserted on their own (TestParkingAroundReadsTheNearestCharging)",
	"api_parking_road_scope":          "the platform counts no road's parking scope; the count is the API's own (#319), its rows asserted equal to the road list's own over every page (TestARoadsParkingScopeCountsWhatTheListKeeps)",
	"api_ops_statement_counters":      "the API's own read of the statement statistics of its own statements (#340); it answers no question, its rows are asserted equal to the statistics' own (TestTheStatementStatisticsAreTheDatabases)",
	"api_ops_relation_sizes":          "the API's own read of the size of the relations its plans scan (#340); it answers no question, its rows are asserted on their own (TestTheStatementStatisticsAreTheDatabases)",
	"api_location_land_area":          "the platform judges the Land and abroad from gazetteer points and an address scan; the Land areas' read is the API's own (#299), its rows asserted on their own (TestTheLandAndAbroadAreReadFromTheLandAreas)",
	"api_affected_records":            "a read the site's pages added in this API (each affected station's register slug and name); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestAffectedStationsAreRankedByWhatAffectsThem)",
	"api_stations_near_named":         "a read the site's pages added in this API (the second slug rule: the nearest register station within 400 m that names the same station); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestStationRecordAndAlerts)",
	"api_catalogue_charging":          "a read the site's pages added in this API (the charging pages of the catalogue); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestChargingKeepsTheSourceRules, TestCatalogueStatesRoadsPlacesChargingRead)",
	"api_catalogue_fuel":              "a read the site's sitemaps added in this API (the fuel pages of the catalogue); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestCatalogueFuelPagesArePagedBySlug)",
	"api_catalogue_stop_stations":     "a read the site's sitemaps added in this API (the stop pages around every station page, stopStations asked of each); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestCatalogueStopPagesAreTheStationPagesStops)",
	"api_catalogue_exits":             "a read the site's pages added in this API (the exit pages of the catalogue); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestExitsAreListedByTheirLastSeenDay)",
	"api_charging_site_towns":         "the platform reads a charging page's town candidates in nearestGemeinden (GEMEINDE_NEAREST_SQL), which the page joins to the place slugs in code; this statement reads both at once under the gazetteer's family, so its rows are asserted on their own (TestAChargingSitesPageReadsItsTownCandidatesAndNearestJunction)",
	"api_charging_site_exit":          "the platform reads a charging page's nearest junction over its motorway points view (ENERGY_EXIT_SQL), which api_reader does not read; the view's test is inlined and the list's family gates it, its rows asserted on their own (TestAChargingSitesPageReadsItsTownCandidatesAndNearestJunction)",
	"api_map_towns":                   "a read the site's maps added in this API (the platform's map context reads every Gemeinde into a national cache and cuts frames in code; the API reads the frame or the floor asked); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestTheMapsTownsAreTheGazetteersGemeindenLargestFirst)",
	"api_map_towns_in":                "the box half of api_map_towns, a statement of its own so each keeps one plan; its rows are asserted on their own (TestTheMapsTownsAreTheGazetteersGemeindenLargestFirst)",
	"api_translation_read":            "a read the site's languages added in this API (the platform translates in its page builder and reads the cache there); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestTheTranslationReadAnswersTheCache)",
	"api_new_messages":                "a read the site's languages added in this API (the new messages to translate before an answer shows them, #105); it answers no question and replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestTheNewMessagesAreThoseAnAnswerWouldList)",
	"api_street_near_each":            "the platform's road card reads a message's nearest street (STREET_NEAR_EACH_SQL) through its live view of the open addresses, which this statement spells over the base table; its rows are asserted on their own (TestTheNearestStreetOfEachPointIsRead)",
	"api_names_near":                  "a read the background translation added in this API (the streets and quarters a text names near its point, #551); it answers no question and replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestTheNamesNearAPointAreRead)",
	"api_catalogue_places":            "a read the site's pages added in this API (the place pages of the catalogue); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestPlacesComeLargestFirstAboveTheirFloor, TestPlacesKeepTheirRuleAndTheSourceRules)",
	"api_catalogue_roads":             "a read the site's pages added in this API (the road pages of the catalogue); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestRoadsKeepTheirRuleAndTheSourceRules, TestTheRoadListChangesWithTheClockAlone)",
	"api_index_towns":                 "a read of the energy index this API adds (every charging place and filling station with its town, read off the request path); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestATownIsAnsweredFromTheEnergyIndex)",
	"api_index_charging_pages":        "as api_index_towns: the places of the newest charging site list, in its order",
	"api_index_charging_sites":        "as api_index_towns: the open public charging records of one source",
	"api_index_charging_points":       "as api_index_towns: the points of one source, with what they are chosen, ordered and compared by",
	"api_index_fuel_stations":         "as api_index_towns: the open filling stations",
	"api_index_families":              "as api_index_towns: which sources' rows of the index a key may be answered from",
	"api_charging_of":                 "api_charging_near's own text for the sites chosen from the energy index in place of those around a position; the platform has no such read, and its rows are asserted on their own (TestATownIsAnsweredFromTheEnergyIndex)",
	"api_fuel_of":                     "api_fuel_near's own text for the stations chosen from the energy index in place of those around a position; the platform has no such read, and its rows are asserted on their own (TestATownIsAnsweredFromTheEnergyIndex)",
	"api_roads_lasting":               "a read the site's road pages added in this API (the points of the federal and Land roads, by which the lasting ones are told); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestTheLastingRoadsAreListedWhateverTheirSituations)",
	"api_road_facts_points":           "a read the site's road pages added in this API (the points of one road); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestTheFactsOfARoadAreReadAtItsPoints)",
	"api_roads_messages":              "a read the site's road pages added in this API (the stored messages of the federal and Land roads, by which the lasting ones are told); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestTheLastingRoadsAreListedWhateverTheirSituations)",
	"api_road_facts_messages":         "a read the site's road pages added in this API (the stored messages on one road); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestTheFactsOfARoadAreReadAtItsPoints)",
	"api_road_facts_kinds":            "a read the site's road pages added in this API (whether a source has filling stations, charging sites or car parks at all); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestTheFactsOfARoadAreReadAtItsPoints)",
	"api_road_facts_objects":          "a read the site's road pages added in this API (what lies at the points of one road); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestTheFactsOfARoadAreReadAtItsPoints)",
	"api_catalogue_states_tick":       "a read the site's pages added in this API (the Land pages' tick of the catalogue); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestCatalogueStatesRoadsPlacesChargingRead)",
	"api_catalogue_stations":          "a read the site's pages added in this API (the station pages of the catalogue); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestCatalogueStationsArePagedBySlug, TestStationsKeepTheSourceRules)",
	"api_board_arrivals":              "a read the site's pages added in this API (the arrivals board of a station, #350); the platform's departure relation states a call's arrival but not whether a passenger may leave the train there, so no view statement answers it; its rows are asserted on their own (TestArrivalsAreTheTripsArrivingFromElsewhere)",
	"api_closed_station":              "a read the site's pages added in this API (the last record of a station the register lists no more, and when it closed, which its page answers in the wait); the platform tells a closed station from no station nowhere, so there is none to compare with; its rows are asserted on their own (TestAClosedStationSaysWhenItClosedToWhoReadItOpen)",
	"api_former_place":                "a read the site's pages added in this API (the last row of a Gemeinde the gazetteer lists no more, and when it closed); the platform has none, so there is none to compare with; its rows are asserted on their own (TestAPlaceTheGazetteerListsNoMoreIsReadByItsSlug)",
	"api_city_work_roads":             "a read the site's pages added in this API (the roads the city roadworks name, by which a road exists); the platform has none, so there is none to compare with; its rows are asserted on their own (TestARoadIsHeldByACityRoadwork, TestTheListAndTheCountsTellAWorkOnce)",
	"api_road_works":                  "a read the site's pages added in this API (the open city roadworks on a numbered road); the platform reads them by a point alone, so there is none to compare with; its rows are asserted on their own (TestTheRoadworksOnARoadAreRead, TestAMessageTellsARoadworkByTheRuleOfAPlacesList)",
	"api_road_held":                   "a read the site's pages added in this API (whether a road exists, by the list and the stored messages its facts are read from); the platform has none, so there is none to compare with; its rows are asserted on their own (TestARoadIsHeldByTheListOrByAMessage)",
	"api_charging_slug_former":        "a read the site's pages added in this API (the place record a retired charging page slug named, and when its site was closed); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestARetiredChargingSlugNamesItsSiteOnlyWhereItMayBeRead)",
	"api_station_of_slug":             "a read the site's pages added in this API (the station a station page slug names, now or before a rename); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestStationRecordAndAlerts)",
	"api_motorway_warnings":           "a read the site's pages added in this API (the weather warnings whose area holds a point of a motorway); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestTheWeatherCardReadsTheWarningsOnTheRoad)",
	"api_speed_official_place":        "a read the site's place pages added in this API (the official list within the ring and the Gemeinde's unlocated rows, as the platform's place page reads it, SPEED_AT_PLACE_SQL); the frozen view carries no row without a location, so there is none to compare with; its rows are asserted on their own (TestAPlacePageReadsItsGemeindesUnlocatedRows)",
	"api_speed_official_along":        "a read the site's pages added in this API (the official speed-camera list within 500 m of a motorway's line, as the site's speed card along a road reads it); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestSpeedAlongReadsTheCorridorOfTheLine)",
	"api_speed_osm_along":             "a read the site's pages added in this API (OpenStreetMap's speed cameras within 500 m of a motorway's line, under the official lists' regional cut); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestSpeedAlongReadsTheCorridorOfTheLine)",
	"api_road_page":                   "a read the site's pages added in this API (one Bundesstraße's or Land's road's readings, as the platform's ROAD_PAGE_SQL reads them over the live view, here on the base table under the key's families, with the Gemeinde's stored slug beside); its rows are asserted equal to the platform's statement's (TestRoadSituationsReadAsThePlatformReads)",
	"api_motorway_fuel":               "a read the site's pages added in this API (the filling stations around a motorway's service areas and junctions, as the platform's MOTORWAY_FUEL_SQL reads them over the live views, here on the base tables under the key's families); its rows are asserted equal to the platform's statement's (TestMotorwayFuelReadsAsThePlatformReads)",
	"api_parking_osm_near":            "OpenStreetMap's car parks around a position for every group, with what states who may park there, where the platform's read left out all but the public ones; its rows are asserted on their own (TestParkingAroundReadsTheToolsStatements, TestTheCarParkRuleInSQLIsTheDomains)",
	"api_motorway_car_parks":          "a read the site's pages added in this API (OpenStreetMap's car parks at each junction of a motorway, as the site's motorway page lists them); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestCarParksAlongReadsTheNearestAtEachJunction)",
	"api_place_poi_anywhere_one":      "api_place_poi_anywhere for a text of one letter, the same question asked of an index that holds so short a text; the places it finds and their order are asserted equal to that statement's (TestAShortTextFindsWhatEveryTextDoes)",
	"api_place_poi_anywhere_two":      "api_place_poi_anywhere for a text of two letters, the same question asked of an index that holds so short a text; the places it finds and their order are asserted equal to that statement's (TestAShortTextFindsWhatEveryTextDoes)",
	"api_place_poi_near_one":          "api_place_poi_near for a text of one letter, the same question asked of an index that holds so short a text; the places it finds and their order are asserted equal to that statement's (TestAShortTextFindsWhatEveryTextDoes)",
	"api_place_poi_near_two":          "api_place_poi_near for a text of two letters, the same question asked of an index that holds so short a text; the places it finds and their order are asserted equal to that statement's (TestAShortTextFindsWhatEveryTextDoes)",
	"api_place_facts":                 "a read the site's pages added in this API (what the OpenStreetMap places an answer names state of themselves, by their keys); it replaced no view statement, so there is none to compare with; its rows are asserted from a seed (TestEveryReadOfAPlaceReadsItsFacts)",
	"api_near_streets":                "a read the site's pages added in this API (the nearest named street of a car park without a name); it replaced no view statement, so there is none to compare with; its rows are asserted from a seed (TestCarParksWithoutAName)",
	"api_charging_corridor":           "a read the site's pages added in this API (the charging search's site read with its circle replaced by a motorway's corridor, as the site's motorway page reads it); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestChargingCorridorReadsTheNearestSitesOfEachPoint)",
	"api_road_forecast_checked":       "a read the site's pages added in this API (whether the road-weather forecast is offered, when no station along a motorway is read); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestTheRoadWeatherReadsTheStationsAlongTheRoad)",
	"api_motorway_road_weather":       "a read the site's pages added in this API (the road-weather stations along a motorway with their forecast hours); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestTheRoadWeatherReadsTheStationsAlongTheRoad)",
	"api_motorway_timeline":           "a read the site's pages added in this API (today's hours of a motorway's hourly jam ledger); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestTheTimelineReadsTodaysHoursOfTheRoad)",
	"api_charging_slug_owner":         "a read the site's pages added in this API (the place record a charging page slug names); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestAChargingPageSlugNamesItsPlacesRecord)",
	"api_parking_corridor_sites":      "the corridor read's sites alone, within a radius of a point when one is given (the exit page and the around block read no report of a site); a read added in this API, so there is no view statement to compare with; its rows are asserted beside the corridor read's (TestParkingFiltersAndRoadReadTheStoredKindAmenitiesAndCorridor)",
	"api_parking_corridor":            "a read the site's pages added in this API (a motorway's parking sites in its page's order and cut, the nearest a point of the line first, as the exit page reads them); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestParkingFiltersAndRoadReadTheStoredKindAmenitiesAndCorridor)",
	"api_motorway_exit_summary":       "a read the site's pages added in this API (a motorway's summary row as its exit page reads it: the sweep it was read at and its counts); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestMotorwayExitReadsTheRegisterAndTheLiveHalf)",
	"api_motorway_exit_held_listing":  "a read the site's pages added in this API (the closures and works the summary worker wrote beside a motorway's row at its sweep, which the exit page takes instead of asking again); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestMotorwayExitTakesTheListsHeldBesideTheSummary)",
	"api_motorway_exit_held_warnings": "a read the site's pages added in this API (the warnings the summary worker wrote beside a motorway's row at its sweep, which the exit page takes instead of asking again); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestMotorwayExitTakesTheListsHeldBesideTheSummary)",
	"api_autobahn_newest_tick":        "a read the site's pages added in this API (the road operator's newest sweep of any road in the half hour, which tells an exit page's quiet road from an unread one); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestMotorwayExitReadsTheRegisterAndTheLiveHalf)",
	"api_motorway_counts_now":         "a read added in this API (api_motorway_counts_every with the delay of each kind's first item, where the motorway summary is old or missing); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestMotorwaysAreCountedWithoutASummary)",
	"api_motorway_frame_ticks":        "a read added in this API (the roads with a reading at a past instant of the live map, and its newest); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestALiveMapFrameCountsEachRoadAtItsSweep)",
	"api_motorways_counted":           "a read added in this API (the roads the road operator lists, counted where the motorway summary is old or missing); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestMotorwaysAreCountedWithoutASummary)",
	"api_motorway_summary":            "a read the site's pages added in this API (each motorway's summary row (counts, worst delay, ends)); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestMotorwaysCarryTheirEndsAndTheSummarysCounts)",
	"api_now_jams_autobahn":           "a read the site's pages added in this API (Germany now's operator jams around the cities); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestNowReadsTheJamsAroundTheCities, TestJamsKeepTheSourceRules)",
	"api_now_jams_police":             "a read the site's pages added in this API (Germany now's police jam messages around the cities); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestNowReadsTheJamsAroundTheCities, TestJamsKeepTheSourceRules)",
	"api_now_junctions":               "a read the site's pages added in this API (Germany now's named junctions of the reports' motorways); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestNowReadsTheReportsInForce)",
	"api_area_punctuality_snapshot":   "an area's punctuality and its window before, read from the snapshot of every area's punctuality the platform computes once a minute (domains.transit_punctuality, #507), not from the frozen view; its rows are asserted equal to the area punctuality definition's at the snapshot's instant for every Land and Kreis, both windows (TestTheSnapshotAnswersAsTheDefinitionAtItsInstant)",
	"api_punctuality_snapshot_age":    "the API's own read of how old the areas' punctuality snapshot is (health, the punctuality_snapshot readiness detail); it answers no question (TestAStaleOrMissingSnapshotAnswersNoFigures)",
	"api_now_punctuality":             "a read the site's pages added in this API (Germany now's punctuality of every area); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestNowReadsThePunctualityOfEveryArea)",
	"api_now_report_places":           "a read the site's pages added in this API (Germany now's nearest named junction of each report); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestNowReadsTheReportsInForce)",
	"api_now_reports":                 "a read the site's pages added in this API (Germany now's reports in force); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestNowReadsTheReportsInForce, TestNowReadsThePublishersMessagesInForce, TestReportsKeepTheSourceRules)",
	"api_motorway_messages":           "a read the site's pages added in this API (the messages along a motorway, the platform's along read as the motorway page sends it); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestMotorwayMessagesReadTheCorridor)",
	"api_motorway_relay_munis":        "a read the site's pages added in this API (the municipalities the relay rule asks for around the relayed messages along a motorway); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestMotorwayMessagesReadTheCorridor)",
	"api_motorway_context":            "a read the site's pages added in this API (the border crossings and signed motorway detours along a motorway, the platform's road context along read as the motorway page sends it); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestMotorwayContextReadsAlongTheLine)",
	"api_motorway_lorry_sevas":        "a read the site's pages added in this API (the SEVAS lorry network along a motorway, the platform's lorry networks along read as the motorway page sends it, one ODbL database a statement); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestMotorwayLorryReadsEachNetworkAlongTheLine)",
	"api_motorway_lorry_ivm":          "a read the site's pages added in this API (the ivm lorry network along a motorway, the platform's lorry networks along read as the motorway page sends it, one ODbL database a statement); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestMotorwayLorryReadsEachNetworkAlongTheLine)",
	"api_motorway_standing_detours":   "a read the site's pages added in this API (the standing detours of a motorway in its Land's register, the platform's detours on roads read for one motorway as the motorway page sends it); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestMotorwayContextReadsAlongTheLine)",
	"api_feed_checks":                 "a read the site's pages added in this API (the police sources' last checks, cadences and pauses the police sight along a motorway is judged by); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestMotorwayMessagesReadTheCorridor)",
	"api_now_stations":                "a read the site's pages added in this API (Germany now's main stations' last half hour); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestNowReadsTheEightMainStations)",
	"api_state_motorways":             "a read the site's pages added in this API (a Land's motorways by their situations in force); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestALandCountsItsMotorwaysAndNamesEachSituationsLand)",
	"api_map_streets_place":           "a read the site's pages added in this API (the streets one map frame draws, as the platform's maps read them per zoom band); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestTheStreetsOfAFrameAreItsBandsClasses)",
	"api_map_streets_radius":          "a read the site's pages added in this API (the streets one map frame draws, as the platform's maps read them per zoom band); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestTheStreetsOfAFrameAreItsBandsClasses)",
	"api_map_streets_trunk":           "a read the site's pages added in this API (the streets one map frame draws, as the platform's maps read them per zoom band); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestTheStreetsOfAFrameAreItsBandsClasses)",
	"api_gemeinde_centroid":           "a read the site's pages added in this API (the centroid of a chosen Gemeinde the platform's motorway index lists the motorways around); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestAPositionIsJudgedByTheBoundaryAndTheNearestGemeinde)",
	"api_road_situations_stretch":     "a read the site's pages added in this API (the situations of a stretch of a motorway, each placed at its nearest junction, as the platform's motorway page reads a stretch between two exits); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestAStretchKeepsTheSituationsAtItsJunctions)",
	"api_road_messages_stretch":       "a read the site's pages added in this API (the messages lighting a stretch's lamp, as the platform's motorway page reads a stretch between two exits); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestAStretchKeepsTheSituationsAtItsJunctions)",
	"api_lamp_warnings_road_stretch":  "a read the site's pages added in this API (the weather warnings on a stretch's junctions, as the platform's motorway page reads a stretch between two exits); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestAStretchKeepsTheSituationsAtItsJunctions)",
	"api_states_road_stretch":         "a read the site's pages added in this API (the Länder of a stretch's junctions, as the platform's motorway page reads a stretch between two exits); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestAStretchKeepsTheSituationsAtItsJunctions)",
	"api_point_in_germany":            "a read the site's pages added in this API (whether the national boundary holds a position, as the platform judges a remembered place before its motorway index lists the motorways around it); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestAPositionIsJudgedByTheBoundaryAndTheNearestGemeinde)",
	"api_point_nearest_gemeinde":      "a read the site's pages added in this API (the nearest Gemeinde a position is judged by, as the platform judges a remembered place before its motorway index lists the motorways around it); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestAPositionIsJudgedByTheBoundaryAndTheNearestGemeinde)",
	"api_motorway_places":             "a read the site's pages added in this API (the towns along a motorway at their nearest exit, as the platform's motorway page lists them on its towns card); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestTheTownsAlongAMotorwayAreAtTheirNearestExit)",
	"api_place_neighbours":            "a read the site's pages added in this API (the towns around a place, as the platform's place page lists them); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestTheTownsAroundAPlaceAreAlongTheirNearestJunctions)",
	"api_places_motorways":            "a read the site's pages added in this API (the motorways a town is along, each at its nearest junction, as the platform's place page relates them); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestTheTownsAroundAPlaceAreAlongTheirNearestJunctions)",
	"api_city_states_near":            "a read the site's pages added in this API (the measured state of the city streets around a position); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestCityStatesAreTheNewestListingNearThePosition)",
	"api_city_counts_near":            "a read the site's pages added in this API (the counting sites around a position); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestCityCountsAreTheNearestSectionsWithEveryDirection)",
	"api_city_counts_past":            "a read the site's pages added in this API (their counts of the same interval on earlier days); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestCityCountsPastAreTheNewestReadingOfTheSameInterval)",
	"api_covered_city":                "the API's own read of the areas that hold a measured street or a counting site, so it asks storage only there; it answers no question, and what it leaves out is asserted (TestOutsideTheCoveredAreasNothingIsRead)",
	"api_covered_coach":               "the API's own read of the areas that hold a coach stop, so it asks storage only there; it answers no question, and what it leaves out is asserted (TestOutsideTheCoveredAreasNothingIsRead)",
	"api_coach_departures":            "a read the site's pages added in this API (the coach departures around a position, over the timetable's own tables); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestCoachDeparturesAreThoseLeavingInTheWindow)",
	"api_stop_boards_next":            "the first departures of several stops' boards, api_stop_boards_calls (which has a view twin) read for the rows a board shows; it replaced no view statement, so there is none to compare with; its boards are compared with that statement's (TestTheFirstDeparturesAreTheWholeBoards)",
	"api_road_context_near":           "the road context the site's pages ask of this API, with its streets and routes counted by name; it replaced no view statement (api_parking_road_context, the read of the same text without that count, has one), and its rows are asserted on their own (TestRoadContextReadsEachKindAndTheCameras)",
	"api_traffic_cameras_near":        "a read the site's pages added in this API (the public traffic cameras around a position); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestRoadContextReadsEachKindAndTheCameras)",
	"api_parking_forecast":            "a read the site's pages added in this API (the publisher's forecast of the listed parking sites); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestParkingForecastReadsTheEditionsInForce)",
	"api_charging_bays":               "a read the site's pages added in this API (the EV bays beside each charging site, as the platform's charging card tallies them); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestTheEVBaysBesideChargersAreTalliedAtTheNearest)",
	"api_charging_last_bodies":        "a read the site's pages added in this API (when an ended charging source last published, as the platform's ended-source line dates it); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestAnEndedSourceLastPublishedAtItsNewestBody)",
	"api_fuel_slugs":                  "a read the site's pages added in this API (the page slug of each filling station an answer keeps, as the platform's fuel card links it); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestFuelPricesAreTheNewestConfirmation)",
	"api_land_towns":                  "a read the site's pages added in this API (a Land's largest Gemeinden and its capitals, as the platform's Land page lists them); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestALandListsItsLargestTownsWithTheOperatorsSituations)",
	"api_land_extent":                 "a read the site's pages added in this API (the box of a Land's keyed BKG Gemeinden, its map's frame; the platform reads every Land's at once, STATE_EXTENTS_SQL); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestALandListsItsLargestTownsWithTheOperatorsSituations)",
	"api_land_jam_hours":              "a read the site's pages added in this API (today's hours of the jam ledger, the platform's STATE_JAM_HOURS_SQL); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestTheLandTimelinePlacesEachJamInItsLand)",
	"api_land_jam_places":             "a read the site's pages added in this API (the Land of each jam of the ledger, the platform's STATE_JAM_PLACES_SQL); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestTheLandTimelinePlacesEachJamInItsLand)",
	"api_land_town_situations":        "a read the site's pages added in this API (the road operator's situations placed at each of a Land's largest towns); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestALandListsItsLargestTownsWithTheOperatorsSituations)",
	"api_motorway_exits_every":        "a read the site's pages added in this API (every motorway's junctions with their Land, the site search's junction index); it replaced no view statement, so there is none to compare with; its rows are asserted equal to each road's own exits (TestRoadSnapshotTTL)",
	"api_motorway_exits_every_warm":   "a read the site's pages added in this API (every motorway's junctions, their Land from the junction Länder); it replaced no view statement, so there is none to compare with; its rows are asserted equal to each road's own exits (TestRoadSnapshotTTL)",
	"api_motorway_interchange":        "a read the site's pages added in this API (the points of the interchange an exit is, as the platform's national interchange read joins them, which its exit page names); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestMotorwayInterchangeJoinsThePointsOfOneInterchange)",
	"api_motorway_crossings":          "a read the site's pages added in this API (the interchanges of a motorway and the motorways meeting there, as the platform's motorway page lists its crossings); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestMotorwayCrossingsAreTheInterchangesOfTheRoad)",
	"api_junction_lands":              "a read the site's pages added in this API (the Land of each related motorway's junction there, as the platform's motorway page lights it); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestARoadsRelatedMotorwaysAreLitAtTheirJunctionThere)",
	"api_motorway_meets":              "a read the site's pages added in this API (the motorways each one meets at an interchange, as the platform's motorway index names its connections over its motorway points view); it replaced no view statement, so there is none to compare with",
	"api_crossing_lamp_messages":      "a read the site's pages added in this API (the situations placed at one junction of a motorway, for the lamp of the platform's one-junction view); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestMotorwayCrossingsAreTheInterchangesOfTheRoad)",
	"api_crossing_lamp_warnings":      "a read the site's pages added in this API (the weather warnings holding a point placed at one junction of a motorway, for the same lamp); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestMotorwayCrossingsAreTheInterchangesOfTheRoad)",
	"api_road_junction_towns":         "a read the site's pages added in this API (the town of each junction of a road's register, as the platform's motorway page names it); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestSituationsArePlacedOnTheJunctionRegister)",
	"api_map_rail_delays":             "the rail delay layer's counts of its stations' next hour, of the platform's STATION_TOP_DISRUPTION_SQL, but read with the families of each station's calls under the contract's rules (withhold, audience) and without its per-ref cut of 500 calls, so its rows differ from the platform's statement by design; its counts are asserted equal to that statement's, run verbatim beside it (TestTheRailDelaysAreThePlatformsCounts)",
	"api_plan_drifted":                "the connection's own prepared statements whose plan history drifted (pg_prepared_statements), read to prepare them afresh (#338); not a read of the platform's data, so there is no view statement to compare with; asserted on its own (TestADriftedOpaqueStatementIsPreparedAfreshAndSettlesGeneric)",
	"api_code_points":                 "the points of the location code list, which tell a road message placed by its code from one with a point of its own (#586); the platform says nothing of the kind, so there is no view statement to compare with; asserted on its own (TestARoadWorkPlacedByACodeSaysSo)",
	"api_road_points":                 "a read the site's pages added in this API (the motorway points a road's ends are read from); it replaced no view statement, so there is none to compare with; its rows are asserted on their own (TestMotorwaysCarryTheirEndsAndTheSummarysCounts)",
}

func init() {
	for _, t := range rowTables {
		noPlatformRead[t.alone.Name] = noPlatformRead[rowKindsRead.Name]
	}
}

// RowKindReads are the names of the statements that ask one table alone for
// the kinds of its rows.
func RowKindReads() []string {
	out := make([]string, len(rowTables))
	for i, t := range rowTables {
		out[i] = t.alone.Name
	}
	return out
}

// legacyOf is the frozen view statement a named statement is compared with. A
// twin over the stops' stored fold (foldedStops), the places' two-letter
// index or one Kreis (kreisOfArea) answers as the statement it twins.
func legacyOf(name string) (string, bool) {
	if legacy, ok := legacyReads[name]; ok {
		return legacy, true
	}
	for _, suffix := range []string{"_folded", "_bigrams", "_kreis"} {
		name = strings.TrimSuffix(name, suffix)
	}
	legacy, ok := legacyReads[name]
	return legacy, ok
}

// WithoutParity are the named statements that have neither a frozen view
// statement nor a reason in noPlatformRead: the release's parity refuses them.
func WithoutParity() []string {
	var out []string
	for _, r := range NamedReads() {
		if _, ok := legacyOf(r.Name); !ok && noPlatformRead[r.Name] == "" {
			out = append(out, r.Name)
		}
	}
	return out
}

// NoPlatformRead is why a named statement has no platform statement to
// compare with; empty when it has one.
func NoPlatformRead(name string) string { return noPlatformRead[name] }

// ParityOn reports whether the run compares the named statements with the
// frozen view statements (-parity); the flags are parsed.
func ParityOn() bool { return *parity }

// EnableParity keeps every named statement a test runs with its arguments,
// to run beside its view statement (ReplayParity, or the test's cleanup):
// the comparison takes three reads, which inside the request would spend
// its budget.
func EnableParity() {
	beside = func(ctx context.Context, tx pgx.Tx, s stmt, args []any) {
		if outlast(ctx, s) {
			return
		}
		t, inTest := ctx.Value(testKey{}).(testing.TB)
		if inTest && isUnknownToPlatform(t) {
			return
		}
		legacy, ok := legacyOf(s.Name)
		if !ok && noPlatformRead[s.Name] != "" {
			return
		}
		if !ok {
			parityMu.Lock()
			defer parityMu.Unlock()
			parityMisses = append(parityMisses, ParityMiss{Name: s.Name, Plan: "no frozen view statement", Args: args})
			return
		}
		// The key's setting, as the read runs under it: one read of a
		// setting, the only work the hook does in the request.
		var own string
		if err := tx.QueryRow(ctx, "select coalesce(current_setting('viafrei_api.own_key', true), '')").Scan(&own); err != nil {
			return // the request's budget ran out, or a failure the test injected: the test's own run reports it
		}
		key := fmt.Sprintf("%s\x1f%s\x1f%#v", s.Name, own, args)
		c := parityCheck{name: s.Name, sql: s.SQL, legacy: legacy, args: slices.Clone(args), own: own}
		if inTest {
			key = t.Name() + "\x1f" + key
		}
		parityMu.Lock()
		defer parityMu.Unlock()
		parityRuns[s.Name]++
		if parityKeys[key] {
			return
		}
		parityKeys[key] = true
		if inTest {
			c.url = tx.Conn().Config().ConnString()
			if b, ok := ctx.Value(batchKey{}).(*parityBatch); ok {
				b.mu.Lock()
				b.checks = append(b.checks, c)
				b.mu.Unlock()
				return
			}
			// Registered now, so it runs before the cleanups of the rows
			// planted before this read.
			t.Cleanup(func() { replayInTest(ctx, t, c) })
			return
		}
		// A read outside a test's context: compared after the tests.
		parityChecks = append(parityChecks, c)
	}
}

// ReplayParity runs each kept named statement beside its view statement, on
// a connection of its own to url, each in a read-only transaction under the
// key's setting it ran with: the view statement, then the named one under
// the custom plan and under the generic one. A named statement that fails
// where the view statement answered is a miss; a view statement that fails
// (arguments a test meant to fail) is skipped.
func ReplayParity(ctx context.Context, url string) error {
	parityMu.Lock()
	checks := slices.Clone(parityChecks)
	parityMu.Unlock()
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close(context.WithoutCancel(ctx)) }()
	for _, c := range checks {
		if err := replay(ctx, conn, c, nil); err != nil {
			return err
		}
	}
	return nil
}

// ReplayedAfter counts, by statement, the checks read outside a test's
// context, so compared only after the tests, against the base seed.
func ReplayedAfter() map[string]int {
	parityMu.Lock()
	defer parityMu.Unlock()
	out := map[string]int{}
	for _, c := range parityChecks {
		out[c.name]++
	}
	return out
}

// replay compares one kept check, each miss also to onMiss when set; it
// fails only when ctx does.
func replay(ctx context.Context, conn *pgx.Conn, c parityCheck, onMiss func(ParityMiss)) error {
	tx, err := conn.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	miss := func(plan string, got, want []string) {
		m := ParityMiss{Name: c.name, Plan: plan, Args: c.args, Got: got, Want: want}
		if onMiss != nil {
			onMiss(m)
		}
		parityMu.Lock()
		defer parityMu.Unlock()
		parityMisses = append(parityMisses, m)
	}
	// The plan settings a read starts with, so both plans compared are
	// ones a read can run.
	if _, err := tx.Exec(ctx, ReadSettings); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "select set_config('viafrei_api.own_key', $1, true)", c.own); err != nil {
		return err
	}
	// The replay runs outside the request's budget, under replayBound: the
	// role's per-read statement timeout would cancel the frozen statement
	// whenever the machine is loaded (six parity shards side by side).
	if _, err := tx.Exec(ctx, "select set_config('statement_timeout', $1, true)", strconv.FormatInt(replayBound.Milliseconds(), 10)); err != nil {
		return err
	}
	sp, err := tx.Begin(ctx)
	if err != nil {
		return err
	}
	want, frozenErr := textRows(ctx, sp, c.legacy, withoutNames(c.name, c.args))
	if frozenErr != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := sp.Rollback(ctx); err != nil {
			return err
		}
		// The frozen statement failed: only a named statement that fails
		// as well (arguments a test meant to fail) leaves nothing to
		// compare; one that answers is a miss, never a silent skip (a
		// frozen statement left behind by a new parameter).
		if _, err := conn.Prepare(ctx, c.name, c.sql); err != nil {
			return ctx.Err()
		}
		got, err := textRows(ctx, tx, c.name, c.args)
		if err != nil {
			return ctx.Err()
		}
		miss("frozen statement failed: "+frozenErr.Error(), got, nil)
		return nil
	}
	if err := sp.Commit(ctx); err != nil {
		return err
	}
	if _, err := conn.Prepare(ctx, c.name, c.sql); err != nil {
		miss("prepare: "+err.Error(), nil, want)
		return ctx.Err()
	}
	for _, plan := range []string{"force_custom_plan", "force_generic_plan"} {
		if _, err := tx.Exec(ctx, "set local plan_cache_mode = "+plan); err != nil {
			return err
		}
		got, err := textRows(ctx, tx, c.name, c.args)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			// The view statement answered: a named statement that fails is a miss.
			miss(plan+": "+err.Error(), nil, want)
			return nil
		}
		// Order is each caller's (its own tests hold it): rows compare as a set.
		if got = asFrozen(c.name, got); !slices.Equal(sorted(got), sorted(want)) {
			miss(plan, got, want)
		}
	}
	parityMu.Lock()
	parityRows[c.name] += len(want)
	parityMu.Unlock()
	return nil
}

// ReplayOne compares one named statement with a frozen one as the parity
// replay does, on a connection of its own to url, and returns its misses
// without keeping them among the run's (a test of the replay itself).
func ReplayOne(ctx context.Context, url, name, sql, legacy string, args []any) ([]ParityMiss, error) {
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		return nil, err
	}
	defer func() { _ = conn.Close(context.WithoutCancel(ctx)) }()
	var got []ParityMiss
	parityMu.Lock()
	n, rows := len(parityMisses), parityRows[name]
	parityMu.Unlock()
	err = replay(ctx, conn, parityCheck{name: name, sql: sql, legacy: legacy, args: args, own: "off"}, func(m ParityMiss) { got = append(got, m) })
	parityMu.Lock()
	parityMisses, parityRows[name] = parityMisses[:n], rows
	parityMu.Unlock()
	return got, err
}

// RowText is a row's values as text, each apart from the next by a unit
// separator, so two rows compare equal only value by value.
func RowText(v []any) string {
	parts := make([]string, len(v))
	for i, x := range v {
		parts[i] = fmt.Sprint(x)
	}
	return strings.Join(parts, "\x1f")
}

// textRows reads every row of sql with args as text.
func textRows(ctx context.Context, tx pgx.Tx, sql string, args []any) ([]string, error) {
	rows, err := tx.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		v, err := rows.Values()
		if err != nil {
			return nil, err
		}
		out = append(out, RowText(v))
	}
	return out, rows.Err()
}

func sorted(rows []string) []string { s := slices.Clone(rows); slices.Sort(s); return s }

// FactField is one fact of a source the register read and openFamilies ask
// for: whether it restricts, and whether it is then null or any text.
type FactField struct {
	Path            string
	Restricts, Text bool
}

// FactFields are the facts of factFields.
func FactFields() []FactField {
	out := make([]FactField, len(factFields))
	for i, f := range factFields {
		out[i] = FactField{f.path, f.stated != "", f.stated == factText}
	}
	return out
}

// RuledFamiliesOnce asks what RuledFamilies asks, the listed names joined.
func RuledFamiliesOnce(expr string) string { return ruledFamiliesOnce(expr) }

// RegisterProbe is the register's probe (api_register_probe) as the service's
// role reads it.
func RegisterProbe(ctx context.Context, s *Store) (string, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (string, error) {
		var probe string
		err := scanOne(run(ctx, tx, registerProbeRead))(&probe)
		return probe, err
	})
}

// CutRegisterProbe runs the register's probe (api_register_probe) in a read
// and then waits in that read until ctx ends, as a read the deadline cuts
// after its statement started.
func CutRegisterProbe(ctx context.Context, s *Store) error {
	_, err := ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (struct{}, error) {
		var probe string
		if err := scanOne(run(ctx, tx, registerProbeRead))(&probe); err != nil {
			return struct{}{}, err
		}
		<-ctx.Done()
		return struct{}{}, ctx.Err()
	})
	return err
}

// LeftRegisterProbe runs the register's probe (api_register_probe) in a
// read that then holds its connection for hold, past a caller that leaves
// earlier: the read is not cancelled with its caller.
func LeftRegisterProbe(ctx context.Context, s *Store, hold time.Duration) error {
	_, err := ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (struct{}, error) {
		var probe string
		if err := scanOne(run(ctx, tx, registerProbeRead))(&probe); err != nil {
			return struct{}{}, err
		}
		time.Sleep(hold)
		return struct{}{}, ctx.Err()
	})
	return err
}

// SleepPastTheBudget runs the register's probe (api_register_probe) in a
// read and then a sleep of sleep, which the read's statement timeout cuts
// when sleep is past the read's budget.
func SleepPastTheBudget(ctx context.Context, s *Store, sleep time.Duration) error {
	_, err := ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (struct{}, error) {
		var probe string
		if err := scanOne(run(ctx, tx, registerProbeRead))(&probe); err != nil {
			return struct{}{}, err
		}
		_, err := tx.Exec(ctx, "select pg_sleep($1)", sleep.Seconds())
		return struct{}{}, err
	})
	return err
}

// HoldJamPlacing takes the placing turn (LandJamHours) until release.
func (s *Store) HoldJamPlacing(ctx context.Context) (release func(), err error) {
	return s.jamPlaces.place(ctx)
}

// ForgetJamPlaces drops the places of the day kept (LandJamHours).
func (s *Store) ForgetJamPlaces() {
	s.jamPlaces.mu.Lock()
	defer s.jamPlaces.mu.Unlock()
	s.jamPlaces.day, s.jamPlaces.placed = time.Time{}, nil
}

// KeptExitKeys are the exit catalogue keeper's keys that hold a read
// (#357): the start lap's warming, seen from the store.
func (s *Store) KeptExitKeys() []string {
	if s.exitsKept == nil {
		return nil
	}
	s.exitsKept.mu.Lock()
	defer s.exitsKept.mu.Unlock()
	var out []string
	for k, e := range s.exitsKept.entries {
		if e.has {
			out = append(out, k)
		}
	}
	return out
}

// MotorwayFrameAt is MotorwayFrame with its frame cache on the clock now
// (the store's own clock stays the wall clock, which the statement budget
// measures against the read's deadline).
func (s *Store) MotorwayFrameAt(ctx context.Context, refs []string, at time.Time, now func() time.Time) (map[string]roads.SituationCounts, error) {
	return s.motorwayFrame(ctx, refs, at, now)
}

// RoadLandsHeld reports whether the background road read holds every
// road's junction Länder, younger than the road snapshot's stale bound.
func (s *Store) RoadLandsHeld() bool {
	return s.lands.current(s.nowFn(), s.roads.staleFor) != nil
}

// RenewPlans renews the drifted plans of tx's connection as a connection
// due at a check of every does (planHistory), and answers how many it
// deallocated.
func RenewPlans(ctx context.Context, tx pgx.Tx, every time.Duration) (int, error) {
	p, data, at := newPlanHistory(every), map[string]any{}, time.Now()
	p.due(data, at)
	return p.renew(ctx, txPrepared{tx}, data, at.Add(every), settles)
}

// OnKeeper marks ctx as a kept read's (onKeeper), as the keepers' refresh
// does.
func OnKeeper(ctx context.Context) context.Context { return onKeeper(ctx) }

// TimesOfDay is timesOfDay, and CallAt callAt: the stop-time pre-filter of
// the boards and a call's planned instant, for the clock-change test.
func TimesOfDay(from, to string) string { return timesOfDay(from, to) }

// LampStateOrder is the id key a Land's warnings are sorted by.
func LampStateOrder() string { return lampStateOrder }

// ShownFamilies is the store's own predicate of the families of expr (a
// text[] expression) a public key is given with nothing held back: the
// statement the parking reads apply, for a test that states which families
// an answer may carry without reading the source rules a second time.
func ShownFamilies(expr string) string { return heldFamilies(expr) }

// RuledFamilies is ruledFamilies and RowRule permitted: the shared
// spellings of the row rule.
func RuledFamilies(expr string) string { return ruledFamilies(expr) }

// RowRule is permitted.
func RowRule(alias string) string { return permitted(alias) }

// OnStatus is onStatus.
func OnStatus(ctx context.Context) context.Context { return onStatus(ctx) }

// CallAt is callAt.
const CallAt = callAt

// StreetFoldOf is streetFoldOf.
func StreetFoldOf(expr string) string { return streetFoldOf(expr) }

// RoadContextArgs are the arguments RoadContext sends api_road_context_near.
func RoadContextArgs(q roads.ContextQuery, families []string) []any {
	return append(contextArgs(q.At, q.Now, contextNearRules(q), families), streetAsked(q.Street))
}

// CitySites is the first half of CityCounts, for a kind of day and an hour.
func (s *Store) CitySites(ctx context.Context, q roads.CityTrafficQuery, dayKind string, hour int, families []string) (roads.CountsRead, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (roads.CountsRead, error) {
		return citySites(ctx, tx, q, dayKind, hour, families)
	})
}

// CityCountsPast is its second half.
func (s *Store) CityCountsPast(ctx context.Context, sites []int64, starts []time.Time, length time.Duration, families []string) ([]roads.CountPast, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]roads.CountPast, error) {
		return cityPast(ctx, tx, roads.PastAsk{Sites: sites, Starts: starts, Length: length}, families)
	})
}

// ReadCovered reads the covered cells once, as KeepCovered does.
func (s *Store) ReadCovered(ctx context.Context) error {
	return s.covers.refresh(ctx, s.nowFn, s.readCovered)
}

// outlasted is the statement OutlastAt holds; nil for none.
var outlasted atomic.Pointer[string]

// The hook stands before any test runs and is never exchanged under one: a
// read that outlives its caller may still be running statements.
func init() {
	beside = func(ctx context.Context, _ pgx.Tx, s stmt, _ []any) { outlast(ctx, s) }
}

// outlast waits for the end of ctx when s is the statement held, and says
// whether it was.
func outlast(ctx context.Context, s stmt) bool {
	if f := toldRuns.Load(); f != nil {
		(*f)(s.Name)
	}
	name := outlasted.Load()
	if name == nil || *name != s.Name {
		return false
	}
	<-ctx.Done()
	return true
}

// toldRuns is told the name of each statement run; nil for none.
var toldRuns atomic.Pointer[func(string)]

// TellRuns tells f the name of every statement run, until the function it
// returns is called.
func TellRuns(f func(name string)) func() {
	toldRuns.Store(&f)
	return func() { toldRuns.Store(nil) }
}

// OutlastAt holds every run of the named statement until its read's time is
// up, until the function it returns is called.
func OutlastAt(name string) func() {
	outlasted.Store(&name)
	return func() { outlasted.Store(nil) }
}

// RowKindsAfterTheEnd reads the kinds of rows in a transaction that has
// ended; nil when none begins.
func (s *Store) RowKindsAfterTheEnd(ctx context.Context) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil // the test expects the error of the read alone
	}
	_ = tx.Rollback(ctx)
	return addRowKinds(ctx, tx, rowKindsRead, map[string][]string{})
}

// NearKept is whether s answers a read of ctx from its kept sweeps, alert
// names and rulings.
func NearKept(ctx context.Context, s *Store) (swept, alerts, rulings bool) {
	_, swept = nearListOf(ctx, s, s.sweepsKept, []string{autobahnFamily}, s.readSweeps)
	_, alerts = nearListOf(ctx, s, s.alertNamesKept, []string{"delfi_rt_sa"}, s.readAlertNames)
	return swept, alerts, s.rulings(ctx) != noRulings
}

// RuledBothWays are the families of fams that ruledFamilies,
// ruledFamiliesOnce, heldFamilies and openFamilies give and that match a
// rule (matchedOr, which may say so of one that matches none while it is not
// decided), by the rulings s keeps and by the rules alone.
func RuledBothWays(ctx context.Context, s *Store, fams []string) (decided, asked [][]string, err error) {
	return decided, asked, errors.Join(ruledWith(ctx, s, s.rulings(ctx), fams, &decided), ruledWith(ctx, s, noRulings, fams, &asked))
}

func ruledWith(ctx context.Context, s *Store, setting string, fams []string, out *[][]string) error {
	matched := `select coalesce(array_agg(x.f), '{}') from unnest($1::text[]) x(f)
	  where ` + matchedOr("x.f") + ` and exists (select from contract_source_rules k where x.f ~ k.pattern)`
	return s.Read(ctx, func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `select set_config('`+rulingsSetting+`', $1, true)`, setting); err != nil {
			return err
		}
		for _, q := range []string{ruledFamilies("$1::text[]"), ruledFamiliesOnce("$1::text[]"), heldFamilies("$1::text[]"), openFamilies("$1::text[]"), matched} {
			var got []string
			if err := tx.QueryRow(ctx, q, fams).Scan(&got); err != nil {
				return err
			}
			slices.Sort(got)
			*out = append(*out, got)
		}
		return nil
	})
}

// FamilyDecided is whether the rulings s answers a read of ctx from name
// family.
func FamilyDecided(ctx context.Context, s *Store, family string) bool {
	return strings.Contains(s.rulings(ctx), `"`+family+`"`)
}

// LegacyLorryLongNear is api_lorry_long_near as it read before it bounded a
// section on the plane.
func LegacyLorryLongNear() string { return legacyReads["api_lorry_long_near"] }

// ReadRulings reads the rulings of ctx's audience again, as the keeper's step
// does when they are due.
func ReadRulings(ctx context.Context, s *Store) {
	aud := access.AudienceOf(ctx)
	s.rulingsKept.lookup(string(aud), func(ctx context.Context) (keptValue[keptRulings], error) {
		return s.readRulings(access.WithAudience(ctx, aud))
	}, true)
	s.rulingsKept.step(ctx, time.Minute)
}

// VersionsBegan reads the versions with a clock that counts the statements
// sent, and reports how many were when the read took its beginning.
func VersionsBegan(ctx context.Context, s *Store, sent func() int) (int, error) {
	was, base := s.nowFn, time.Now()
	s.nowFn = func() time.Time { return base.Add(time.Duration(sent()) * time.Microsecond) }
	defer func() { s.nowFn = was }()
	_, err := s.FreshnessVersions(ctx)
	return int(s.refs.seenAt.Sub(base) / time.Microsecond), err
}

// OSMParkingRule is the SQL of the rules a car park o's name matches, and of whether
// a visitor's car may not park on it.
func OSMParkingRule() (names, closed string) { return osmParkingNames, osmParkingClosed }

// PlaceFlights is how many reads around a place run now, and PlaceReadsAsked how
// often the one called name was asked since the last report.
func PlaceFlights(s *Store) int {
	s.placesKept.mu.Lock()
	defer s.placesKept.mu.Unlock()
	return len(s.placesKept.flights)
}

func PlaceReadsAsked(s *Store, name string) int {
	s.placesKept.mu.Lock()
	defer s.placesKept.mu.Unlock()
	return s.placesKept.countLocked(name).asked
}

// RunAll is runAll over named statements without parameters.
func RunAll(ctx context.Context, tx pgx.Tx, last bool, read func(int, pgx.Rows) error, names ...string) error {
	if len(names) == 0 { // warmStatements stands for the place page's
		return runAll(ctx, tx, nil, last, read)
	}
	stmts, err := warmStatements(names)
	if err != nil {
		return err
	}
	calls := make([]call, len(stmts))
	for i, st := range stmts {
		calls[i].stmt = st
	}
	return runAll(ctx, tx, calls, last, read)
}

// Simple is simple.
func Simple(ctx context.Context, tx pgx.Tx, sql string) ([]*pgconn.Result, error) {
	return simple(ctx, tx, sql)
}

// EndsWith is endsWith, and Ended whether tx's commit has gone out with its
// last statement.
func EndsWith(tx pgx.Tx)   { endsWith(tx) }
func Ended(tx pgx.Tx) bool { return tx.(*readTx).ended }

// Heard counts a read storage answered.
func (s *Store) Heard() { s.heard.Add(1) }

// JSONOf is v as JSON, for a comparison of values that hold pointers.
func JSONOf(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(b)
}

// RowTableNames are the tables of the kinds of rows (rowTables).
func RowTableNames() []string {
	out := make([]string, len(rowTables))
	for i, t := range rowTables {
		out[i] = t.name
	}
	return out
}

// RowKindsSQL is the statement of the kinds of rows.
func RowKindsSQL() string { return rowKindsRead.SQL }
