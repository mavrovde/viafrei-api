//go:build integration

package store_test

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
	"github.com/mavrovde/viafrei-api/internal/testkit/pgtest"
)

// nearKept is st's database read by a second store with the rulings and the
// near lists kept, each read once, and the versions they were read under.
func nearKept(t *testing.T, cp *pgtest.DB) (*store.Store, provenance.Versions) {
	t.Helper()
	kept := storeWith(t, cp.ReaderURL).WithKeeper(time.Minute, 5*time.Minute, time.Hour, 8*time.Second, 2).
		WithFamilyRulings(true).WithNearLists(30 * time.Second)
	vs, err := kept.FreshnessVersions(bounded(t))
	if err != nil {
		t.Fatal(err)
	}
	// The first ask of each notes what is to be kept.
	if swept, alerts, rulings := store.NearKept(bounded(t), kept); swept || alerts || rulings {
		t.Fatal("something is kept before it was read")
	}
	if cold := kept.WarmKept(bounded(t)); len(cold) > 0 {
		t.Fatalf("not kept: %v", cold)
	}
	if swept, alerts, rulings := store.NearKept(bounded(t), kept); !swept || !alerts || !rulings {
		t.Fatalf("not answered from: sweeps %v, alerts %v, rulings %v", swept, alerts, rulings)
	}
	return kept, vs
}

// The situations and the lamp's messages near a place are the same rows, in
// the same order, with the kept rulings and sweeps as without them, at every
// distance from a motorway row: over it, at the edge of the radius and past it.
func TestTheSituationsNearAreTheSameFromTheKeptSweeps(t *testing.T) {
	st, cp := private(t, autobahnListSeed...)
	kept, _ := nearKept(t, cp)
	now, fams, rows, empty := time.Now(), roads.Families{Roads: every(t)}, 0, 0
	for _, radius := range []int{1200, 5000, 20000} {
		t.Run(fmt.Sprintf("within %d m", radius), func(t *testing.T) {
			for i := range 16 {
				// Northwards from a row of the seed, to three times the radius.
				q := roads.AreaQuery{At: geo.Point{Lat: 47.6 + float64(i)*float64(radius)/111195/5, Lon: 7.7}, RadiusM: radius,
					Filter: roads.Filter{MinSeverity: roads.SeverityInfo}, Limit: 50}
				want, err := st.SituationsNear(bounded(t), q, fams, now)
				if err != nil {
					t.Fatal(err)
				}
				got, err := kept.SituationsNear(bounded(t), q, fams, now)
				if err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(got, want) {
					t.Errorf("%d m around %v: %+v, want %+v", radius, q.At, got, want)
				}
				rows += len(want.Items)
				if len(want.Items) == 0 {
					empty++
				}
			}
		})
	}
	if rows == 0 || empty == 0 {
		t.Errorf("%d rows, %d places without any: the check proves nothing", rows, empty)
	}
}

// A kept list answers only an answer tagged with the versions it was read
// under: when a source of its moved, the read is the one without it.
func TestTheNearListsEndWithTheVersionsOfTheirSources(t *testing.T) {
	_, cp := private(t)
	kept, vs := nearKept(t, cp)
	tagged := func(change func(*provenance.Versions)) (swept, alerts, rulings bool) {
		moved := vs
		moved.Families = map[string]string{}
		for f, v := range vs.Families {
			moved.Families[f] = v
		}
		change(&moved)
		return store.NearKept(provenance.WithVersions(bounded(t), moved), kept)
	}
	if swept, alerts, rulings := tagged(func(*provenance.Versions) {}); !swept || !alerts || !rulings {
		t.Fatalf("the same versions: %v %v %v", swept, alerts, rulings)
	}
	if swept, alerts, rulings := tagged(func(v *provenance.Versions) { v.Families["autobahn"] = "moved" }); swept || !alerts || !rulings {
		t.Errorf("the motorway's sweeps moved: %v %v %v", swept, alerts, rulings)
	}
	if swept, alerts, rulings := tagged(func(v *provenance.Versions) { v.Families["delfi_rt_sa"] = "moved" }); !swept || alerts || !rulings {
		t.Errorf("the alerts moved: %v %v %v", swept, alerts, rulings)
	}
}

// The alerts of a stop are the same rows with the kept names as without
// them, and nothing is read for a stop, a line and a Kreis none names.
func TestTheStationAlertsAreTheSameFromTheKeptNames(t *testing.T) {
	st, cp := private(t, `insert into public.delfi_service_alerts (source_id, source_feed, alert_id, header, line_names, stop_ids, kreise, dedupe_key, content_hash, active_periods, last_seen_at, closed_at)
		 values ('delfi_rt_sa', 'delfi_rt_sa', 'n1', 'A', '{RE1}', '{de:99999:1}', '{02000}', 'n1', 'h', '[]', now(), null),
		        ('delfi_siri_sx', 'delfi_siri_sx', 'n2', 'B', '{RE2}', '{}', '{05315}', 'n2', 'h', '[]', now(), null),
		        ('delfi_rt_sa', 'delfi_rt_sa', 'n3', 'C', '{RE3}', '{de:99999:3}', '{02000}', 'n3', 'h', '[]', now(), now()),
		        ('delfi_rt_sa', 'delfi_rt_sa', 'n4', 'D', '{RE4}', '{de:99999:4}', '{02000}', 'n4', 'h', '[{"end":"2000-01-01T00:00:00Z"}]', now(), null)`)
	kept, _ := nearKept(t, cp)
	fams, now, found := append(every(t), "delfi_rt_sa", "delfi_siri_sx"), time.Now(), []int{}
	for _, stop := range []string{"de:99999:1", "de:99999:3", "de:99999:9"} {
		for _, line := range []string{"RE1", "RE2", "RE3", "RE9"} {
			for _, kreis := range []string{"02000", "05315", "09999"} {
				q := transit.StationAlertsQuery{Now: now, IDs: []string{stop}, Lines: []string{line}, Kreis: []string{kreis}, Limit: 12,
					Told: []transit.KreisLine{{Kreis: kreis, Line: line}}}
				want, err := st.StationAlerts(bounded(t), q, fams)
				if err != nil {
					t.Fatal(err)
				}
				got, err := kept.StationAlerts(bounded(t), q, fams)
				if err != nil || !reflect.DeepEqual(got, want) {
					t.Errorf("%s %s %s: %+v, want %+v (%v)", stop, line, kreis, got, want, err)
				}
				found = append(found, len(want))
			}
		}
	}
	// An alert that is over is no name of the list; an instant far from the
	// clock's is not asked of it.
	old := transit.StationAlertsQuery{Now: time.Date(1999, 12, 31, 0, 0, 0, 0, time.UTC), IDs: []string{"de:99999:4"}, Lines: []string{}, Kreis: []string{}, Limit: 12}
	if got, err := kept.StationAlerts(bounded(t), old, fams); err != nil || len(got) != 1 {
		t.Errorf("an alert over since, asked for its own time: %+v, %v", got, err)
	}
	if slices.Max(found) == 0 || slices.Min(found) > 0 {
		t.Errorf("rows found %v: the check proves nothing", found)
	}
}

// Every family the register names is given, held, open and ruled the same
// by the kept rulings as by the rules, for both audiences; so are the
// families the rulings do not name, and each rule and fact decides some.
func TestTheKeptRulingsAreTheRules(t *testing.T) {
	_, cp := private(t)
	kept, _ := nearKept(t, cp)
	fams := append(every(t), "no_family_of_ours", "autobahn%", "")
	for _, a := range []access.Audience{access.AudiencePublic, access.AudienceOwn} {
		ctx := access.WithAudience(bounded(t), a)
		store.NearKept(ctx, kept)
		if cold := kept.WarmKept(ctx); len(cold) > 0 {
			t.Fatalf("not kept: %v", cold)
		}
		decided, asked, err := store.RuledBothWays(ctx, kept, fams)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(decided, asked) {
			t.Errorf("%s: the kept rulings give %v, the rules %v", a, decided, asked)
		}
		if len(asked) != 5 || len(asked[0]) == 0 || len(asked[4]) == 0 {
			t.Errorf("%s: %v: the check proves nothing", a, asked)
		}
	}
}

// A source that is restricted is refused from the next versions read on, even
// when that read fails at the fingerprints after it found the change, and even
// when the rule is put back before the next one: the rulings decided from
// other rows are not used.
func TestARestrictedSourceIsRefusedWhileTheFingerprintsFail(t *testing.T) {
	_, cp := private(t, append(contextNearSeed,
		`insert into public.contract_source_rules (priority, pattern, excluded, audience, display_class) select min(priority) - 1, '^ctx_near$', false, 'public', 'open' from public.contract_source_rules`)...)
	st, f := faultyOn(t, cp.ReaderURL)
	kept := st.WithKeeper(time.Minute, 5*time.Minute, time.Hour, 8*time.Second, 2).WithFamilyRulings(true)
	owner := func(sql string) {
		t.Helper()
		conn, err := cp.Owner(bounded(t))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = conn.Close(context.WithoutCancel(t.Context())) }()
		if tag, err := conn.Exec(bounded(t), sql); err != nil || tag.RowsAffected() != 1 {
			t.Fatalf("%s: %v, %v", sql, tag, err)
		}
	}
	rows := func() int {
		t.Helper()
		v, err := kept.RoadContext(bounded(t), contextQuery(time.Now()), []string{"ctx_near"})
		if err != nil {
			t.Fatal(err)
		}
		return len(v.Rows)
	}
	versions := func() error {
		_, err := kept.FreshnessVersions(bounded(t))
		return err
	}
	decide := func() {
		t.Helper()
		if err := versions(); err != nil {
			t.Fatal(err)
		}
		store.ReadRulings(bounded(t), kept)
		if err := versions(); err != nil || !store.FamilyDecided(bounded(t), kept, "ctx_near") {
			t.Fatalf("the source is not decided: %v", err)
		}
	}
	rule := func(class string) {
		t.Helper()
		owner(`update public.contract_source_rules set display_class = '` + class + `' where pattern = '^ctx_near$'`)
	}
	decide()
	if rows() == 0 {
		t.Fatal("no row of an open source: the check proves nothing")
	}
	rule("withhold")
	f.armNamed("api_reference_versions")
	if err := versions(); err == nil {
		t.Fatal("the fingerprints were read")
	}
	if n := rows(); n != 0 || store.FamilyDecided(bounded(t), kept, "ctx_near") {
		t.Errorf("%d rows of a restricted source while the fingerprints fail", n)
	}
	f.arm(0)
	rule("open")
	decide()
	// Decided while restricted by mistake, then put back before the next
	// versions read: the kept rulings are of rows no versions read found.
	rule("withhold")
	store.ReadRulings(bounded(t), kept)
	rule("open")
	if err := versions(); err != nil {
		t.Fatal(err)
	}
	if store.FamilyDecided(bounded(t), kept, "ctx_near") || rows() == 0 {
		t.Error("a rule put back is answered from the rulings of its mistake")
	}
	decide()
	if rows() == 0 {
		t.Error("the open source is refused by its rulings read again")
	}
}

// A versions read begins before its transaction does: before it waits for
// the connection and the slot its snapshot may be taken long after or before.
func TestAVersionsReadBeginsBeforeItsTransaction(t *testing.T) {
	st, f := faulty(t)
	if _, err := st.FreshnessVersions(bounded(t)); err != nil {
		t.Fatal(err)
	}
	f.arm(-1)
	began, err := store.VersionsBegan(bounded(t), st, f.counted)
	if err != nil || began != 0 || f.counted() < 2 {
		t.Errorf("begun after %d of %d statements, %v", began, f.counted(), err)
	}
}
