package main

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mavrovde/viafrei-api/internal/testkit/pace"
)

// check is one assertion of a scenario.
type check struct {
	name   string
	ok     bool
	detail string
	// share: it judges a share of what the same machine answered, which the
	// machine can miss as well as the server. A miss is judged on a second
	// machine too (-elsewhere).
	share bool
}

// outcome is what one scenario did and found.
type outcome struct {
	name, fault, expect string
	pending             []string
	results             []result
	samples             []sample
	sampleErr           error
	checks              []check
	notes               []string
	memGrowth           *float64 // the soak's resident-memory growth after warm-up, a fraction
}

func (o *outcome) add(name string, ok bool, format string, a ...any) {
	o.checks = append(o.checks, check{name: name, ok: ok, detail: fmt.Sprintf(format, a...)})
}

// addShare is add for a share of what the same machine answered.
func (o *outcome) addShare(name string, ok bool, format string, a ...any) {
	o.checks = append(o.checks, check{name: name, ok: ok, detail: fmt.Sprintf(format, a...), share: true})
}

// missedShare: the scenario failed, and by nothing but a share.
func (o *outcome) missedShare() bool {
	missed := false
	for _, c := range o.checks {
		if !c.ok && !c.share {
			return false
		}
		missed = missed || !c.ok
	}
	return missed
}

func (o *outcome) note(format string, a ...any) { o.notes = append(o.notes, fmt.Sprintf(format, a...)) }

// passed: every assertion held, and there was at least one.
func (o *outcome) passed() bool {
	for _, c := range o.checks {
		if !c.ok {
			return false
		}
	}
	return len(o.checks) > 0
}

func (o *outcome) verdict() string {
	if o.passed() {
		return "pass"
	}
	failed := 0
	for _, c := range o.checks {
		if !c.ok {
			failed++
		}
	}
	return fmt.Sprintf("FAIL (%d of %d assertions)", failed, len(o.checks))
}

// scenario is one entry of the catalogue: the fault it injects, the
// behaviour it expects, and what of that behaviour is not built yet.
type scenario struct {
	name, fault, expect string
	pending             []string
	run                 func(context.Context, *runner, *outcome)
}

// catalogue lists every scenario in the order it runs. The instance is
// killed last, so nothing after it depends on how the restart went.
var catalogue = []scenario{
	{name: "soak", fault: "none", expect: "design load: every answer 2xx and within the class budget; resident memory grows at most 10 % after warm-up; no connection left busy", run: soak},
	{name: "spike", fault: "none", expect: "four times design load briefly: refusals carry Retry-After; back within budget after it", run: spike},
	{name: "stress", fault: "none", expect: "a ramp past the knee: throughput flat above it; excess refused 429 within 50 ms", run: stress},
	{name: "slow-storage", fault: "latency on every storage byte, beyond the deadline", expect: "503 deadline-exhausted by the deadline, or refused by the breaker it opens; storage idle within the cancel grace plus 100 ms", run: slowStorage},
	{name: "hanging-query", fault: "every feature table locked, so each read hangs in storage", expect: "cut at the deadline; afterwards no poisoned connection", run: hangingQuery},
	{name: "pool-exhausted", fault: "every permit held by hanging reads, plus bursts", expect: "the admission refuses, each refusal by the tier's queue_max_wait (RATE-011)", run: poolExhausted},
	{name: "composed-part-timeout", fault: "the parking tables locked", expect: "200 with the parking part timeout and the charging part ok", run: composedPart},
	{
		name: "storage-killed", fault: "the storage route of the fault proxy cut", expect: "503 upstream-unavailable with Retry-After within 50 ms; the breaker opens, its half-open probes are bounded and a failed one opens it again; closed by a probe and 2xx again after the repair; the instance with the result cache serves what it answered within cache.stale_if_error.parking with served_stale and its Age, and 503 for everything else", run: storageKilled,
	},
	{
		name: "access-store-down", fault: "the access-store route of the fault proxy cut", expect: "a cached key keeps working; an uncached key is 503 upstream-unavailable; both work after the repair", run: accessStoreDown,
		pending: []string{"metering buffering up to metering.max_keys_buffered (NFR-RES-005) is covered by unit tests, not observed here"},
	},
	{
		name: "clock-skew", fault: "the source clock moved ahead of and behind the service clock", expect: "no negative age; ahead is fresh, behind is stale with data_stale", run: clockSkew,
		pending: []string{"the service's own clock cannot be moved inside its distroless container; quota windows under a moved clock (RATE-003) are covered by unit tests"},
	},
	{
		name: "instance-killed", fault: "the instance killed (SIGKILL) under load, then started", expect: "nothing past the deadline; ready within 30 s; 2xx again", run: instanceKilled,
		pending: []string{"counts lost to the kill (at most one metering interval, QAS-REL-05) are not read back"},
	},
}

func (r *runner) runAll(ctx context.Context, sel []scenario) []*outcome {
	out := make([]*outcome, 0, len(sel))
	for _, s := range sel {
		out = append(out, r.runScenario(ctx, s))
	}
	return out
}

// runScenario runs one scenario with the storage sampler beside it, puts
// the fault proxy back, and adds the assertions every scenario shares.
func (r *runner) runScenario(ctx context.Context, s scenario) *outcome {
	o := &outcome{name: s.name, fault: s.fault, expect: s.expect, pending: s.pending}
	var mu sync.Mutex
	stop := every(ctx, r.p.sample, func(ctx context.Context) {
		smp, err := r.backends(ctx)
		mu.Lock()
		defer mu.Unlock()
		switch {
		case err == nil:
			o.samples = append(o.samples, smp)
		case ctx.Err() == nil && o.sampleErr == nil:
			o.sampleErr = err
		}
	})
	s.run(ctx, r, o)
	stop()
	if err := r.reset(ctx); err != nil {
		o.add("fault proxy reset after the scenario", false, "%v", err)
	}
	r.shared(o)
	return o
}

// shared adds the assertions of every scenario: it sent requests, nothing
// was answered past the deadline plus 50 ms, the storage connections stayed
// within the pool, and no storage statement outlived its deadline.
func (r *runner) shared(o *outcome) {
	o.add("requests sent (a scenario that sent none fails)", len(o.results) > 0, "%d", len(o.results))
	worst := percentile(took(o.results, anyResult), 1)
	late := count(o.results, func(x result) bool { return x.took > r.limit })
	o.add(fmt.Sprintf("no request completes later than %s (NFR-PERF-001)", r.limit), late == 0, "%d late, slowest %s", late, worst.Round(time.Millisecond))
	conns, overdue := 0, 0
	for _, s := range o.samples {
		conns, overdue = max(conns, s.conns), max(overdue, s.overdue)
	}
	o.add("storage backends read throughout", o.sampleErr == nil && len(o.samples) > 0, "%d reads%s", len(o.samples), errSuffix(o.sampleErr))
	o.add(fmt.Sprintf("storage connections at most db.pool_max + db.keeper_pool_max + db.status_pool_max = %d (NFR-CAP-002)", r.connMax), conns <= r.connMax, "peak %d", conns)
	o.add(fmt.Sprintf("no storage statement older than %s: idle within the cancel grace plus 100 ms of a deadline (NFR-PERF-002)", r.overdue), overdue == 0, "peak %d", overdue)
}

func errSuffix(err error) string {
	if err == nil {
		return ""
	}
	return ", " + err.Error()
}

// classBudgets asserts p95 and p99 of the 2xx answers of each class present
// in rs against its budget (NFR-PERF-003).
func (r *runner) classBudgets(o *outcome, rs []result) {
	for _, c := range requiredClasses {
		ds := took(rs, func(x result) bool { return x.class == c && ok(x) })
		if len(ds) == 0 {
			continue
		}
		b := r.budgets[c]
		p95, p99 := percentile(ds, 0.95), percentile(ds, 0.99)
		o.add(fmt.Sprintf("%s: p95 within %s and p99 within %s (NFR-PERF-003)", c, b.p95, b.p99), p95 <= b.p95 && p99 <= b.p99,
			"p95 %s, p99 %s over %d answers", p95.Round(time.Millisecond), p99.Round(time.Millisecond), len(ds))
	}
}

// recovered asserts that q is answered 2xx again within the restart budget
// and that design load afterwards is all 2xx.
func (r *runner) recovered(ctx context.Context, o *outcome, q request) {
	rs, up := r.awaitOK(ctx, q, r.p.ready)
	o.results = append(o.results, rs...)
	o.add(fmt.Sprintf("2xx again within %s of the repair", r.p.ready), up, "after %d tries", len(rs))
	if !up {
		return
	}
	tail := r.drive(ctx, r.p.rate, r.p.recover, r.mix)
	o.results = append(o.results, tail...)
	n := count(tail, ok)
	o.add("design load after the repair: all 2xx", n == len(tail), "%d of %d%s", n, len(tail), notOK(tail))
}

// notOK names the answers of rs that were not 2xx, by status and problem,
// with when the first of each was sent after the first request of rs:
// empty when every answer was 2xx.
func notOK(rs []result) string {
	if len(rs) == 0 {
		return ""
	}
	first := slices.MinFunc(rs, func(a, b result) int { return a.sent.Compare(b.sent) }).sent
	type seen struct {
		n  int
		at time.Duration
	}
	by := map[string]*seen{}
	for _, x := range rs {
		if ok(x) {
			continue
		}
		k := fmt.Sprintf("%d %s", x.status, x.problem)
		at := x.sent.Sub(first)
		if s, has := by[k]; has {
			s.n++
			s.at = min(s.at, at)
		} else {
			by[k] = &seen{n: 1, at: at}
		}
	}
	var out []string
	for _, k := range slices.Sorted(maps.Keys(by)) {
		out = append(out, fmt.Sprintf("%s ×%d, the first sent at +%s", k, by[k].n, by[k].at.Round(time.Millisecond)))
	}
	if len(out) == 0 {
		return ""
	}
	return "; not 2xx: " + strings.Join(out, ", ")
}

func problemIs(slug string) func(result) bool {
	return func(r result) bool { return r.problem == slug }
}

// cutOrShed: an answer of a request whose storage read could not finish in
// time: 503 deadline-exhausted, or turned away by the admission.
func cutOrShed(r result) bool {
	return (r.status == http.StatusServiceUnavailable && r.problem == "deadline-exhausted" && r.retry) || (refused(r) && r.retry)
}

// breakerSettings are the breaker.* settings of the instance under test
// (NFR-RES-002).
type breakerSettings struct {
	failures int           // breaker.failure_threshold
	openFor  time.Duration // breaker.open_for
	probes   int           // breaker.half_open_probes
}

// breakerDetail is the detail of the answer of an open or half-open breaker,
// which did not ask storage (internal/adapters/httpapi, storageProblem).
const breakerDetail = "Storage is unavailable; it is not asked again until the time given."

// breakerRefused: 503 upstream-unavailable with Retry-After from the
// breaker itself; the request was given its body (request.keep).
func breakerRefused(r result) bool {
	detail, _ := r.body["detail"].(string)
	return r.status == http.StatusServiceUnavailable && r.problem == "upstream-unavailable" && r.retry && detail == breakerDetail
}

// breakerLogLine is the instance's log of a change of the breaker's state
// (internal/runtime/wire, BreakerAt).
const breakerLogLine = "storage circuit breaker changed state"

// transitions reads the breaker's changes of state the instance logged
// since t, as "from>to", in order.
func (r *runner) transitions(ctx context.Context, since time.Time) ([]stateChange, error) {
	out, err := r.docker(ctx, "logs", "--no-color", "--no-log-prefix", "--since", since.UTC().Format(time.RFC3339Nano), "api") //nolint:misspell // docker's flag is spelled so
	if err != nil {
		return nil, err
	}
	var cs []stateChange
	for line := range strings.SplitSeq(out, "\n") {
		var e struct {
			Time          time.Time
			Msg, From, To string
		}
		if json.Unmarshal([]byte(line), &e) != nil || e.Msg != breakerLogLine {
			continue
		}
		if e.Time.IsZero() {
			return nil, fmt.Errorf("a change of the breaker's state carries no time: %s", line)
		}
		cs = append(cs, stateChange{at: e.Time, step: e.From + ">" + e.To})
	}
	return cs, nil
}

// stateChange is one logged change of the breaker's state, "from>to".
type stateChange struct {
	at   time.Time
	step string
}

func steps(cs []stateChange) []string {
	out := make([]string, len(cs))
	for i, c := range cs {
		out[i] = c.step
	}
	return out
}

// probeSlack is how far outside a half-open period a read may have been
// sent and still be one of its probes: the breaker admits a read when it
// arrives, a moment after it was sent, and logs the period's end a moment
// after the probe that ended it.
const probeSlack = 100 * time.Millisecond

// period is one half-open period: from the change into half-open to the
// next change out of it (zero while it lasts).
type period struct{ from, to time.Time }

func (p period) holds(t time.Time) bool {
	return !p.from.After(t.Add(probeSlack)) && (p.to.IsZero() || !t.After(p.to.Add(probeSlack)))
}

// probesPerPeriod assigns each read of rs that reached storage (not refused
// by the breaker) to the half-open period it was sent in (probeSlack
// allowed at either end), among the periods that began before the repair.
// It returns the reads of each period and the reads that fall in none:
// sent while the breaker was open, before the first period or between two,
// they reached storage although nothing should have.
func probesPerPeriod(rs []result, cs []stateChange, repaired time.Time) (per []int, stray int) {
	var ps []period
	for _, c := range cs {
		switch {
		case c.step == "open>half-open" && c.at.Before(repaired):
			ps = append(ps, period{from: c.at})
		case strings.HasPrefix(c.step, "half-open>") && len(ps) > 0 && ps[len(ps)-1].to.IsZero():
			ps[len(ps)-1].to = c.at
		}
	}
	per = make([]int, len(ps))
	for _, x := range rs {
		if breakerRefused(x) {
			continue
		}
		i := slices.IndexFunc(ps, func(p period) bool { return p.holds(x.sent) })
		if i < 0 {
			stray++
			continue
		}
		per[i]++
	}
	return per, stray
}

func soak(ctx context.Context, r *runner, o *outcome) {
	o.results = append(o.results, r.drive(ctx, r.p.rate, r.p.warm, r.mix)...)
	var (
		mu     sync.Mutex
		rss    []int64
		rssErr error
	)
	stop := every(ctx, r.p.sample, func(ctx context.Context) {
		v, err := r.rss(ctx)
		mu.Lock()
		defer mu.Unlock()
		switch {
		case err == nil:
			rss = append(rss, v)
		case ctx.Err() == nil && rssErr == nil:
			rssErr = err
		}
	})
	steady := r.drive(ctx, r.p.rate, r.p.soak, r.mix)
	stop()
	o.results = append(o.results, steady...)
	n := count(steady, ok)
	o.add("every answer at design load is 2xx", n == len(steady), "%d of %d", n, len(steady))
	r.classBudgets(o, steady)
	if third := len(rss) / 3; rssErr == nil && third > 0 {
		first, last := median(rss[:third]), median(rss[len(rss)-third:])
		growth := float64(last-first) / float64(first)
		o.memGrowth = &growth
		o.add("resident memory grows at most 10 % after warm-up (TST-007)", growth <= 0.10,
			"%.1f MiB to %.1f MiB (%+.1f %%), median of the first and the last third of %d reads", mib(first), mib(last), growth*100, len(rss))
	} else {
		o.add("resident memory read throughout", false, "%d reads%s", len(rss), errSuffix(rssErr))
	}
	_ = sleep(ctx, r.p.sample)
	busy, err := r.busy(ctx, r.p.sample)
	o.add("no storage connection left busy after the load (no leak)", err == nil && busy == 0, "%d busy since the load ended%s", busy, errSuffix(err))
}

func median(v []int64) int64 {
	s := slices.Clone(v)
	slices.Sort(s)
	return s[len(s)/2]
}

func mib(b int64) float64 { return float64(b) / (1 << 20) }

func spike(ctx context.Context, r *runner, o *outcome) {
	o.results = append(o.results, r.drive(ctx, r.p.rate, r.p.spikeBase, r.mix)...)
	sp := r.drive(ctx, 4*r.p.rate, r.p.spikeBurst, r.mix)
	rec := r.drive(ctx, r.p.rate, r.p.recover, r.mix)
	o.results = append(append(o.results, sp...), rec...)
	shed := count(sp, refused)
	o.add("every refusal in the spike carries Retry-After", shed == count(sp, func(x result) bool { return refused(x) && x.retry }), "%d refused of %d", shed, len(sp))
	tail := rec[len(rec)/2:]
	n := count(tail, ok)
	o.add("the second half of design load after the spike: all 2xx", n == len(tail), "%d of %d", n, len(tail))
	r.classBudgets(o, tail)
}

// stressMeasures is how often the steps the throughput rule compares are
// measured. One step on a machine shared with others can fall short for a reason
// that is not the server's: the rule judges the median, and its 80 % stays.
// A miss is measured on to stressMeasuresMost, the misses counted with the
// rest, and judged once more. Each of those is a measurement of one machine: a
// miss of all of them is judged on a second one (check.share).
const (
	stressMeasures     = pace.Measures
	stressMeasuresMost = 7
)

// flat is the share of the peak the throughput above the knee keeps
// (NFR-CAP-003).
const flat = 0.8

// rampStep is one rate of the stress ramp: what it answered 2xx a second, once
// for each time it was measured.
type rampStep struct {
	rate   float64
	served []float64
}

func (s rampStep) median() float64 { return pace.Median(s.served) }

// throughput is the best step's median and the lowest one from the knee on.
func throughput(steps []rampStep, knee int) (above, peak float64) {
	above = steps[knee].median()
	for i, s := range steps {
		peak = max(peak, s.median())
		if i >= knee {
			above = min(above, s.median())
		}
	}
	return above, peak
}

func stress(ctx context.Context, r *runner, o *outcome) {
	drive := func(rate float64) ([]result, float64) {
		rs := r.drive(ctx, rate, r.p.step, r.mix)
		o.results = append(o.results, rs...)
		return rs, float64(count(rs, ok)) / r.p.step.Seconds()
	}
	knee, best := -1, 0
	var steps []rampStep
	for rate, i := r.p.rate, 0; rate <= r.p.maxRate; rate, i = rate*2, i+1 {
		rs, served := drive(rate)
		steps = append(steps, rampStep{rate, []float64{served}})
		shed := count(rs, refused)
		o.note("%.0f/s offered: %.0f/s answered 2xx, %d of %d refused", rate, served, shed, len(rs))
		if served > steps[best].served[0] {
			best = i
		}
		if knee < 0 && float64(shed) >= 0.01*float64(len(rs)) {
			knee = i
		}
		if knee >= 0 && i > knee {
			break // the knee plus one step of margin
		}
	}
	o.add(fmt.Sprintf("the knee is reached below %.0f/s", r.p.maxRate), knee >= 0, "first step refusing 1 %% or more: %d", knee)
	if knee < 0 {
		return
	}
	// The best step and those from the knee on again, in turns, so that a slow
	// minute of the machine meets both sides of the comparison.
	measured := 1
	measure := func(to int) (above, peak float64) {
		for ; measured < to; measured++ {
			for i := range steps {
				if i == best || i >= knee {
					_, served := drive(steps[i].rate)
					steps[i].served = append(steps[i].served, served)
				}
			}
		}
		return throughput(steps, knee)
	}
	above, peak := measure(stressMeasures)
	if above < flat*peak {
		above, peak = measure(stressMeasuresMost)
	}
	for i, s := range steps {
		if len(s.served) > 1 {
			o.note("%.0f/s offered, measured %d times: %.0f/s answered 2xx", s.rate, len(steps[i].served), s.served)
		}
	}
	o.addShare("throughput stays flat above the knee: at least 80 % of the peak (NFR-CAP-003)", above >= flat*peak, "%.0f/s against a peak of %.0f/s, medians of %d", above, peak, measured)
	shed := took(o.results, refused)
	p95 := percentile(shed, 0.95)
	o.add("excess refused within 50 ms, p95 (NFR-CAP-003)", p95 <= r.fast, "p95 %s over %d refusals", p95.Round(time.Millisecond), len(shed))
	n := count(o.results, func(x result) bool { return refused(x) && x.status == http.StatusTooManyRequests && x.retry })
	o.add("every refusal is 429 with Retry-After", n == len(shed), "%d of %d", n, len(shed))
}

func slowStorage(ctx context.Context, r *runner, o *outcome) {
	if err := r.addLatency(ctx, proxyStorage, r.limit+500*time.Millisecond); err != nil {
		o.add("latency injected", false, "%v", err)
		return
	}
	q := r.charging()
	q.keep = true
	rs := r.drive(ctx, r.p.faultRate, r.p.fault, func(int) request { return q })
	o.results = append(o.results, rs...)
	cut := count(rs, problemIs("deadline-exhausted"))
	// A storage slower than every deadline is a failing storage: once
	// breaker.failure_threshold reads have run out of time opening their
	// transaction, the breaker opens and refuses the rest (NFR-RES-002).
	o.add("slowed storage is answered 503 deadline-exhausted, shed, or refused by the breaker, with Retry-After",
		count(rs, func(x result) bool { return cutOrShed(x) || breakerRefused(x) }) == len(rs) && cut > 0,
		"%d deadline-exhausted, %d shed, %d refused by the breaker, %d answers", cut, count(rs, refused), count(rs, breakerRefused), len(rs))
	if err := r.reset(ctx); err != nil {
		o.add("latency removed", false, "%v", err)
		return
	}
	r.recovered(ctx, o, r.charging())
}

func hangingQuery(ctx context.Context, r *runner, o *outcome) {
	release, err := r.hold(ctx, featureTables, r.p.fault+r.p.ready)
	if err != nil {
		o.add("feature tables locked", false, "%v", err)
		_ = release()
		return
	}
	rs := r.drive(ctx, r.p.faultRate, r.p.fault, func(int) request { return r.charging() })
	o.results = append(o.results, rs...)
	cut := count(rs, problemIs("deadline-exhausted"))
	o.add("a hanging read is cut at the deadline: 503 deadline-exhausted, or shed, with Retry-After", count(rs, cutOrShed) == len(rs) && cut > 0,
		"%d deadline-exhausted, %d shed, %d answers", cut, count(rs, refused), len(rs))
	err = release()
	o.add("lock released", err == nil, "%v", err)
	after := r.drive(ctx, r.p.rate, time.Duration(float64(r.p.after)/r.p.rate*float64(time.Second)), r.mix)
	o.results = append(o.results, after...)
	n := count(after, ok)
	o.add(fmt.Sprintf("%d requests after it, all 2xx: no poisoned connection (NFR-RES-007)", len(after)), n == len(after), "%d of %d", n, len(after))
}

func poolExhausted(ctx context.Context, r *runner, o *outcome) {
	release, err := r.hold(ctx, featureTables, r.p.fault+r.p.ready)
	if err != nil {
		o.add("feature tables locked", false, "%v", err)
		_ = release()
		return
	}
	var rs []result
	for end := time.Now().Add(r.p.fault); time.Now().Before(end); {
		rs = append(rs, r.burst(ctx, r.p.burst, r.charging())...)
	}
	o.results = append(o.results, rs...)
	shed := took(rs, refused)
	o.add("the admission refuses while every permit is held (RATE-011)", len(shed) > 0, "%d of %d refused", len(shed), len(rs))
	p95 := percentile(shed, 0.95)
	// A request is refused at once when its estimated wait does not fit,
	// else it waits in its tier's queue at most queue_max_wait
	// (docs/rate-limits.md, gate 4): no refusal may come later than that.
	// The 50 ms on top is NFR-CAP-003's budget for a refusal's own path:
	// the queue's timer firing, the 429 rendered and read back by the
	// client. Measured on the local load stack (three runs, 2026-11-24, a
	// burst of 40 timing out together), a refusal that waited out
	// queue_max_wait took beyond it p50 12-15 ms, p95 17-31 ms, max 18-31
	// ms; the run's note gives the figures of each run.
	o.add(fmt.Sprintf("each refusal within the tier's queue_max_wait plus 50 ms: p95 within %s (RATE-011)", r.queued+r.fast), len(shed) > 0 && p95 <= r.queued+r.fast, "p95 %s", p95.Round(time.Millisecond))
	o.note("%s", refusalCost(shed, r.queued))
	err = release()
	o.add("lock released", err == nil, "%v", err)
	r.recovered(ctx, o, r.charging())
}

// refusalCost splits refusals into those refused at once and those that
// waited out queue_max_wait, and gives what the latter took beyond it: the
// timer, the refusal's answer and the way back to the client, which the
// 50 ms of NFR-CAP-003 covers.
func refusalCost(shed []time.Duration, wait time.Duration) string {
	var beyond []time.Duration
	for _, d := range shed {
		if d >= wait {
			beyond = append(beyond, d-wait)
		}
	}
	if len(beyond) == 0 {
		return fmt.Sprintf("%d refused at once, none waited out queue_max_wait", len(shed))
	}
	return fmt.Sprintf("%d refused at once; %d waited out queue_max_wait and took beyond it p50 %s, p95 %s, max %s",
		len(shed)-len(beyond), len(beyond), percentile(beyond, 0.5).Round(time.Millisecond),
		percentile(beyond, 0.95).Round(time.Millisecond), percentile(beyond, 1).Round(time.Millisecond))
}

func composedPart(ctx context.Context, r *runner, o *outcome) {
	release, err := r.hold(ctx, parkingTables, r.p.fault+r.p.ready)
	if err != nil {
		o.add("parking tables locked", false, "%v", err)
		_ = release()
		return
	}
	q := r.overview()
	q.keep = true
	rs := r.drive(ctx, 2, r.p.fault, func(int) request { return q })
	o.results = append(o.results, rs...)
	want := map[string]string{"charging": "ok", "parking": "timeout"}
	right := func(x result) bool { return x.status == http.StatusOK && maps.Equal(parts(x.body), want) }
	n, others := 0, ""
	for _, x := range rs {
		if right(x) {
			n++
			continue
		}
		others += fmt.Sprintf("; %d after %s, parts %v", x.status, x.took.Round(time.Millisecond), parts(x.body))
	}
	o.add("200 with the parking part timeout and the charging part ok (NFR-RES-003)", n == len(rs), "%d of %d%s", n, len(rs), others)
	err = release()
	o.add("lock released", err == nil, "%v", err)
	r.recovered(ctx, o, r.overview())
}

// parts reads meta.parts of a composed answer as part → status.
func parts(body map[string]any) map[string]string {
	meta, _ := body["meta"].(map[string]any)
	list, _ := meta["parts"].([]any)
	out := map[string]string{}
	for _, p := range list {
		m, _ := p.(map[string]any)
		part, _ := m["part"].(string)
		status, _ := m["status"].(string)
		out[part] = status
	}
	return out
}

// The requests of the instance with the result cache: a parking search it
// answers just before storage is cut, one it answered longer ago than its
// stale allowance, one it never answered, and a charging search, whose
// families cache.no_stale_families lists.
func (r *runner) cachedParking(radius string) request {
	return request{class: classNear, path: "/v1/parking-options?at=50.39,10.23&radius_m=" + radius, cached: true, keep: true}
}

func (r *runner) cachedCharging() request {
	q := r.charging()
	q.cached, q.keep = true, true
	return q
}

// warnings are the codes of meta.warnings of a kept answer.
func warnings(x result) []string {
	meta, _ := x.body["meta"].(map[string]any)
	list, _ := meta["warnings"].([]any)
	var out []string
	for _, w := range list {
		m, _ := w.(map[string]any)
		code, _ := m["code"].(string)
		out = append(out, code)
	}
	return out
}

func servedStale(x result) bool { return ok(x) && slices.Contains(warnings(x), "served_stale") }

// warmCache has the instance with the result cache answer the requests
// served stale later: the old one first, then, once it is older than the
// stale allowance, the others.
func (r *runner) warmCache(ctx context.Context, o *outcome) bool {
	rs, up := r.awaitOK(ctx, r.cachedParking("40000"), r.p.ready)
	o.results = append(o.results, rs...)
	_ = sleep(ctx, r.staleFor+r.staleFor/2)
	for _, q := range []request{r.cachedParking("50000"), r.cachedCharging()} {
		w, ok := r.awaitOK(ctx, q, r.p.ready)
		o.results = append(o.results, w...)
		up = up && ok
	}
	o.add("the instance with the result cache answered before the fault", up, "")
	return up
}

// staleAnswers asks the instance with the result cache while storage is
// cut (NFR-RES-004, PROT-047), once what it stored is past its max-age and
// the versions it read are past their TTL: until then it replays a stored
// answer as fresh, from memory, and storage is never asked.
func (r *runner) staleAnswers(ctx context.Context, o *outcome) {
	_ = sleep(ctx, r.freshFor+r.freshFor/2)
	var rs []result
	for range 5 {
		rs = append(rs, r.do(ctx, r.cachedParking("50000")))
	}
	o.results = append(o.results, rs...)
	served := took(rs, servedStale)
	o.add("a request answered before the fault is served from the cache with served_stale (NFR-RES-004, PROT-047)", len(served) == len(rs), "%d of %d", len(served), len(rs))
	o.add("each stale answer within 50 ms, p95 (NFR-RES-004)", len(served) > 0 && percentile(served, 0.95) <= r.fast, "p95 %s", percentile(served, 0.95).Round(time.Millisecond))
	oldest, aged := -1, true
	for _, x := range rs {
		s, err := strconv.Atoi(x.age)
		aged = aged && err == nil && s >= 0 && time.Duration(s)*time.Second <= r.staleFor
		oldest = max(oldest, s)
	}
	o.add(fmt.Sprintf("each carries its Age, none older than cache.stale_if_error.parking = %s (NFR-RES-004)", r.staleFor), aged, "oldest Age %d s", oldest)
	for _, c := range []struct {
		name string
		q    request
	}{
		{"a request the cache never answered", r.cachedParking("30000")},
		{"a request answered longer ago than cache.stale_if_error.parking", r.cachedParking("40000")},
		{"a family listed in cache.no_stale_families", r.cachedCharging()},
	} {
		x := r.do(ctx, c.q)
		o.results = append(o.results, x)
		o.add(c.name+" is answered 503 upstream-unavailable with Retry-After (NFR-RES-004)",
			x.status == http.StatusServiceUnavailable && x.retry && x.problem == "upstream-unavailable", "%d %s", x.status, x.problem)
	}
}

func storageKilled(ctx context.Context, r *runner, o *outcome) {
	start := time.Now()
	warm := r.warmCache(ctx, o)
	if err := r.setProxy(ctx, proxyStorage, false); err != nil {
		o.add("storage route cut", false, "%v", err)
		return
	}
	if warm {
		r.staleAnswers(ctx, o)
	}
	q := r.charging()
	q.keep = true
	rs := r.drive(ctx, r.p.faultRate, r.p.fault, func(int) request { return q })
	o.results = append(o.results, rs...)
	lost := took(rs, func(x result) bool {
		return x.status == http.StatusServiceUnavailable && x.retry && x.problem == "upstream-unavailable"
	})
	o.add("lost storage is answered 503 upstream-unavailable with Retry-After", len(lost) == len(rs), "%d of %d", len(lost), len(rs))
	p95 := percentile(lost, 0.95)
	o.add("each 503 within 50 ms, p95 (QAS-REL-02)", len(lost) > 0 && p95 <= r.fast, "p95 %s", p95.Round(time.Millisecond))
	stale := count(rs, servedStale)
	o.add("the instance without a result cache serves nothing stale (NFR-RES-004)", stale == 0, "%d", stale)
	// The answers in the order they were sent: the reads before the
	// breaker's first refusal reached the lost storage, and after it only
	// the half-open probes do.
	slices.SortStableFunc(rs, func(a, b result) int { return a.sent.Compare(b.sent) })
	first := slices.IndexFunc(rs, breakerRefused)
	o.add(fmt.Sprintf("the breaker opens after at most breaker.failure_threshold = %d reads reached the lost storage (NFR-RES-002)", r.brk.failures),
		first >= 0 && first <= r.brk.failures, "first refused by the breaker: answer %d of %d", first+1, len(rs))
	repaired := time.Now()
	if err := r.setProxy(ctx, proxyStorage, true); err != nil {
		o.add("storage route restored", false, "%v", err)
		return
	}
	r.recovered(ctx, o, r.charging())
	if warm {
		// A read from storage carries no Age; a replay from memory does.
		again, up := r.awaitWhere(ctx, r.cachedParking("50000"), r.p.ready, func(x result) bool { return ok(x) && !servedStale(x) && x.age == "" })
		o.results = append(o.results, again...)
		o.add(fmt.Sprintf("the instance with the result cache answers from storage again within %s of the repair", r.p.ready), up, "after %d tries", len(again))
	}
	cs, err := r.transitions(ctx, start)
	ts := steps(cs)
	o.add("the breaker's changes of state are read from the instance's log", err == nil && len(ts) > 0, "%d changes%s", len(ts), errSuffix(err))
	seen := strings.Join(ts, ", ")
	o.add("the breaker opened: closed > open (NFR-RES-002)", slices.Contains(ts, "closed>open"), "%s", seen)
	if first >= 0 {
		per, stray := probesPerPeriod(rs[first:], cs, repaired)
		most := 0
		if len(per) > 0 {
			most = slices.Max(per)
		}
		o.add(fmt.Sprintf("at most breaker.half_open_probes = %d reads reached storage in each half-open period before the repair, none while open (NFR-RES-002)", r.brk.probes),
			most <= r.brk.probes && stray == 0, "reads per half-open period %v, %d while open", per, stray)
	}
	if r.p.fault > 2*r.brk.openFor {
		o.add("after breaker.open_for it let probes through, and a failed one opened it again: half-open > open", slices.Contains(ts, "half-open>open"), "%s", seen)
	}
	o.add("after the repair a probe closed it: half-open > closed, the last change", len(ts) > 0 && ts[len(ts)-1] == "half-open>closed", "%s", seen)
}

func accessStoreDown(ctx context.Context, r *runner, o *outcome) {
	warm, up := r.awaitOK(ctx, r.charging(), r.p.ready)
	o.results = append(o.results, warm...)
	if !up {
		o.add("the warm key answered before the fault", false, "after %d tries", len(warm))
		return
	}
	if err := r.setProxy(ctx, proxyAccess, false); err != nil {
		o.add("access-store route cut", false, "%v", err)
		return
	}
	rs := r.drive(ctx, r.p.faultRate, r.p.fault, func(int) request { return r.charging() })
	coldQ := r.charging()
	coldQ.cold = true
	cold := r.do(ctx, coldQ)
	o.results = append(append(o.results, rs...), cold)
	n := count(rs, ok)
	o.add("a key in the key cache keeps working while the access store is down (NFR-RES-005)", n == len(rs), "%d of %d", n, len(rs))
	o.add("a key not in the cache is answered 503 upstream-unavailable", cold.status == http.StatusServiceUnavailable && cold.problem == "upstream-unavailable", "%d %s", cold.status, cold.problem)
	if err := r.setProxy(ctx, proxyAccess, true); err != nil {
		o.add("access-store route restored", false, "%v", err)
		return
	}
	again, up := r.awaitOK(ctx, coldQ, r.p.ready)
	o.results = append(o.results, again...)
	o.add(fmt.Sprintf("the uncached key works within %s of the repair", r.p.ready), up, "after %d tries", len(again))
}

func instanceKilled(ctx context.Context, r *runner, o *outcome) {
	done := make(chan []result, 1)
	go func() { done <- r.drive(ctx, r.p.rate, r.p.fault, r.mix) }()
	_ = sleep(ctx, r.p.fault/3)
	_, kerr := r.docker(ctx, "kill", "-s", "SIGKILL", "api")
	o.add("instance killed under load", kerr == nil, "%v", kerr)
	_, serr := r.docker(ctx, "start", "api")
	o.add("instance started", serr == nil, "%v", serr)
	after, ready := r.awaitReady(ctx, r.p.ready)
	o.add(fmt.Sprintf("ready within %s of the start (QAS-REL-05)", r.p.ready), ready, "after %s", after.Round(time.Millisecond))
	rs := <-done
	o.results = append(o.results, rs...)
	o.note("%d of %d requests met a closed or refused connection while the instance was down", count(rs, func(x result) bool { return x.status == 0 }), len(rs))
	if ready {
		r.recovered(ctx, o, r.charging())
	}
}

// The clock-skew statements: the freshness instants are saved, moved and
// put back, all as the owner of the throwaway database. The read contract's
// contract.source_freshness is a view, which cannot be written; its
// data_as_of is the last_changed_at of the platform's source ledger
// (control.feed_state, keyed by ledger and key), which is moved instead.
const (
	skewSave    = "drop table if exists loadrun_freshness; create table loadrun_freshness as select ledger, key, last_changed_at from control.feed_state"
	skewMove    = "update control.feed_state set last_changed_at = "
	skewRestore = "update control.feed_state f set last_changed_at = s.last_changed_at from loadrun_freshness s where s.ledger = f.ledger and s.key = f.key; drop table loadrun_freshness"
)

func clockSkew(ctx context.Context, r *runner, o *outcome) {
	if _, err := r.psql(ctx, skewSave); err != nil {
		o.add("source clock saved", false, "%v", err)
		return
	}
	q := r.charging()
	q.keep = true
	for _, c := range []struct {
		name, at string
		want     func(freshnessView) bool
	}{
		{"source clock 10 minutes ahead: age 0 and fresh", "now() + interval '10 minutes'", func(f freshnessView) bool { return f.n > 0 && f.zeroAge == f.n && f.stale == 0 }},
		{"source clock 30 days behind: stale, with the data_stale warning", "now() - interval '30 days'", func(f freshnessView) bool { return f.n > 0 && f.stale == f.n && f.staleWarning }},
	} {
		if _, err := r.psql(ctx, skewMove+c.at); err != nil {
			o.add(c.name, false, "%v", err)
			continue
		}
		rs, seen := r.awaitWhere(ctx, q, r.p.ready, func(x result) bool { return x.status == http.StatusOK && c.want(freshnessOf(x.body)) })
		o.results = append(o.results, rs...)
		o.add(c.name, seen, "after %d answers", len(rs))
	}
	_, err := r.psql(ctx, skewRestore)
	o.add("source clock restored", err == nil, "%v", err)
	neg := count(o.results, func(x result) bool { return freshnessOf(x.body).negative > 0 })
	o.add("no negative age in any answer", neg == 0, "%d", neg)
}

// freshnessView summarises meta.freshness and meta.warnings of an answer.
type freshnessView struct {
	n, zeroAge, stale, negative int
	staleWarning                bool
}

func freshnessOf(body map[string]any) freshnessView {
	var v freshnessView
	meta, _ := body["meta"].(map[string]any)
	list, _ := meta["freshness"].([]any)
	for _, e := range list {
		m, _ := e.(map[string]any)
		v.n++
		if age, isNum := m["ageS"].(float64); isNum {
			if age == 0 {
				v.zeroAge++
			}
			if age < 0 {
				v.negative++
			}
		}
		if s, _ := m["stale"].(bool); s {
			v.stale++
		}
	}
	warnings, _ := meta["warnings"].([]any)
	for _, w := range warnings {
		m, _ := w.(map[string]any)
		v.staleWarning = v.staleWarning || m["code"] == "data_stale"
	}
	return v
}
