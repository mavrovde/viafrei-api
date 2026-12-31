//go:build integration

package store_test

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/dbcontract"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/fixtures"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// seed loads the tiny fixture set and its planted rows into the shared test
// database. TestMain runs it once, as setup: generating and loading the
// fixtures is outside every test body's bound, which it would otherwise spend
// in whichever test happened to ask first.
// seedRows are the store tests' rows: the tiny set and its planted rows.
func seedRows() (string, error) {
	var buf bytes.Buffer
	if _, err := fixtures.Generate(&buf, "tiny", 1, dbcontract.ContractVersion); err != nil {
		return "", err
	}
	err := fixtures.Planted(&buf, "tiny", 1, dbcontract.ContractVersion)
	return buf.String(), err
}

// seeded opens a store on the shared test database, which TestMain seeded.
func seeded(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(context.Background(), readerConfig(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	return st
}

func TestRegisterReadsEveryFamilysTerms(t *testing.T) {
	req.Covers(t, "SEC-030")
	reg, err := seeded(t).Register(bounded(t))
	if err != nil {
		t.Fatal(err)
	}
	byFamily := map[string]access.Terms{}
	for _, r := range reg {
		byFamily[r.Family] = r
	}
	// Expected from docs/test-data.md, not from the code under test.
	if g := byFamily["chargepool_gamma"]; !slices.Equal(g.UseClasses, []access.UseClass{"consumer"}) || g.AcceptanceRequired {
		t.Errorf("restricted-purpose family: %+v", g)
	}
	// A family that needs accepting is versioned by its terms gate.
	if d := byFamily["truckpark_sid_static"]; !d.AcceptanceRequired || d.Version != "sid-terms-1" {
		t.Errorf("terms family: %+v", d)
	}
	if e := byFamily["roads_epsilon"]; e.Family == "" || len(e.UseClasses) != 0 {
		t.Errorf("unreviewed family: %+v", e)
	}
	if len(reg) < 20 {
		t.Errorf("only %d families read", len(reg))
	}
}

func TestSourcesReadsTheAllowedFamiliesOnly(t *testing.T) {
	req.Covers(t, "SEC-031")
	st := seeded(t)
	got, err := st.Sources(bounded(t), []string{"roads_alpha", "charge_beta", "no-such-family"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Family != "charge_beta" || got[1].Family != "roads_alpha" {
		t.Fatalf("read %+v", got)
	}
	if b := got[0]; !b.ShareAlike || b.ShareAlikeOffer == nil || b.Publisher == "" || b.TermsURL == nil {
		t.Errorf("share-alike attribution: %+v", b)
	}
	none, err := st.Sources(bounded(t), nil)
	if err != nil || len(none) != 0 {
		t.Fatalf("an empty allowed set read %d families: %v", len(none), err)
	}
}

func TestRegisterAndSourcesReportStorageFaults(t *testing.T) {
	st := seeded(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := st.Register(ctx); err == nil {
		t.Error("Register on an ended context succeeded")
	}
	if _, err := st.Sources(ctx, []string{"x"}); err == nil {
		t.Error("Sources on an ended context succeeded")
	}
}

// TestTheRegisterFingerprintMovesWithEveryLicenceInput: whatever decides a
// source's terms, in its register row, its notes or its own facts (#584),
// moves the version an answer is cached under when it changes, and puts it
// back when it is as it was. It does so in a store that reads the fingerprint
// every time and in one that keeps it for minutes while the probe of its rows
// (referenceProbe) stays, so an input the probe leaves out is found too.
func TestTheRegisterFingerprintMovesWithEveryLicenceInput(t *testing.T) {
	req.Covers(t, "NFR-PERF-005", "SEC-030")
	v := settingsOf(t, "invented_town_list")
	row := func(set string) string {
		return "update public.source_register set " + set + " where source_id = '" + v.source + "'"
	}
	note := func(set string) string {
		return "update public.source_register_notes set " + set + " where source_id = '" + v.source + "' and lang = 'de'"
	}
	fact := func(path, value string) string {
		return "update public.source_facts set facts = jsonb_set(facts, '" + path + "', '" + value + "') where source_id = '" + v.source + "'"
	}
	v.exec(t, fact("{licence,use_classes}", `["consumer"]`), fact("{licence,credit}", `"Town"`), fact("{licence,changes}", `"changed"`), fact("{topic}", `"roads"`), fact("{notes}", `[]`), fact("{page}", "null"))
	keeps := storeWith(t, v.cp.ReaderURL).WithReferenceVersions(5 * time.Minute)
	version := func(t *testing.T) (read, kept string) {
		t.Helper()
		var of [2]string
		for i, st := range []*store.Store{v.st, keeps} {
			got, err := store.ReadVersions(bounded(t), st)
			if err != nil || got.Register == "" || len(got.Families) == 0 {
				t.Fatalf("versions %+v, %v", got, err)
			}
			of[i] = got.Register
		}
		return of[0], of[1]
	}
	moves := func(t *testing.T, base, do, undo string) {
		t.Helper()
		v.exec(t, do)
		read, kept := version(t)
		v.exec(t, undo)
		if read == base {
			t.Error("it changed and the fingerprint did not")
		}
		if kept != read {
			t.Error("it changed and the probe did not: the kept fingerprint is still told")
		}
		if read, kept := version(t); read != base || kept != base {
			t.Errorf("undone, the fingerprint is %q read and %q kept, want %q", read, kept, base)
		}
	}
	base, _ := version(t)
	for _, change := range []struct{ name, do, undo string }{
		{"the register's version", row("register_version = register_version + 1"), row("register_version = register_version - 1")},
		{"the register's note", note("body = body || ' (probe)'"), note("body = left(body, -8)")},
		{"the uses of its facts", fact("{licence,use_classes}", `["consumer", "commercial"]`), fact("{licence,use_classes}", `["consumer"]`)},
		{"the credit of its facts", fact("{licence,credit}", `"Other town"`), fact("{licence,credit}", `"Town"`)},
		{"the page of its facts", fact("{page}", `"https://town.example/new"`), fact("{page}", "null")},
		{"the changes of its facts", fact("{licence,changes}", `"summed up"`), fact("{licence,changes}", `"changed"`)},
		{"the topic of its facts", fact("{topic}", `"transit"`), fact("{topic}", `"roads"`)},
		{"a note of its facts", fact("{notes}", `[{"kind": "condition", "lang": "de", "body": "x"}]`), fact("{notes}", `[]`)},
	} {
		t.Run(change.name, func(t *testing.T) { moves(t, base, change.do, change.undo) })
	}
	// What the facts state too counts from the register once they are gone.
	v.exec(t, "delete from public.source_facts where source_id = '"+v.source+"'")
	base, _ = version(t)
	for name, change := range map[string][2]string{
		"the register's uses":        {row("use_classes = '{consumer,commercial}'"), row("use_classes = '{consumer}'")},
		"the register's attribution": {row("attribution_text = 'Other'"), row("attribution_text = 'As registered'")},
	} {
		t.Run(name, func(t *testing.T) { moves(t, base, change[0], change[1]) })
	}
}

// TestAFamilyVersionMovesWithItsDataAsOf is the clock-skew case of the load
// tests: the source's data_as_of moves while its freshness version stays the
// same. Every answer renders its age, staleness and Last-Modified from
// data_as_of, so the version the HTTP cache compares, and the one an answer
// is tagged with, must move with it, and the two must stay equal.
func TestAFamilyVersionMovesWithItsDataAsOf(t *testing.T) {
	req.Covers(t, "NFR-PERF-005")
	st := seeded(t)
	seedChanges(t, "source_freshness.data_as_of")
	ctx := bounded(t)
	conn, err := db.Owner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.WithoutCancel(ctx)) }()
	const family = "chargepool_gamma"
	tagged := func() string {
		t.Helper()
		fs, err := st.Provenance(ctx, []string{family}, "en")
		if err != nil || len(fs) != 1 {
			t.Fatalf("provenance %+v, %v", fs, err)
		}
		return fs[0].Version
	}
	base, err := st.FreshnessVersions(ctx)
	if err != nil || base.Families[family] == "" {
		t.Fatalf("versions %+v, %v", base, err)
	}
	if got := tagged(); got != base.Families[family] {
		t.Fatalf("the answer is tagged %q, the cache compares %q", got, base.Families[family])
	}
	for _, c := range []struct{ shift, back string }{
		{"+ interval '10 minutes'", "- interval '10 minutes'"},
		{"- interval '30 days'", "+ interval '30 days'"},
	} {
		shift := c.shift
		if _, err := conn.Exec(ctx, `update contract.source_freshness set data_as_of = data_as_of `+shift+` where source_ref = $1`, family); err != nil {
			t.Fatal(err)
		}
		moved, err := st.FreshnessVersions(ctx)
		answer := tagged()
		if _, uerr := conn.Exec(ctx, `update contract.source_freshness set data_as_of = data_as_of `+c.back+` where source_ref = $1`, family); uerr != nil {
			t.Fatal(uerr)
		}
		if err != nil || moved.Families[family] == base.Families[family] {
			t.Errorf("data_as_of moved %s and the version did not: %q (%v)", shift, moved.Families[family], err)
		}
		if answer != moved.Families[family] {
			t.Errorf("after data_as_of moved %s the answer is tagged %q, the cache compares %q", shift, answer, moved.Families[family])
		}
		if back, err := st.FreshnessVersions(ctx); err != nil || back.Families[family] != base.Families[family] {
			t.Errorf("data_as_of moved back and the version is %q, want %q (%v)", back.Families[family], base.Families[family], err)
		}
	}
}

// TestTheLampsVersionsMoveWithWhatItJudges: the road lamp judges a family by
// its newest confirmation and reads the coverage of traffic messages and the
// junctions' states, so a confirmation moves that family's confirmation
// version and no data version, and a coverage row or a junction's state moves
// the lamp's reference and not the register.
func TestTheLampsVersionsMoveWithWhatItJudges(t *testing.T) {
	req.Covers(t, "NFR-PERF-005", "FR-ROAD-004")
	st := seeded(t)
	seedChanges(t, "source_freshness.confirmed_at", "source_freshness.confirm_interval_s", "source_freshness.updates_paused", "message_coverage.current_only", "junction.state_code")
	ctx := bounded(t)
	conn, err := db.Owner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.WithoutCancel(ctx)) }()
	const family = "chargepool_gamma"
	read := func() provenance.Versions {
		t.Helper()
		vs, err := st.FreshnessVersions(ctx)
		if err != nil || vs.LampReference == "" || vs.Confirmations[family] == "" {
			t.Fatalf("versions %+v, %v", vs, err)
		}
		return vs
	}
	exec := func(sql string) {
		t.Helper()
		if _, err := conn.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	base := read()
	var junction string
	var state *string
	owner(t, `select junction_id, state_code from contract.junction order by junction_id limit 1`, &junction, &state)
	var held struct {
		at       *string
		interval *int64
		paused   bool
	}
	owner(t, `select confirmed_at::text, confirm_interval_s::bigint, updates_paused from contract.source_freshness where source_ref = '`+family+`'`, &held.at, &held.interval, &held.paused)
	t.Cleanup(func() {
		ctx := context.WithoutCancel(ctx)
		c, err := db.Owner(ctx)
		if err != nil {
			t.Error(err)
			return
		}
		defer func() { _ = c.Close(ctx) }()
		for _, sql := range []string{
			`update contract.source_freshness set confirmed_at = ` + literal(held.at) + `, confirm_interval_s = ` + literal(held.interval) + `, updates_paused = ` + fmt.Sprint(held.paused) + ` where source_ref = '` + family + `'`,
			`delete from contract.message_coverage where state_code = '96'`,
			`update contract.junction set state_code = ` + literal(state) + ` where junction_id = '` + junction + `'`,
		} {
			if _, err := c.Exec(ctx, sql); err != nil {
				t.Error(err)
			}
		}
	})
	seen := map[string]bool{base.Confirmations[family]: true}
	for _, change := range []string{
		`update contract.source_freshness set confirmed_at = '2102-01-01T00:30:00Z' where source_ref = '` + family + `'`,
		`update contract.source_freshness set confirm_interval_s = 301 where source_ref = '` + family + `'`,
		`update contract.source_freshness set updates_paused = true where source_ref = '` + family + `'`, // paused by its budget
	} {
		before := read()
		exec(change)
		moved := read()
		if seen[moved.Confirmations[family]] {
			t.Errorf("%s did not move the confirmation version %q", change, moved.Confirmations[family])
		}
		seen[moved.Confirmations[family]] = true
		// The confirmation interval is the family's freshness target too
		// (the platform keeps one interval), so it moves the register.
		registerMoves := strings.Contains(change, "confirm_interval_s")
		if moved.Families[family] != base.Families[family] || (moved.Register != before.Register) != registerMoves || moved.LampReference != base.LampReference {
			t.Errorf("%s moved more than the confirmation version: %+v", change, moved)
		}
	}
	refs := map[string]bool{base.LampReference: true}
	for _, change := range []string{
		`insert into vf_seed.message_coverage (state_code, source_ref, coverage_role, current_only) values ('96', '` + family + `', 'own', true)`,
		`update contract.message_coverage set current_only = false where state_code = '96'`,
		`update contract.junction set state_code = '96' where junction_id = '` + junction + `'`,
	} {
		before := read().Register
		exec(change)
		moved := read()
		if refs[moved.LampReference] {
			t.Errorf("%s did not move the lamp's reference %q", change, moved.LampReference)
		}
		refs[moved.LampReference] = true
		if moved.Register != before {
			t.Errorf("%s moved the register", change)
		}
	}
}

// TestTheRulesReferenceMovesWithTheRuleRows: the curated rules carry no
// freshness version of their own, so an edited, added or removed rule or
// topic moves the rules reference, and nothing else moves with it.
func TestTheRulesReferenceMovesWithTheRuleRows(t *testing.T) {
	req.Covers(t, "NFR-PERF-005", "FR-RULES-001")
	st := seeded(t)
	seedChanges(t, "rule_topic.reviewed_on", "rule_statement.body")
	ctx := bounded(t)
	conn, err := db.Owner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.WithoutCancel(ctx)) }()
	read := func() provenance.Versions {
		t.Helper()
		vs, err := st.FreshnessVersions(ctx)
		if err != nil || vs.RulesReference == "" {
			t.Fatalf("versions %+v, %v", vs, err)
		}
		return vs
	}
	base := read()
	t.Cleanup(func() {
		ctx := context.WithoutCancel(ctx)
		c, err := db.Owner(ctx)
		if err != nil {
			t.Error(err)
			return
		}
		defer func() { _ = c.Close(ctx) }()
		for _, sql := range []string{
			`delete from contract.rule_statement where topic_code = 'rt_reference'`,
			`delete from contract.rule_topic where topic_code = 'rt_reference'`,
		} {
			if _, err := c.Exec(ctx, sql); err != nil {
				t.Error(err)
			}
		}
	})
	refs := map[string]bool{base.RulesReference: true}
	for _, change := range []string{
		`insert into vf_seed.rule_topic (topic_code, title, title_en, reviewed_on) values ('rt_reference', 'Bezug', 'Reference', '2026-01-01')`,
		`insert into vf_seed.rule_statement (statement_id, topic_code, position, body, body_en, legal_basis, legal_basis_url, reviewed_on, headline)
values ('rt_reference.one', 'rt_reference', 1, 'Eins', 'One', '§ 0 synthetic', 'https://law.example/rt_reference', '2026-01-01', false)`,
		`update contract.rule_statement set body = 'Eins, geändert' where statement_id = 'rt_reference.one'`,
		`update contract.rule_topic set reviewed_on = '2026-02-01' where topic_code = 'rt_reference'`,
		`delete from contract.rule_statement where statement_id = 'rt_reference.one'`,
	} {
		if _, err := conn.Exec(ctx, change); err != nil {
			t.Fatal(err)
		}
		moved := read()
		if refs[moved.RulesReference] {
			t.Errorf("%s did not move the rules reference %q", change, moved.RulesReference)
		}
		refs[moved.RulesReference] = true
		if moved.Register != base.Register || moved.LampReference != base.LampReference || !maps.Equal(moved.Families, base.Families) {
			t.Errorf("%s moved more than the rules reference: %+v", change, moved)
		}
	}
}

// literal writes a nullable value as SQL.
func literal[T any](v *T) string {
	if v == nil {
		return "null"
	}
	return "'" + fmt.Sprint(*v) + "'"
}

// deref is a nullable value, or nil.
func deref[T any](v *T) any {
	if v == nil {
		return nil
	}
	return *v
}

// TestRegisterSnapshotTTL: with db.register_snapshot_ttl 0s every Register
// reads storage, so a closed pool fails it at once; with the default, a read
// within the snapshot's lifetime answers from the snapshot without storage.
func TestRegisterSnapshotTTL(t *testing.T) {
	want, err := seeded(t).Register(bounded(t))
	if err != nil || len(want) == 0 {
		t.Fatalf("the register: %d families, %v", len(want), err)
	}
	for _, c := range []struct {
		name   string
		extra  []string
		closed bool // Register still answers once the pool is closed
	}{
		{"0s reads every request", []string{"VFAPI_DB_REGISTER_SNAPSHOT_TTL=0s"}, false},
		{"the default answers from the snapshot", nil, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			st, err := store.Open(bounded(t), readerConfig(t, c.extra...))
			if err != nil {
				t.Fatal(err)
			}
			got, err := st.Register(bounded(t))
			if err != nil || len(got) != len(want) {
				t.Fatalf("first read: %d families, want %d, %v", len(got), len(want), err)
			}
			st.Close()
			got, err = st.Register(bounded(t))
			if c.closed != (err == nil) {
				t.Fatalf("after the pool closed: %d families, %v", len(got), err)
			}
		})
	}
}

// TestShareAlikeIsTheRegistersPredicate: the sources and the provenance
// read a family as share-alike by the register's one predicate, the
// register's own word or the licence code, so a family whose register row
// says share-alike under a licence code that does not name it is
// share-alike, with its offer; an open one is neither.
func TestShareAlikeIsTheRegistersPredicate(t *testing.T) {
	st, _ := private(t, exitRegister("vfr_regsa", "Custom terms", true), exitRegister("vfr_open", "CC BY 4.0", false),
		exitRegister("vfr_sa", "CC BY-SA 4.0", false))
	ctx := access.WithAudience(bounded(t), access.AudienceOwn)
	fams := []string{"vfr_open", "vfr_regsa", "vfr_sa"}
	want := map[string]bool{"vfr_open": false, "vfr_regsa": true, "vfr_sa": true}
	src, err := st.Sources(ctx, fams)
	if err != nil || len(src) != 3 {
		t.Fatalf("%+v %v", src, err)
	}
	prov, err := st.Provenance(ctx, fams, "en")
	if err != nil || len(prov) != 3 {
		t.Fatalf("%+v %v", prov, err)
	}
	for i, s := range src {
		for _, v := range []access.Source{s, prov[i].Source} {
			if v.ShareAlike != want[v.Family] || (v.ShareAlikeOffer != nil) != want[v.Family] {
				t.Errorf("%s: share-alike %v, offer %v", v.Family, v.ShareAlike, v.ShareAlikeOffer)
			}
		}
	}
}
