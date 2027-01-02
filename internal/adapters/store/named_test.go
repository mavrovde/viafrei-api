package store

import (
	"errors"
	"regexp"
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/runtime/config"
)

// refusedReads are what no statement of the store may read: every column of a
// relation (select *, t.*), the read contract's views (the store reads the
// platform's tables), and the columns the platform keeps from the API
// (raw provider payloads, contact data and operational internals).
var refusedReads = map[string]*regexp.Regexp{
	"every column":        regexp.MustCompile(`(?i)\bselect\s+(distinct\s+)?\*|\b[a-z_][a-z0-9_]*\.\*`),
	"a contract view":     regexp.MustCompile(`(?i)\bcontract\.`),
	"a raw payload":       regexp.MustCompile(`(?i)\b(raw|raw_hash|payload)\b`),
	"a contact column":    regexp.MustCompile(`(?i)\b(operator_tokens|service_phone)\b`),
	"an internal setting": regexp.MustCompile(`(?i)\b(subscription_var|runtime_config|source_schedule|control\.[a-z_]+)\b`),
}

// allowedReads are the forms of a refused name a statement may read, cut
// from its text before refusedReads is applied: a named field of a provider
// payload (a jsonb path of literal keys, never the payload whole), whether
// one is stored (is [not] null), the comparison of two payloads' hashes, a
// jsonb path query of a literal path (the fields it names, never the payload
// whole), the platform's data status (the freshness the read contract
// publishes) and the families each dataset holds (#169, granted to the reader).
var allowedReads = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\bjsonb_path_(?:query|query_first|query_array|exists)\(\s*(?:[a-z_][a-z0-9_]*\.)?[a-z_][a-z0-9_]*\s*,\s*'[^']*'`),
	regexp.MustCompile(`(?i)\b(?:[a-z_][a-z0-9_]*\.)?(?:raw|payload)(?:\s*(?:->>?|#>>?)\s*'[^']*')+`),
	regexp.MustCompile(`(?i)\b(?:[a-z_][a-z0-9_]*\.)?(?:raw|payload)\s+is\s+(?:not\s+)?null\b`),
	regexp.MustCompile(`(?i)\b[a-z_][a-z0-9_]*\.raw_hash\s*=\s*[a-z_][a-z0-9_]*\.raw_hash\b`),
	regexp.MustCompile(`(?i)\bcontrol\.(?:data_status|family_holdings|family_holdings_datasets)\b`),
}

// refusals names what of refusedReads the text sql reads.
func refusals(sql string) []string {
	for _, re := range allowedReads {
		sql = re.ReplaceAllString(sql, " ")
	}
	var out []string
	for kind, re := range refusedReads {
		if re.MatchString(sql) {
			out = append(out, kind)
		}
	}
	return out
}

// withoutStationTelephone is sql without the telephone of a station's service
// centre, which the station's record alone reads: a number of the place, ruled
// publishable by the data steward on 2026-12-30, given only where its own
// prefix says that it is no mobile's (contact.Phone).
func withoutStationTelephone(s stmt, sql string) string {
	if s.Name != stationRecord.Name && s.Name != closedStation.Name {
		return sql
	}
	return strings.Replace(sql, "s.service_phone, s.mobility_service", "", 1)
}

// withoutTrafficEvents is sql without the traffic events relation, read
// whole or around its rule match.
func withoutTrafficEvents(sql string) string {
	// A statement read opaque (namedOpaque) holds each part with its
	// parameters as opaque wrote them; read back as written, the parts match.
	sql = opaqueParamRead.ReplaceAllString(sql, "${1}")
	before, after, _ := strings.Cut(relTrafficEvent, rulesPerRow("b.source_ref"))
	// the form that reads the stored Land, cut around its rules (their $1 is made opaque)
	landBefore, landAfter, _ := strings.Cut(trafficEventsOfFamilies, rulesOfFamilies("b.source_ref"))
	// the motorway answer's sweep rows and plan rule, which derive fields from the payload
	motorway := []string{motorwaySweepRows("$3", "true"), motorwaySweepRows("$6", "true"), planInForce,
		motorwaySweepRows("$10", "$11::boolean"), planSuspended, strategyPayloadColumn, strategyPayloadOnce,
		// the catalogue's road pages, which decide a situation in force as the platform does
		roadPageInForce,
		// the reports tile's national read, which derives fields from the payload and answers the listed columns
		nowReportsRelation,
		// the motorway messages' read, which derives fields from the payload and answers the listed columns
		motorwayMessagesRelation,
		// the stored road operator item resolved, read by its named fields only
		autobahnRawResolved,
		// the exit catalogue's sweep rows, which decide a site in force as the platform does
		exitSweepOutOfForce,
		// the live map's frame rows, which derive fields from the payload as the platform does
		motorwayFrameRows,
		// an Autobahn row's site key, computed from the payload where its writer stored none, never answered
		autobahnSiteKey,
		// and its start, computed from the payload where its writer stored none, never answered
		autobahnStartByPayload,
		// a Land's traffic messages, handed whole to the traffic events relation around them
		landMessages("$3"), landMessages("$8")}
	for _, part := range append([]string{relTrafficEvent, before, after, landBefore, landAfter}, motorway...) {
		sql = strings.ReplaceAll(sql, part, "")
	}
	return withoutTwinRule(operatorEntry.ReplaceAllString(sql, " "))
}

// operatorEntry is where the road operator's messages (operatorMessages and
// its siblings) hand the publisher's entry on, for the statements to derive a
// message's fields from: as a column of the relation, and as what a changed
// message said before. A statement that answers the column still names it.
var operatorEntry = regexp.MustCompile(`a\.geom::geometry place, a\.raw, a\.raw_hash,|r\.geom, r\.payload, null::bytea,|` +
	`\(select k\.payload from road_event_ticks k|then r\.payload else|, r\.payload\) else r\.payload end p offset 0`)

// opaqueParamRead is a parameter as opaque writes it, ((select $n::type)::type),
// its first group the parameter ($n, its cast after it as written).
var opaqueParamRead = regexp.MustCompile(`\(\(select (\$[0-9]+)::[a-z0-9_ ]+(?:\[\])?\)::[a-z0-9_ ]+(?:\[\])?\)`)

// twinWords are the forms in which the place-grouped charging read reads
// the operator's comparable words: compared between two sites (the
// register's twin rule), and carried to that comparison in the column
// lists of the sites read.
var twinWords = regexp.MustCompile(`\b(?:[a-z_]+\.)?operator_tokens\s*&&\s*[a-z_]+\.operator_tokens\b|` +
	`(?:\(c\.site\)|\b[asw])\.operator_tokens,|\bgeom, operator_tokens,`)

// withoutTwinRule cuts the twin rule's reads of the operator's words from
// the place-grouped charging read and the motorway corridor's, whose answered columns (their last select
// list) never name them.
func withoutTwinRule(sql string) string {
	if sql != chargingPlacesNear.SQL && sql != chargingCorridor.SQL {
		return sql
	}
	return twinWords.ReplaceAllString(sql, " ")
}

// TestTheTwinRuleAnswersNoOperatorWords: the place-grouped charging read
// answers no operator words, and the cut leaves every other read of them.
func TestTheTwinRuleAnswersNoOperatorWords(t *testing.T) {
	for _, sql := range []string{chargingPlacesNear.SQL, chargingCorridor.SQL} {
		head, _, _ := strings.Cut(sql[strings.LastIndex(sql, "select k.source_feed"):], "(select (select eps.slug")
		if strings.Contains(head, "operator_tokens") {
			t.Errorf("the answered columns name the operator words: %s", head)
		}
	}
	if got := withoutTwinRule("select operator_tokens from s"); got != "select operator_tokens from s" {
		t.Errorf("another statement was cut: %s", got)
	}
}

// TestNamedStatementsReadNoRefusedColumn: no named statement reads a whole
// row, a contract view or a column the platform keeps from the API.
//
// The traffic events relation alone (and its form with the rules matched
// per family, the motorway answer's sweep rows and plan rule, and the
// catalogue's road page rule and exit sweep rule, the reports tile's national read) reads the
// Autobahn payload, to derive an event's fields from
// it as the platform does; it never answers it.
func TestNamedStatementsReadNoRefusedColumn(t *testing.T) {
	// One statement a subtest, side by side: each one's patterns are its
	// own work.
	for _, s := range namedList() {
		t.Run(s.Name, func(t *testing.T) {
			t.Parallel()
			if r := refusals(withoutStationTelephone(s, withoutTrafficEvents(s.SQL))); len(r) > 0 {
				t.Errorf("%s reads %s", s.Name, strings.Join(r, ", "))
			}
			if !strings.HasPrefix(s.Name, "api_") {
				t.Errorf("%s: a statement's name starts with api_", s.Name)
			}
		})
	}
}

// TestRefusalsCatchEachKind: each refused kind is caught, and a plain read
// passes.
func TestRefusalsCatchEachKind(t *testing.T) {
	for sql, want := range map[string]string{
		"select * from t":                                                   "every column",
		"select distinct * from t":                                          "every column",
		"select t.* from t":                                                 "every column",
		"select a from contract.place":                                      "a contract view",
		"select e.raw from autobahn_events":                                 "a raw payload",
		"select payload from road_events":                                   "a raw payload",
		"select raw from autobahn_events":                                   "a raw payload",
		"select e.raw->>'a', e.raw from e":                                  "a raw payload",
		"select coalesce(e.raw, r.raw) from e":                              "a raw payload",
		"select e.raw_hash from e":                                          "a raw payload",
		"select k from control.data_status_x":                               "an internal setting",
		"select operator_tokens from s":                                     "a contact column",
		"select service_phone from s":                                       "a contact column",
		"select subscription_var from c":                                    "an internal setting",
		"select k from control.budgets":                                     "an internal setting",
		"select k from control.feed_state":                                  "an internal setting",
		"select k from control.data_status join control.refusals r on true": "an internal setting",
	} {
		if got := refusals(sql); len(got) != 1 || got[0] != want {
			t.Errorf("%q: %v, want %s", sql, got, want)
		}
	}
	for _, sql := range []string{
		"select count(*), p.name from gazetteer_places p",
		"select e.raw->>'isBlocked', e.raw -> 'description', r.raw->'a'->>'b', raw #>> '{a,b}' from e",
		"select 1 from e, r where e.raw is null and r.raw is not null and r.raw_hash = e.raw_hash",
		"select d.key from control.data_status d",
	} {
		if got := refusals(sql); len(got) != 0 {
			t.Errorf("%q refused: %v", sql, got)
		}
	}
}

// TestNamedStatementsSayWhoseTwinTheyAre: the plan check takes a twin for
// the statement it stands for only where it is one.
func TestNamedStatementsSayWhoseTwinTheyAre(t *testing.T) {
	by := map[string]NamedStatement{}
	for _, s := range NamedStatements() {
		by[s.Name] = s
	}
	if len(by) != len(namedList()) {
		t.Errorf("%d of %d named statements", len(by), len(namedList()))
	}
	for name, of := range map[string]string{
		"api_lookup_eva_folded": "api_lookup_eva", "api_poi_match_bigrams": "api_poi_match", "api_feeding_holdings": "api_feeding", "api_lookup_eva": "",
	} {
		if s := by[name]; s.SQL == "" || len(s.Types) == 0 || s.TwinOf != of {
			t.Errorf("%s: %+v, want the twin of %q", name, s, of)
		}
	}
}

// TestNamedRefusesAMalformedStatement: a taken name, a parameter without a
// type, an unused type and a use without its cast each panic.
func TestNamedRefusesAMalformedStatement(t *testing.T) {
	namedSealed = false
	defer func() { namedSealed = true }()
	named("api_test_once", "select $1::int", "int")
	for what, f := range map[string]func(){
		"taken":   func() { named("api_test_once", "select $1::int", "int") },
		"untyped": func() { named("api_test_untyped", "select $2::int", "int") },
		"unused":  func() { named("api_test_unused", "select $1::int", "int", "text") },
		"uncast":  func() { named("api_test_uncast", "select $1", "int") },
		"miscast": func() { named("api_test_miscast", "select $1::text", "int") },
		"zero":    func() { named("api_test_zero", "select $0::int", "int") },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: no panic", what)
				}
			}()
			f()
		}()
	}
	namedMu.Lock()
	delete(namedStmts, "api_test_once")
	namedMu.Unlock()
}

// TestFailedRowsCarryTheError: the rows of a statement that could not be
// prepared hold nothing and answer its error wherever rows answer one.
func TestFailedRowsCarryTheError(t *testing.T) {
	want := errors.New("not prepared")
	r := failedRows{err: want}
	r.Close()
	_, vErr := r.Values()
	if r.Next() || !errors.Is(r.Err(), want) || !errors.Is(r.Scan(), want) || !errors.Is(vErr, want) ||
		r.CommandTag().String() != "" || r.FieldDescriptions() != nil || r.RawValues() != nil || r.Conn() != nil || r.TypeMap() != nil {
		t.Fatal("failed rows answer more than their error")
	}
}

// someRows hold a row that cannot be scanned.
type someRows struct{ failedRows }

func (someRows) Next() bool { return true }

// TestOneRowAnswersTheScanError: a row that cannot be scanned answers the
// scan's error, not a missing row.
func TestOneRowAnswersTheScanError(t *testing.T) {
	want := errors.New("cannot scan")
	if err := (oneRow{someRows{failedRows{err: want}}}).Scan(); !errors.Is(err, want) {
		t.Fatalf("Scan = %v, want %v", err, want)
	}
}

// TestDeparturesOfTripsKeepTheRelation: the trip and stop keys are put before the
// departure relation's own columns, which stay as they are.
func TestDeparturesOfTripsKeepTheRelation(t *testing.T) {
	if !strings.HasPrefix(relDeparture, "\n SELECT ") ||
		departuresOfTrips != "\n SELECT t.gtfs_feed_key AS board_feed, t.id AS board_trip, t.headsign AS board_headsign, s.gtfs_feed_key AS board_stop_feed, s.id AS board_stop,"+relDeparture[len("\n SELECT"):] {
		t.Fatal("the departure relation no longer begins with its select list")
	}
}

// TestDeparturesOfWindowReplaceOnce: the stop times' join and the real-time
// call's freshness check are each found once in the departure relation and
// replaced, by the join in the window's times of day and the fresh sources
// read once.
func TestDeparturesOfWindowReplaceOnce(t *testing.T) {
	w := departuresOfWindow("$2::timestamptz", "$3::timestamptz")
	if strings.Count(departuresOfTrips, stopTimesOfStop) != 1 || strings.Count(departuresOfTrips, siriFresh) != 1 ||
		strings.Contains(w, siriFresh) ||
		!strings.Contains(w, "CROSS JOIN ("+timesOfDay("$2::timestamptz", "$3::timestamptz")+") tod\n     "+stopTimesOfStop+
			" AND "+stopTimeOfDay+" >= tod.lo AND "+stopTimeOfDay+" < tod.hi\n") ||
		!strings.Contains(w, "(c.source_feed = ANY (ARRAY( SELECT k_1.feed_key") {
		t.Fatal("the departure relation's stop times join or real-time freshness check is not replaced once")
	}
}

// TestTrafficEventsOfFamiliesMatchRulesOnce: the per-event rule match is
// found in the traffic event relation and replaced.
func TestTrafficEventsOfFamiliesMatchRulesOnce(t *testing.T) {
	if strings.Count(relTrafficEvent, rulesPerRow("b.source_ref")) != 1 || strings.Contains(trafficEventsOfFamilies, rulesPerRow("b.source_ref")) {
		t.Fatal("the traffic event relation's rule match changed")
	}
}

// TestTrafficEventsOfFamiliesReadTheStoredLand: each fragment the stored
// Land replaces is found once in the relation, and none is left.
func TestTrafficEventsOfFamiliesReadTheStoredLand(t *testing.T) {
	for _, f := range []string{autobahnBranchEnd, datexBranchEnd, landPerEvent, autobahnCarriesLand, eventSourceRefs} {
		if strings.Count(relTrafficEvent, f) != 1 {
			t.Fatalf("the traffic event relation changed: %q", f)
		}
	}
	for _, f := range []string{autobahnBranchEnd, datexBranchEnd, landPerEvent} {
		if strings.Contains(trafficEventsOfFamilies, f) {
			t.Fatalf("not replaced: %q", f)
		}
	}
	if strings.Count(trafficEventsOfFamilies, "e.land_code") != 2 || !strings.Contains(trafficEventsOfFamilies, "SELECT b.land_code AS code") {
		t.Fatal("the stored Land is not read")
	}
}

// TestStationDisruptionOfHourProbesEachRef: the per-ref probe (kept a probe
// by OFFSET 0, of the families only) and its limit, the stations' read
// through the index view and the per-call source test are found in the
// station disruption relation and replaced, and the calls are picked and
// grouped by byte order.
func TestStationDisruptionOfHourProbesEachRef(t *testing.T) {
	if strings.Count(relStationDisruption, callsPerRef) != 1 || strings.Contains(stationDisruptionOfHour, callsPerRef) ||
		strings.Contains(stationDisruptionOfHour, "LIMIT 500") || !strings.Contains(stationDisruptionOfHour, "OFFSET 0) c_1") ||
		!strings.Contains(stationDisruptionOfHour, "WHERE x.stop_ref = r.ref AND x.source_feed = any($1::text[]) AND ") ||
		strings.Count(relStationDisruption, stationsOfIndex) != 1 || strings.Contains(stationDisruptionOfHour, stationsOfIndex) ||
		!strings.Contains(stationDisruptionOfHour, stationsWithSlug) || strings.Count(relStationDisruption, freshPerCall) != 1 || strings.Contains(stationDisruptionOfHour, freshPerCall) ||
		strings.Count(relStationDisruption, rulesPerRow("c.source_feed")) != 1 || strings.Contains(stationDisruptionOfHour, rulesPerRow("c.source_feed")) {
		t.Fatal("the station disruption relation's read of the calls changed")
	}
	for from, to := range map[string]string{callsDistinct: callsDistinctBytes, callsNewestFirst: callsNewestFirstBytes, callsLineKey: callsLineKeyBytes} {
		if strings.Count(relStationDisruption, from) != 1 || strings.Contains(stationDisruptionOfHour, from) || strings.Count(stationDisruptionOfHour, to) != 1 {
			t.Fatalf("the calls are not compared by byte order: %q", from)
		}
	}
}

// TestNamedIsSealedOnceThePackageLoaded: every statement is built when the
// package loads; one named later (built per call, so planned on every call)
// panics.
func TestNamedIsSealedOnceThePackageLoaded(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("a statement named after the package loaded: no panic")
		}
	}()
	named("api_test_per_call", "select $1::int", "int")
}

// TestStatementCacheCoversEveryStatement: the default statement cache holds
// every distinct statement of the store, the named ones and the texts sent
// as they are, so none is evicted and prepared (and planned) again on the
// same connection.
func TestStatementCacheCoversEveryStatement(t *testing.T) {
	cfg, err := config.Load(config.Options{})
	if err != nil {
		t.Fatal(err)
	}
	n := len(namedList())
	for file, texts := range rawAllowed {
		if file != "named.go" { // run's own call sends a named statement
			n += len(texts)
		}
	}
	if n < 100 || cfg.DB.StatementCacheCapacity < n {
		t.Errorf("db.statement_cache_capacity %d for %d statements", cfg.DB.StatementCacheCapacity, n)
	}
}

// TestAMotorwayRowThatCannotBeScannedFailsTheList: the motorway list answers
// the scan's error, with no roads and no families counted.
func TestAMotorwayRowThatCannotBeScannedFailsTheList(t *testing.T) {
	want := errors.New("cannot scan")
	ms, counted, err := collectMotorways(someRows{failedRows{err: want}}, nil)
	if !errors.Is(err, want) || ms != nil || counted != nil {
		t.Fatalf("collectMotorways = %v, %v, %v; want the scan's error alone", ms, counted, err)
	}
}

// messageTable is a read of the traffic messages' table.
var messageTable = regexp.MustCompile(`(?i)\broad_events\b`)

// askedRule is messagesGiven of any alias, with any expression of families.
var askedRule = anyOf(messagesGiven("ALIAS", "FAMILIES"))

// carriedRule, keysRuled and rowRuled are what a statement asks beside a read
// of messageReads: the restriction in the columns, the rule of the keys cur
// holds, and any of the three for the row whose id is read.
var (
	carriedRule = regexp.MustCompile(regexp.QuoteMeta(eventPermitted))
	keysRuled   = regexp.MustCompile(`(?s)\bcur as \([^;]*?f\.feed_key = any\(\(` + anyOf(ruledFamilies("FAMILIES")).String())
	rowRuled    = regexp.MustCompile(askedRule.String() + `|` + carriedRule.String() + `|` + keysRuled.String())
)

// messageReads are the reads of the table that ask their rule in another way
// than messagesGiven, each with why it hands on no restricted row and what
// its statement asks beside it (nil: nothing, as it answers no row).
var messageReads = []struct {
	why   string
	is    *regexp.Regexp
	needs *regexp.Regexp
}{
	{why: "the traffic events, their restriction in the columns", needs: carriedRule,
		is: regexp.MustCompile(`st_y\(st_centroid\(e\.geom\)\), e\.id, false\s+from road_events e\s`)},
	{why: "the traffic events of a Land or of de, their restriction in the columns", needs: carriedRule,
		is: regexp.MustCompile(`st_y\(st_centroid\(e\.geom\)\), e\.id, false\s+from \(select [a-z_., ]+ from road_events r where [^;=]{1,60} = 'de' union all select [a-z_., ]+ from road_events r where [^;]{1,60} <> 'de' and r\.land_code = [^;=]{1,60}\) e\s`)},
	{why: "the traffic events near a point, their restriction in the columns", needs: carriedRule,
		is: regexp.MustCompile(`st_y\(st_centroid\(e\.geom\)\), e\.id, false\s+from \(select [^;]*? kind, [^;]*? severity, [^;]*? at\s+from road_events e\s`)},
	{why: "the platform's relation of the traffic events, its restriction in the columns", needs: carriedRule,
		is: regexp.MustCompile(`e\.confidentiality(?:,\s+e\.land_code,\s+NULL::text AS site_key)?\s+FROM road_events e\s`)},
	{why: "the road operator's own messages, of its family alone (operatorMessages): restricted by none, and its family's rule is asked of the relation as of the snapshots",
		is: regexp.MustCompile(`(?:from|join) road_events [gr]\b[^;]{0,900}?\b[gr]\.feed_key = '` + autobahnFamily + `'`)},
	{why: "the keys were decided before, in cur", needs: keysRuled,
		is: regexp.MustCompile(`(?s)from road_events e\s+cross join lateral \([^;]*?` + regexp.QuoteMeta(keptMessages("e", "cur.keys")))},
	{why: "the words of a listed situation", needs: rowRuled,
		is: regexp.MustCompile(`(?s)from road_events e\s+cross join lateral \(select e\.payload #> '\{\}' as p offset 0\) d\s.*?where e\.id = s\.c31\b`)},
	{why: "the words of a listed situation, to find its twin", needs: rowRuled,
		is: regexp.MustCompile(`(?s)from road_events m,\s+jsonb_path_query\([^;]{0,200}?where m\.id = l\.note_ref\b`)},
	{why: "the page's own row again", needs: rowRuled,
		is: regexp.MustCompile(`from road_events e\s+where e\.id = k\.id\b`)},
	{why: "the status's own row again", needs: rowRuled,
		is: regexp.MustCompile(`join road_events x on x\.id = p\.id\b`)},
	{why: "the jam's own row again", needs: rowRuled,
		is: regexp.MustCompile(`from road_events x\s+where x\.deleted_at is null and x\.source_id = m\.source_id and x\.publication_id = m\.publication_id\b`)},
	{why: "names the families that have rows, no row; the gate reads their terms after it",
		is: regexp.MustCompile(`select e\.source_feed, e\.source_feed from road_events e where e\.deleted_at is null`)},
	{why: "whether a family of the register has a row, no row",
		is: regexp.MustCompile(`s\.source_ref in \(select distinct e\.source_feed from road_events e where e\.deleted_at is null and ` + regexp.QuoteMeta(notOperators("e")) + `\)`)},
}

// anyOf is the pattern of messagesGiven's text for every alias and families.
func anyOf(rule string) *regexp.Regexp {
	p := regexp.QuoteMeta(rule)
	return regexp.MustCompile(strings.NewReplacer("ALIAS", `[a-z_0-9]+`, "FAMILIES", `[^;]{1,80}?`).Replace(p))
}

// unruledMessages says what of sql's reads of the traffic messages' table asks
// no rule: empty when there is none. used is called with each of messageReads
// that sql has.
func unruledMessages(sql string, used func(int)) string {
	asked, whole := len(askedRule.FindAllString(sql, -1)), sql
	for i, r := range messageReads {
		if !r.is.MatchString(sql) {
			continue
		}
		used(i)
		if r.needs != nil && !r.needs.MatchString(whole) {
			return r.why + ": but the statement does not ask the rule beside it"
		}
		sql = r.is.ReplaceAllString(sql, " ")
	}
	if n := len(messageTable.FindAllString(sql, -1)); n > asked {
		return "a read of road_events asks no rule: use messagesGiven"
	}
	return ""
}

// TestEveryReadOfTheMessagesAsksTheirRule: every named statement that reads
// the traffic messages leaves out, or states, what their source or publisher
// restricts. A new statement that does neither fails here; each other way to
// read them is one of messageReads, and each of those is in use.
func TestEveryReadOfTheMessagesAsksTheirRule(t *testing.T) {
	used := map[int]bool{}
	reads := 0
	for _, s := range namedList() {
		if !messageTable.MatchString(s.SQL) {
			continue
		}
		reads++
		t.Run(s.Name, func(t *testing.T) {
			if bad := unruledMessages(s.SQL, func(i int) { used[i] = true }); bad != "" {
				t.Error(bad)
			}
		})
	}
	if reads < 20 {
		t.Errorf("only %d statements read the messages: the test looks past them", reads)
	}
	for i, r := range messageReads {
		if !used[i] {
			t.Errorf("no statement reads so any more: %s", r.why)
		}
	}
}

// TestAReadWithoutTheRuleIsFound: each way to forget the rule is named.
func TestAReadWithoutTheRuleIsFound(t *testing.T) {
	ruled := `select e.id from road_events e where e.deleted_at is null and ` + messagesGiven("e", "$1::text[]")
	rewritten := opaque(ruled, "text[]")
	forget(rewritten)
	for name, c := range map[string]struct {
		sql string
		bad bool
	}{
		"asked":                       {ruled, false},
		"asked, parameters opaque":    {rewritten, false},
		"no rule":                     {`select e.id from road_events e where e.feed_key = any($1::text[])`, true},
		"the publisher's alone":       {`select e.id from public.road_events e where ` + messageFree("e"), true},
		"the families alone":          {`select e.id from road_events e where e.feed_key = any((` + ruledFamilies("$1::text[]") + `)::text[])`, true},
		"one of two":                  {ruled + ` union all select x.id from road_events x`, true},
		"the table whole":             {`select e.id from (select * from road_events where deleted_at is null) e`, true},
		"a carried rule not asked":    {`select e.event_id from ` + trafficEventsOf("", "$2::timestamptz") + ` e where e.source_ref = any($1)`, true},
		"a carried rule asked":        {`select e.event_id from ` + trafficEventsOf("", "$2::timestamptz") + ` e where ` + eventPermitted, false},
		"a Land's rule not asked":     {`select e.event_id from ` + trafficEventsOf("$3", "$2::timestamptz") + ` e where e.source_ref = any($1) and e.state_code = $3`, true},
		"a Land's rule asked":         {`select e.event_id from ` + trafficEventsOf("$3", "$2::timestamptz") + ` e where ` + eventPermitted + ` and e.state_code = $3`, false},
		"by the id of an unruled row": {`select (select 1 from road_events e where e.id = k.id) from k`, true},
	} {
		if got := unruledMessages(c.sql, func(int) {}); (got != "") != c.bad {
			t.Errorf("%s: %q", name, got)
		}
	}
}

// TestOneStatusPerKey: the platform's status view has a row per key and
// ledger, so a source that moved from one loader to another has two. No
// statement reads it but through feedStatus and feedStatusOf, which answer the row confirmed
// last; whether a key has a row at all is the same for one row and for two.
func TestOneStatusPerKey(t *testing.T) {
	const one, any = "(one status a key)", "exists (select from control.data_status y where y.key = "
	of := regexp.MustCompile(strings.ReplaceAll(regexp.QuoteMeta(feedStatusOf("KEY")), "KEY", `[a-z0-9_]+\.[a-z_]+`))
	reads := 0
	for _, s := range NamedStatements() {
		sql := of.ReplaceAllString(strings.ReplaceAll(s.SQL, feedStatus, one), one)
		reads += strings.Count(sql, one)
		if sql = strings.ReplaceAll(sql, any, ""); strings.Contains(sql, "control.data_status") {
			t.Errorf("%s reads control.data_status past feedStatus and feedStatusOf", s.Name)
		}
	}
	if reads == 0 {
		t.Error("no statement reads feedStatus: the test looks for a text nothing has")
	}
}

// TestScoredOnceRefusesAReadWithoutItsFloor: a read of the places by name whose
// text holds not one relation and one floor behind it is refused at the start.
func TestScoredOnceRefusesAReadWithoutItsFloor(t *testing.T) {
	from, floor := "\n    from osm_pois p\n", "\n     and ("+poiScore+" >= 0.3)"
	for what, sql := range map[string]string{
		"no relation": "select 1" + floor, "no floor": "select 1" + from, "the floor first": "select 1" + floor + from,
		"two relations": "select 1" + from + from + floor, "two floors": "select 1" + from + floor + floor,
	} {
		if msg := panics(func() { scoredOnce(sql) }); !strings.Contains(msg, "no single floor") {
			t.Errorf("%s: %q", what, msg)
		}
	}
	if got := scoredOnce("select " + poiScore + from + "   where true" + floor); !strings.HasPrefix(got, "select p.score\n") || !strings.HasSuffix(got, "where (p.score >= 0.3)") {
		t.Errorf("read: %s", got)
	}
}
