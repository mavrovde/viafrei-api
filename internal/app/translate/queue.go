// Package translate is the background fill of the translation cache: an
// answer that shows a message sentence the cache does not hold hands it
// here and is answered at once in German; this queue, never an answer, asks
// the translator, checks the translation and stores it, so the next answer
// reads it.
//
//   - Bounded. At most Settings.MaxPending sentences wait; a new one beyond
//     is refused and counted. Settings.Workers sentences are translated at a
//     time (the translator has one CPU and holds two models).
//   - Single flight. One job per (language, key) in this process; across
//     processes a transaction-scoped advisory lock per row, taken with try,
//     so a second writer skips instead of asking twice.
//   - Pivot. A language served through English translates the German into
//     English first, and that is the English row itself, made once and
//     reused by every pivot language.
//   - Never a wrong name. A translation is stored only when it comes from
//     the model version the row names and carries every placeholder of its
//     masked sentence exactly once; a translation that breaks one is asked
//     again in the next placeholder form (translation.Forms), then with
//     fewer placeholders at a time (translation.Part), and one nothing
//     carries is dropped, counted, and not asked again for
//     Settings.RefusedCool: the same model answers the same sentence the
//     same way, so an early second asking is a call for nothing. Any other
//     failure is not asked again for Settings.FailureCool.
//   - Waits for an answer that is coming. Taken (the translator keeps the
//     answer) and loading (it reads the model in) are asked again after
//     Settings.WaitPoll, at most Settings.WaitAsks times, and only then
//     counted as failed; the answers it gave by then are kept. A
//     sentence of many calls waits the same way: it lets go of its row
//     after Settings.AskTime and goes on. A translator that cannot take the sentence just
//     now (busy, too slow, unreachable) is asked again after
//     Settings.RetryCool.
//   - One model at a time where it can. The next job is one whose route
//     ends in the model just used, when one waits.
//   - Touches. The rows an answer read have their last use moved at most
//     once a day each, written every Settings.TouchFlush.
//   - Drains on shutdown. Once the queue's context ends no sentence is
//     begun and none is asked again; the sentences in flight end on a
//     context of their own, so their answers are stored, and Shutdown
//     waits for them at most Settings.DrainTimeout before it cuts them
//     off (#105 C3).
//   - Says what it did. Every Settings.StatsEvery one line counts the
//     window: the sentences answers showed pending and what became of
//     them (Report, #105 E1).
package translate

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/translation"
)

// Translator translates one sentence with one model (its short name).
type Translator interface {
	Translate(ctx context.Context, model, text string) translation.Outcome
}

// Writer is the cache as its writer role reaches it.
type Writer interface {
	// Has is the row's text, false when there is none.
	Has(ctx context.Context, key, lang, model string) (string, bool, error)
	// Locked runs fill in one transaction under the row's advisory lock,
	// taken with try: false, without running fill, when another holds it.
	// fill is handed the row's text when the row is there by then, and
	// answers the text to insert (insert once: an existing row is never
	// rewritten), or false to insert nothing.
	Locked(ctx context.Context, key, lang, model string, fill func(have string, found bool) (string, bool)) (bool, error)
	// Touch moves the last use of the rows (lang, model, keys) to now, a
	// row used within the day left alone.
	Touch(ctx context.Context, lang, model string, keys []string) error
}

// Settings bound the queue.
type Settings struct {
	MaxPending, CoolingMax, TouchedMax, WaitAsks, Workers int
	// PartSlots is how many placeholders a clause of a sentence no form
	// carried may hold when it is asked by itself (0: never asked again in
	// parts), and PartCalls the most calls such a sentence may take. AskTime
	// is how long one ask may hold the row's lock before it begins no other
	// call: it is held in a transaction, which the database ends when it
	// idles too long.
	PartSlots, PartCalls                                                                         int
	FailureCool, RefusedCool, RetryCool, WaitPoll, TouchFlush, DrainTimeout, StatsEvery, AskTime time.Duration
}

// Result is what Enqueue did with a sentence.
type Result string

// The results.
const (
	Queued      Result = "queued"
	InFlight    Result = "inflight"
	Full        Result = "full"
	Unsupported Result = "unsupported"
	Cooling     Result = "cooling"
)

// Counts are the queue's counters since it started. Shown is every
// sentence an answer showed pending and handed over: Queued, Joined to one
// in flight, Held while cooling, or Full. Stopped is a sentence whose
// asking the shutdown ended. RescuedCurly and RescuedX are the stored
// sentences a later placeholder form carried after the brackets broke
// (translation.Forms, #105 E1), and FormCalls the translator calls made in
// a form after the brackets. RescuedTogether and RescuedParts are those no
// form carried until placeholders that belong together were written as one,
// or its clauses asked one by one (translation.Part), and PartCalls the
// calls made for them.
type Counts struct {
	Stored, Refused, Failed, Full, Skipped   int
	Shown, Queued, Joined, Held, Stopped     int
	RescuedCurly, RescuedX, FormCalls        int
	RescuedTogether, RescuedParts, PartCalls int
}

// Queue is the background fill.
type Queue struct {
	w     Writer
	tr    Translator
	set   Settings
	now   func() time.Time
	sleep func(context.Context, time.Duration)
	log   *slog.Logger

	mu        sync.Mutex
	order     []string
	jobs      map[string]translation.Job
	busy      map[string]bool
	cooling   map[string]time.Time
	coolOrder []string
	touches   map[string]map[string]bool
	touched   map[string]string
	lastModel string
	lastFlush time.Time
	running   int
	idle      chan struct{}
	n         Counts
	reported  Counts
	// ctx is the queue's: its end stops it (no sentence begun, none asked
	// again). inflight is the context of the calls in flight, ended only by
	// abort.
	ctx      context.Context
	inflight context.Context
	abort    context.CancelFunc
}

// New is a queue writing through w and asking tr; it works on ctx, whose
// end stops it.
func New(ctx context.Context, w Writer, tr Translator, set Settings, now func() time.Time, log *slog.Logger) *Queue {
	work, abort := context.WithCancel(context.WithoutCancel(ctx))
	return &Queue{w: w, tr: tr, set: set, now: now, log: log, ctx: ctx, inflight: work, abort: abort,
		sleep: func(ctx context.Context, d time.Duration) {
			t := time.NewTimer(d)
			defer t.Stop()
			select {
			case <-ctx.Done():
			case <-t.C:
			}
		},
		jobs: map[string]translation.Job{}, busy: map[string]bool{}, cooling: map[string]time.Time{},
		touches: map[string]map[string]bool{}, touched: map[string]string{}, lastFlush: now()}
}

// WithSleep replaces the pause between two asks (the tests' door).
func (q *Queue) WithSleep(sleep func(context.Context, time.Duration)) *Queue {
	q.sleep = sleep
	return q
}

func idOf(lang, key string) string { return lang + "|" + key }

// Enqueue hands a sentence over; it never waits.
func (q *Queue) Enqueue(j translation.Job) Result {
	if _, ok := translation.Routes[j.Lang]; !ok {
		return Unsupported
	}
	if j.Slots > translation.MaxSlots {
		// no translation of it could carry its placeholders: never asked
		return Unsupported
	}
	id := idOf(j.Lang, j.Key)
	q.mu.Lock()
	defer q.mu.Unlock()
	q.n.Shown++
	if _, ok := q.jobs[id]; ok {
		q.n.Joined++
		return InFlight
	}
	if until, ok := q.cooling[id]; ok {
		if until.After(q.now()) {
			q.n.Held++
			return Cooling
		}
		delete(q.cooling, id)
	}
	if len(q.jobs) >= q.set.MaxPending {
		q.n.Full++
		return Full
	}
	q.n.Queued++
	q.jobs[id] = j
	q.order = append(q.order, id)
	q.kick()
	return Queued
}

// Touch records that an answer read the rows (lang, model, keys): each is
// touched at most once a day, on the next flush.
func (q *Queue) Touch(lang, model string, keys []string) {
	day := q.now().UTC().Format(time.DateOnly)
	k := lang + "|" + model
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, key := range keys {
		id := k + "|" + key
		if q.touched[id] == day {
			continue
		}
		if len(q.touched) >= q.set.TouchedMax {
			clear(q.touched)
		}
		q.touched[id] = day
		if q.touches[k] == nil {
			q.touches[k] = map[string]bool{}
		}
		q.touches[k][key] = true
	}
}

// Pending is how many sentences wait or are in flight.
func (q *Queue) Pending() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.jobs)
}

// Counts are the counters since start.
func (q *Queue) Counts() Counts {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.n
}

// Held is how many sentences are cooling and how many touches of the day
// are remembered.
func (q *Queue) Held() (cooling, touched int) {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.cooling), len(q.touched)
}

// Drain waits until no sentence waits or is in flight, then writes the
// touches: the tests' door, and the shutdown's (Shutdown). Once the
// queue's context has ended it waits only for the sentences in flight.
// When ctx ends first, the sentences in flight are cut off (the context
// of their calls ends) and Drain returns.
func (q *Queue) Drain(ctx context.Context) {
	q.mu.Lock()
	q.kick()
	idle := q.idle
	q.mu.Unlock()
	if idle != nil {
		select {
		case <-idle:
		case <-ctx.Done():
			q.abort()
		}
	}
	q.flush(ctx)
}

// Shutdown is the process's last door, called once the queue's context has
// ended: Drain, for at most Settings.DrainTimeout.
func (q *Queue) Shutdown(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, q.set.DrainTimeout)
	defer cancel()
	q.Drain(ctx)
}

// Report logs the window's counts (LogStats) every Settings.StatsEvery
// until ctx ends; it returns at once when StatsEvery is 0.
func (q *Queue) Report(ctx context.Context) {
	if q.set.StatsEvery <= 0 {
		return
	}
	t := time.NewTicker(q.set.StatsEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			q.LogStats()
		}
	}
}

// LogStats logs one line: what the queue did since the line before (or its
// start), and what it holds now.
func (q *Queue) LogStats() {
	q.mu.Lock()
	n, was := q.n, q.reported
	q.reported = n
	pending, cooling := len(q.jobs), len(q.cooling)
	q.mu.Unlock()
	q.log.Info("translation fill: the window's sentences", "kind", "translation_fill_stats", "window", q.set.StatsEvery.String(),
		"shown_pending", n.Shown-was.Shown, "queued", n.Queued-was.Queued, "joined", n.Joined-was.Joined, "cooling_hit", n.Held-was.Held,
		"full", n.Full-was.Full, "stored", n.Stored-was.Stored, "refused", n.Refused-was.Refused, "failed", n.Failed-was.Failed,
		"skipped", n.Skipped-was.Skipped, "stopped", n.Stopped-was.Stopped,
		"rescued_curly", n.RescuedCurly-was.RescuedCurly, "rescued_x", n.RescuedX-was.RescuedX, "form_calls", n.FormCalls-was.FormCalls,
		"rescued_together", n.RescuedTogether-was.RescuedTogether, "rescued_parts", n.RescuedParts-was.RescuedParts, "part_calls", n.PartCalls-was.PartCalls,
		"pending_now", pending, "cooling_now", cooling)
}

// kick starts workers up to Settings.Workers while jobs wait. Under q.mu.
func (q *Queue) kick() {
	for q.running < min(q.set.Workers, len(q.jobs)) {
		if q.running == 0 {
			q.idle = make(chan struct{})
		}
		q.running++
		go q.work()
	}
}

// pick is the oldest waiting job not in flight whose route ends in the
// model just used, else the oldest. Under q.mu.
func (q *Queue) pick() (string, translation.Job, bool) {
	if q.ctx.Err() != nil {
		// Shutting down: no new sentence is begun; those waiting are
		// asked again by the next process's answers.
		return "", translation.Job{}, false
	}
	first := ""
	for _, id := range q.order {
		if q.busy[id] {
			continue
		}
		if first == "" {
			first = id
		}
		if q.lastModel == "" {
			break
		}
		if r := translation.Routes[q.jobs[id].Lang]; r[len(r)-1] == q.lastModel {
			return id, q.jobs[id], true
		}
	}
	if first == "" {
		return "", translation.Job{}, false
	}
	return first, q.jobs[first], true
}

func (q *Queue) work() {
	for {
		q.mu.Lock()
		id, job, ok := q.pick()
		if !ok {
			q.running--
			if q.running == 0 {
				close(q.idle)
				q.idle = nil
			}
			q.mu.Unlock()
			return
		}
		q.busy[id] = true
		q.mu.Unlock()

		a := &asking{answers: map[string]translation.Outcome{}, parts: map[string]int{}}
		got := q.ensure(a, job, job.Lang)
		for asked := 1; got.wait != "" && asked < q.set.WaitAsks; asked++ {
			q.sleep(q.ctx, q.set.WaitPoll)
			if q.ctx.Err() != nil {
				// shutting down: not asked again; the next process's
				// answers hand the sentence over again
				q.count(func(n *Counts) { n.Stopped++ })
				got = outcome{stopped: true}
				break
			}
			got = q.ensure(a, job, job.Lang)
		}
		if got.wait != "" {
			q.count(func(n *Counts) { n.Failed++ })
			q.log.Warn("the translator did not translate a message sentence: shown German-only", "kind", "translation_failed", "reason", got.wait, "model", got.model, "asks", q.set.WaitAsks)
			got = outcome{retry: true}
		}

		q.mu.Lock()
		delete(q.jobs, id)
		delete(q.busy, id)
		for i, o := range q.order {
			if o == id {
				q.order = append(q.order[:i], q.order[i+1:]...)
				break
			}
		}
		switch {
		case got.stopped:
		case got.retry:
			q.cool(id, q.now().Add(q.set.RetryCool))
		case got.refused:
			q.cool(id, q.now().Add(q.set.RefusedCool))
		case !got.ok:
			q.cool(id, q.now().Add(q.set.FailureCool))
		}
		flush := q.now().Sub(q.lastFlush) >= q.set.TouchFlush
		q.mu.Unlock()
		if flush {
			q.flush(q.inflight)
		}
	}
}

func (q *Queue) count(f func(*Counts)) {
	q.mu.Lock()
	defer q.mu.Unlock()
	f(&q.n)
}

// cool keeps a sentence from being asked again until until; over
// Settings.CoolingMax the lapsed entries go, then the oldest. Under q.mu.
func (q *Queue) cool(id string, until time.Time) {
	if _, ok := q.cooling[id]; !ok && len(q.cooling) >= q.set.CoolingMax {
		now := q.now()
		kept := q.coolOrder[:0]
		for _, k := range q.coolOrder {
			if u, ok := q.cooling[k]; ok && u.After(now) {
				kept = append(kept, k)
			} else {
				delete(q.cooling, k)
			}
		}
		q.coolOrder = kept
		for len(q.cooling) >= q.set.CoolingMax {
			delete(q.cooling, q.coolOrder[0])
			q.coolOrder = q.coolOrder[1:]
		}
	}
	if _, ok := q.cooling[id]; !ok {
		q.coolOrder = append(q.coolOrder, id)
	}
	q.cooling[id] = until
}

// outcome is ensure's answer: the text (ok), or a retry soon, or a wait
// for an answer that is coming, or refused (the pinned model's own answer
// breaks a placeholder in every form and in parts), or nothing (none of these).
type outcome struct {
	text               string
	ok, retry, stopped bool
	refused            bool
	wait, model        string
}

// ensure is the cached translation of the job in lang under its route's
// model, translated (and its English pivot) when absent.
func (q *Queue) ensure(a *asking, job translation.Job, lang string) outcome {
	steps := translation.Routes[lang]
	model, _ := translation.CacheModel(lang)
	have, found, err := q.w.Has(q.inflight, job.Key, lang, model)
	if err != nil {
		return q.stored(err)
	}
	if found {
		return outcome{text: have, ok: true}
	}
	input := job.Text
	if len(steps) == 2 {
		en := q.ensure(a, job, "en")
		if !en.ok {
			return en
		}
		input = en.text
	}
	step := steps[len(steps)-1]
	var got outcome
	inserted, form := false, ""
	locked, err := q.w.Locked(q.inflight, job.Key, lang, model, func(have string, found bool) (string, bool) {
		if found {
			got = outcome{text: have, ok: true}
			return "", false
		}
		a.since = q.now()
		out, intact, used := q.translate(a, step, input, job)
		q.mu.Lock()
		q.lastModel = step
		q.mu.Unlock()
		switch {
		case out.Reason == translation.Taken || out.Reason == translation.Loading || out.Reason == later:
			got = outcome{wait: string(out.Reason), model: step}
		case !out.OK():
			q.count(func(n *Counts) { n.Failed++ })
			q.log.Warn("the translator did not translate a message sentence: shown German-only", "kind", "translation_failed", "reason", string(out.Reason), "model", step)
			got = outcome{retry: out.Reason == translation.Busy || out.Reason == translation.Timeout || out.Reason == translation.Unavailable}
		case out.Model != translation.ModelVersion(step) || !intact:
			q.count(func(n *Counts) { n.Refused++ })
			why := "placeholders"
			if out.Model != translation.ModelVersion(step) {
				why = "model"
			}
			got = outcome{refused: why == "placeholders"}
			q.log.Warn("a translation was refused: shown German-only", "kind", "translation_refused", "model", step, "served", out.Model, "why", why,
				"placeholders", job.Slots, "together", translation.WholePart(input, job.Kinds, translation.Models[step]).Slots)
		default:
			got, inserted, form = outcome{text: strings.TrimSpace(out.Text), ok: true}, true, used
			return got.text, true
		}
		return "", false
	})
	if err != nil {
		return q.stored(err)
	}
	if !locked {
		q.count(func(n *Counts) { n.Skipped++ })
		return outcome{}
	}
	if inserted {
		if form != translation.Forms[0].Name {
			q.log.Info("a translation the brackets broke was stored another way", "kind", "translation_rescued", "key", job.Key, "lang", lang, "model", model, "way", form)
		}
		q.count(func(n *Counts) {
			n.Stored++
			switch form {
			case "curly":
				n.RescuedCurly++
			case "x":
				n.RescuedX++
			case together:
				n.RescuedTogether++
			case clauses:
				n.RescuedParts++
			}
		})
	}
	return got
}

// The ways after the forms that carried a sentence, named as a form is.
const (
	together = "together"
	clauses  = "clauses"
)

// later is the reason of a sentence whose asking stopped at
// Settings.AskTime: it goes on with the next ask.
const later translation.Reason = "time"

// asking is what one sentence's asking keeps while it lasts, over every ask
// of it (Settings.WaitAsks) and both steps of a pivot: the answers the
// translator gave, by step and text, so none is asked for twice, and the
// calls made in parts, by step. since is when the ask that holds the row's
// lock began.
type asking struct {
	answers map[string]translation.Outcome
	parts   map[string]int
	since   time.Time
}

// translate asks the translator for input in step until an answer carries
// every placeholder of the job exactly once (#105 E1): in each form (ask),
// then whole with fewer placeholders (translation.WholePart), then clause by
// clause (translation.PartsOf), these two within Settings.PartCalls calls.
// It answers the translation, whether it did, and the name of the form or
// the way that carried it. A call the translator does not answer, or
// answers from another model version, ends the asking.
func (q *Queue) translate(a *asking, step, input string, job translation.Job) (translation.Outcome, bool, string) {
	out, intact, form := q.ask(a, step, input, job.Slots, false)
	if intact || !pinned(out, step) || q.set.PartSlots == 0 {
		return out, intact, form
	}
	whole := translation.WholePart(input, job.Kinds, translation.Models[step])
	if whole.Slots < job.Slots {
		if out, intact = q.askParts(a, step, []translation.Part{whole}, job.Slots); intact || !pinned(out, step) {
			return out, intact, together
		}
	}
	if parts := translation.PartsOf(whole, q.set.PartSlots); parts != nil {
		out, intact = q.askParts(a, step, parts, job.Slots)
	}
	return out, intact, clauses
}

// pinned tells whether an outcome is a translation by step's pinned model.
func pinned(out translation.Outcome, step string) bool {
	return out.OK() && out.Model == translation.ModelVersion(step)
}

// askParts asks for each part that holds a word and joins the answers, which
// must carry the sentence's slots placeholders like any other; it ends at
// the first part no form carries.
func (q *Queue) askParts(a *asking, step string, parts []translation.Part, slots int) (translation.Outcome, bool) {
	answers := make([]string, len(parts))
	for i, p := range parts {
		if !p.Asks() {
			answers[i] = p.Text
			continue
		}
		got, intact, _ := q.ask(a, step, p.Text, p.Slots, true)
		if !intact {
			return got, false
		}
		answers[i] = strings.TrimSpace(got.Text)
	}
	text, ok := translation.JoinParts(parts, answers)
	return translation.Outcome{Model: translation.ModelVersion(step), Text: text}, ok && translation.PlaceholdersIntact(text, slots)
}

// ask asks the translator for input in step, in each placeholder form that
// fits it (translation.Forms) until an answer carries every one of its slots
// placeholders exactly once, and, for a part, holds a word: the answer, read
// back into brackets, whether it did, and the name of the form that carried
// it. A form whose call the translator does not answer, or answers from
// another model version, ends the asking with that answer; the next form is
// asked only for a translation that dropped, doubled or broke a
// placeholder. An answer the asking already holds is not asked for again.
// No call begins once the lock is held for Settings.AskTime (later), and
// none for a part once Settings.PartCalls were made, waits for a slow
// translator counted too.
func (q *Queue) ask(a *asking, step, input string, slots int, part bool) (translation.Outcome, bool, string) {
	out := translation.Outcome{Model: translation.ModelVersion(step)}
	for i, f := range translation.Forms {
		if !f.Fits(input) {
			continue
		}
		text := f.Encode(input)
		got, held := a.answers[step+":"+text]
		if !held {
			if part && a.parts[step] >= q.set.PartCalls {
				return out, false, ""
			}
			if q.now().Sub(a.since) >= q.set.AskTime {
				return translation.Outcome{Reason: later}, false, ""
			}
			switch {
			case part:
				a.parts[step]++
				q.count(func(n *Counts) { n.PartCalls++ })
			case i > 0:
				q.count(func(n *Counts) { n.FormCalls++ })
			}
			got = q.tr.Translate(q.inflight, step, text)
			if !pinned(got, step) {
				return got, false, ""
			}
			a.answers[step+":"+text] = got
		}
		out = got
		out.Text = f.Decode(out.Text)
		if translation.PlaceholdersIntact(out.Text, slots) && (!part || translation.HasWord(out.Text)) {
			return out, true, f.Name
		}
	}
	return out, false, ""
}

// stored counts and logs a cache that could not be read or written.
func (q *Queue) stored(err error) outcome {
	q.count(func(n *Counts) { n.Failed++ })
	q.log.Warn("a translation could not be stored", "kind", "translation_failed", "reason", "db", "err", err.Error())
	return outcome{}
}

// flush writes the touches held.
func (q *Queue) flush(ctx context.Context) {
	q.mu.Lock()
	q.lastFlush = q.now()
	batch := q.touches
	q.touches = map[string]map[string]bool{}
	q.mu.Unlock()
	for k, keys := range batch {
		lang, model, _ := strings.Cut(k, "|")
		list := make([]string, 0, len(keys))
		for key := range keys {
			list = append(list, key)
		}
		if err := q.w.Touch(ctx, lang, model, list); err != nil {
			q.log.Warn("translation cache: last use not recorded", "kind", "translation_touch_failed", "err", err.Error())
		}
	}
}
