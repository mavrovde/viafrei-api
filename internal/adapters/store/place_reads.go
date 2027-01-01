package store

import (
	"container/list"
	"context"
	"crypto/sha256"
	"encoding/json"
	"log/slog"
	"maps"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
)

// placeReads holds the rows of the reads around a place that change with
// their sources alone: the road context and OpenStreetMap's car parks and
// amenities. A place's page is asked in every site language, and each asked
// the same rows again (db.kept_places_*). A read is keyed by everything it
// asks and by its key's audience, never by a language, a caller's key or a
// header.
//
// Unlike a keeper's (kept), an entry is read by the request that misses it,
// for every other that asks it meanwhile (placeFlight), and never again off the
// request path: there are more places than a keeper
// could go round.
//
// Rows answer a request while a read of them would find the same: under the
// versions the request's answer is tagged with (versionsFor), the register,
// what the source rules say of every source that may hold such rows (ruledAs)
// and its data version are the ones they were read under, the same of these
// sources are checked in time, and none of the sources that gave a row was
// checked again (a row states when its source was last read). Past keepFor they
// are read again whatever the versions say.
//
// A read over sources one of which always moves would never be held so. It
// may say for how long its rows answer as of their read instead
// (placeAsk.lasts): the instant is noted for the answer that states it
// (provenance.NoteHeldRead).
type placeReads struct {
	maxEntries int
	maxBytes   int64
	keepFor    time.Duration
	// movingFor is how long the rows of a read over sources that always move
	// answer as of their read (placeAsk.lasts); 0 while their versions stand.
	movingFor time.Duration
	now       func() time.Time
	log       *slog.Logger

	mu      sync.Mutex
	room    *keptShare
	entries map[placeKey]*placeRead
	// byAge are the entries, the one asked longest ago last.
	byAge list.List
	// passing are those that answer for movingFor alone, the oldest first.
	passing list.List
	bytes   int64
	dropped int
	counts  map[string]*placeCount
	// flights are the reads running now.
	flights map[placeStampKey]*placeFlight
}

type placeKey [sha256.Size]byte

// berlinZone is the zone of the day roadContextSQL holds an entry's period
// against. The zone data is linked in, so it always loads.
var berlinZone, _ = time.LoadLocation("Europe/Berlin")

// placeReadType is an entry's own type, whose size counts beside its rows.
var placeReadType = reflect.TypeFor[placeRead]()

// placeRead is one read's rows and what they were read under.
type placeRead struct {
	key       placeKey
	stamp     placeKey
	confirmed map[string]string
	at        time.Time
	lasts     time.Duration
	rows      any
	size      int64
	elem      *list.Element
	passes    *list.Element // in passing, nil for any other
}

// placeCount is how often a read was asked, and answered from its held rows
// or by another request's read at the same moment, since the last report.
type placeCount struct{ asked, held, joined int }

// WithPlaceReads holds the reads around a place (placeReads): at most
// maxEntries of them and maxBytes bytes, which count in the keepers' room
// (WithKeptRoom) beside the keepers' own, each for at most keepFor. A no-op
// without WithKeeper or with maxEntries 0; call it before WithKeptRoom.
func (s *Store) WithPlaceReads(maxEntries int, maxBytes int64, keepFor time.Duration) *Store {
	if s.landKept != nil && maxEntries > 0 {
		s.placesKept = s.newPlaceReads(maxEntries, maxBytes, keepFor)
	}
	return s
}

// WithPointReads holds the municipality of each point a road message lies at
// (MunicipalitiesNear): at most maxEntries of them, each for at most keepFor.
// They are apart from the reads around a place: a point is asked now and then by
// every place around it and is a few hundred bytes, and those reads, of many
// thousand, would push it out between two questions. Their bytes count in the
// keepers' room. A no-op without WithKeeper or with maxEntries 0; call it before
// WithKeptRoom.
func (s *Store) WithPointReads(maxEntries int, keepFor time.Duration) *Store {
	if s.landKept != nil && maxEntries > 0 {
		s.pointsKept = s.newPlaceReads(maxEntries, math.MaxInt64, keepFor)
	}
	return s
}

func (s *Store) newPlaceReads(maxEntries int, maxBytes int64, keepFor time.Duration) *placeReads {
	log := s.log
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &placeReads{maxEntries: maxEntries, maxBytes: maxBytes, keepFor: keepFor, now: s.nowFn, log: log,
		entries: map[placeKey]*placeRead{}, counts: map[string]*placeCount{}, flights: map[placeStampKey]*placeFlight{}}
}

// WithMovingPlaceReads has the held reads over sources one of which always
// moves answer as of their read for d. A no-op without WithPlaceReads.
func (s *Store) WithMovingPlaceReads(d time.Duration) *Store {
	if s.placesKept != nil {
		s.placesKept.movingFor = d
	}
	return s
}

// movingFor is the time WithMovingPlaceReads gives.
func (s *Store) movingFor() time.Duration {
	if s.placesKept == nil {
		return 0
	}
	return s.placesKept.movingFor
}

// setRoom counts what p holds in the shared rest of a room: it has no
// reserve, so the keepers' own stay as they are.
func (p *placeReads) setRoom(room *keptRoom) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.room = &keptShare{room: room}
}

// placeAsk is one read around a place: its statement's name, what it asks
// beside its families and the clock, the families that may hold its rows, and
// the instant it is asked for.
type placeAsk struct {
	name     string
	asked    any
	families []string
	now      time.Time
	// checked: its rows state when each of its families was last read, so a
	// check of any of them ends them.
	checked bool
	// lasts, when not 0, is how long the rows answer as of their read, whatever
	// the versions of its families say.
	lasts time.Duration
}

// heldAsk is one read around a place on its way: claimed before the
// request's transaction opens (askHeld), so its versions are never newer than
// the snapshot its rows are read in, and then held already, read by this
// request, or read by another request at this moment, which this one waits
// for (wait) without a transaction or a storage permit. A nil one is a read
// nobody asked.
type heldAsk[T any] struct {
	// p is nil when nothing tells that a read would find the same: the rows
	// are then read and not held.
	p         *placeReads
	name      string
	stamp     placeStampKey
	confirmed map[string]string
	at        time.Time
	lasts     time.Duration
	family    func(T) string
	// flight is the read of these rows running now; lead, that it is this
	// request's own.
	flight *placeFlight
	lead   bool
	rows   []T
	ready  bool
}

// placeStampKey is a read under what its rows rest on.
type placeStampKey struct{ key, stamp placeKey }

// placeFlight is a read running for every request that asks the same under
// the same versions. e is set before done is closed: nil when it answered
// nothing.
type placeFlight struct {
	done chan struct{}
	e    *placeRead
}

// askHeld claims the read ask. family names the source of a row that states
// when it was last read; nil when none does. Call it before the transaction
// opens, and end it (end) whatever becomes of the read.
func askHeld[T any](ctx context.Context, s *Store, ask placeAsk, family func(T) string) *heldAsk[T] {
	return askHeldEach(ctx, s, s.placesKept, ask, []any{nil}, family)[0]
}

// askHeldEach is askHeld for as many reads, held in p: each asks ask and one of
// each beside it. What they all rest on is worked out once.
func askHeldEach[E, T any](ctx context.Context, s *Store, p *placeReads, ask placeAsk, each []E, family func(T) string) []*heldAsk[T] {
	out := make([]*heldAsk[T], len(each))
	for i := range out {
		out[i] = &heldAsk[T]{}
	}
	if p == nil {
		return out
	}
	vs, ok := s.versionsFor(ctx)
	// Of the newest versions read, which may have failed at the fingerprints: a
	// source restricted since is not answered (decided).
	ruled := s.ruledAs(ctx, ask.families)
	if !ok || vs.Register == "" || ruled == "" {
		return out
	}
	stamp, day := placeStamp(ruled, vs, ask), ask.now.In(berlinZone).Format(time.DateOnly)
	for i, one := range each {
		key, err := json.Marshal([]any{ask.name, access.AudienceOf(ctx), day, ask.asked, one})
		if err != nil {
			continue
		}
		h := &heldAsk[T]{p: p, name: ask.name, confirmed: vs.Confirmations, at: p.now(), lasts: ask.lasts, family: family,
			stamp: placeStampKey{sha256.Sum256(key), stamp}}
		var e *placeRead
		if e, h.flight, h.lead = p.claim(h.name, h.stamp, h.confirmed); e != nil {
			h.takeHeld(ctx, e)
		}
		out[i] = h
	}
	return out
}

// takeHeld makes the rows of e the answer of h, as of their read where they
// say so (placeAsk.lasts).
func (h *heldAsk[T]) takeHeld(ctx context.Context, e *placeRead) {
	if h.lasts > 0 {
		provenance.NoteHeldRead(ctx, e.at)
	}
	h.take(slices.Clone(e.rows.([]T)))
}

// take makes rows the answer of h. The slice is the caller's own; what its
// rows point to is shared and is never written.
func (h *heldAsk[T]) take(rows []T) { h.rows, h.ready = rows, true }

// got are the rows h answers with.
func (h *heldAsk[T]) got() []T {
	if h == nil {
		return nil
	}
	return h.rows
}

// toRead is whether this request reads the rows itself.
func (h *heldAsk[T]) toRead() bool { return h != nil && !h.ready && (h.flight == nil || h.lead) }

// read are read's rows, which are then held and answer every request waiting
// for them. It runs in the read's own goroutine, which may outlive the
// request: it writes nothing of h.
func (h *heldAsk[T]) read(read func() ([]T, error)) ([]T, error) {
	rows, err := read()
	if err != nil || h.p == nil {
		return rows, err
	}
	e := &placeRead{key: h.stamp.key, stamp: h.stamp.stamp, confirmed: map[string]string{}, at: h.at, lasts: h.lasts, rows: slices.Clone(rows)}
	if h.family != nil {
		for _, r := range rows {
			e.confirmed[h.family(r)] = h.confirmed[h.family(r)]
		}
	}
	h.p.put(e)
	h.land(e)
	return rows, nil
}

// end ends the read h leads, if any still runs: whoever waits for it reads
// for itself.
func (h *heldAsk[T]) end() {
	if h != nil {
		h.land(nil)
	}
}

func (h *heldAsk[T]) land(e *placeRead) {
	if h.lead {
		h.p.land(h.stamp, h.flight, e)
	}
}

// wait waits for the read another request runs, for as long as this one could
// still start a read of its own. Where that read answered nothing, or not what
// this request's versions ask, the rows are left to read (toRead). The error is
// the request's own end.
func (h *heldAsk[T]) wait(ctx context.Context, s *Store) error {
	if h == nil || h.ready || h.flight == nil || h.lead {
		return nil
	}
	// A context without a deadline waits no longer than deadline.request.
	budget, _ := s.Budget(ctx)
	t := time.NewTimer(budget)
	defer t.Stop()
	select {
	case <-h.flight.done:
	case <-t.C:
		return ErrDeadlineExhausted
	case <-ctx.Done():
		return ended(ctx, ctx.Err())
	}
	e := h.flight.e
	h.flight = nil
	if e != nil && e.confirmedBy(h.confirmed) {
		h.p.joined(h.name)
		h.takeHeld(ctx, e)
	}
	return nil
}

// inFlights runs read, one transaction of the reads that end lands, and ends
// them: at once when it never began, else when the transaction itself is over,
// which a request whose client left does not wait for.
func inFlights[T any](ctx context.Context, s *Store, end func(), read func(context.Context, pgx.Tx) (T, error)) (T, error) {
	var began atomic.Bool
	defer func() {
		if !began.Load() {
			end()
		}
	}()
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (T, error) {
		began.Store(true)
		defer end()
		return read(ctx, tx)
	})
}

// placeStamp is what the rows of ask rest on under vs: what the source rules
// say of its families (ruledAs), the register, and, unless they last, each
// family's data version and whether it is checked in time, or its last check.
func placeStamp(ruled string, vs provenance.Versions, ask placeAsk) placeKey {
	var b strings.Builder
	b.WriteString(ruled + "\n" + vs.Register)
	for _, f := range slices.Sorted(slices.Values(ask.families)) {
		if ask.lasts > 0 {
			break
		}
		check := strconv.FormatBool(checkedInTime(vs.Confirmations[f], ask.now))
		if ask.checked {
			check = vs.Confirmations[f]
		}
		b.WriteString("\n" + f + "=" + vs.Families[f] + "=" + check)
	}
	return sha256.Sum256([]byte(b.String()))
}

// checkedInTime is whether a source of the confirmation version
// (confirmationVersion) was checked within three of its cadences before now,
// or is paused with its rows held: roadContextSQL's own condition.
func checkedInTime(confirmation string, now time.Time) bool {
	at, rest, _ := strings.Cut(confirmation, "@")
	every, paused, _ := strings.Cut(rest, "@")
	checked, err := strconv.ParseFloat(at, 64)
	if err != nil {
		return false // never checked
	}
	cadence, err := strconv.ParseFloat(every, 64)
	if err != nil {
		cadence = 86400
	}
	return paused == "true" || checked > float64(now.UnixMicro())/1e6-3*cadence
}

// claim answers the rows held under k while they still answer under its stamp
// and confirmed, else the read of them that runs now, or a new one the caller
// leads; and counts the question.
func (p *placeReads) claim(name string, k placeStampKey, confirmed map[string]string) (e *placeRead, f *placeFlight, lead bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	c := p.countLocked(name)
	c.asked++
	if e := p.entries[k.key]; e != nil && e.stamp == k.stamp && p.now().Sub(e.at) < e.keepFor(p.keepFor) && e.confirmedBy(confirmed) {
		c.held++
		p.byAge.MoveToFront(e.elem)
		return e, nil, false
	}
	if f := p.flights[k]; f != nil {
		return nil, f, false
	}
	f = &placeFlight{done: make(chan struct{})}
	p.flights[k] = f
	return nil, f, true
}

// keepFor is how long the rows of e answer, at most as long as any do.
func (e *placeRead) keepFor(most time.Duration) time.Duration {
	if e.lasts > 0 {
		return min(e.lasts, most)
	}
	return most
}

// land ends the flight f of k with the rows e; a second end changes nothing.
func (p *placeReads) land(k placeStampKey, f *placeFlight, e *placeRead) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.flights[k] == f {
		delete(p.flights, k)
		f.e = e
		close(f.done)
	}
}

// joined counts a question answered by another request's read.
func (p *placeReads) joined(name string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.countLocked(name).joined++
}

// countLocked are the counts of the read name. p.mu is held.
func (p *placeReads) countLocked(name string) *placeCount {
	c := p.counts[name]
	if c == nil {
		c = &placeCount{}
		p.counts[name] = c
	}
	return c
}

// confirmedBy is whether every source that gave a row is at the check it was
// read under.
func (e *placeRead) confirmedBy(confirmed map[string]string) bool {
	for f, v := range e.confirmed {
		if confirmed[f] != v {
			return false
		}
	}
	return true
}

// put holds e in place of its key's rows before, and drops the passing entries
// whose time is over, which take room from those that last, and the ones asked
// longest ago until p is within its own bounds and the room's: e itself when
// it does not fit alone.
func (p *placeReads) put(e *placeRead) {
	e.size = heapSize(e.rows) + heapSize(e.confirmed) + typeSize(placeReadType)
	p.mu.Lock()
	defer p.mu.Unlock()
	if old := p.entries[e.key]; old != nil {
		p.dropLocked(old)
	}
	for f := p.passing.Front(); f != nil && e.at.Sub(f.Value.(*placeRead).at) >= f.Value.(*placeRead).keepFor(p.keepFor); f = p.passing.Front() {
		p.dropLocked(f.Value.(*placeRead))
	}
	p.entries[e.key], e.elem = e, p.byAge.PushFront(e)
	if e.lasts > 0 {
		e.passes = p.passing.PushBack(e)
	}
	over := p.growLocked(e.size)
	for over || p.bytes > p.maxBytes || len(p.entries) > p.maxEntries {
		p.dropped++
		over = p.dropLocked(p.byAge.Back().Value.(*placeRead))
	}
}

// dropLocked ends e; growLocked's answer.
func (p *placeReads) dropLocked(e *placeRead) bool {
	delete(p.entries, e.key)
	p.byAge.Remove(e.elem)
	if e.passes != nil {
		p.passing.Remove(e.passes)
	}
	return p.growLocked(-e.size)
}

// growLocked counts delta bytes, in the room too, and answers whether the
// room asks some back. p.mu is held.
func (p *placeReads) growLocked(delta int64) bool {
	p.bytes += delta
	return p.room != nil && p.room.grow(delta)
}

// report logs how often each read was asked since the last report and how
// often its held rows answered, and what p holds.
func (p *placeReads) report() {
	p.mu.Lock()
	counts, dropped := p.counts, p.dropped
	entries, bytes := len(p.entries), p.bytes
	p.counts, p.dropped = map[string]*placeCount{}, 0
	p.mu.Unlock()
	for _, name := range slices.Sorted(maps.Keys(counts)) {
		c := counts[name]
		p.log.Info("kept: place reads", "read", name, "asked", c.asked, "held", c.held, "joined", c.joined, "entries", entries, "bytes", bytes, "dropped", dropped)
	}
}

// keep reports every refreshAt until ctx ends.
func (p *placeReads) keep(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			p.report()
		}
	}
}

// contextFamilies are those of families that have road context rows
// (access.RowsRoadContext), as the last read of the register found them: the
// others give the road context nothing, and most of them change by the
// minute. A source's first rows are found by the next such read, within
// db.reference_versions_ttl. False when no read of the register can tell.
func (s *Store) contextFamilies(families []string) ([]string, bool) {
	k := &s.regKept
	k.mu.Lock()
	items := k.items
	k.mu.Unlock()
	if len(items) == 0 || s.rowsUnread.Load() {
		return nil, false
	}
	out := []string{}
	for _, t := range items {
		if slices.Contains(t.Rows, access.RowsRoadContext) && slices.Contains(families, t.Family) {
			out = append(out, t.Family)
		}
	}
	return out, true
}

// heldOf are the rows of the one read h claimed: held, read by read, or
// waited for.
func heldOf[T any](ctx context.Context, s *Store, h *heldAsk[T], read func() ([]T, error)) ([]T, error) {
	defer h.end()
	if err := h.wait(ctx, s); err != nil {
		return nil, err
	}
	if h.toRead() {
		rows, err := h.read(read)
		if err != nil {
			return nil, err
		}
		h.take(rows)
	}
	return h.got(), nil
}

// heldOne is heldOf for a read of one value, over ask.
func heldOne[T any](ctx context.Context, s *Store, ask placeAsk, read func(context.Context) (T, error)) (T, error) {
	got, err := heldOf(ctx, s, askHeld[T](ctx, s, ask, nil), func() ([]T, error) {
		v, err := read(ctx)
		return []T{v}, err
	})
	if err != nil {
		var none T
		return none, err
	}
	return got[0], nil
}

// askContext claims a read of the road context (askHeld) of the families:
// asked is what it asks beside them and the clock.
func (s *Store) askContext(ctx context.Context, name string, asked any, families []string, now time.Time) *heldAsk[parking.ContextRow] {
	holders, ok := s.contextFamilies(families)
	if !ok {
		return &heldAsk[parking.ContextRow]{}
	}
	ask := placeAsk{name: name, asked: []any{asked, slices.Sorted(slices.Values(families))}, families: holders, now: now}
	return askHeld(ctx, s, ask, func(r parking.ContextRow) string { return r.Family })
}
