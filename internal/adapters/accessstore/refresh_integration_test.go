//go:build integration

package accessstore_test

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/accessstore"
	"github.com/mavrovde/viafrei-api/internal/app/auth"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/refresh"
	"github.com/mavrovde/viafrei-api/internal/fixtures"
	"github.com/mavrovde/viafrei-api/internal/runtime/wire"
	"github.com/mavrovde/viafrei-api/internal/testkit/fakelive"
)

// refreshAt is the asker's clock: a day of the fixture world, whose
// partitions hold the ticks the fake writes.
var refreshAt = fixtures.ReferenceInstant.AddDate(0, 0, 2)

// fake runs the fake live refresher on the test database with the
// repository's registry and script.
func fake(t *testing.T) *fakelive.Fake {
	t.Helper()
	sc, err := fakelive.Load(filepath.Join("..", "..", "..", "test", "live", "registry.json"), filepath.Join("..", "..", "..", "test", "live", "fakelive.json"))
	if err != nil {
		t.Fatal(err)
	}
	f, err := fakelive.Start(bounded(t), db.OwnerURL, sc)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := f.Stop(); err != nil {
			t.Error(err)
		}
	})
	return f
}

// askers issues n keys of ViaFrei's own audience.
func askers(t *testing.T, s *accessstore.Store, n int) []string {
	t.Helper()
	k := auth.NewKeys(wire.AuthSettings(cfg(t)), s, nil, nil)
	plan := newPlan(t, k, "consumer", "fuel_alpha")
	ids := make([]string, n)
	for i := range ids {
		key, err := k.IssueAs(bounded(t), access.AudienceOwn, plan, "site", "ops@example.test", 0, "tester")
		if err != nil {
			t.Fatal(err)
		}
		ids[i] = key.ID
	}
	return ids
}

const fuel, board = "fuel-prices-de", "train-board-de"

// ask is a request as the use case records it: the stored subject is the
// public id its key names (at for fuel, eva for a train board).
func ask(source, key, keyID string) refresh.New {
	field := "at"
	if source == board {
		field = "eva"
	}
	return refresh.New{Source: source, Subject: map[string]any{field: key}, SubjectKey: key, KeyID: keyID, RequestedBy: "site", At: refreshAt}
}

// Every ask and read below takes its own bounded(t), as every request has
// its own deadline: one deadline for all of them left the last ask less
// than the answer reserve on a slower database, so its wait was cut to
// nothing and it answered pending before the fake settled it.
//
// settled is an ask's deadline when the ask waits for its settle: past the
// wait and its reserve, so the wait is not cut. The settle's poke ends the
// wait, not its length, so a long wait is no guess at the load (a 1.2 s
// one was).
func settled(t *testing.T, s *accessstore.Store) (context.Context, time.Duration) {
	t.Helper()
	const wait = 10 * time.Second
	ctx, cancel := context.WithTimeout(context.Background(), wait+s.AnswerReserve()+testBound)
	t.Cleanup(cancel)
	return ctx, wait
}

// The claims counted are each request's own: the database is shared, and a
// request an earlier test left pending is claimed by this test's fake too.
func TestARefreshSettlesByTheFakeAndAnswersItsAskers(t *testing.T) {
	s := open(t)
	f := fake(t)
	ids := askers(t, s, 2)
	var firstID string

	for _, c := range []struct {
		key    string
		state  refresh.State
		reason string
	}{
		{"ags:09162000", refresh.Refreshed, ""},
		{"ags:11000000", refresh.NoneDue, ""},
		{"ags:02000000", refresh.Refused, "the hourly refresh cap of the area is reached"},
		{"ags:14612000", refresh.Failed, "the provider did not answer"},
	} {
		n := ask(fuel, c.key, ids[0])
		ctx, wait := settled(t, s)
		r, err := s.Request(ctx, n, time.Time{}, wait)
		if err != nil || r.ID == "" || r.Source != fuel || r.State != c.state || r.Reason != c.reason || r.Reused ||
			r.SettledAt == nil || !r.SettledAt.Equal(refreshAt) || !r.CreatedAt.Equal(refreshAt) || r.Position != nil || f.ClaimsOf(r.ID) != 1 {
			t.Fatalf("%s: %+v %v, %d claims of it; %s", c.key, r, err, f.ClaimsOf(r.ID), queue(t, f))
		}
		if firstID == "" {
			firstID = r.ID
		}
		got, err := s.Refresh(bounded(t), r.ID, ids[0])
		if err != nil || got.State != c.state {
			t.Fatalf("%s read back: %+v %v", c.key, got, err)
		}
	}
	// The fake wrote the source's ticks: the fixture's newest prices again,
	// dated at the settle.
	var ticks int
	if err := owner(t).QueryRow(bounded(t), `select count(*) from contract.fuel_price_observation where observed_at = $1`, refreshAt).Scan(&ticks); err != nil || ticks == 0 {
		t.Fatalf("no ticks written: %d %v", ticks, err)
	}
	// Each request names the own service that asked, the key's plan
	// (privacy ruling: which of our own services made it, nothing more).
	var doors []string
	if err := owner(t).QueryRow(bounded(t), `select array_agg(distinct coalesce(requested_by, '-')) from live.refresh_requests`).Scan(&doors); err != nil || !slices.Equal(doors, []string{"site"}) {
		t.Fatalf("requested_by: %v %v", doors, err)
	}

	// A refresh the key did not ask for, an id of none and an id that is
	// no request id are not found.
	first := ask(fuel, "ags:09162000", ids[0])
	if _, err := s.Refresh(bounded(t), "999999999", ids[0]); !errors.Is(err, refresh.ErrNotFound) {
		t.Fatalf("none: %v", err)
	}
	if _, err := s.Refresh(bounded(t), "not-an-id", ids[0]); !errors.Is(err, refresh.ErrNotFound) {
		t.Fatalf("no id: %v", err)
	}

	// Inside the freshness window a settled refresh answers a new ask, and
	// the new asker may read it; outside it a new refresh is made.
	// A reused request is the first one, claimed once and not again.
	ctx, wait := settled(t, s)
	again, err := s.Request(ctx, first, refreshAt.Add(-time.Minute), wait)
	if err != nil || again.ID != firstID || again.State != refresh.Refreshed || !again.Reused || f.ClaimsOf(firstID) != 1 {
		t.Fatalf("fresh: %+v %v, first %s, %d claims of it", again, err, firstID, f.ClaimsOf(firstID))
	}
	other := ask(fuel, "ags:09162000", ids[1])
	ctx, wait = settled(t, s)
	shared, err := s.Request(ctx, other, refreshAt.Add(-time.Minute), wait)
	if err != nil || shared.ID != firstID || !shared.Reused || f.ClaimsOf(firstID) != 1 {
		t.Fatalf("shared fresh: %+v %v, %d claims of it", shared, err, f.ClaimsOf(firstID))
	}
	if _, err := s.Refresh(bounded(t), shared.ID, ids[1]); err != nil {
		t.Fatalf("the second asker reads it: %v", err)
	}
	ctx, wait = settled(t, s)
	newer, err := s.Request(ctx, ask(fuel, "ags:09162000", ids[1]), refreshAt.Add(time.Minute), wait)
	if err != nil || newer.ID == shared.ID || newer.State != refresh.Refreshed || newer.Reused || f.ClaimsOf(newer.ID) != 1 {
		t.Fatalf("stale: %+v %v, %d claims of it", newer, err, f.ClaimsOf(newer.ID))
	}
}

func TestAnOpenRefreshAnswersPendingAtTheDeadline(t *testing.T) {
	s := open(t)
	// slow (below) is claimed and waits 3 s to settle, longer than the test
	// runs: the fake's stop ends that wait and leaves it open, and a run
	// after this one (-count) would join it instead of recording its own.
	// So its rows go, after the fake's stop: this cleanup is registered
	// before the fake's, and cleanups run last registered first.
	var slowID string
	conn := owner(t)
	t.Cleanup(func() {
		if slowID == "" {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), testBound)
		defer cancel()
		for _, q := range []string{`delete from live.refresh_askers where request_id = $1::bigint`, `delete from live.refresh_requests where id = $1::bigint`} {
			if _, err := conn.Exec(ctx, q, slowID); err != nil {
				t.Error(err)
			}
		}
	})
	f := fake(t)
	ids := askers(t, s, 1)
	// never: the fake leaves it pending, first in the queue of pending ones.
	n := ask(fuel, "ags:05315000", ids[0])
	r, err := s.Request(bounded(t), n, time.Time{}, 150*time.Millisecond)
	if err != nil || r.State != refresh.Pending || r.Position == nil || *r.Position < 1 || r.SettledAt != nil {
		t.Fatalf("never: %+v %v", r, err)
	}
	// slow: recorded, then claimed and running at position 0; it settles 3 s
	// after the claim. The claim is awaited as the fake's event: a wait long
	// enough for the fake to hear the insert is a guess at the load (a
	// 300 ms one read it unclaimed at a load average of 24).
	slow := ask(fuel, "ags:06412000", ids[0])
	r, err = s.Request(bounded(t), slow, time.Time{}, 0)
	if err != nil || r.State != refresh.Pending || r.Reused {
		t.Fatalf("slow: %+v %v", r, err)
	}
	slowID = r.ID
	if err := f.AwaitClaim(bounded(t), slowID); err != nil {
		t.Fatalf("slow: %v; %s", err, queue(t, f))
	}
	// No wait at all reads it as it stands; the second ask joined it.
	r, err = s.Request(bounded(t), ask(fuel, "ags:06412000", ids[0]), time.Time{}, 0)
	if err != nil || r.ID != slowID || r.State != refresh.Pending || r.Position == nil || *r.Position != 0 || !r.Reused || f.ClaimsOf(slowID) != 1 {
		t.Fatalf("no wait: %+v %v", r, err)
	}
	// A cancelled ask is an error, not an answer, whether it was cancelled
	// before it was recorded or while it waits.
	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.Request(cctx, ask(fuel, "ags:05315000", ids[0]), time.Time{}, time.Second); err == nil {
		t.Fatal("a cancelled ask answered")
	}
	wctx, drop := context.WithCancel(bounded(t))
	time.AfterFunc(300*time.Millisecond, drop)
	if _, err := s.Request(wctx, ask(fuel, "ags:05315000", ids[0]), time.Time{}, 5*time.Second); !errors.Is(err, context.Canceled) {
		t.Fatalf("an ask cancelled in its wait: %v", err)
	}
	// An ask whose deadline comes before its wait ends answers pending in
	// time: the wait stops short of the deadline by the answer's reserve.
	dctx, stop := context.WithTimeout(bounded(t), 600*time.Millisecond)
	defer stop()
	r, err = s.Request(dctx, ask(fuel, "ags:05315000", ids[0]), time.Time{}, 5*time.Second)
	if err != nil || r.State != refresh.Pending || dctx.Err() != nil {
		t.Fatalf("an ask past its deadline's budget: %+v %v %v", r, err, dctx.Err())
	}
	// An asker of no key is refused by the store, and so is a subject that
	// is no public id (the database's privacy checks): a position, a
	// station's name, none.
	if _, err := s.Request(bounded(t), ask(fuel, "ags:05315000", "no-such-key"), time.Time{}, 0); err == nil {
		t.Fatal("an asker of no key was recorded")
	}
	for _, n := range []refresh.New{ask(fuel, "pt:48.137,11.575", ids[0]), ask(board, "Köln Hbf", ids[0]), {Source: board, SubjectKey: "8011160", KeyID: ids[0], At: refreshAt}} {
		if _, err := s.Request(bounded(t), n, time.Time{}, 0); err == nil {
			t.Fatalf("%+v was recorded", n)
		}
	}
	var leaked int
	if err := owner(t).QueryRow(bounded(t), `select count(*) from live.refresh_requests where subject::text like '%pt:%' or subject ? 'name'`).Scan(&leaked); err != nil || leaked != 0 {
		t.Fatalf("%d rows hold a position or a name: %v", leaked, err)
	}
}

// TestALostListenerIsOpenedAgain: the store's one settle listener, lost,
// leaves the waiting asks to their deadlines and is opened again, after
// which a settle answers its asks at once again.
func TestALostListenerIsOpenedAgain(t *testing.T) {
	// The listeners of the stores earlier tests closed may linger a moment
	// in pg_stat_activity: only this store's, opened after since, is ended.
	var since time.Time
	if err := owner(t).QueryRow(bounded(t), `select clock_timestamp()`).Scan(&since); err != nil {
		t.Fatal(err)
	}
	s, err := accessstore.Open(context.Background(), cfg(t, "VFAPI_DB_CONNECT_TIMEOUT=200ms"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	f := fake(t)
	ids := askers(t, s, 1)
	r, err := s.Request(bounded(t), ask(fuel, "ags:05315000", ids[0]), time.Time{}, 200*time.Millisecond)
	if err != nil || r.State != refresh.Pending {
		t.Fatalf("never: %+v %v", r, err)
	}
	var lost int
	if err := owner(t).QueryRow(bounded(t), `select count(pg_terminate_backend(pid)) from pg_stat_activity
		where usename = 'api_access' and query like '%listen "live_refresh_settled"%' and backend_start >= $1`, since).Scan(&lost); err != nil || lost != 1 {
		t.Fatalf("%d listeners ended: %v", lost, err)
	}
	// The settle answers the ask by a poke of the reopened listener (its
	// notification, or the poke every ask gets once it listens again), not
	// by the wait running out: an answer before the whole wait has passed is
	// that poke, whatever the load. The deadline is past the wait and its
	// reserve, so the wait is not cut. The claims counted are this request's:
	// a request an earlier test left pending is claimed by this fake too.
	const wait = 10 * time.Second
	ctx, cancel := context.WithTimeout(context.Background(), wait+s.AnswerReserve()+testBound)
	defer cancel()
	start := time.Now()
	r, err = s.Request(ctx, ask(board, "8000209", ids[0]), time.Time{}, wait)
	if took := time.Since(start); err != nil || r.State != refresh.Refreshed || took >= wait || f.ClaimsOf(r.ID) != 1 {
		t.Fatalf("after the loss: %+v %v after %s, %d claims of it", r, err, took, f.ClaimsOf(r.ID))
	}
}

// queue states what a failed wait saw: the fake's claims and every request
// not settled, oldest first, with its claim (CI met one never claimed).
func queue(t *testing.T, f *fakelive.Fake) string {
	t.Helper()
	var open string
	if err := owner(t).QueryRow(bounded(t), `select coalesce(string_agg(format('%s %s/%s claimed=%s', id, source, subject_key, claimed_at is not null), '; ' order by created_at, id), 'none')
		from live.refresh_requests where settled_at is null`).Scan(&open); err != nil {
		return fmt.Sprintf("%d claims; the queue unread: %v", f.Claims(), err)
	}
	return fmt.Sprintf("%d claims; not settled: %s", f.Claims(), open)
}

// TestConcurrentAsksShareOneRefresh: N people asking about one subject at
// once, while its refresh runs (the script settles it 500 ms after the
// claim), get one request, one claim and N identical answers; another
// subject gets its own.
func TestConcurrentAsksShareOneRefresh(t *testing.T) {
	s := open(t)
	f := fake(t)
	const n = 12
	ids := askers(t, s, n)
	// The asks' deadline is past their wait: a wait is cut to its deadline
	// less the answer's reserve, which the test's 2 s bound would cut short.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	// The rows before this run's: the count below is of this run's rows
	// only, so the test holds under -count and after other tests' rows.
	var before int64
	o := owner(t)
	if err := o.QueryRow(ctx, `select coalesce(max(id), 0) from live.refresh_requests`).Scan(&before); err != nil {
		t.Fatal(err)
	}
	answers := make([]refresh.Request, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			// The wait is not what is tested here (TestAnOpenRefreshAnswersPendingAtTheDeadline
			// is): 5 s keeps the sharing check off the fake's connection set-up
			// under a loaded machine, where 500 ms of script plus two fresh
			// connections overran 1.2 s.
			answers[i], errs[i] = s.Request(ctx, ask(board, "8000207", ids[i]), time.Time{}, 5*time.Second)
		})
	}
	wg.Wait()
	for i := range n {
		if errs[i] != nil || answers[i].ID != answers[0].ID || answers[i].State != refresh.Refreshed ||
			!answers[i].SettledAt.Equal(*answers[0].SettledAt) {
			t.Fatalf("asker %d: %+v %v; first %+v; %s", i, answers[i], errs[i], answers[0], queue(t, f))
		}
	}
	// This run's request, claimed once: a request an earlier test left
	// pending is claimed by this fake too, so the fake's total proves nothing.
	if f.ClaimsOf(answers[0].ID) != 1 {
		t.Fatalf("%d claims for one subject", f.ClaimsOf(answers[0].ID))
	}
	var rows, linked int
	if err := o.QueryRow(ctx, `select count(*) from live.refresh_requests where subject_key = '8000207' and id > $1`, before).Scan(&rows); err != nil || rows != 1 {
		t.Fatalf("%d rows %v", rows, err)
	}
	if err := o.QueryRow(ctx, `select count(*) from live.refresh_askers where request_id = $1::bigint`, answers[0].ID).Scan(&linked); err != nil || linked != n {
		t.Fatalf("%d askers %v", linked, err)
	}
	for i := range n {
		if _, err := s.Refresh(ctx, answers[0].ID, ids[i]); err != nil {
			t.Fatalf("asker %d reads it: %v", i, err)
		}
	}
	// Another subject gets its own request and its own claim. The ask waits
	// for the settle's poke, not within a wait's length: awaiting the claim
	// alone left the request open when the fake stopped, and the next run
	// (-count) joined it, so this fake never claimed it.
	sctx, wait := settled(t, s)
	other, err := s.Request(sctx, ask(board, "8000096", ids[0]), time.Time{}, wait)
	if err != nil || other.ID == answers[0].ID || other.State != refresh.Refreshed || other.Reused || f.ClaimsOf(other.ID) != 1 {
		t.Fatalf("another subject: %+v %v, %d claims of it; %s", other, err, f.ClaimsOf(other.ID), queue(t, f))
	}
}

// TestTheNewestOfTiedSettlesIsTheHighestID: two refreshes of one subject
// settled at one instant answer a fresh ask with the higher id, compared
// as a number: as text, 999999 ranked above 1000000.
func TestTheNewestOfTiedSettlesIsTheHighestID(t *testing.T) {
	s := open(t)
	ids := askers(t, s, 1)
	// The ids are fixed, so a run removes them before and after itself: a
	// second run (-count=2) inserts them again.
	tied := []int64{999999, 1000000}
	conn := owner(t)
	drop := func(ctx context.Context) {
		for _, q := range []string{`delete from live.refresh_askers where request_id = any($1::bigint[])`, `delete from live.refresh_requests where id = any($1::bigint[])`} {
			if _, err := conn.Exec(ctx, q, tied); err != nil {
				t.Fatal(err)
			}
		}
	}
	drop(bounded(t))
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), testBound)
		defer cancel()
		drop(ctx)
	})
	for _, id := range tied {
		if _, err := conn.Exec(bounded(t), `insert into live.refresh_requests (id, source, subject, subject_key, created_at, requested_by, claimed_at, state, settled_at)
			overriding system value values ($1, $2, '{"at":"ags:08111000"}', 'ags:08111000', $3, 'site', $3, 'refreshed', $3)`, id, fuel, refreshAt); err != nil {
			t.Fatal(err)
		}
	}
	r, err := s.Request(bounded(t), ask(fuel, "ags:08111000", ids[0]), refreshAt.Add(-time.Minute), 0)
	if err != nil || r.ID != "1000000" || !r.Reused {
		t.Fatalf("tied settles: %+v %v", r, err)
	}
}

func TestPruneRefreshesKeepsThirtyDays(t *testing.T) {
	s := open(t)
	ctx := bounded(t)
	if _, err := s.PruneRefreshes(ctx, time.Now().Add(-time.Hour)); err == nil {
		t.Fatal("a prune of younger refreshes ran")
	}
	if _, err := s.PruneRefreshes(ctx, time.Now().Add(-accessstore.RefreshRetention-time.Hour)); err != nil {
		t.Fatal(err)
	}
}

// TestRefreshRetentionRunsAtOnceAndOnItsInterval: the retention job prunes
// at start and then on its interval, at RefreshRetention before its clock,
// and reports each round: a request made 31 days ago goes, in any state,
// with its askers (the database refuses a younger cut by its own clock).
func TestRefreshRetentionRunsAtOnceAndOnItsInterval(t *testing.T) {
	s := open(t)
	ids := askers(t, s, 1)
	ctx := bounded(t)
	n := ask(fuel, "ags:05315000", ids[0])
	n.At = time.Now().Add(-accessstore.RefreshRetention - 24*time.Hour)
	if _, err := s.Request(ctx, n, time.Time{}, 0); err != nil {
		t.Fatal(err)
	}
	rctx, stop := context.WithCancel(ctx)
	rounds := make(chan int64, 8)
	done := make(chan struct{})
	go func() {
		s.RunRefreshRetention(rctx, 20*time.Millisecond, func(n int64, err error) {
			if err != nil {
				t.Error(err)
			}
			rounds <- n
		})
		close(done)
	}()
	if got := <-rounds; got < 1 {
		t.Fatalf("the first round removed %d", got)
	}
	if got := <-rounds; got != 0 {
		t.Fatalf("the second round removed %d", got)
	}
	stop()
	<-done
	var left int
	if err := owner(t).QueryRow(ctx, `select count(*) from live.refresh_askers where key_id = $1`, ids[0]).Scan(&left); err != nil || left != 0 {
		t.Fatalf("%d askers left: %v", left, err)
	}
}

// A round that fails while the job runs is reported as failed, and the job
// goes on; only its stop ends it (#160).
func TestAFailedRetentionRoundIsReported(t *testing.T) {
	s := open(t)
	s.Close()
	ctx, stop := context.WithCancel(bounded(t))
	got := make(chan error, 8)
	done := make(chan struct{})
	go func() {
		s.RunRefreshRetention(ctx, time.Millisecond, func(_ int64, err error) {
			select {
			case got <- err:
			default: // the test has read its two rounds
			}
		})
		close(done)
	}()
	for range 2 {
		if err := <-got; err == nil || !strings.Contains(err.Error(), "accessstore: prune refreshes") {
			t.Errorf("a round on a closed pool reported %v", err)
		}
	}
	stop()
	<-done
}
