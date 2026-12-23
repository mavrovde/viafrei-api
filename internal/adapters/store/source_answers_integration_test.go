//go:build integration

package store_test

import (
	"bytes"
	"log/slog"
	"slices"
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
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
	req.Covers(t, "SEC-030")
	st, cp := private(t)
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
	if err := st.CheckAnswers(bounded(t)); err != store.ErrAnswersMissing { //nolint:errorlint // the very error, for the log line at the start
		t.Errorf("start check: %v", err)
	}
	ownerExec(t, cp, `update public.source_register set answers = '{"rank": 5}' where source_id = (select min(source_id) from public.source_register)`)
	if _, err := st.Register(bounded(t)); err == nil || got != before {
		t.Errorf("a failed read: %v, replaced %v", err, got != before)
	}
}

// TestTheRegisterAnswersTheOlderSourcesAsItsValuesState: every older source is
// answered as the values written into its register row state; with none
// written the start check says so.
func TestTheRegisterAnswersTheOlderSourcesAsItsValuesState(t *testing.T) {
	req.Covers(t, "SEC-030")
	var got *answers.Set
	st, cp := private(t)
	st.WithAnswers(func(s *answers.Set) { got = s })
	if _, err := st.Register(bounded(t)); err != nil {
		t.Fatal(err)
	}
	if err := st.CheckAnswers(bounded(t)); err != nil {
		t.Errorf("start check: %v", err)
	}
	want := answerseed.Set()
	for _, r := range answerseed.Registered() {
		if a, b := got.MayTranslate(r.Source), want.MayTranslate(r.Source); a != b {
			t.Errorf("%s translated: %v, want %v", r.Source, a, b)
		}
	}
	for _, a := range []string{answers.ReadRoadStatus, answers.ReadMotorwayMessages, answers.ReadRoadPages, answers.ReadNational, answers.ReadJams} {
		if !slices.Equal(got.Reading(a), want.Reading(a)) {
			t.Errorf("%s reads %v, want %v", a, got.Reading(a), want.Reading(a))
		}
	}
	ownerExec(t, cp, `update public.source_register set answers = null`)
	if err := st.CheckAnswers(bounded(t)); err != store.ErrAnswersMissing { //nolint:errorlint // the very error, for the log line at the start
		t.Errorf("no source states its answers: %v", err)
	}
}
