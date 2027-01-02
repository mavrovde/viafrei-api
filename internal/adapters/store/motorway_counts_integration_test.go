//go:build integration

package store_test

import (
	"context"
	"errors"
	"log/slog"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/catalogue"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/testkit/pgtest"
)

// unsummed are mapSeed's messages and two more, a queue on A99 and a warning
// on A97, with a summary written for the last time two hours ago.
var unsummed = append(slices.Clone(mapSeed),
	`insert into public.autobahn_events (observed_at, road, kind, ext_id, title, subtitle, abnormal_traffic_type, delay_s, geom, extent, raw, raw_hash, source)
	 values ((select max(observed_at) from public.autobahn_events where road = 'A99'), 'A99', 'warning', 'j2', 'A99 | Stau', 'München -> Salzburg', 'QUEUING_TRAFFIC', 60, 'SRID=4326;POINT(11.7 48.1)'::geography, '48.1,11.7,48.2,11.7',
	         jsonb_build_object('description', jsonb_build_array('Stau')), decode(md5('j2'), 'hex'), 'autobahn'),
	        (now() - interval '1 minute', 'A97', 'warning', 'w10', 'A97 | Gegenstände', 'Nord -> Süd', null, 120, 'SRID=4326;POINT(11.9 48.3)'::geography, '48.3,11.9,48.31,11.9',
	         jsonb_build_object('description', jsonb_build_array('Gegenstände')), decode(md5('w10'), 'hex'), 'autobahn')`,
	`insert into public.autobahn_roads (road) values ('A96') on conflict do nothing`,
	`update public.motorway_summary set read_at = now() - interval '2 hours', tick = now() - interval '2 hours'`)

// With a summary that is old, or none, every motorway is counted from the
// road operator's messages, from either table: its situations by kind as the
// summary counts them, the delay of the item first on its page (the queue on
// A99, though another jam states more; the closure of A8, which states none;
// the warning alone on A97), and none on a listed road without a message.
func TestMotorwaysAreCountedWithoutASummary(t *testing.T) {
	for name, more := range map[string]string{"old": `select 1`, "none": `delete from public.motorway_summary`} {
		t.Run(name, func(t *testing.T) {
			inEitherTable(t, append(slices.Clone(unsummed), more), countedWithoutASummary)
		})
	}
}

func countedWithoutASummary(t *testing.T, st *store.Store, db *pgtest.DB) {
	queue, warning := 60, 120
	want := map[string]roads.SituationCounts{"A99": {Closures: 1, Jams: 2}, "A8": {Closures: 1, Roadworks: 1}, "A97": {Warnings: 1}, "A96": {}}
	delays := map[string]*int{"A99": &queue, "A97": &warning}
	fams, fresh := []string{"autobahn", "bast_lcl"}, 30*time.Minute
	c, err := st.MotorwayCountsNow(bounded(t), fams, time.Now(), fresh)
	if err != nil {
		t.Fatal(err)
	}
	ms, _, _, err := st.Motorways(bounded(t), roads.CatalogueQuery{Limit: 500, SummaryFresh: fresh}, fams, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	listed := map[string]roads.Motorway{}
	for _, m := range ms {
		listed[m.Road] = m
	}
	for road, w := range want {
		if got, ok := c[road]; !ok || got != w {
			t.Errorf("the map's %s: %+v %t, want %+v", road, got, ok, w)
		}
		m := listed[road]
		if m.Counts == nil || *m.Counts != w || !reflect.DeepEqual(m.WorstDelayS, delays[road]) {
			t.Errorf("the list's %s: %+v %v, want %+v %v", road, m.Counts, m.WorstDelayS, w, delays[road])
		}
	}
	// Of a family the key may not read, or asked for no counts, none.
	if c, err := st.MotorwayCountsNow(bounded(t), []string{"bast_lcl"}, time.Now(), fresh); err != nil || len(c) != 0 {
		t.Errorf("not permitted: %+v %v", c, err)
	}
	if ms, _, _, err := st.Motorways(bounded(t), roads.CatalogueQuery{Limit: 500}, fams, time.Now()); err != nil || slices.ContainsFunc(ms, func(m roads.Motorway) bool { return m.Counts != nil }) {
		t.Errorf("no freshness: %v", err)
	}
	// Kept, the counts stay as they were read until the keeper reads again.
	kept := storeOn(t, db).WithKeeper(time.Minute, 5*time.Minute, time.Hour, 8*time.Second, 2).WithMotorwayKeeper(5*time.Minute, 10*time.Minute)
	if _, err := kept.MotorwayCountsNow(bounded(t), fams, time.Now(), fresh); err != nil {
		t.Fatal(err)
	}
	if cold := kept.WarmKept(lapped(t)); len(cold) != 0 {
		t.Fatalf("cold: %v", cold)
	}
	ownerExec(t, db, `delete from public.autobahn_roads`)
	if k, err := kept.MotorwayCountsNow(bounded(t), fams, time.Now(), fresh); err != nil || !reflect.DeepEqual(k, c) {
		t.Errorf("kept: %+v %v, want %+v", k, err, c)
	}
	if c, err := st.MotorwayCountsNow(bounded(t), fams, time.Now(), fresh); err != nil || len(c) != 0 {
		t.Errorf("no road listed: %+v %v", c, err)
	}
}

// The questions that state the counts of A99, each answering whether it has the
// motorway and its counts.
var countQuestions = map[string]func(context.Context, *store.Store) (found, counted bool, err error){
	"the map": func(ctx context.Context, st *store.Store) (bool, bool, error) {
		c, err := st.MotorwayCountsNow(ctx, []string{"autobahn", "bast_lcl"}, time.Now(), 30*time.Minute)
		return c != nil, c["A99"].Jams == 2, err
	},
	"the list":     func(ctx context.Context, st *store.Store) (bool, bool, error) { return countedA99(ctx, st, "") },
	"a road's row": func(ctx context.Context, st *store.Store) (bool, bool, error) { return countedA99(ctx, st, "A99") },
}

func countedA99(ctx context.Context, st *store.Store, road string) (found, counted bool, err error) {
	ms, _, _, err := st.Motorways(ctx, roads.CatalogueQuery{Road: road, Limit: 500, SummaryFresh: 30 * time.Minute}, []string{"autobahn", "bast_lcl"}, time.Now())
	i := slices.IndexFunc(ms, func(m roads.Motorway) bool { return m.Road == "A99" })
	return i >= 0, i >= 0 && ms[i].Counts != nil, err
}

// A count that fails leaves the answer without counts, and says why in the log;
// it is not kept, nor begun again by the next question before its time, and
// then the counts are there, beside a list kept meanwhile too.
func TestAFailedCountLeavesTheAnswerWithoutCounts(t *testing.T) {
	_, db := private(t, unsummed...)
	for name, ask := range countQuestions {
		for _, statement := range []string{"api_motorways_counted", "api_motorway_latest_ticks", "api_motorway_counts_now"} {
			t.Run(name+" "+statement, func(t *testing.T) {
				var ahead time.Duration
				var log syncBuffer
				st, f := faultyOn(t, db.ReaderURL)
				st.WithLogger(slog.New(slog.NewTextHandler(&log, nil))).KeepMotorwaysOn(func() time.Time { return time.Now().Add(ahead) }, time.Minute)
				f.armNamed(statement)
				if found, counted, err := ask(bounded(t), st); err != nil || !found || counted || !f.hasFired() {
					t.Fatalf("failed: found %t, counted %t, %v", found, counted, err)
				}
				if l := log.String(); !strings.Contains(l, "could not be read") || !strings.Contains(l, errInjected.Error()) {
					t.Errorf("the log has no cause: %s", l)
				}
				f.armNamedAt("api_motorways_counted", 0)
				if found, counted, err := ask(bounded(t), st); err != nil || !found || counted || f.runsOf() != 0 {
					t.Errorf("the next question: found %t, counted %t, %v, read %d times", found, counted, err, f.runsOf())
				}
				ahead = time.Minute
				if _, counted, err := ask(bounded(t), st); err != nil || !counted {
					t.Errorf("when it is due: counted %t, %v", counted, err)
				}
				if cold := st.WarmKept(lapped(t)); len(cold) != 0 {
					t.Fatalf("cold: %v", cold)
				}
				f.armNamedAt("api_motorways_counted", 0)
				if _, counted, err := ask(bounded(t), st); err != nil || !counted || f.runsOf() != 0 {
					t.Errorf("kept: counted %t, %v, read %d times", counted, err, f.runsOf())
				}
			})
		}
	}
}

// A count the database does not answer takes half of the request's time at most:
// the answer goes without it.
func TestACountThatHangsLeavesTheAnswerItsTime(t *testing.T) {
	st, db := private(t, unsummed...)
	// Its connection is open and its statements prepared before the lock.
	if c, err := st.MotorwayCountsNow(bounded(t), []string{"autobahn"}, time.Now(), 30*time.Minute); err != nil || len(c) == 0 {
		t.Fatalf("%+v %v", c, err)
	}
	conn, err := db.Owner(bounded(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.Background()) }()
	if _, err := conn.Exec(bounded(t), `begin; lock table public.autobahn_roads in access exclusive mode`); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	if c, err := st.MotorwayCountsNow(ctx, []string{"autobahn"}, time.Now(), 30*time.Minute); err != nil || len(c) != 0 || ctx.Err() != nil {
		t.Errorf("%+v %v %v", c, err, ctx.Err())
	}
}

// wholeExit is the failure of a motorway's page: the read's, that of its live
// half, or of the country's counts, in whose place the warnings listed stand.
func wholeExit(r roads.ExitRead, err error) error {
	if err == nil && r.LiveFailed == nil && len(r.Warnings) > 0 && roads.CountsOf(r.Live.Counts).Jams == 0 {
		err = errors.New("the page has no counts")
	}
	return errors.Join(err, r.LiveFailed)
}

// A motorway's page lists what the road operator says now when the summary's
// row of the road is old, from either table; a failed read of it leaves the
// register answered.
func TestAMotorwaysPageIsLiveWithAnOldSummary(t *testing.T) {
	rows := append(exitSeed(), `delete from public.autobahn_events where observed_at > now()`,
		`update public.motorway_summary set read_at = now() - interval '2 hours'`)
	inEitherTable(t, rows, func(t *testing.T, st *store.Store, db *pgtest.DB) {
		now, fresh := time.Now(), 30*time.Minute
		r, err := st.MotorwayExit(bounded(t), "A99", now, fresh, true)
		if err != nil || r.LiveFailed != nil || len(r.Register.Junctions) != 2 {
			t.Fatalf("%+v %v", r, err)
		}
		if r.Live.Summary != nil || len(r.Listing) == 0 || r.Live.Listed != r.Listing[0].Total || len(r.Warnings) != 1 || roads.CountsOf(r.Live.Counts).Jams != 1 {
			t.Errorf("lists %+v %+v %+v", r.Live, r.Listing, r.Warnings)
		}
		if s := roads.ExitLiveOf(r.Live, now, fresh); s != roads.ExitLiveRead {
			t.Errorf("the page is %s", s)
		}
		// The next question is answered from the motorways' keeper.
		keptMotorwayIsLive(t, storeOn(t, db), now, func(ctx context.Context, s *store.Store) (roads.ExitRead, error) {
			return s.MotorwayExit(ctx, "A99", now, fresh, true)
		}, r)
		fst, f := faultyOn(t, db.ReaderURL)
		failEach(t, fst, f, "MotorwayExit", func(ctx context.Context, s *store.Store) error {
			r, err := s.MotorwayExit(ctx, "A99", now, fresh, true)
			if r.LiveFailed != nil && len(r.Register.Junctions) != 2 {
				t.Errorf("no register beside %v", r.LiveFailed)
			}
			return wholeExit(r, err)
		})
		// Without the country's counts the page still lists, and is live.
		f.armNamed("api_motorway_counts_now")
		if r, err := fst.MotorwayExit(bounded(t), "A99", now, fresh, true); err != nil || r.LiveFailed != nil || len(r.Listing) == 0 || !f.hasFired() || roads.ExitLiveOf(r.Live, now, fresh) != roads.ExitLiveRead {
			t.Errorf("without the counts: %+v %v", r.Live, err)
		}
		// A fresh row of a road no reading named: quiet, and nothing else asked.
		ownerExec(t, db, `update public.motorway_summary set read_at = now(), tick = null, closures = 0, jams = 0, roadworks = 0 where road = 'A99'`)
		if r, err := st.MotorwayExit(bounded(t), "A99", time.Now(), fresh, true); err != nil || r.Live.Summary == nil || r.Listing != nil || roads.ExitLiveOf(r.Live, time.Now(), fresh) != roads.ExitLiveQuiet {
			t.Errorf("no reading of the road: %+v %v", r.Live, err)
		}
	})
}

// The Länder's pages are as new as the newest summary, and, once the
// operator's messages are kept as they stand, as the last sight of one.
func TestTheLandPagesAreAsNewAsTheLastSight(t *testing.T) {
	inEitherTable(t, unsummed, func(t *testing.T, st *store.Store, _ *pgtest.DB) {
		p := readAs(t, st, access.AudienceOwn, catalogue.States, []string{"autobahn"}, time.Now())
		if len(p.Items) != 16 || p.Items[0].LastModified == nil {
			t.Fatalf("%+v", p)
		}
		age := time.Since(*p.Items[0].LastModified)
		if state := strings.HasSuffix(t.Name(), "/state"); state != (age < time.Hour) {
			t.Errorf("as new as %s ago", age)
		}
	})
}
