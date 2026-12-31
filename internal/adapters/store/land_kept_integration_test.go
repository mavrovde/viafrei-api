//go:build integration

package store_test

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/app/warmup"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/catalogue"
	"github.com/mavrovde/viafrei-api/internal/domain/national"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
	"github.com/mavrovde/viafrei-api/internal/runtime/wire"
	"github.com/mavrovde/viafrei-api/internal/testkit/pgtest"
)

// keptLandStore is a store on the seeded database with the Land keeper on,
// its log in buf.
func keptLandStore(t *testing.T, buf *bytes.Buffer) *store.Store {
	t.Helper()
	return seeded(t).WithLogger(slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug}))).
		WithKeeper(time.Minute, 5*time.Minute, time.Hour, 8*time.Second, 2)
}

// Every kept Land question answers what the same question read live at the
// kept read's instant answers (#365): the kept read runs the same statements.
// Four Länder a test, each within the per-test bound (TST-012).
func TestAKeptLandPageIsTheLivePageAtItsRead(t *testing.T) { keptIsLive(t, landsOf(1, 4)...) }

// As TestAKeptLandPageIsTheLivePageAtItsRead, for the Länder 05 to 08.
func TestAKeptLandPageIsTheLivePageAtItsReadInTheWest(t *testing.T) { keptIsLive(t, landsOf(5, 8)...) }

// As TestAKeptLandPageIsTheLivePageAtItsRead, for the Länder 09 to 12.
func TestAKeptLandPageIsTheLivePageAtItsReadInTheSouth(t *testing.T) {
	keptIsLive(t, landsOf(9, 12)...)
}

// As TestAKeptLandPageIsTheLivePageAtItsRead, for the Länder 13 to 16.
func TestAKeptLandPageIsTheLivePageAtItsReadInTheEast(t *testing.T) {
	keptIsLive(t, landsOf(13, 16)...)
}

// As TestAKeptLandPageIsTheLivePageAtItsRead, for the whole country (de),
// the national state page, kept as one read of its own.
func TestTheKeptWholeCountryIsTheLivePageAtItsRead(t *testing.T) { keptIsLive(t, "de") }

// landsOf are the Land codes from to to.
func landsOf(from, to int) []string {
	var out []string
	for n := from; n <= to; n++ {
		out = append(out, fmt.Sprintf("%02d", n))
	}
	return out
}

// keptIsLive compares each kept Land question of the states (Länder, or
// de) with the same question read live at the kept read's instant.
func keptIsLive(t *testing.T, states ...string) {
	t.Helper()
	var buf bytes.Buffer
	kept := keptLandStore(t, &buf)
	f := roads.Families{Roads: families(t, kept, "roads")}
	warm := kept.WarmLands
	if slices.Contains(states, "de") {
		warm = kept.WarmCountry
	}
	if cold := warm(lapped(t), []roads.Families{f}); len(cold) != 0 {
		t.Fatalf("the lap left %d cold: %v", len(cold), cold)
	}
	live := seeded(t)
	listed := 0
	for _, state := range states {
		questions := store.KeptLandQueries
		if state == "de" {
			questions = store.KeptCountryQueries
		}
		for _, q := range questions {
			q.State = state
			asked := time.Now()
			if q.Horizon > 0 {
				q.From, q.Until = asked, asked.Add(q.Horizon)
			}
			got, err := kept.SituationsNear(bounded(t), q, f, asked)
			if err != nil {
				t.Fatal(err)
			}
			if got.ReadAt.IsZero() {
				t.Fatalf("%s %+v was read live, not kept", state, q.Filter)
			}
			at := got.ReadAt
			if q.Horizon > 0 {
				q.From, q.Until = at, at.Add(q.Horizon)
			}
			want, err := live.SituationsNear(bounded(t), q, f, at)
			if err != nil {
				t.Fatal(err)
			}
			got.ReadAt = time.Time{}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("%s %+v: the kept page differs from the live one\nkept %+v\nlive %+v", state, q.Filter, got, want)
			}
			listed += len(got.Items)
		}
	}
	if listed == 0 {
		t.Fatal("no kept page listed a situation: the comparison proves nothing on this seed")
	}
	if !strings.Contains(buf.String(), `msg="kept: refreshed"`) || !strings.Contains(buf.String(), `msg="kept: land read"`) {
		t.Fatalf("the lap logged no refresh: %q", buf.String())
	}
}

// A question that is not kept, and a later page, are read live.
func TestAnUnkeptLandQuestionIsReadLive(t *testing.T) {
	var buf bytes.Buffer
	kept := keptLandStore(t, &buf)
	f := roads.Families{Roads: families(t, kept, "roads")}
	kept.WarmLands(lapped(t), []roads.Families{f})
	for name, q := range map[string]roads.AreaQuery{
		"accidents":    {State: "09", Classes: []roads.Class{roads.ClassMotorway}, Filter: roads.Filter{Kinds: []roads.Kind{roads.KindAccident}, MinSeverity: roads.SeverityInfo}, Limit: 100},
		"a later page": {State: "09", Classes: []roads.Class{roads.ClassMotorway}, Filter: roads.Filter{MinSeverity: roads.SeverityInfo}, Limit: 100, Offset: 100},
	} {
		got, err := kept.SituationsNear(bounded(t), q, f, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if !got.ReadAt.IsZero() {
			t.Errorf("%s was answered from the kept read", name)
		}
	}
}

// A failed statement of the Land keeper's lap leaves its Land cold, never a
// kept read short of one of its parts (#365).
func TestEveryStatementFaultLeavesTheLandCold(t *testing.T) {
	fst, f := faulty(t)
	every := families(t, fst, "roads")
	// The lap runs with no clock over it, as the keeper runs it: each
	// Land's read is held to the keeper's timeout (testBound). One clock
	// over the whole lap of 16 Länder named those it never reached cold
	// whenever the machine was busy.
	failEnds(t, fst, f, "WarmLands", func(ctx context.Context, s *store.Store) error {
		cold := s.WithKeeper(time.Minute, 5*time.Minute, time.Hour, testBound, 2).WarmLands(store.WithTest(context.WithoutCancel(ctx), t), []roads.Families{{Roads: every}})
		if len(cold) > 0 {
			return fmt.Errorf("%d Länder cold", len(cold))
		}
		return nil
	})
}

// A lap the test waits for, with no clock over it, still names a Land
// whose read failed cold: the planted negative of the laps above.
func TestALapWithoutAClockNamesAFailedLandCold(t *testing.T) {
	fst, f := faulty(t)
	every := families(t, fst, "roads")
	kept := fst.WithKeeper(time.Minute, 5*time.Minute, time.Hour, 8*time.Second, 2)
	f.arm(1)
	cold := kept.WarmLands(lapped(t), []roads.Families{{Roads: every}})
	if !f.hasFired() || len(cold) != 1 {
		t.Fatalf("fired %t, cold %d: %v", f.hasFired(), len(cold), cold)
	}
}

// Every statement of one Land's kept read failing fails the read.
func TestEveryStatementFaultFailsALandRead(t *testing.T) {
	fst, f := faulty(t)
	every := families(t, fst, "roads")
	failEach(t, fst, f, "ReadLand", func(ctx context.Context, s *store.Store) error {
		return s.ReadLand(ctx, "09", roads.Families{Roads: every})
	})
}

// The first question of a family set is read live and registers every Land:
// the keeper's next steps read them all, and their questions answer from
// the kept reads (#365).
func TestTheFirstLandQuestionWarmsEveryLand(t *testing.T) {
	var buf bytes.Buffer
	kept := keptLandStore(t, &buf)
	f := roads.Families{Roads: families(t, kept, "roads")}
	q := store.KeptLandQueries[0]
	q.State = "09"
	first, err := kept.SituationsNear(bounded(t), q, f, time.Now())
	if err != nil || !first.ReadAt.IsZero() {
		t.Fatalf("the first question: kept %t, %v; want a live read", !first.ReadAt.IsZero(), err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	done := make(chan struct{})
	go func() { kept.Keep(ctx, 50*time.Millisecond); close(done) }()
	for n := 1; n <= 16; n++ {
		q.State = fmt.Sprintf("%02d", n)
		for {
			p, err := kept.SituationsNear(bounded(t), q, f, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			if !p.ReadAt.IsZero() {
				break
			}
			if ctx.Err() != nil {
				t.Fatalf("Land %s not kept within the bound", q.State)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	cancel()
	<-done
}

// Every Land question kept for an own key answers what the same question
// read live for an own key answers at the kept read's instant: the kept read
// runs for the audience that asked (#365).
func TestAKeptLandPageIsTheLivePageForItsAudience(t *testing.T) {
	var buf bytes.Buffer
	kept := keptLandStore(t, &buf)
	f := roads.Families{Roads: families(t, kept, "roads")}
	own := func(t *testing.T) context.Context { return access.WithAudience(bounded(t), access.AudienceOwn) }
	if cold := kept.WarmLands(access.WithAudience(lapped(t), access.AudienceOwn), []roads.Families{f}); len(cold) != 0 {
		t.Fatalf("the lap left %d Länder cold: %v", len(cold), cold)
	}
	live := seeded(t)
	for n := 1; n <= 16; n++ {
		q := store.KeptLandQueries[0]
		q.State = fmt.Sprintf("%02d", n)
		got, err := kept.SituationsNear(own(t), q, f, time.Now())
		if err != nil || got.ReadAt.IsZero() {
			t.Fatalf("%s: kept %t, %v", q.State, !got.ReadAt.IsZero(), err)
		}
		want, err := live.SituationsNear(own(t), q, f, got.ReadAt)
		if err != nil {
			t.Fatal(err)
		}
		got.ReadAt = time.Time{}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: the own kept page differs from the own live one", q.State)
		}
		// The public audience was never warmed: it reads live.
		if pub, err := kept.SituationsNear(bounded(t), q, f, time.Now()); err != nil || !pub.ReadAt.IsZero() {
			t.Fatalf("%s: a public question answered from an own kept read (%v)", q.State, err)
		}
	}
}

// Each domain of the national picture, and the affected stations at every
// limit up to the kept one, answer from their kept reads what the same read
// live at the kept read's instant answers, for either audience (#365).
func TestKeptNationalAndAffectedAreTheLiveReadsAtTheirRead(t *testing.T) {
	var buf bytes.Buffer
	st, cp := private(t, manyAffected...)
	kept := st.WithLogger(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))).
		WithKeeper(time.Minute, 5*time.Minute, time.Hour, 8*time.Second, 2)
	live := storeOn(t, cp)
	transitFams := append(families(t, kept, "transit"), families(t, kept, "accessibility")...)
	rows, stations := 0, 0
	for _, aud := range []access.Audience{access.AudiencePublic, access.AudienceOwn} {
		ctx := func(t *testing.T) context.Context { return access.WithAudience(bounded(t), aud) }
		for _, d := range national.Domains {
			fams := families(t, kept, d)
			if _, err := kept.National(ctx(t), d, fams, time.Now(), time.Hour); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := kept.AffectedStations(ctx(t), transitFams, time.Now(), 10, ""); err != nil {
			t.Fatal(err)
		}
		if cold := kept.WarmKept(access.WithAudience(lapped(t), aud)); len(cold) != 0 {
			t.Fatalf("%s: cold after the lap: %v", aud, cold)
		}
		for _, d := range national.Domains {
			fams := families(t, kept, d)
			got, err := kept.National(ctx(t), d, fams, time.Now(), time.Hour)
			if err != nil {
				t.Fatal(err)
			}
			if got.ReadAt.IsZero() {
				if got.Rows == nil && d == "places" {
					continue // a domain with no part reads nothing
				}
				t.Fatalf("%s %s: read live, not kept", aud, d)
			}
			want, err := live.National(ctx(t), d, fams, got.ReadAt, time.Hour)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got.Rows, want.Rows) {
				t.Errorf("%s %s: the kept rows differ from the live ones\nkept %+v\nlive %+v", aud, d, got.Rows, want.Rows)
			}
			rows += len(got.Rows)
		}
		for _, limit := range []int{1, 5, 10, 50} {
			got, err := kept.AffectedStations(ctx(t), transitFams, time.Now(), limit, "")
			if err != nil || got.ReadAt.IsZero() {
				t.Fatalf("%s limit %d: kept %t, %v", aud, limit, !got.ReadAt.IsZero(), err)
			}
			want, err := live.AffectedStations(ctx(t), transitFams, got.ReadAt, limit, "")
			if err != nil {
				t.Fatal(err)
			}
			stations += len(got.Stations)
			if limit == affectedLimitTested && len(got.Stations) <= 10 {
				t.Fatalf("%s: %d affected stations at limit %d: the cut to limits 1, 5 and 10 is not exercised on this seed", aud, len(got.Stations), limit)
			}
			got.ReadAt = time.Time{}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("%s limit %d: the kept board differs from the live one\nkept %+v\nlive %+v", aud, limit, got, want)
			}
		}
		// viafrei-web#100: each Land's own board, kept and live alike.
		all, err := kept.AffectedStations(ctx(t), transitFams, time.Now(), 50, "")
		if err != nil {
			t.Fatal(err)
		}
		lands := map[string]bool{}
		for _, a := range all.Stations {
			if a.Station.RegionCode != nil && len(*a.Station.RegionCode) >= 2 {
				lands[(*a.Station.RegionCode)[:2]] = true
			}
		}
		if len(lands) == 0 {
			t.Fatalf("%s: no affected station with a Land on this seed: the Land boards are not exercised", aud)
		}
		for land := range lands {
			for _, limit := range []int{1, 5} {
				got, err := kept.AffectedStations(ctx(t), transitFams, time.Now(), limit, land)
				if err != nil || got.ReadAt.IsZero() || len(got.Stations) == 0 {
					t.Fatalf("%s Land %s limit %d: kept %t, %d stations, %v", aud, land, limit, !got.ReadAt.IsZero(), len(got.Stations), err)
				}
				want, err := live.AffectedStations(ctx(t), transitFams, got.ReadAt, limit, land)
				if err != nil {
					t.Fatal(err)
				}
				got.ReadAt = time.Time{}
				if !reflect.DeepEqual(got, want) {
					t.Errorf("%s Land %s limit %d: the kept board differs from the live one\nkept %+v\nlive %+v", aud, land, limit, got, want)
				}
			}
		}
	}
	if rows == 0 || stations == 0 {
		t.Fatalf("kept national rows %d, affected stations %d: a comparison of nothing proves nothing on this seed", rows, stations)
	}
	if !strings.Contains(buf.String(), `read=national`) || !strings.Contains(buf.String(), `read=affected_stations`) {
		t.Fatalf("no refresh line of the national or affected reads: %q", buf.String())
	}
}

// manyAffected plants twelve stations with a cancelled call each, more than
// the largest smaller limit asked (10): the kept board's cut to a smaller
// limit is compared on a board it actually cuts.
var manyAffected = []string{`insert into vf_seed.stop_place (stop_place_id, name, location, national_stop_code, source_ref, eva_no)
select '1:de:09998:' || n, 'Testbahnhof ' || n, st_setsrid(st_makepoint(11.0 + n / 100.0, 49.0), 4326), 'de:09998:' || n, 'delfi_static', (8099800 + n)::text
from generate_series(1, 12) n`,
	`insert into vf_seed.departure (stop_place_id, stop_point_id, journey_id, call_order, line_name, transport_mode, planned_departure_at,
  boarding, realtime_source, cancelled, delay_s, source_ref)
select '1:de:09998:' || n, '1:de:09998:' || n, '1:many-' || n || ':' || to_char(now() at time zone 'Europe/Berlin', 'YYYYMMDD'), 1, 'RE 9', 'rail',
       date_trunc('minute', now()) + interval '10 minutes', true, 'delfi_siri_et_zz', true, null, 'delfi_static'
from generate_series(1, 12) n`}

// storeOn opens another store over cp's database: the live reads compared
// with a kept store's, on the same rows.
func storeOn(t *testing.T, cp *pgtest.DB) *store.Store {
	t.Helper()
	cfg, err := config.Load(config.Options{Environ: []string{"VFAPI_DB_URL=" + cp.ReaderURL, gatherNone}, RequireSecrets: true})
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(bounded(t), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	return st
}

// affectedLimitTested is the kept affected read's own limit, the board the
// smaller limits are cut from.
const affectedLimitTested = 50

// siteKeys answers the site's key record.
type siteKeys struct{ k access.Record }

func (s siteKeys) Lookup(context.Context, string) (access.Record, error) { return s.k, nil }

// lapThenAsk runs the start lap over the site's Land questions land (each
// asked of every Land after it), and the national picture and the affected
// stations when others; then asks each as the site does, before any other
// request: each must answer from a kept read, as of that read, no site
// question paying a cold read after readiness (#365 review, Should 1 and 4).
// A test per group keeps each within the per-test bound (TST-012).
func lapThenAsk(t *testing.T, land []roads.AreaQuery, others bool) {
	t.Helper()
	var buf bytes.Buffer
	st := keptLandStore(t, &buf)
	reg, err := st.Register(bounded(t))
	if err != nil {
		t.Fatal(err)
	}
	var every []string
	for _, r := range reg {
		every = append(every, r.Family)
	}
	k := access.Record{Audience: access.AudienceOwn, Plan: access.Plan{Name: "site", UseClass: "commercial", Tier: "standard",
		Scopes: []access.Scope{"roads", "weather", "energy", "parking", "transit", "accessibility"}, Sources: every}}
	cfg := config.Defaults()
	svc := features.New(features.Repositories{Register: st, Roads: st, Weather: st, National: st, Affected: st, Rules: st, Transit: st,
		Fuel: st, Charging: st, Parking: st, Places: st, Coverage: st, States: st, Motorways: st, Pages: st, EnergyIndex: st, Catalogue: st}, wire.FeatureSettings(cfg), time.Now)
	set := warmup.Settings{KeyID: "site", Deadline: 2 * time.Minute, Land: land, FuelWindow: cfg.Fuel.PriceFresh, AffectedLimit: 10, MotorwaysLimit: roads.CatalogueDefaultLimit}
	var site warmup.Site = svc
	if !others {
		site = landOnly{svc}
	}
	opened := false
	warmup.Run(context.Background(), set, siteKeys{k}, site, st, time.Now, slog.New(slog.NewTextHandler(&buf, nil)), func() { opened = true })
	if !opened || !strings.Contains(buf.String(), `msg="kept: start lap done"`) {
		t.Fatalf("the lap did not end warm: %q", buf.String())
	}
	asked := time.Now()
	ctx := func(t *testing.T) context.Context { return access.WithAudience(bounded(t), access.AudienceOwn) }
	var slowest time.Duration
	timed := func(f func() time.Time, what string) {
		t.Helper()
		start := time.Now()
		at := f()
		slowest = max(slowest, time.Since(start))
		if !at.Before(asked) {
			t.Errorf("%s answered as of %v, after readiness at %v: read live, not kept", what, at, asked)
		}
	}
	for n := 1; n <= 16; n++ {
		for _, q := range land {
			q.State = fmt.Sprintf("%02d", n)
			if q.Horizon > 0 {
				q.From, q.Until = time.Now(), time.Now().Add(q.Horizon)
			}
			timed(func() time.Time {
				c, err := svc.RoadConditions(ctx(t), k, q)
				if err != nil {
					t.Fatal(err)
				}
				return c.At
			}, fmt.Sprintf("Land %s %+v", q.State, q.Filter))
		}
	}
	if others {
		timed(func() time.Time {
			a, err := svc.National(ctx(t), k, cfg.Fuel.PriceFresh)
			if err != nil {
				t.Fatal(err)
			}
			return a.Meta.At
		}, "the national picture")
		timed(func() time.Time {
			_, a, err := svc.AffectedStations(ctx(t), k, 5, "")
			if err != nil {
				t.Fatal(err)
			}
			return a.At
		}, "the affected stations")
		// The exit catalogue (#357): the lap's question registered its kept
		// read and the lap read it, for the site key's audience, so its
		// first page after readiness is cut from that read.
		if held := st.KeptExitKeys(); len(held) != 1 || !strings.HasPrefix(held[0], string(access.AudienceOwn)+"|") {
			t.Errorf("the exit catalogue kept after the lap: %v, want one read for the own audience", held)
		}
	}
	t.Logf("slowest kept answer after the lap: %v", slowest)
}

// landOnly is the site's service with no national picture or affected
// stations asked: a lap of Land questions alone.
type landOnly struct{ *features.Service }

func (landOnly) National(context.Context, access.Record, time.Duration) (features.NationalAnswer, error) {
	return features.NationalAnswer{}, nil
}

func (landOnly) CataloguePage(context.Context, access.Record, catalogue.Query) (catalogue.Page, features.Answer[struct{}], error) {
	return catalogue.Page{}, features.Answer[struct{}]{}, nil
}

func (landOnly) Motorways(context.Context, access.Record, roads.CatalogueQuery) (features.MotorwaysAnswer, error) {
	return features.MotorwaysAnswer{}, nil
}

func (landOnly) StateAlerts(context.Context, access.Record, string, int) (features.StateAlertsAnswer, error) {
	return features.StateAlertsAnswer{}, nil
}

func (landOnly) AffectedStations(context.Context, access.Record, int, string) ([]transit.Affected, features.Answer[struct{}], error) {
	return nil, features.Answer[struct{}]{}, nil
}

// After the start lap the site's first two Land questions of every Land
// answer from kept reads.
func TestAfterTheStartLapTheFirstLandQuestionsAnswerFromKeptReads(t *testing.T) {
	lapThenAsk(t, store.SiteLandQuestions()[:2], false)
}

// After the start lap the site's third and fourth Land questions of every
// Land answer from kept reads.
func TestAfterTheStartLapTheMiddleLandQuestionsAnswerFromKeptReads(t *testing.T) {
	lapThenAsk(t, store.SiteLandQuestions()[2:4], false)
}

// After the start lap the site's last Land questions of every Land answer
// from kept reads.
func TestAfterTheStartLapTheLastLandQuestionsAnswerFromKeptReads(t *testing.T) {
	lapThenAsk(t, store.SiteLandQuestions()[4:], false)
}

// After the start lap the national picture and the affected stations answer
// from kept reads.
func TestAfterTheStartLapTheNationalAndAffectedAnswerFromKeptReads(t *testing.T) {
	lapThenAsk(t, nil, true)
}

// With every road family open to ViaFrei's own keys only, an own key's
// kept Land read lists their situations as its live read does, and a
// public key's lists none (TestAPublicKeptLandReadListsNoOwnRows): the kept
// read runs for the audience that asked (#365). An audience a test keeps
// each within the per-test bound (TST-012).
func TestAKeptLandReadRunsForItsAudience(t *testing.T) {
	keptListedFor(t, access.AudienceOwn, func(t *testing.T, listed int) {
		if listed == 0 {
			t.Fatal("the own key's kept Länder list none of its situations")
		}
	})
}

// A public key's kept Land read lists none of the rows open to ViaFrei's
// own keys only.
func TestAPublicKeptLandReadListsNoOwnRows(t *testing.T) {
	keptListedFor(t, access.AudiencePublic, func(t *testing.T, listed int) {
		if listed != 0 {
			t.Fatalf("the public key's kept Länder list %d own-only situations", listed)
		}
	})
}

// keptListedFor opens every road family to the own keys only (the setup,
// in t), then, in one leaf of its own, which TST-012 times, registers every
// Land's first site question for aud, runs the lap on a context of no
// audience, as the keeper's steps do, counts the situations each Land's
// kept read lists for aud, and hands the count to check.
func keptListedFor(t *testing.T, aud access.Audience, check func(t *testing.T, listed int)) {
	t.Helper()
	st, cp := private(t)
	every := families(t, st, "roads")
	plantRule(t, cp, -3, "^("+strings.Join(every, "|")+")$", "own", "open")
	var buf bytes.Buffer
	kept := st.WithLogger(slog.New(slog.NewTextHandler(&buf, nil))).WithKeeper(time.Minute, 5*time.Minute, time.Hour, 8*time.Second, 2)
	f := roads.Families{Roads: every}
	t.Run(string(aud)+" key over the 16 Länder", func(t *testing.T) {
		ctx := func(t *testing.T) context.Context { return access.WithAudience(bounded(t), aud) }
		first := store.KeptLandQueries[0]
		first.State = "01"
		if _, err := kept.SituationsNear(ctx(t), first, f, time.Now()); err != nil {
			t.Fatal(err)
		}
		if cold := kept.WarmKept(lapped(t)); len(cold) != 0 {
			t.Fatalf("%s: cold %v", aud, cold)
		}
		listed := 0
		for n := 1; n <= 16; n++ {
			q := store.KeptLandQueries[0]
			q.State = fmt.Sprintf("%02d", n)
			got, err := kept.SituationsNear(ctx(t), q, f, time.Now())
			if err != nil || got.ReadAt.IsZero() {
				t.Fatalf("%s %s: kept %t, %v", aud, q.State, !got.ReadAt.IsZero(), err)
			}
			listed += len(got.Items)
		}
		check(t, listed)
	})
}
