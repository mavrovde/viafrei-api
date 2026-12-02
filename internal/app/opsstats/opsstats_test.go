package opsstats_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/opsstats"
)

type fake struct {
	mu                sync.Mutex
	stmts             []opsstats.Statement
	stmtsErr          error
	plans             map[string]opsstats.Plan
	explainErr        map[string]error
	counters          map[int64]opsstats.Counters
	countErr          error
	sizes             map[string]opsstats.Size
	bytesErr          error
	asked             [][]int64
	explains, samples int
}

func (f *fake) Statements(context.Context) ([]opsstats.Statement, error) { return f.stmts, f.stmtsErr }

func (f *fake) Explain(_ context.Context, s opsstats.Statement) (opsstats.Plan, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.explains++
	if err := f.explainErr[s.Name]; err != nil {
		return opsstats.Plan{}, err
	}
	return f.plans[s.Name], nil
}

func (f *fake) Counters(_ context.Context, ids []int64) (map[int64]opsstats.Counters, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.samples++
	f.asked = append(f.asked, ids)
	if f.countErr != nil {
		return nil, f.countErr
	}
	out := map[int64]opsstats.Counters{}
	for k, v := range f.counters {
		out[k] = v
	}
	return out, nil
}

func (f *fake) RelationSizes(_ context.Context, rels []string) (map[string]opsstats.Size, error) {
	if f.bytesErr != nil {
		return nil, f.bytesErr
	}
	out := map[string]opsstats.Size{}
	for _, r := range rels {
		out[r] = f.sizes[r]
	}
	return out, nil
}

func (f *fake) set(c map[int64]opsstats.Counters) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.counters = c
}

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

// tRows is the planner's estimate of public.t.
var tRows int64 = 12000

func newFake() *fake {
	return &fake{
		stmts: []opsstats.Statement{{Name: "api_a", SQL: "select 1"}, {Name: "api_b", SQL: "select 2"}, {Name: "api_c", SQL: "select 3"}},
		plans: map[string]opsstats.Plan{
			"api_a": {QueryID: 11, Nodes: []opsstats.Node{{Type: "Limit"}, {Type: opsstats.SeqScan, Relation: "public.t"}}},
			"api_b": {QueryID: 22, Nodes: []opsstats.Node{{Type: "Index Scan", Relation: "public.u"}, {Type: opsstats.SeqScan, Relation: "public.t"}}},
		},
		explainErr: map[string]error{"api_c": errors.New("no plan")},
		sizes:      map[string]opsstats.Size{"public.t": {Bytes: 8192, Rows: &tRows}},
	}
}

// on is a keeper's settings whose loops the test runs by hand.
var on = opsstats.Settings{SampleInterval: time.Hour, PlanRefresh: time.Hour, MaxWindow: 5 * time.Minute}

func discard() *slog.Logger { return slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)) }

func TestAWindowIsTheDeltaOfItsSamples(t *testing.T) {
	f, clk := newFake(), &clock{t: time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)}
	k := opsstats.New(on, f, clk.now, discard())
	if _, err := k.Window(time.Minute); !errors.Is(err, opsstats.ErrNoWindow) {
		t.Fatalf("no sample: %v", err)
	}
	if err := k.ExplainAll(context.Background()); err == nil || !strings.Contains(err.Error(), "no plan") {
		t.Fatalf("the failed explain is answered: %v", err)
	}
	// Every 10 s for 6 minutes: calls grow by 1 a sample; plans by 2.
	for i := range 37 {
		f.set(map[int64]opsstats.Counters{11: {Calls: int64(i), Plans: int64(2 * i), PlanMs: float64(i) / 2, ExecMs: float64(i), Rows: int64(3 * i),
			SharedBlocksRead: int64(i), TempBlocksRead: int64(i), TempBlocksWritten: int64(i)}})
		if err := k.Sample(context.Background()); err != nil {
			t.Fatal(err)
		}
		if i < 36 {
			clk.t = clk.t.Add(10 * time.Second)
		}
	}
	if got := f.asked[0]; len(got) != 2 || got[0] != 11 || got[1] != 22 {
		t.Fatalf("the sample asked for %v", got)
	}
	for _, c := range []struct {
		ask, want time.Duration
	}{{time.Minute, time.Minute}, {0, 10 * time.Second}, {15 * time.Second, 20 * time.Second}, {time.Hour, on.MaxWindow}} {
		rep, err := k.Window(c.ask)
		if err != nil {
			t.Fatal(err)
		}
		if got := rep.To.Sub(rep.From); got != c.want || !rep.To.Equal(clk.t) {
			t.Errorf("window %v: %v to %v", c.ask, rep.From, rep.To)
		}
		n := int64(c.want / (10 * time.Second))
		a := rep.Rows[0]
		want := opsstats.Counters{Calls: n, Plans: 2 * n, PlanMs: float64(n) / 2, ExecMs: float64(n), Rows: 3 * n, SharedBlocksRead: n, TempBlocksRead: n, TempBlocksWritten: n}
		if a.Name != "api_a" || !a.Held || a.Delta != want || a.Plan.QueryID != 11 || a.ExplainError != "" {
			t.Errorf("window %v: %+v, want %+v", c.ask, a, want)
		}
		if b := rep.Rows[1]; b.Name != "api_b" || b.Held || b.Delta != (opsstats.Counters{}) || b.Plan == nil {
			t.Errorf("a statement the statistics do not hold: %+v", b)
		}
		if cr := rep.Rows[2]; cr.Name != "api_c" || cr.Plan != nil || cr.ExplainError != "no plan" {
			t.Errorf("a statement never explained: %+v", cr)
		}
		if s := rep.RelationSizes["public.t"]; len(rep.RelationSizes) != 1 || s.Bytes != 8192 || s.Rows == nil || *s.Rows != 12000 {
			t.Errorf("the scanned relations: %v", rep.RelationSizes)
		}
	}
}

func TestAResetCounterCountsWhollyInTheWindow(t *testing.T) {
	f, clk := newFake(), &clock{t: time.Now()}
	k := opsstats.New(on, f, clk.now, discard())
	_ = k.ExplainAll(context.Background())
	for _, c := range []opsstats.Counters{{Calls: 100, Plans: 5}, {Calls: 3, Plans: 6}} {
		f.set(map[int64]opsstats.Counters{11: c})
		_ = k.Sample(context.Background())
		clk.t = clk.t.Add(time.Second)
	}
	rep, _ := k.Window(time.Minute)
	if rep.Rows[0].Delta != (opsstats.Counters{Calls: 3, Plans: 6}) {
		t.Fatalf("a reset entry: %+v", rep.Rows[0].Delta)
	}
	f.set(map[int64]opsstats.Counters{11: {Calls: 4, Plans: 1}})
	_ = k.Sample(context.Background())
	if rep, _ := k.Window(time.Second); rep.Rows[0].Delta != (opsstats.Counters{Calls: 4, Plans: 1}) {
		t.Fatalf("a reset plan count: %+v", rep.Rows[0].Delta)
	}
}

func TestAFailedReadKeepsWhatWasKept(t *testing.T) {
	f := newFake()
	k := opsstats.New(on, f, nil, discard())
	_ = k.ExplainAll(context.Background())
	// A plan that fails later keeps the last one; one that works again
	// drops its error; a size read that fails is answered.
	f.explainErr = map[string]error{"api_a": errors.New("gone")}
	f.bytesErr = errors.New("no sizes")
	if err := k.ExplainAll(context.Background()); err == nil || !strings.Contains(err.Error(), "gone") || !strings.Contains(err.Error(), "no sizes") {
		t.Fatalf("both failures: %v", err)
	}
	f.countErr = errors.New("no statistics")
	if err := k.Sample(context.Background()); !errors.Is(err, f.countErr) {
		t.Fatalf("the failed sample: %v", err)
	}
	f.countErr = nil
	_ = k.Sample(context.Background())
	_ = k.Sample(context.Background())
	rep, err := k.Window(time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if a, c := rep.Rows[0], rep.Rows[2]; a.Plan == nil || a.Plan.QueryID != 11 || a.ExplainError != "gone" || c.ExplainError != "" || c.Plan == nil {
		t.Fatalf("after the second explain: %+v %+v", a, c)
	}
	// The statements cannot be listed: the plans and their list are kept.
	f.stmtsErr = errors.New("no list")
	f.stmts = nil
	if err := k.ExplainAll(context.Background()); !errors.Is(err, f.stmtsErr) {
		t.Fatalf("the failed list: %v", err)
	}
	if rep, _ := k.Window(time.Minute); len(rep.Rows) != 3 {
		t.Fatalf("the list was dropped: %+v", rep.Rows)
	}
	// No plan scans a table in full: no size is asked for.
	g := newFake()
	g.plans = map[string]opsstats.Plan{"api_a": {QueryID: 1, Nodes: []opsstats.Node{{Type: "Result"}}}}
	g.bytesErr = errors.New("asked")
	if err := opsstats.New(opsstats.Settings{}, g, nil, discard()).ExplainAll(context.Background()); err == nil || strings.Contains(err.Error(), "asked") {
		t.Fatalf("sizes asked for no sequential scan: %v", err)
	}
}

func TestRunExplainsAndSamplesOnItsIntervals(t *testing.T) {
	f := newFake()
	f.countErr = errors.New("no statistics")
	var log bytes.Buffer
	k := opsstats.New(opsstats.Settings{SampleInterval: time.Millisecond, PlanRefresh: time.Millisecond}, f, nil, slog.New(slog.NewTextHandler(&log, nil)))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { k.Run(ctx); close(done) }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		f.mu.Lock()
		e, s := f.explains, f.samples
		f.mu.Unlock()
		if e >= 3*len(f.stmts) && s >= 3 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("explains %d, samples %d", e, s)
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	<-done
	if !strings.Contains(log.String(), "the sample of the statement statistics failed") || !strings.Contains(log.String(), "the explain of the statements failed") {
		t.Fatalf("the failures are not logged: %s", log.String())
	}
	// Off: Run returns at once and reads nothing.
	g := newFake()
	off := opsstats.New(opsstats.Settings{}, g, nil, discard())
	off.Run(context.Background())
	if g.explains != 0 || g.samples != 0 {
		t.Fatal("a keeper switched off read the database")
	}
	if _, err := off.Window(time.Minute); !errors.Is(err, opsstats.ErrOff) {
		t.Fatalf("a keeper switched off answered %v", err)
	}
	// A failure after the context ended is not logged.
	log.Reset()
	ended, stop := context.WithCancel(context.Background())
	stop()
	opsstats.New(opsstats.Settings{SampleInterval: time.Hour, PlanRefresh: time.Hour}, newFake(), nil, slog.New(slog.NewTextHandler(&log, nil))).Run(ended)
	if log.Len() != 0 {
		t.Fatalf("a failure after the end was logged: %s", log.String())
	}
}

// A plan refreshed to a new identifier inside the window: the samples that
// never asked for it are no zero base, so its lifetime counts are never
// reported as the window's.
func TestANewIdentifierCountsFromTheFirstSampleThatAskedForIt(t *testing.T) {
	f, clk := newFake(), &clock{t: time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)}
	k := opsstats.New(on, f, clk.now, discard())
	_ = k.ExplainAll(context.Background())
	step := func(c map[int64]opsstats.Counters) {
		f.set(c)
		if err := k.Sample(context.Background()); err != nil {
			t.Fatal(err)
		}
		clk.t = clk.t.Add(10 * time.Second)
	}
	start := clk.t
	step(map[int64]opsstats.Counters{11: {Calls: 5}})
	step(map[int64]opsstats.Counters{11: {Calls: 6}})
	// The statement's plan moves to identifier 33, whose entry already
	// holds 1000 calls.
	f.plans["api_a"] = opsstats.Plan{QueryID: 33, Nodes: []opsstats.Node{{Type: "Result"}}}
	_ = k.ExplainAll(context.Background())
	step(map[int64]opsstats.Counters{33: {Calls: 1000}})
	rep, err := k.Window(time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if a := rep.Rows[0]; !a.Held || a.Delta != (opsstats.Counters{}) || !a.Since.IsZero() || !rep.From.Equal(start) {
		t.Fatalf("asked by the newest sample only: %+v (window from %v)", a, rep.From)
	}
	refreshed := clk.t.Add(-10 * time.Second)
	step(map[int64]opsstats.Counters{33: {Calls: 1004}})
	rep, _ = k.Window(time.Minute)
	if a := rep.Rows[0]; a.Delta != (opsstats.Counters{Calls: 4}) || !a.Since.Equal(refreshed) || !rep.From.Equal(start) {
		t.Fatalf("from the first sample that asked: %+v since %v, want %v", a.Delta, a.Since, refreshed)
	}
	// A statement asked for from the window's start, absent then: a zero
	// base, since the window's start.
	if b := rep.Rows[1]; b.Held || !b.Since.Equal(start) {
		t.Fatalf("an identifier asked and absent: %+v", b)
	}
}
