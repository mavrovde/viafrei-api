// Package opsstats keeps the per-statement plan statistics of the service's
// own named statements (issue 340): each statement's query identifier and
// generic plan, and samples of the statement statistics the database keeps
// for the service's own role, so a caller with the ops scope reads, per
// named statement, the calls, plans and their times over a window it names.
//
// The answer is read from memory: a call costs the database nothing. The
// database is read by two loops, one sample of the counters every
// ops.sample_interval and one explain of every statement every
// ops.plan_refresh.
package opsstats

import (
	"context"
	"errors"
	"log/slog"
	"sort"
	"sync"
	"time"
)

// Statement is one named statement of the service: its stable name and its
// text.
type Statement struct {
	Name, SQL string
}

// Node is one node of a statement's generic plan.
type Node struct {
	// Type is the node's type as the database names it (Seq Scan, Index
	// Scan, Hash Join, ...).
	Type string
	// Relation is the schema-qualified relation a scan node reads; empty
	// for any other node.
	Relation string
}

// Plan is a statement's query identifier and the nodes of its generic plan,
// in the plan's order.
type Plan struct {
	QueryID int64
	Nodes   []Node
}

// Counters are a statement's cumulative statistics, as the database keeps
// them for the service's role, top-level executions only.
type Counters struct {
	Calls, Plans                      int64
	PlanMs, ExecMs                    float64
	Rows                              int64
	SharedBlocksRead                  int64
	TempBlocksRead, TempBlocksWritten int64
}

// sub is c minus base. A counter that fell was reset (the database evicted
// and re-created the statement's entry), so the window holds all of c.
func (c Counters) sub(base Counters) Counters {
	if c.Calls < base.Calls || c.Plans < base.Plans {
		return c
	}
	return Counters{
		Calls: c.Calls - base.Calls, Plans: c.Plans - base.Plans,
		PlanMs: c.PlanMs - base.PlanMs, ExecMs: c.ExecMs - base.ExecMs,
		Rows: c.Rows - base.Rows, SharedBlocksRead: c.SharedBlocksRead - base.SharedBlocksRead,
		TempBlocksRead: c.TempBlocksRead - base.TempBlocksRead, TempBlocksWritten: c.TempBlocksWritten - base.TempBlocksWritten,
	}
}

// Reader is the port to the database.
type Reader interface {
	// Statements is every named statement the service runs on this
	// database.
	Statements(ctx context.Context) ([]Statement, error)
	// Explain answers the statement's query identifier and generic plan.
	Explain(ctx context.Context, s Statement) (Plan, error)
	// Counters answers the cumulative statistics of the given query
	// identifiers for the service's own role; an identifier the database
	// holds no statistics for is absent.
	Counters(ctx context.Context, ids []int64) (map[int64]Counters, error)
	// RelationSizes answers the size of each relation named; a name that
	// resolves to no relation is absent.
	RelationSizes(ctx context.Context, relations []string) (map[string]Size, error)
}

// Size is a relation's size: on disk, and in rows as the planner estimates
// them (nil when it holds no estimate: the relation was never analysed).
type Size struct {
	Bytes int64
	Rows  *int64
}

// Settings configure a Keeper.
type Settings struct {
	// SampleInterval is the interval of the counters' samples; 0 keeps
	// none, and every window is unavailable.
	SampleInterval time.Duration
	// PlanRefresh is the interval of the explain of every statement.
	PlanRefresh time.Duration
	// MaxWindow is the longest window a caller may name; the samples of
	// the last MaxWindow are kept.
	MaxWindow time.Duration
}

type sample struct {
	at  time.Time
	got map[int64]Counters
	// asked are the identifiers the sample asked for: one asked and absent
	// is a statement the statistics held no entry for (a zero base); one not
	// asked was not yet explained, so the sample is no base for it.
	asked map[int64]bool
}

// Keeper holds the plans and the samples.
type Keeper struct {
	s   Settings
	r   Reader
	now func() time.Time
	log *slog.Logger

	mu      sync.Mutex
	names   []string
	plans   map[string]Plan
	failed  map[string]string
	sizes   map[string]Size
	samples []sample
}

// New returns a Keeper over r on the clock now (time.Now when nil).
func New(s Settings, r Reader, now func() time.Time, log *slog.Logger) *Keeper {
	if now == nil {
		now = time.Now
	}
	return &Keeper{s: s, r: r, now: now, log: log, plans: map[string]Plan{}, failed: map[string]string{}, sizes: map[string]Size{}}
}

// ExplainAll explains every statement and keeps each plan; a statement that
// cannot be explained keeps its last plan, and its error is answered with
// it. It then reads the size of every relation a sequential scan reads.
func (k *Keeper) ExplainAll(ctx context.Context) error {
	stmts, err := k.r.Statements(ctx)
	if err != nil {
		return err
	}
	var errs []error
	names := make([]string, len(stmts))
	plans, failed := map[string]Plan{}, map[string]string{}
	seen := map[string]bool{}
	var rels []string
	for i, st := range stmts {
		names[i] = st.Name
		p, err := k.r.Explain(ctx, st)
		if err != nil {
			errs = append(errs, err)
			failed[st.Name] = err.Error()
			continue
		}
		plans[st.Name] = p
		for _, n := range p.Nodes {
			if n.Type == SeqScan && !seen[n.Relation] {
				seen[n.Relation] = true
				rels = append(rels, n.Relation)
			}
		}
	}
	sort.Strings(rels)
	var sizes map[string]Size
	if len(rels) > 0 {
		var err error
		if sizes, err = k.r.RelationSizes(ctx, rels); err != nil {
			errs = append(errs, err)
		}
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	k.names = names
	for name, p := range plans {
		k.plans[name] = p
		delete(k.failed, name)
	}
	for name, e := range failed {
		k.failed[name] = e
	}
	for r, b := range sizes {
		k.sizes[r] = b
	}
	return errors.Join(errs...)
}

// SeqScan is the node type of a sequential scan.
const SeqScan = "Seq Scan"

// Sample reads the counters of every explained statement and keeps them,
// with the samples of the last Settings.MaxWindow and the one before them.
func (k *Keeper) Sample(ctx context.Context) error {
	k.mu.Lock()
	ids := make([]int64, 0, len(k.names))
	for _, name := range k.names {
		if p, ok := k.plans[name]; ok {
			ids = append(ids, p.QueryID)
		}
	}
	k.mu.Unlock()
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	got, err := k.r.Counters(ctx, ids)
	if err != nil {
		return err
	}
	at := k.now()
	k.mu.Lock()
	defer k.mu.Unlock()
	asked := make(map[int64]bool, len(ids))
	for _, id := range ids {
		asked[id] = true
	}
	k.samples = append(k.samples, sample{at: at, got: got, asked: asked})
	// Keep the newest sample at or before at - MaxWindow, the base of the
	// longest window, and every one after it.
	drop := 0
	for i := 1; i < len(k.samples) && !k.samples[i].at.After(at.Add(-k.s.MaxWindow)); i++ {
		drop = i
	}
	k.samples = k.samples[drop:]
	return nil
}

// Run explains every statement at once and every PlanRefresh, and samples
// the counters every SampleInterval, until ctx ends. A failed step is logged
// at warn and tried again at its next tick. A no-op when SampleInterval is 0.
func (k *Keeper) Run(ctx context.Context) {
	if k.s.SampleInterval <= 0 {
		return
	}
	warn := func(what string, err error) {
		if err != nil && ctx.Err() == nil {
			k.log.Warn("opsstats: "+what+" failed", "err", err)
		}
	}
	warn("the explain of the statements", k.ExplainAll(ctx))
	warn("the sample of the statement statistics", k.Sample(ctx))
	plans, samples := time.NewTicker(k.s.PlanRefresh), time.NewTicker(k.s.SampleInterval)
	defer plans.Stop()
	defer samples.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-plans.C:
			warn("the explain of the statements", k.ExplainAll(ctx))
		case <-samples.C:
			warn("the sample of the statement statistics", k.Sample(ctx))
		}
	}
}

// ErrNoWindow is the answer while fewer than two samples are held.
var ErrNoWindow = errors.New("opsstats: no window sampled yet")

// ErrOff is the answer of a Keeper whose SampleInterval is 0.
var ErrOff = errors.New("opsstats: the statement statistics are switched off")

// Row is one statement of a report.
type Row struct {
	Name string
	// Plan is the statement's query identifier and generic plan; nil
	// when it was never explained.
	Plan *Plan
	// ExplainError is why the last explain failed; empty when it did not.
	ExplainError string
	// Delta is the window's statistics; zero for a statement not run in
	// it.
	Delta Counters
	// Since is the sample the statement's delta is taken from: the
	// window's start (Report.From), or a later sample when no earlier one
	// asked for its identifier (its plan was refreshed to a new identifier
	// inside the window); zero when no sample before the newest asked for
	// it, and then Delta is zero.
	Since time.Time
	// Held reports whether the database held statistics for the statement
	// at the window's end.
	Held bool
}

// Report is the statistics of every named statement over one window.
type Report struct {
	From, To time.Time
	Rows     []Row
	// RelationSizes is the size of each relation a sequential scan of a
	// plan reads.
	RelationSizes map[string]Size
}

// Window answers the statistics of the newest window of at least d that the
// samples cover, or of the longest one held when they cover less: From and
// To say which. d is held to 1 s to Settings.MaxWindow.
func (k *Keeper) Window(d time.Duration) (Report, error) {
	if k.s.SampleInterval <= 0 {
		return Report{}, ErrOff
	}
	d = min(max(d, time.Second), k.s.MaxWindow)
	k.mu.Lock()
	defer k.mu.Unlock()
	if len(k.samples) < 2 {
		return Report{}, ErrNoWindow
	}
	last := k.samples[len(k.samples)-1]
	from := 0
	for i, s := range k.samples[:len(k.samples)-1] {
		if s.at.After(last.at.Add(-d)) {
			break
		}
		from = i
	}
	base := k.samples[from]
	rep := Report{From: base.at, To: last.at, RelationSizes: map[string]Size{}}
	for r, b := range k.sizes {
		rep.RelationSizes[r] = b
	}
	for _, name := range k.names {
		row := Row{Name: name, ExplainError: k.failed[name]}
		if p, ok := k.plans[name]; ok {
			row.Plan = &p
			c, held := last.got[p.QueryID]
			row.Held = held
			// The first sample of the window that asked for the identifier
			// is the row's base: a sample that never asked is no zero base.
			for _, s := range k.samples[from : len(k.samples)-1] {
				if s.asked[p.QueryID] {
					row.Since = s.at
					if held {
						row.Delta = c.sub(s.got[p.QueryID])
					}
					break
				}
			}
		}
		rep.Rows = append(rep.Rows, row)
	}
	return rep, nil
}
