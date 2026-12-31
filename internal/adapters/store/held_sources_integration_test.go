//go:build integration

package store_test

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/weather"
	"github.com/mavrovde/viafrei-api/internal/testkit/pgtest"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// openFacts are the facts of a source everybody may see and use, of a
// share-alike licence, which alone holds nothing back.
const openFacts = `{"topic": "roads", "notes": [], "display": {"shown": true, "audience": "public", "class": null, "terms_gate": null, "hold_reason": null, "origin_restriction": null},
  "licence": {"share_alike": true, "share_alike_database": true, "use_classes": ["consumer", "non_commercial", "commercial"], "consumer_answers_only": false, "no_redistribution": false}}`

// stateFacts registers source with openFacts, the one at path set to value.
func stateFacts(t *testing.T, cp *pgtest.DB, source, path, value string) {
	t.Helper()
	ownerExec(t, cp, factsOf(source, path, value)...)
}

// owned is ownerExec on one connection of its own to cp, held until t ends,
// for a test that writes many times.
func owned(t *testing.T, cp *pgtest.DB) func(t *testing.T, sqls ...string) {
	t.Helper()
	conn, err := cp.Owner(bounded(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(context.Background()) })
	return func(t *testing.T, sqls ...string) {
		t.Helper()
		for _, q := range sqls {
			if _, err := conn.Exec(bounded(t), q); err != nil {
				t.Fatalf("%s: %v", q, err)
			}
		}
	}
}

// factsOf are the statements of stateFacts.
func factsOf(source, path, value string) []string {
	return []string{`insert into ingestor.sources (id, name, domain, provider, config_sha256, status, publisher, country, added_in, licence_id, attribution, schedule, registered_by)
 values ('` + source + `', 's', 'd', 'p', repeat('0', 64), 'enabled', 'p', 'DE', '0.2.0', 'l', 'a', '{}', 'test') on conflict (id) do nothing`,
		`insert into public.source_facts (source_id, facts, ruling, config_sha256)
 values ('` + source + `', jsonb_set('` + openFacts + `', '` + path + `', '` + value + `'), '{}', 'x') on conflict (source_id) do update set facts = excluded.facts`}
}

// openFor states source open to everybody and of the licence of the sources a
// table takes: share-alike as they are, or not, as a table everybody sees asks.
func openFor(t *testing.T, cp *pgtest.DB, source, label string, alike bool) {
	t.Helper()
	stateFacts(t, cp, source, "{licence}", fmt.Sprintf(`{"label": "%s", "share_alike": %t, "share_alike_database": %t, "use_classes": ["consumer", "non_commercial", "commercial"],
  "consumer_answers_only": false, "no_redistribution": false}`, label, alike, alike))
}

// TestAHeldSourceGivesNoRowToAnyRead: each read of the city traffic, the
// road context, the coaches and the forecast, asked with a family the key's
// gate let through, gives its rows while the source is open and none once
// the source's own facts or its rule hold it back.
func TestAHeldSourceGivesNoRowToAnyRead(t *testing.T) {
	req.Covers(t, "SEC-030")
	now := time.Now()
	coaches := func(ctx context.Context, st *store.Store, _ *pgtest.DB) (int, error) {
		v, err := st.CoachDepartures(ctx, coachQuery(), coachFamilies)
		return len(v.Departures), err
	}
	parkingContext := []string{"ctx_now"}
	for name, c := range map[string]struct {
		seed   []string
		source string
		rows   func(context.Context, *store.Store, *pgtest.DB) (int, error)
	}{
		"street states": {cityTrafficSeed, "hh_verkehrslage", func(ctx context.Context, st *store.Store, _ *pgtest.DB) (int, error) {
			v, err := st.CityStates(ctx, cityQuery(now), cityTrafficFamilies)
			return len(v), err
		}},
		"counting sites": {cityTrafficSeed, "hh_verkehrszaehlstellen", func(ctx context.Context, st *store.Store, _ *pgtest.DB) (int, error) {
			v, err := st.CitySites(ctx, cityQuery(now), "workday", 7, cityTrafficFamilies)
			n := 0
			for _, s := range v.Sites {
				if s.Family == "hh_verkehrszaehlstellen" {
					n++
				}
			}
			return n, err
		}},
		"counts": {cityTrafficSeed, "hh_verkehrszaehlung", func(ctx context.Context, st *store.Store, _ *pgtest.DB) (int, error) {
			v, err := st.CitySites(ctx, cityQuery(now), "workday", 7, cityTrafficFamilies)
			n := 0
			for _, s := range v.Sites {
				if s.Count != nil {
					n++
				}
			}
			return n, err
		}},
		// a profile of another source than its site's
		"profiles": {append(append([]string{}, cityTrafficSeed...), `update public.traffic_count_sites set source_feed = 'hh_verkehrszaehlstellen' where id = 9105`),
			"berlin_verkehrsdetektion", func(ctx context.Context, st *store.Store, _ *pgtest.DB) (int, error) {
				v, err := st.CitySites(ctx, cityQuery(now), "workday", 7, cityTrafficFamilies)
				n := 0
				for _, s := range v.Sites {
					if s.Profile != nil && s.Profile.Family == "berlin_verkehrsdetektion" {
						n++
					}
				}
				return n, err
			}},
		"earlier counts": {cityTrafficSeed, "hh_verkehrszaehlung", func(ctx context.Context, st *store.Store, cp *pgtest.DB) (int, error) {
			var start time.Time
			conn, err := cp.Owner(ctx)
			if err != nil {
				return 0, err
			}
			defer func() { _ = conn.Close(ctx) }()
			if err := conn.QueryRow(ctx, `select min(interval_start) from public.traffic_count_ticks where site_id = 9101`).Scan(&start); err != nil {
				return 0, err
			}
			v, err := st.CityCountsPast(ctx, []int64{9101, 9102}, []time.Time{start}, 15*time.Minute, cityTrafficFamilies)
			return len(v), err
		}},
		"road context": {contextNearSeed, "ctx_near", func(ctx context.Context, st *store.Store, _ *pgtest.DB) (int, error) {
			v, err := st.RoadContext(ctx, contextQuery(now), []string{"ctx_near", "hh_verkehrskameras"})
			return len(v.Rows), err
		}},
		"traffic cameras": {contextNearSeed, "hh_verkehrskameras", func(ctx context.Context, st *store.Store, _ *pgtest.DB) (int, error) {
			v, err := st.RoadContext(ctx, contextQuery(now), []string{"ctx_near", "hh_verkehrskameras"})
			return len(v.Cameras), err
		}},
		"road context beside a parking list": {aroundSeed, "ctx_now", func(ctx context.Context, st *store.Store, _ *pgtest.DB) (int, error) {
			v, err := st.ParkingAround(ctx, parking.AroundQuery{At: aroundAt, Now: now, Context: true, ContextFamilies: parkingContext})
			return len(v.Context), err
		}},
		"parking forecast": {forecastSeed, "fc_test", func(ctx context.Context, st *store.Store, cp *pgtest.DB) (int, error) {
			var id string
			conn, err := cp.Owner(ctx)
			if err != nil {
				return 0, err
			}
			defer func() { _ = conn.Close(ctx) }()
			if err := conn.QueryRow(ctx, `select 'p:' || facility_id from public.parking_forecast_profiles where source_version = 'v1'`).Scan(&id); err != nil {
				return 0, err
			}
			v, err := st.ParkingForecast(ctx, []string{id}, "weekday", []string{"fc_test"}, now)
			return len(v), err
		}},
		"coach stops":        {coachSeed, "flix-stops", coaches},
		"coach times":        {coachSeed, "flix-stop-times", coaches},
		"coach trips":        {coachSeed, "flix-trips", coaches},
		"coach routes":       {coachSeed, "flix-routes", coaches},
		"coach operators":    {coachSeed, "flix-agencies", coaches},
		"coach service days": {coachSeed, "flix-service-dates", coaches},
		"coach predictions": {coachSeed, "flix-trip-updates", func(ctx context.Context, st *store.Store, _ *pgtest.DB) (int, error) {
			v, err := st.CoachDepartures(ctx, coachQuery(), coachFamilies)
			n := 0
			for _, d := range v.Departures {
				if d.RealtimeFamily != "" {
					n++
				}
			}
			return n, err
		}},
	} {
		t.Run(name, func(t *testing.T) {
			st, cp := private(t, c.seed...)
			// Each read is a test of its own, so an open one is compared with
			// its view statement (-parity) before the source is held. The view
			// statements know no hold: a held read is not compared on these rows.
			rows := func(when string, some bool) {
				t.Helper()
				t.Run(when, func(t *testing.T) {
					ctx := bounded(t)
					if !some {
						held, cancel := context.WithTimeout(t.Context(), testBound)
						defer cancel()
						ctx = held
					}
					n, err := c.rows(ctx, st, cp)
					if err != nil || (n > 0) != some {
						t.Errorf("%d rows of %s, %v", n, c.source, err)
					}
				})
			}
			rows("no facts stated", true)
			stateFacts(t, cp, c.source, "{display,shown}", "false")
			rows("held back by its facts", false)
			stateFacts(t, cp, c.source, "{display,shown}", "true")
			rows("open by its facts", true)
			ownerExec(t, cp, `insert into public.contract_source_rules (priority, pattern, excluded, audience, display_class) values (0, '^`+c.source+`$', false, 'public', 'withhold')`)
			rows("withheld by its rule", false)
		})
	}
}

// fingerprints are the reads of the register's fingerprint and of its probe.
func fingerprints(t *testing.T, st *store.Store) (register, probe func() string) {
	t.Helper()
	register = func() string {
		t.Helper()
		v, err := st.FreshnessVersions(bounded(t))
		if err != nil {
			t.Fatal(err)
		}
		return v.Register
	}
	probe = func() string {
		t.Helper()
		v, err := store.RegisterProbe(bounded(t), st)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	return register, probe
}

// TestASourceHeldByItsFactsEndsTheAnswersBefore: the facts of a source are
// part of the register's fingerprint and of both of its probes, so an
// answer read before a source was held back, or let go, is current no more.
// What the facts say beside that ends nothing: a new commit, hash or cadence
// of the configuration leaves the register's fingerprint, though the probe has
// the register read once more, and the same facts again leave both. A rule
// changed alone moves both too. The probe sees facts changed under the time
// they had, and two flags that swap, whichever two.
func TestASourceHeldByItsFactsEndsTheAnswersBefore(t *testing.T) {
	req.Covers(t, "SEC-030")
	st, cp := private(t)
	register, probe := fingerprints(t, st)
	const source = "flix-stops"
	stateFacts(t, cp, source, "{display,shown}", "true")
	open, openProbe := register(), probe()
	stateFacts(t, cp, source, "{display,shown}", "true")
	if register() != open || probe() != openProbe {
		t.Error("the same facts again moved the register")
	}
	ownerExec(t, cp, `update public.source_facts set config_commit = repeat('c', 40), config_sha256 = repeat('9', 64), updated_at = now(),
	   facts = facts || '{"config_commit": "cccc", "config_sha256": "9999", "unit": "u", "cadence_s": 60, "enabled": true}' where source_id = '`+source+`'`)
	if register() != open {
		t.Error("a new commit and hash of the configuration moved the register")
	}
	openProbe = probe()
	for _, c := range [][2]string{{"{display,audience}", `"own"`}, {"{licence,use_classes}", `["consumer"]`}, {"{licence,consumer_answers_only}", "true"}, {"{licence,no_redistribution}", "true"}} {
		stateFacts(t, cp, source, c[0], c[1])
		if register() == open || probe() == openProbe {
			t.Errorf("%s = %s left the register as it was", c[0], c[1])
		}
	}
	stateFacts(t, cp, source, "{display,shown}", "false")
	if register() == open || probe() == openProbe {
		t.Error("a source held back left the register as it was")
	}
	// The hash of a document turns by one bit a value, 32 to the round, so two
	// flags 32 values apart that swap leave it as it was: the time of the write
	// tells them. Facts of 40 flags hold such pairs wherever they lie.
	flags := func(set string) string {
		t.Helper()
		ownerExec(t, cp, `update public.source_facts set updated_at = clock_timestamp(), facts = facts || jsonb_build_object('probe',
		   (select jsonb_agg(i = `+set+`) from generate_series(1, 40) i)) where source_id = '`+source+`'`)
		return probe()
	}
	if flags("1") == flags("33") {
		t.Error("two flags of a source swapped and left the probe as it was")
	}
	ownerExec(t, cp, `delete from public.source_facts where source_id = '`+source+`'`)
	if v := register(); v == open {
		t.Error("facts taken away left the register as it was")
	}
	before := probe()
	ownerExec(t, cp, `insert into public.contract_source_rules (priority, pattern, excluded, audience, display_class) values (0, '^`+source+`$', false, 'public', 'withhold')`)
	if probe() == before {
		t.Error("a rule left the probe as it was")
	}
}

// TestTwoSourcesThatSwapAGroupEndTheAnswersBefore: two sources that swap a
// group of their facts are two others than before: a use class withdrawn from
// the one and given to the other is not left in the kept register (#566).
func TestTwoSourcesThatSwapAGroupEndTheAnswersBefore(t *testing.T) {
	req.Covers(t, "SEC-030")
	st, cp := private(t)
	register, probe := fingerprints(t, st)
	const source, second = "flix-stops", "flix-trips"
	stateFacts(t, cp, source, "{licence,use_classes}", `["consumer"]`)
	stateFacts(t, cp, second, "{display,audience}", `"own"`)
	for _, group := range []string{"licence", "display"} {
		apart, apartProbe := register(), probe()
		ownerExec(t, cp, `update public.source_facts a set facts = jsonb_set(a.facts, '{`+group+`}', b.facts -> '`+group+`')
	   from public.source_facts b where a.source_id in ('`+source+`', '`+second+`') and b.source_id in ('`+source+`', '`+second+`') and a.source_id <> b.source_id`)
		if register() == apart || probe() == apartProbe {
			t.Errorf("two sources swapped their %s and left the register as it was", group)
		}
	}
	// The parity replay reads the rows this test leaves, and the frozen
	// statement knows no facts of a source: none are left.
	ownerExec(t, cp, `delete from public.source_facts where source_id in ('`+source+`', '`+second+`')`)
}

// TestASourceIsReadByItsOwnFacts: a source known by its facts alone (no
// register row, named nowhere in the code) has the terms and the domain they
// state; one that is held, for own keys, or without facts is not opened by
// a plan of every source. A source with a register row too has the uses of
// its facts and else the stricter terms of the two, and the log says which
// differ.
func TestASourceIsReadByItsOwnFacts(t *testing.T) {
	store.UnknownToThePlatform(t)
	req.Covers(t, "SEC-030")
	st, cp := private(t)
	exec := owned(t, cp)
	var logs bytes.Buffer
	st.WithRegisterSnapshot(0, 0).WithReferenceVersions(0).WithLogger(slog.New(slog.NewTextHandler(&logs, nil)))
	register := func(t *testing.T) []access.Terms {
		t.Helper()
		v, err := st.Register(bounded(t))
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	refusal := func(reg []access.Terms, source string, audience access.Audience) access.Refusal {
		return access.NewGate(reg, access.Plan{Name: "site", UseClass: "consumer", Sources: []string{access.EverySource}}, audience, nil, nil).Refused(source)
	}
	const invented = "invented-town-works"
	t.Run("its facts alone", func(t *testing.T) {
		exec(t, factsOf(invented, "{topic}", `"parking"`)...)
		reg := register(t)
		i := slices.IndexFunc(reg, func(v access.Terms) bool { return v.Family == invented })
		if i < 0 {
			t.Fatal("a source with facts alone is not in the register")
		}
		if v := reg[i]; v.Domain != "parking" || !slices.Equal(v.UseClasses, []access.UseClass{"consumer", "non_commercial", "commercial"}) {
			t.Errorf("terms %+v", v)
		}
		if got := refusal(reg, invented, access.AudienceOwn); got != access.Allowed {
			t.Errorf("refused as %q", got)
		}
		if got := refusal(reg, invented, access.AudiencePublic); got != access.NotInPlan {
			t.Errorf("a public key: %q", got)
		}
	})
	t.Run("open to own keys alone", func(t *testing.T) {
		for _, c := range []struct{ path, value string }{{"{display,audience}", `"own"`}, {"{licence,no_redistribution}", "true"}, {"{display,class}", `"no_redistribution"`}} {
			exec(t, factsOf(invented, c.path, c.value)...)
			if got := refusal(register(t), invented, access.AudienceOwn); got != access.Allowed {
				t.Errorf("%s = %s, an own key: %q", c.path, c.value, got)
			}
			// A public key whose plan names it is refused.
			named := access.Plan{Name: "partner", UseClass: "consumer", Sources: []string{invented}}
			if got := access.NewGate(register(t), named, access.AudiencePublic, nil, nil).Refused(invented); got == access.Allowed {
				t.Errorf("%s = %s: open to a public key", c.path, c.value)
			}
		}
	})
	t.Run("without facts", func(t *testing.T) {
		exec(t, `delete from public.source_facts where source_id = '`+invented+`'`)
		if got := refusal(register(t), invented, access.AudienceOwn); got != access.Unreviewed {
			t.Errorf("without facts or register row: %q", got)
		}
	})

	// With a register row the stricter of the two holds, and the log names it.
	const both = "tankerkoenig"
	terms := func(t *testing.T) access.Terms {
		t.Helper()
		reg := register(t)
		i := slices.IndexFunc(reg, func(v access.Terms) bool { return v.Family == both })
		if i < 0 {
			t.Fatalf("%s is not in the register", both)
		}
		return reg[i]
	}
	t.Run("beside a register row", func(t *testing.T) {
		before := terms(t)
		exec(t, factsOf(both, "{licence,use_classes}", "[]")...)
		logs.Reset()
		if got := terms(t); len(before.UseClasses) == 0 || len(got.UseClasses) != 0 {
			t.Errorf("uses before %v, with facts that permit none %v", before.UseClasses, got.UseClasses)
		}
		if got := logs.String(); !strings.Contains(got, "family="+both) || !strings.Contains(got, "use_classes") {
			t.Errorf("the difference is not logged: %s", got)
		}
		exec(t, factsOf(both, "{display,audience}", `"own"`)...)
		if got := terms(t); got.Audience != access.AudienceOwn {
			t.Errorf("audience %q", got.Audience)
		}
		logs.Reset()
		exec(t, factsOf(both, "{display,origin_restriction}", `"some_police"`)...)
		if got := terms(t); got.HoldReason != "origin_restricted" {
			t.Errorf("a restricted origin: %q", got.HoldReason)
		}
		if got := logs.String(); !strings.Contains(got, "origin_restriction") {
			t.Errorf("the restricted origin is not logged as a difference: %s", got)
		}
	})
	// The credit line is the one its facts state; without one the register's.
	// An answer's credit comes from the provenance, which an instance keeps and
	// renews in the background (KeepProvenance), reading its rows again only when
	// their probe moved: as set by default, the next renewal gives the new line.
	// The one statement reads it at once.
	t.Run("the credit line beside a register row", func(t *testing.T) {
		kept, one := storeWith(t, cp.ReaderURL), storeWith(t, cp.ReaderURL, oneStatement)
		credit := func(t *testing.T) string {
			t.Helper()
			v, err := st.Sources(bounded(t), []string{both})
			if err != nil || len(v) != 1 {
				t.Fatalf("%d sources, %v", len(v), err)
			}
			if err := store.RenewProvenance(bounded(t), kept); err != nil {
				t.Fatal(err)
			}
			for name, s := range map[string]*store.Store{"kept": kept, "one statement": one} {
				p, err := s.Provenance(bounded(t), []string{both}, "de")
				if err != nil || len(p) != 1 || p[0].Source.AttributionText != v[0].AttributionText {
					t.Fatalf("%s: the provenance %+v beside %q, %v", name, p, v[0].AttributionText, err)
				}
			}
			return v[0].AttributionText
		}
		exec(t, `delete from public.source_facts where source_id = '`+both+`'`)
		registered := credit(t)
		for _, c := range []struct{ value, want string }{{`"Invented Town, CC BY 4.0"`, "Invented Town, CC BY 4.0"}, {`" "`, registered}, {"null", registered}} {
			exec(t, factsOf(both, "{licence,credit}", c.value)...)
			if got := credit(t); got != c.want || registered == "" {
				t.Errorf("with the credit %s: %q, want %q", c.value, got, c.want)
			}
		}
	})
	// So is the page the credit links to: a publisher that moves its page is
	// followed with the configuration alone, the register row kept as it was.
	t.Run("the page of the credit beside a register row", func(t *testing.T) {
		kept, one := storeWith(t, cp.ReaderURL), storeWith(t, cp.ReaderURL, oneStatement)
		page := func(t *testing.T) string {
			t.Helper()
			if err := store.RenewProvenance(bounded(t), kept); err != nil {
				t.Fatal(err)
			}
			var pages []string
			for name, s := range map[string]*store.Store{"kept": kept, "one statement": one} {
				p, err := s.Provenance(bounded(t), []string{both}, "de")
				if err != nil || len(p) != 1 || p[0].Source.SourceURL == nil {
					t.Fatalf("%s: the provenance %+v, %v", name, p, err)
				}
				pages = append(pages, *p[0].Source.SourceURL)
			}
			if pages[0] != pages[1] {
				t.Fatalf("the kept read and the one statement link to %q", pages)
			}
			return pages[0]
		}
		exec(t, `update public.source_register set source_url = 'https://town.example/old' where source_id = (select register_id from contract_sources where source_ref = '`+both+`')`)
		exec(t, `delete from public.source_facts where source_id = '`+both+`'`)
		if got := page(t); got != "https://town.example/old" {
			t.Fatalf("without facts: %q, want the register's page", got)
		}
		for _, c := range []struct{ value, want string }{{`"https://town.example/new"`, "https://town.example/new"}, {`" "`, "https://town.example/old"}, {"null", "https://town.example/old"}} {
			exec(t, factsOf(both, "{page}", c.value)...)
			if got := page(t); got != c.want {
				t.Errorf("with the page %s: %q, want %q", c.value, got, c.want)
			}
		}
	})
}

// TestEveryRestrictingFactHoldsTheSourceUnlessItIsStatedOpen walks every fact
// the register read asks for, each alone from the open state. A restricting
// one refuses the source to ViaFrei's own keys, a plan of every source
// included, when it restricts, is missing or is anything unknown, whether
// the source has a register row or not. Every one, restricting or not, moves
// the register's probe and fingerprint, so no stored answer outlives it. The
// facts are the code's own list (FactFields).
func TestEveryRestrictingFactHoldsTheSourceUnlessItIsStatedOpen(t *testing.T) {
	req.Covers(t, "SEC-030")
	st, cp := private(t)
	exec := owned(t, cp)
	st.WithRegisterSnapshot(0, 0).WithReferenceVersions(0)
	// More values that restrict, beside those the facts never have.
	also := map[string][]string{
		"display,shown":              {"false"},
		"display,class":              {`"withhold"`},
		"display,terms_gate":         {`"some-terms-1"`},
		"display,hold_reason":        {`"some_reason"`},
		"display,origin_restriction": {`"some_police"`},
		"licence,use_classes":        {"[]", `["commercial"]`, `["consumer", "everything"]`},
		"notes":                      {`[{"text": "to be said"}]`},
		"topic":                      {`"no such domain"`},
	}
	// The fields are the code's own list, so one added there is walked here.
	restricting, alone, stated := map[string][]string{}, map[string][]string{}, map[string][]string{}
	for _, f := range store.FactFields() {
		if !f.Restricts {
			stated[f.Path] = []string{`"https://example.test/changed"`}
			continue
		}
		values := append(also[f.Path], "17", "{}", "[17]")
		delete(also, f.Path)
		if !f.Text {
			values = append(values, `"no such value"`)
			// No class of its own is what an open source states.
			if f.Path != "display,class" {
				values = append(values, "null")
			}
		}
		// Restricting for a source without a register row alone: any other is
		// answered under its pattern's domain.
		if f.Path == "topic" {
			alone[f.Path] = values
		} else {
			restricting[f.Path] = values
		}
	}
	if len(also) > 0 || len(restricting) < 12 || len(alone) != 1 || len(stated) == 0 {
		t.Fatalf("the walk covers %d restricting facts, %d alone, %d stated; of no fact: %v", len(restricting), len(alone), len(stated), also)
	}

	const invented, both = "invented-town-works", "tankerkoenig"
	// The reads are the whole test's: they are compared with the platform's
	// (-args -parity) at its end, when the sources state nothing any more.
	read := func() context.Context { return bounded(t) }
	state := func(t *testing.T, source string) (refused access.Refusal, probe, version string) {
		t.Helper()
		reg, err := st.Register(read())
		if err != nil {
			t.Fatal(err)
		}
		probe, err = store.RegisterProbe(read(), st)
		if err != nil {
			t.Fatal(err)
		}
		v, err := st.FreshnessVersions(read())
		if err != nil {
			t.Fatal(err)
		}
		plan := access.Plan{Name: "site", UseClass: "consumer", Sources: []string{access.EverySource}}
		return access.NewGate(reg, plan, access.AudienceOwn, nil, nil).Refused(source), probe, v.Register
	}
	for _, source := range []string{invented, both} {
		exec(t, factsOf(source, "{display,shown}", "true")...)
		open, openProbe, openVersion := state(t, source)
		if open != access.Allowed {
			t.Fatalf("%s with open facts: %q", source, open)
		}
		check := func(t *testing.T, field, what string, holds bool) {
			t.Helper()
			refused, probe, version := state(t, source)
			if holds && refused == access.Allowed {
				t.Errorf("%s, %s %s: not refused", source, field, what)
			}
			if probe == openProbe || version == openVersion {
				t.Errorf("%s, %s %s: probe moved %t, fingerprint moved %t", source, field, what, probe != openProbe, version != openVersion)
			}
		}
		walk := func(fields map[string][]string, holds bool) {
			t.Helper()
			for field, values := range fields {
				for _, v := range values {
					t.Run(source+" "+field+" = "+v, func(t *testing.T) {
						exec(t, factsOf(source, "{"+field+"}", v)...)
						check(t, field, "= "+v, holds)
					})
				}
				if holds {
					t.Run(source+" without "+field, func(t *testing.T) {
						exec(t, factsOf(source, "{display,shown}", "true")...)
						exec(t, `update public.source_facts set facts = facts #- '{`+field+`}' where source_id = '`+source+`'`)
						check(t, field, "missing", true)
					})
				}
			}
		}
		walk(restricting, true)
		walk(stated, false)
		if source == invented {
			walk(alone, true)
		}
		exec(t, factsOf(source, "{display,shown}", "true")...)
		if refused, probe, version := state(t, source); refused != access.Allowed || probe != openProbe || version != openVersion {
			t.Errorf("%s: the open facts again are not the open state", source)
		}
		exec(t, `delete from public.source_facts where source_id = '`+source+`'`)
	}
}

// TestAnInventedCityIsAnsweredByItsFactsAndOneRow: a source with its facts
// and one row of the city roadworks, named nowhere in the code, appears
// around a position over a window ahead and now, to ViaFrei's own key; one
// whose facts do not show it, or that is for another audience and a public
// key, does not.
func TestAnInventedCityIsAnsweredByItsFactsAndOneRow(t *testing.T) {
	store.UnknownToThePlatform(t)
	req.Covers(t, "SEC-030", "FR-ROAD-006")
	const invented = "invented-town-works"
	st, cp := private(t)
	exec := owned(t, cp)
	st.WithRegisterSnapshot(0, 0).WithReferenceVersions(0)
	exec(t, factsOf(invented, "{display,shown}", "true")...)
	exec(t, `insert into opendata_roadworks (source_feed, source_publisher, site_id, kind, title, closure, props, geom, anchor, content_hash,
    first_seen_at, last_seen_at, starts_at, ends_at, place_text)
  select '`+invented+`', 'Synthetic city', 'one', 'roadworks', 'Leitungsarbeiten', false, '{}', p, p, 'h', now() - interval '2 days', now(),
    now() + interval '1 day', now() + interval '3 days', 'Marktplatz' from (select st_setsrid(st_makepoint(7.2200, 51.5400), 4326) p) x`)
	now := time.Now()
	read := func(t *testing.T, audience access.Audience, plan access.Plan, ahead bool) int {
		t.Helper()
		reg, err := st.Register(bounded(t))
		if err != nil {
			t.Fatal(err)
		}
		gate := access.NewGate(reg, plan, audience, nil, nil)
		families := access.Answering(reg, "roads")
		f := roads.Filter{MinSeverity: roads.SeverityInfo, From: now, Until: now.Add(7 * 24 * time.Hour), Ahead: ahead}
		if ahead {
			families = access.WithRows(nil, reg, access.RowsCityWorks)
		}
		permitted := slices.DeleteFunc(families, func(f string) bool { return !gate.Permits(f) })
		if len(permitted) == 0 {
			return 0
		}
		p, err := st.SituationsNear(bounded(t), roads.AreaQuery{At: geo.Point{Lat: 51.5400, Lon: 7.2200}, RadiusM: 2000, Limit: 50, Filter: f}, roads.Families{Roads: permitted}, now)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, s := range p.Items {
			if s.Family == invented {
				n++
			}
		}
		return n
	}
	site := access.Plan{Name: "site", UseClass: "consumer", Sources: []string{access.EverySource}}
	partner := access.Plan{Name: "partner", UseClass: "consumer", Sources: []string{invented}}
	t.Run("open", func(t *testing.T) {
		for _, ahead := range []bool{true, false} {
			if n := read(t, access.AudienceOwn, site, ahead); n != 1 {
				t.Errorf("ahead %t: %d rows of the invented city, want 1", ahead, n)
			}
		}
		if n := read(t, access.AudiencePublic, partner, true); n != 1 {
			t.Errorf("a public key whose plan names it: %d rows, want 1", n)
		}
	})
	t.Run("for own keys only", func(t *testing.T) {
		exec(t, factsOf(invented, "{display,audience}", `"own"`)...)
		if own, public := read(t, access.AudienceOwn, site, true), read(t, access.AudiencePublic, partner, true); own != 1 || public != 0 {
			t.Errorf("for own keys only: %d rows to an own key, %d to a public one", own, public)
		}
	})
	t.Run("not shown", func(t *testing.T) {
		exec(t, factsOf(invented, "{display,shown}", "false")...)
		for _, ahead := range []bool{true, false} {
			if n := read(t, access.AudienceOwn, site, ahead); n != 0 {
				t.Errorf("ahead %t: %d rows of a source not shown", ahead, n)
			}
		}
	})
}

// TestARowInEitherStoreOfCityRoadworksIsKnown: a source with one row in the
// second store of the cities' roadworks is a city with roadworks too.
func TestARowInEitherStoreOfCityRoadworksIsKnown(t *testing.T) {
	store.UnknownToThePlatform(t)
	const source = "invented-second-store"
	st, cp := private(t)
	st.WithRegisterSnapshot(0, 0).WithReferenceVersions(0)
	stateFacts(t, cp, source, "{display,shown}", "true")
	works := func() bool {
		t.Helper()
		reg, err := st.Register(bounded(t))
		if err != nil {
			t.Fatal(err)
		}
		return slices.Contains(access.WithRows(nil, reg, access.RowsCityWorks), source)
	}
	if works() {
		t.Error("a source without rows is a city with roadworks")
	}
	ownerExec(t, cp, work(source, "one:1", "Marktplatz", "", "7.22", "51.54", yesterday, nextWeek, "", ""))
	if !works() {
		t.Error("a row of the second store is not known")
	}
}

// TestAHeldSourceIsNotAnsweredUnderAnothersName: a source whose answers name
// it as the weather warnings' family is answered as that while it is open to
// every key and use; held back by its facts, its rule or its register row, no
// name lets its warning pass from the next read of the register on. A key that
// may read the warnings' family is all the statement is asked with.
func TestAHeldSourceIsNotAnsweredUnderAnothersName(t *testing.T) {
	store.UnknownToThePlatform(t)
	req.Covers(t, "SEC-030")
	const source, name = "invented-warnings", "dwd_warnings"
	st, cp := private(t)
	exec := owned(t, cp)
	st.WithRegisterSnapshot(0, 0).WithReferenceVersions(0)
	named := func(t *testing.T, path, value string) {
		t.Helper()
		exec(t, factsOf(source, path, value)...)
		exec(t, `update public.source_facts set facts = jsonb_set(jsonb_set(jsonb_set(facts || '{"topic": "weather", "answers": {"public_name": "`+name+`"}}',
     '{licence,share_alike}', 'false'), '{licence,share_alike_database}', 'false'), '`+path+`', '`+value+`') where source_id = '`+source+`'`)
	}
	named(t, "{display,shown}", "true")
	exec(t, warningOf(source))
	rows := func(t *testing.T, what string, want int) {
		t.Helper()
		if _, err := st.Register(bounded(t)); err != nil {
			t.Fatal(err)
		}
		if got := warningsAsked(t, st, name); len(got) != want || want == 1 && got[0] != name {
			t.Errorf("%s: warnings of %q, want %d", what, got, want)
		}
	}
	rows(t, "open", 1)
	for _, c := range [][2]string{{"{display,shown}", "false"}, {"{display,audience}", `"own"`}, {"{display,hold_reason}", `"some_reason"`}, {"{display,terms_gate}", `"some-terms-1"`},
		{"{licence,use_classes}", `["consumer"]`}, {"{notes}", `[{"text": "to be said"}]`}, {"{topic}", `"no such domain"`}} {
		t.Run(c[0], func(t *testing.T) {
			named(t, c[0], c[1])
			rows(t, c[1], 0)
		})
	}
	// A share-alike source is answered by its own name alone, to a key that
	// may read it: its rows carry their own credit.
	for _, path := range []string{"{licence,share_alike}", "{licence,share_alike_database}"} {
		t.Run(path, func(t *testing.T) {
			named(t, path, "true")
			rows(t, path, 0)
			if got := warningsAsked(t, st, source); !slices.Equal(got, []string{source}) {
				t.Errorf("asked by its own name: %q", got)
			}
		})
	}
	named(t, "{display,shown}", "true")
	rows(t, "open again", 1)
	for _, set := range []string{"display_class = 'withhold'", "audience = 'own'", "terms_gate = 'some-terms-1'", "hold_reason = 'some_reason'", "origin_restriction = 'some_police'"} {
		t.Run("its rule: "+set, func(t *testing.T) {
			exec(t, `insert into public.contract_source_rules (priority, pattern, excluded, audience, display_class) values (0, '^`+source+`$', false, 'public', 'open')`,
				`update public.contract_source_rules set `+set+` where pattern = '^`+source+`$'`)
			rows(t, set, 0)
			// A restricted origin holds nothing back: like a share-alike source's,
			// its rows carry their own credit and are answered by their own name.
			if strings.HasPrefix(set, "origin_restriction") {
				if got := warningsAsked(t, st, source); !slices.Equal(got, []string{source}) {
					t.Errorf("asked by its own name: %q", got)
				}
			}
			exec(t, `delete from public.contract_source_rules where pattern = '^`+source+`$'`)
		})
	}
	rows(t, "without the rule", 1)
}

// warningOf is a weather warning of source in force at the point
// warningsAsked asks about, where the fixture has none.
func warningOf(source string) string {
	return `insert into domains.weather_warnings (source_id, external_id, identifier, warncell_id, version, event, level, headline, official_sha256, area_sha256, valid_from, valid_to, geom)
 values ('` + source + `', 'i:1:1', 'i', '1', 1, 'FROST', 2, 'Invented', repeat('0', 64), repeat('0', 64), now() - interval '1 hour', now() + interval '1 hour',
   st_multi(st_buffer(st_setsrid(st_makepoint(4.2, 54.2), 4326), 0.1)))`
}

// warningsAsked are the families of the warnings at warningOf's point, asked
// with the family name alone.
func warningsAsked(t *testing.T, st *store.Store, name string) []string {
	t.Helper()
	sc, err := st.WarningsAt(bounded(t), weather.Query{At: geo.Point{Lat: 54.2, Lon: 4.2}, MinLevel: 0, Limit: 5}, []string{name}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	out := []string{}
	for _, w := range sc.Warnings {
		out = append(out, w.Family)
	}
	return out
}
