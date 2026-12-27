package store

import (
	"container/list"
	"context"
	"crypto/sha256"
	"encoding/json"
	"log/slog"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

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
// Unlike a keeper's (kept), an entry is read by the request that misses it
// and never again off the request path: there are more places than a keeper
// could go round.
//
// Rows answer a request while a read of them would find the same: under the
// versions the request's answer is tagged with (versionsFor), the register
// and the data version of every source that may hold such rows are the ones
// they were read under, the same of these sources are checked in time, and
// none of the sources that gave a row was checked again (a row states when
// its source was last read). Past keepFor they are read again whatever the
// versions say.
type placeReads struct {
	maxEntries int
	maxBytes   int64
	keepFor    time.Duration
	now        func() time.Time
	log        *slog.Logger

	mu      sync.Mutex
	room    *keptShare
	entries map[placeKey]*placeRead
	// byAge are the entries, the one asked longest ago last.
	byAge   list.List
	bytes   int64
	dropped int
	counts  map[string]*placeCount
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
	rows      any
	size      int64
	elem      *list.Element
}

// placeCount is how often a read was asked, and answered from its held rows,
// since the last report.
type placeCount struct{ asked, held int }

// WithPlaceReads holds the reads around a place (placeReads): at most
// maxEntries of them and maxBytes bytes, which count in the keepers' room
// (WithKeptRoom) beside the keepers' own, each for at most keepFor. A no-op
// without WithKeeper or with maxEntries 0; call it before WithKeptRoom.
func (s *Store) WithPlaceReads(maxEntries int, maxBytes int64, keepFor time.Duration) *Store {
	if s.landKept == nil || maxEntries <= 0 {
		return s
	}
	log := s.log
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	s.placesKept = &placeReads{maxEntries: maxEntries, maxBytes: maxBytes, keepFor: keepFor, now: s.nowFn, log: log,
		entries: map[placeKey]*placeRead{}, counts: map[string]*placeCount{}}
	return s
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
}

// heldRows are the rows of ask: the held ones while they answer it, else
// read's, which are then held. family names the source of a row that states
// when it was last read; nil when none does. The slice is the caller's own;
// what its rows point to is shared and is never written.
func heldRows[T any](ctx context.Context, s *Store, ask placeAsk, family func(T) string, read func() ([]T, error)) ([]T, error) {
	p := s.placesKept
	if p == nil {
		return read()
	}
	vs, ok := s.versionsFor(ctx)
	// The probe of the newest versions read, which may have failed at the
	// fingerprints: a source restricted since is not answered (rulings).
	probe := s.refs.confirmed(s.nowFn(), s.reg.staleFor)
	if !ok || vs.Register == "" || probe == "" {
		return read()
	}
	key, err := json.Marshal([]any{ask.name, access.AudienceOf(ctx), ask.now.In(berlinZone).Format(time.DateOnly), ask.asked})
	if err != nil {
		return read()
	}
	k, stamp := placeKey(sha256.Sum256(key)), placeStamp(probe, vs, ask.families, ask.now)
	if rows, ok := p.get(ask.name, k, stamp, vs.Confirmations); ok {
		return slices.Clone(rows.([]T)), nil
	}
	at := p.now()
	rows, err := read()
	if err != nil {
		return rows, err
	}
	e := &placeRead{key: k, stamp: stamp, confirmed: map[string]string{}, at: at, rows: slices.Clone(rows)}
	if family != nil {
		for _, r := range rows {
			e.confirmed[family(r)] = vs.Confirmations[family(r)]
		}
	}
	p.put(e)
	return rows, nil
}

// placeStamp is what rows of the families rest on at now under vs: the
// rows the sources are ruled by (probe), the register, and each family's data
// version and whether it is checked in time.
func placeStamp(probe string, vs provenance.Versions, families []string, now time.Time) placeKey {
	var b strings.Builder
	b.WriteString(probe + "\n" + vs.Register)
	for _, f := range slices.Sorted(slices.Values(families)) {
		b.WriteString("\n" + f + "=" + vs.Families[f] + "=" + strconv.FormatBool(checkedInTime(vs.Confirmations[f], now)))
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

// get answers the rows held under k while they still answer under stamp and
// confirmed, and counts the question.
func (p *placeReads) get(name string, k, stamp placeKey, confirmed map[string]string) (any, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	c := p.counts[name]
	if c == nil {
		c = &placeCount{}
		p.counts[name] = c
	}
	c.asked++
	e := p.entries[k]
	if e == nil {
		return nil, false
	}
	if e.stamp != stamp || p.now().Sub(e.at) >= p.keepFor {
		return nil, false
	}
	for f, v := range e.confirmed {
		if confirmed[f] != v {
			return nil, false
		}
	}
	c.held++
	p.byAge.MoveToFront(e.elem)
	return e.rows, true
}

// put holds e in place of its key's rows before, and drops the entries asked
// longest ago until p is within its own bounds and the room's: e itself when
// it does not fit alone.
func (p *placeReads) put(e *placeRead) {
	e.size = keptSize(e.rows) + keptSize(e.confirmed) + typeSize(placeReadType)
	p.mu.Lock()
	defer p.mu.Unlock()
	if old := p.entries[e.key]; old != nil {
		p.dropLocked(old)
	}
	p.entries[e.key], e.elem = e, p.byAge.PushFront(e)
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
		p.log.Info("kept: place reads", "read", name, "asked", c.asked, "held", c.held, "entries", entries, "bytes", bytes, "dropped", dropped)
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

// contextRows are the road context's rows of a read (heldRows) of the
// families: asked is what it asks beside them and the clock.
func (s *Store) contextRows(ctx context.Context, name string, asked any, families []string, now time.Time, read func() ([]parking.ContextRow, error)) ([]parking.ContextRow, error) {
	holders, ok := s.contextFamilies(families)
	if !ok {
		return read()
	}
	ask := placeAsk{name: name, asked: []any{asked, slices.Sorted(slices.Values(families))}, families: holders, now: now}
	return heldRows(ctx, s, ask, func(r parking.ContextRow) string { return r.Family }, read)
}
