//go:build integration

package store_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/answers"
	"github.com/mavrovde/viafrei-api/internal/testkit/answerseed"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// eventOf is an open road message of source.
func eventOf(source string) string {
	return `insert into public.road_events (source_id, source_feed, feed_key, publication_id, version, payload, event_type, overall_start, first_seen_at, last_seen_at)
 values ('` + source + `', '` + source + `', '` + source + `', 'x1', 1, '{}', 'accident', now(), now(), now())`
}

// TestTheAnswersOfASourceAreReadWhileTheServiceRuns: a source registered
// while the service runs is read by the answers its rows belong to at the
// next read of the register; a fact of it changed changes how it is
// answered; a fact not of its form is its default and logged once; and a
// read that fails leaves the last good one in use.
func TestTheAnswersOfASourceAreReadWhileTheServiceRuns(t *testing.T) {
	store.UnknownToThePlatform(t)
	req.Covers(t, "SEC-030")
	st, cp := private(t)
	st.WithRegisterSnapshot(0, 0).WithReferenceVersions(0)
	var (
		got    *answers.Set
		logged bytes.Buffer
	)
	st.WithLogger(slog.New(slog.NewTextHandler(&logged, nil))).WithAnswers(func(s *answers.Set) { got = s })
	read := func() {
		t.Helper()
		if _, err := st.Register(bounded(t)); err != nil {
			t.Fatal(err)
		}
	}
	read()
	if got == nil || got.MayTranslate("invented-messages") || slices.Contains(got.Reading(answers.ReadRoadStatus), "invented-messages") {
		t.Fatal("a source nobody registered is answered")
	}

	stateFacts(t, cp, "invented-messages", "{answers}", `{"scope": "national"}`)
	ownerExec(t, cp, eventOf("invented-messages"))
	read()
	for _, a := range []string{answers.ReadRoadStatus, answers.ReadNational} {
		if !slices.Contains(got.Reading(a), "invented-messages") {
			t.Errorf("%s does not read the new source: %v", a, got.Reading(a))
		}
	}

	stateFacts(t, cp, "invented-messages", "{answers}", `{"scope": "land", "land": "05", "rank": "first"}`)
	read()
	if f := got.Of("invented-messages"); f.Scope != answers.ScopeLand || f.Land != "05" || f.Rank != answers.DefaultRank || slices.Contains(got.Reading(answers.ReadNational), "invented-messages") {
		t.Errorf("after the change: %+v", f)
	}
	if !strings.Contains(logged.String(), "invented-messages") || !strings.Contains(logged.String(), "rank") {
		t.Errorf("the wrong fact is not logged: %s", logged.String())
	}

	before := got
	ownerExec(t, cp, `alter table public.source_register rename column may_translate to may_translate_gone`)
	defer ownerExec(t, cp, `alter table public.source_register rename column may_translate_gone to may_translate`)
	if _, err := st.Register(bounded(t)); !errors.Is(err, store.ErrAnswersMissing) || got != before {
		t.Errorf("a failed read: %v, replaced %v", err, got != before)
	}
}

// TestTheRegisterAnswersTheOlderSourcesAsItsValuesState: every older source is
// answered as the values written into its register row state; with none
// written the register does not find them (TestLostAnswersAreNoOutage).
func TestTheRegisterAnswersTheOlderSourcesAsItsValuesState(t *testing.T) {
	req.Covers(t, "SEC-030")
	var got *answers.Set
	st, cp := private(t)
	ownerExec(t, cp, answerseed.SourcesSQL())
	st.WithAnswers(func(s *answers.Set) { got = s })
	if _, err := st.Register(bounded(t)); err != nil {
		t.Fatal(err)
	}
	if !st.AnswersStated() || !st.RegisterRead() || !st.RegisterRefreshed() {
		t.Errorf("stated %t, read %t, refreshed %t", st.AnswersStated(), st.RegisterRead(), st.RegisterRefreshed())
	}
	want := answerseed.Set()
	var seeded []string
	for _, r := range answerseed.Registered() {
		seeded = append(seeded, r.Source)
		if a, b := got.MayTranslate(r.Source), want.MayTranslate(r.Source); a != b {
			t.Errorf("%s translated: %v, want %v", r.Source, a, b)
		}
	}
	for _, a := range []string{answers.ReadRoadStatus, answers.ReadMotorwayMessages, answers.ReadRoadPages, answers.ReadNational, answers.ReadJams} {
		// The fixture's made-up sources are read too, by their rows.
		read := slices.DeleteFunc(slices.Clone(got.Reading(a)), func(f string) bool { return !slices.Contains(seeded, f) })
		if !slices.Equal(read, want.Reading(a)) {
			t.Errorf("%s reads %v, want %v", a, read, want.Reading(a))
		}
	}
}

// TestLostAnswersAreNoOutage: the values taken from the database while the
// service runs, or before it starts: every read of the register succeeds. The
// running one keeps what it knew, the names of the warnings among it, and
// translates nothing of it; the one that
// starts answers on the restricting side; both say so, and the values
// written again are taken at the next read. One source's values are not
// enough.
func TestLostAnswersAreNoOutage(t *testing.T) {
	store.UnknownToThePlatform(t)
	req.Covers(t, "SEC-030")
	st, cp := private(t)
	exec := owned(t, cp)
	st.WithRegisterSnapshot(0, 0).WithReferenceVersions(0)
	var (
		got    *answers.Set
		logged bytes.Buffer
	)
	st.WithLogger(slog.New(slog.NewTextHandler(&logged, nil))).WithAnswers(func(s *answers.Set) { got = s })
	read := func(t *testing.T, st *store.Store) {
		t.Helper()
		if _, err := st.Register(bounded(t)); err != nil {
			t.Fatal(err)
		}
	}
	// A service that starts without the values finds a source of road messages by
	// its rows; one with tables of its own (the motorways') is known by its
	// values alone.
	const plans, messages = "roadworks_akd", "traffic_nrw"
	exec(t, answerseed.SourcesSQL(), eventOf(messages))
	read(t, st)
	// The warnings' source, and the name a plan has for it.
	const warns, warnsAs = "dwd-warnungen-gemeinden", "dwd_warnings"
	exec(t, warningOf(warns))
	warned := func(t *testing.T, what string) {
		t.Helper()
		if got := warningsAsked(t, st, warnsAs); !slices.Equal(got, []string{warnsAs}) {
			t.Errorf("%s: a plan that names %s alone gets the warnings of %q", what, warnsAs, got)
		}
	}
	warned(t, "the values whole")
	whole := got
	if !st.AnswersStated() || whole.Of(plans).Plan != answers.PlansOnly {
		t.Fatal("the values are not whole")
	}
	t.Run("lost while running", func(t *testing.T) {
		for _, lose := range []string{`update public.source_register set answers = null, may_translate = false`,
			`update public.source_register set answers = '{"rank": 5}' where source_id = (select min(source_id) from public.source_register)`} {
			exec(t, lose)
			read(t, st)
			if st.AnswersStated() || got.Of(plans).Plan != answers.PlansOnly || got.MayTranslate(plans) || !slices.Equal(got.Reading(answers.ReadRoadStatus)[1:3], whole.Reading(answers.ReadRoadStatus)[1:3]) {
				t.Errorf("lost while running: stated %t, %+v", st.AnswersStated(), got.Of(plans))
			}
			warned(t, "lost while running")
		}
		if !strings.Contains(logged.String(), "lost") {
			t.Errorf("the loss is not logged: %s", logged.String())
		}
	})
	t.Run("lost before the start", func(t *testing.T) {
		started := storeWith(t, cp.ReaderURL).WithAnswers(func(s *answers.Set) { got = s })
		read(t, started)
		if started.AnswersStated() || !started.RegisterRead() || !got.Of(messages).ClosureInText || !got.Of(messages).NeverTranslate || !slices.Contains(got.Reading(answers.ReadRoadStatus), messages) ||
			!slices.Contains(got.Unplaced(answers.ReadRoadStatus), "autobahn") || slices.Contains(got.Unplaced(answers.ReadRoadStatus), messages) {
			t.Errorf("lost before the start: stated %t, read %t, %+v", started.AnswersStated(), started.RegisterRead(), got.Of(messages))
		}
	})
	t.Run("written again", func(t *testing.T) {
		exec(t, answerseed.SQL())
		read(t, st)
		if !st.AnswersStated() || got.Of(messages).ClosureInText != whole.Of(messages).ClosureInText {
			t.Error("the values written again are not taken")
		}
		warned(t, "the values written again")
	})
}

// TestATableThatCannotBeReadCostsItsOwnRowsAlone: the service's role loses a
// table that only says which sources an answer reads: the register is read,
// the sources known to have rows in it keep them, the other tables' are read
// anew, and it is told. A service that starts then does not know them.
func TestATableThatCannotBeReadCostsItsOwnRowsAlone(t *testing.T) {
	store.UnknownToThePlatform(t)
	req.Covers(t, "SEC-030")
	st, cp := private(t)
	exec := owned(t, cp)
	st.WithRegisterSnapshot(0, 0).WithReferenceVersions(0)
	openFor(t, cp, invented, "", false)
	exec(t, lorryRowOf("lorry_city", "restriction", ", kind", ", 'ban'"))
	city := access.RowsLorry + "city"
	rows := func(t *testing.T, st *store.Store) []string {
		t.Helper()
		reg, err := st.Register(bounded(t))
		if err != nil {
			t.Fatal(err)
		}
		return reg[slices.IndexFunc(reg, func(v access.Terms) bool { return v.Family == invented })].Rows
	}
	t.Run("with the table", func(t *testing.T) {
		if got := rows(t, st); !slices.Equal(got, []string{city}) || !st.RegisterRefreshed() {
			t.Fatalf("rows %v, refreshed %t", got, st.RegisterRefreshed())
		}
	})
	t.Run("without the table", func(t *testing.T) {
		exec(t, `revoke select on public.lorry_city from api_reader`, eventOf(invented))
		if got := rows(t, st); !slices.Equal(got, []string{city, access.RowsRoadEvents}) || st.RegisterRefreshed() {
			t.Errorf("without the table: rows %v, refreshed %t", got, st.RegisterRefreshed())
		}
	})
	t.Run("a new service without the table", func(t *testing.T) {
		started := storeWith(t, cp.ReaderURL)
		if got := rows(t, started); !slices.Equal(got, []string{access.RowsRoadEvents}) || started.RegisterRefreshed() {
			t.Errorf("a new service without the table: rows %v, refreshed %t", got, started.RegisterRefreshed())
		}
	})
	t.Run("the table again", func(t *testing.T) {
		exec(t, `grant select on public.lorry_city to api_reader`)
		if got := rows(t, st); !slices.Equal(got, []string{city, access.RowsRoadEvents}) || !st.RegisterRefreshed() {
			t.Errorf("the table again: rows %v, refreshed %t", got, st.RegisterRefreshed())
		}
	})
}

// TestARegisterReadCutShortFails: a read whose time ends at the tables of the
// rows, at the first of them read alone, or at the answers is an error, never
// a register that lacks them.
func TestARegisterReadCutShortFails(t *testing.T) {
	req.Covers(t, "SEC-030")
	st, cp := private(t)
	st.WithRegisterSnapshot(0, 0).WithReferenceVersions(0)
	store.UnknownToThePlatform(t)
	// The read is not the caller's to cancel, so its time itself runs out.
	cut := func(at string, fails bool) {
		t.Run(at, func(t *testing.T) {
			// A read that is to be cut ends as soon as its time does.
			within := testBound
			if fails {
				within = 300 * time.Millisecond
				// Opening a connection may take that long: one is open before.
				if err := st.Read(bounded(t), func(context.Context, pgx.Tx) error { return nil }); err != nil {
					t.Fatal(err)
				}
			}
			ctx, cancel := context.WithTimeout(bounded(t), within)
			defer cancel()
			defer store.OutlastAt(at)()
			if _, err := st.Register(ctx); (err != nil) != fails {
				t.Errorf("fails %t: %v", fails, err)
			}
		})
	}
	cut("api_register_rows", true)
	cut("api_source_answers", true)
	cut("api_register_unlisted", true)
	ownerExec(t, cp, `revoke select on public.lorry_city from api_reader`)
	cut("api_register_rows_road_events", true)
	cut("no such statement", false)
	if err := st.RowKindsAfterTheEnd(bounded(t)); err == nil {
		t.Error("in a transaction that has ended: no error")
	}
}

// TestTheReaderMayRunEveryStatement: each statement of the store, asked for
// its generic plan by the service's own role, on the database as released:
// the server checks every table's and column's grant then. A comparison as
// the owner does not see a missing one.
func TestTheReaderMayRunEveryStatement(t *testing.T) {
	req.Covers(t, "SEC-030")
	ctx := lapped(t)
	conn, err := pgx.Connect(ctx, db.ReaderURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	var role string
	if err := conn.QueryRow(ctx, `select current_user`).Scan(&role); err != nil || role != "api_reader" {
		t.Fatalf("asked as %q, %v", role, err)
	}
	reads := store.NamedReads()
	if len(reads) < 200 {
		t.Fatalf("only %d statements", len(reads))
	}
	for _, r := range reads {
		t.Run(r.Name, func(t *testing.T) {
			// The simple protocol: the text's parameters stay unbound.
			if _, err := conn.PgConn().Exec(ctx, "explain (generic_plan, costs off) "+r.SQL).ReadAll(); err != nil {
				t.Error(err)
			}
		})
	}
}
