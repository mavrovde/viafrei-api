package httpapi

import (
	"bytes"
	"container/list"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
)

// VersionReader reads, in one snapshot, the freshness version of every source
// family and the fingerprint of the licence register.
type VersionReader interface {
	FreshnessVersions(ctx context.Context) (provenance.Versions, error)
}

// varyOn are the request headers a cached answer depends on; the
// compression layer adds Accept-Encoding.
const varyOn = "Authorization, X-API-Key, Accept, Accept-Language"

// cacheNote collects, while a data operation runs, what its answer depends
// on besides the request: the source families it was built from (dataMeta
// records them), the earliest instant it changes with the clock alone, what
// it shows that the clock changes, and whether it is degraded.
type cacheNote struct {
	mu   sync.Mutex
	fams []provenance.Family
	// until is the earliest instant the answer would change with no family
	// changing its version: a family turning stale, a charging report
	// ageing past its limit, a parking report leaving a free_min filter.
	// Zero when nothing in it changes with the clock.
	until time.Time
	// shown is what the answer states that changes with the clock (each
	// family's stale flag, each charge point's shown state, the sites a
	// filter on live reports kept); it is part of the ETag, so an answer
	// built after until is never validated by one built before.
	shown []string
	// degraded is set when a part of the answer is missing for a reason
	// that may pass (a part timed out or was unavailable): such an answer
	// is never stored and carries no ETag.
	degraded bool
	// sight are the families a road lamp read, by domain, whether or not
	// they contributed (fams holds the attributed ones); empty for an
	// answer with no lamp.
	sight []sightFamily
	// lamp is set when the answer holds a road lamp: it then also rests on
	// the lamp's reference rows (provenance.Versions.LampReference).
	lamp bool
	// read are the families a lamp read by their data alone (no
	// confirmation), whether or not they contributed: the weather lamp's.
	read []sightFamily
	// rules is set when the answer holds curated rules: it then also rests
	// on the rule rows (provenance.Versions.RulesReference).
	rules bool
	// bound is the earliest instant the answer is wrong from, whatever
	// storage can do: it is never served at or after it, not even stale
	// (a weather warning starting or ending). Zero when there is none.
	bound time.Time
	// again is set when the answer may change with no version it notes: it
	// is read again after its max-age, and what it says is in shown.
	again bool
	// held is the instant of the oldest held read the answer is as of
	// (noteHeld), zero when it has none.
	held time.Time
	// pending are the texts the answer shows pending: once the translation
	// of one is there and the answer is as old as cache.pending_hold, it is
	// read anew, whatever its sources' versions say.
	pending []features.PendingText
	// empty is the domain of an answer that lists nothing and so has no
	// family; "" for any other.
	empty string
}

// sightFamily is one family a road lamp read, and the domain of its data.
type sightFamily struct{ family, domain string }

type cacheNoteKey struct{}

// noteFamilies records the families of a data answer for its ETag and
// Cache-Control.
func noteFamilies(ctx context.Context, fams []provenance.Family) {
	if n, ok := ctx.Value(cacheNoteKey{}).(*cacheNote); ok {
		n.mu.Lock()
		n.fams = append(n.fams, fams...)
		n.mu.Unlock()
	}
}

// noteChangesAt records that the answer changes at t with the clock alone.
func noteChangesAt(ctx context.Context, t time.Time) {
	if n, ok := ctx.Value(cacheNoteKey{}).(*cacheNote); ok {
		n.mu.Lock()
		if n.until.IsZero() || t.Before(n.until) {
			n.until = t
		}
		n.mu.Unlock()
	}
}

// noteSight records that the answer holds a road lamp that read families of
// domain: the lamp changes with each family's data and with its
// confirmation, and with the lamp's reference rows.
func noteSight(ctx context.Context, domain string, families []string) {
	if n, ok := ctx.Value(cacheNoteKey{}).(*cacheNote); ok {
		n.mu.Lock()
		n.lamp = true
		for _, f := range families {
			n.sight = append(n.sight, sightFamily{family: f, domain: domain})
		}
		n.mu.Unlock()
	}
}

// noteRead records that the answer holds a lamp that read families of
// domain by their data alone: a new version of any of them may change it,
// and a family with no data yet changes it with its first.
func noteRead(ctx context.Context, domain string, families []string) {
	if n, ok := ctx.Value(cacheNoteKey{}).(*cacheNote); ok {
		n.mu.Lock()
		for _, f := range families {
			n.read = append(n.read, sightFamily{family: f, domain: domain})
		}
		n.mu.Unlock()
	}
}

// noteRules records that the answer holds curated rules: it changes with
// the rule rows.
func noteRules(ctx context.Context) {
	if n, ok := ctx.Value(cacheNoteKey{}).(*cacheNote); ok {
		n.mu.Lock()
		n.rules = true
		n.mu.Unlock()
	}
}

// noteBound records that the answer is wrong from t on, whatever storage
// can do: it changes then with the clock alone (noteChangesAt), and it is
// never served stale past it either.
func noteBound(ctx context.Context, t time.Time) {
	noteChangesAt(ctx, t)
	if n, ok := ctx.Value(cacheNoteKey{}).(*cacheNote); ok {
		n.mu.Lock()
		if n.bound.IsZero() || t.Before(n.bound) {
			n.bound = t
		}
		n.mu.Unlock()
	}
}

// noteShown records what the answer states that the clock changes.
func noteShown(ctx context.Context, shown ...string) {
	if n, ok := ctx.Value(cacheNoteKey{}).(*cacheNote); ok {
		n.mu.Lock()
		n.shown = append(n.shown, shown...)
		n.mu.Unlock()
	}
}

// noteContent records what the answer lists as part of its ETag, and that it
// is read again after its max-age: it may change with no version it notes,
// as when a source it states nothing of now says something, or with the
// clock.
func noteContent(ctx context.Context, content any) {
	if n, ok := ctx.Value(cacheNoteKey{}).(*cacheNote); ok {
		body, _ := json.Marshal(content)
		sum := sha256.Sum256(body)
		n.mu.Lock()
		n.again = true
		n.shown = append(n.shown, "content "+base64.RawURLEncoding.EncodeToString(sum[:]))
		n.mu.Unlock()
	}
}

// noteHeld records that a part of the answer is as of a read made at at, under
// versions its sources may have left since: the oldest such read is part of
// its ETag, and it is read again after its max-age.
func (n *cacheNote) noteHeld(at time.Time) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.again = true
	if n.held.IsZero() || at.Before(n.held) {
		n.held = at
	}
}

// notePending records a text the answer shows pending. The answer is told
// anew once its translation is there (translated), under another ETag, and
// read again after its max-age, for another process may have stored it.
func (n *cacheNote) notePending(t features.PendingText) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.pending, n.again = append(n.pending, t), true
	sum := sha256.Sum256([]byte(t.Tag))
	n.shown = append(n.shown, "pending "+base64.RawURLEncoding.EncodeToString(sum[:]))
}

// noteEmpty records, of an answer of domain that credits no family because
// it lists nothing, that no version tells when it changes: it is validated
// by its content, and read again after cache.empty_max_age (at most its
// domain's max-age). It records nothing of an answer that credits one.
func noteEmpty(ctx context.Context, domain string, fams []provenance.Family, content any) {
	if n, ok := ctx.Value(cacheNoteKey{}).(*cacheNote); ok && len(fams) == 0 {
		n.mu.Lock()
		n.empty = domain
		n.mu.Unlock()
		noteContent(ctx, content)
	}
}

// noteDegraded records that a part of the answer is missing for a reason
// that may pass.
func noteDegraded(ctx context.Context) {
	if n, ok := ctx.Value(cacheNoteKey{}).(*cacheNote); ok {
		n.mu.Lock()
		n.degraded = true
		n.mu.Unlock()
	}
}

// familyVersion is one family an answer was read from, at the version read.
type familyVersion struct{ family, version string }

// entry is one answer of the result cache. Its body is kept while it is
// younger than its max-age, or than its stale allowance when that is longer,
// and fits the budget; get drops a body past both. It is replayed as fresh
// only before expires, and as stale only while storage cannot answer
// (serveStale).
// The ETag, the family versions and the register fingerprint stay while the
// entry is in the cache, so a matching If-None-Match is answered without the
// handler for as long as nothing the answer rests on changed. A stored entry
// is never written again: get replaces it with a copy, so a request still
// sending it reads what it was given.
type entry struct {
	key      string
	etag     string
	families []familyVersion
	// sight are the families a road lamp read (cacheNote.sight), each at its
	// sightVersion; lamp is set when the answer holds a lamp, and
	// lampReference is then the reference fingerprint it was read under.
	sight         []familyVersion
	lamp          bool
	lampReference string
	// read are the families a lamp read by their data alone
	// (cacheNote.read), each at its version; rules is set when the answer
	// holds curated rules, and rulesReference is then the fingerprint of the
	// rule rows it was read under.
	read           []familyVersion
	rules          bool
	rulesReference string
	// confirmed are the families the answer attributes, each at the version
	// of its newest confirmation: a confirmation changes what the answer
	// states of a family with no change in its data (it recovers a stale
	// family, provenance.Family.KnownCurrent, and moves a fresh one's
	// confirmation), so the answer ends, though its data version stayed the
	// same. Every family is kept, not only those stale when the answer was
	// read: one that turned stale since was confirmed at a version the
	// answer never saw (correctness over 304s).
	confirmed []familyVersion
	// pending is cacheNote.pending.
	pending []features.PendingText
	// bound is cacheNote.bound: the answer is neither current nor served
	// stale at or after it.
	bound time.Time
	// register is the licence register's fingerprint the answer was read
	// under: the gate's decision, the attribution and the notes rest on it.
	register  string
	until     time.Time // cacheNote.until
	maxAge    time.Duration
	modified  *time.Time
	header    http.Header // nil when the entry keeps no body
	body      []byte
	requestID string
	// built is the instant the answer was read: a replay says how long ago
	// in its Age header (sendEntry).
	built   time.Time
	expires time.Time
	// stale is how long after built the answer may still be served stale
	// (the smallest cache.stale_if_error of the domains it was read from,
	// a road lamp's read included,
	// or 0 when a family it was read from is in cache.no_stale_families),
	// and keep is when its body is dropped: the
	// later of expires and built plus stale.
	stale time.Duration
	keep  time.Time
	elem  *list.Element
	// unversioned is set when nothing can tell when the answer changes: a
	// family carried no freshness version, the versions could not be read
	// before the answer, or the answer is degraded. It gets no ETag, is
	// never stored, is never current and is sent with no-store, so no cache
	// downstream keeps it either.
	unversioned bool
	// held is set on a motorway page's answer (heldOperations): it is
	// replayed as of its read until built plus maxAge, then while swr more
	// as one request reads it again (replayHeld).
	held bool
	swr  time.Duration
}

// translated reports whether a text e shows pending is translated since: e is
// then read anew (cache.pending_hold).
func (e *entry) translated() bool {
	return slices.ContainsFunc(e.pending, func(t features.PendingText) bool { return t.Landed() })
}

// current reports whether e still answers at at, on the answers' clock,
// under versions: every family has the version it was read at, the register
// is the one it was read under, and the clock has not reached the instant it
// changes.
func (e *entry) current(versions provenance.Versions, at time.Time) bool {
	if e.unversioned || versions.Register != e.register {
		return false
	}
	if !e.until.IsZero() && !at.Before(e.until) {
		return false
	}
	for _, f := range slices.Concat(e.families, e.read) {
		if versions.Families[f.family] != f.version {
			return false
		}
	}
	if e.rules && versions.RulesReference != e.rulesReference {
		return false
	}
	for _, f := range e.confirmed {
		if versions.Confirmations[f.family] != f.version {
			return false
		}
	}
	for _, f := range e.sight {
		if sightVersion(versions, f.family) != f.version {
			return false
		}
	}
	return !e.lamp || versions.LampReference == e.lampReference
}

// sightVersion is what a road lamp read of family rests on: the version of
// its data and of its confirmation. A family with neither (no freshness
// row) is the empty pair, so its first data or confirmation ends the entry:
// the lamp judged it missing.
func sightVersion(vs provenance.Versions, family string) string {
	return vs.Families[family] + "|" + vs.Confirmations[family]
}

// resultCache is the in-process cache of encoded answers: a byte budget over
// the entries and a cap on their number, least recently used dropped first,
// and single-flight so identical concurrent requests cause one read.
type resultCache struct {
	maxBytes, maxEntry, maxEntries int
	mu                             sync.Mutex
	entries                        map[string]*entry
	lru                            list.List
	bytes                          int
	flights                        map[string]*flight
}

// flight is one handler run that identical requests wait for. Its answer is
// handed to them whether or not it is stored: an unversioned answer, or one
// too large to keep, still answers every request that waited for it.
type flight struct {
	done chan struct{}
	e    *entry // the leader's answer; nil when it had no 200 from source families
	// failed is set when storage could not answer the leader: the requests
	// that waited are then answered stale as the leader was, when they may
	// be, rather than each asking the storage that just failed.
	failed bool
	// waiters is how many identical requests joined the flight to wait
	// for its answer (under resultCache.mu).
	waiters int
}

func newResultCache(c config.Cache) *resultCache {
	return &resultCache{
		maxBytes: c.MaxBytes, maxEntry: c.MaxEntryBytes, maxEntries: c.MaxEntries,
		entries: map[string]*entry{}, flights: map[string]*flight{},
	}
}

// get returns the entry of key, the most recently used from now on. An entry
// whose body is past its keep at now is replaced by its bodiless copy first.
func (c *resultCache) get(key string, now time.Time) *entry {
	c.mu.Lock()
	defer c.mu.Unlock()
	e := c.entries[key]
	if e == nil {
		return nil
	}
	if e.body != nil && now.After(e.keep) {
		bare := *e
		bare.body, bare.header = nil, nil
		c.remove(e)
		c.insert(&bare)
		return &bare
	}
	c.lru.MoveToFront(e.elem)
	return e
}

// put stores e under its key, dropping the least recently used entries past
// the budget or the cap. An entry keeps its body (and the headers it is
// replayed with) only when the body fits maxEntry; otherwise a bodiless copy
// is stored, so e itself still answers the requests waiting on its flight.
func (c *resultCache) put(e *entry) {
	if e.body == nil || len(e.body) > c.maxEntry || c.maxBytes == 0 {
		bare := *e
		bare.body, bare.header = nil, nil
		e = &bare
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if old := c.entries[e.key]; old != nil {
		c.remove(old)
	}
	c.insert(e)
}

func (c *resultCache) insert(e *entry) {
	e.elem = c.lru.PushFront(e)
	c.entries[e.key] = e
	c.bytes += e.size()
	for (c.bytes > c.maxBytes || c.lru.Len() > c.maxEntries) && c.lru.Len() > 0 {
		c.remove(c.lru.Back().Value.(*entry))
	}
}

func (c *resultCache) remove(e *entry) {
	c.lru.Remove(e.elem)
	delete(c.entries, e.key)
	c.bytes -= e.size()
}

// entryOverhead is what an entry holds besides its strings and body: the
// struct, its list element and its map slot, rounded up.
const entryOverhead = 256

// size is what e holds in memory, as the budget counts it: every string,
// the stored headers and the body, plus the fixed overhead.
func (e *entry) size() int {
	n := entryOverhead + len(e.key) + len(e.etag) + len(e.register) + len(e.lampReference) + len(e.rulesReference) + len(e.requestID) + len(e.body)
	for _, f := range slices.Concat(e.families, e.sight, e.read, e.confirmed) {
		n += len(f.family) + len(f.version)
	}
	for name, vs := range e.header {
		n += len(name)
		for _, v := range vs {
			n += len(v)
		}
	}
	return n
}

// join makes the caller the leader of the flight for key, or returns the
// flight already running.
func (c *resultCache) join(key string) (f *flight, leader bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if f := c.flights[key]; f != nil {
		f.waiters++
		return f, false
	}
	f = &flight{done: make(chan struct{})}
	c.flights[key] = f
	return f, true
}

// land ends the flight for key: stored, when set, is kept in the cache, and
// answer is handed to the requests that waited.
func (c *resultCache) land(key string, f *flight, stored, answer *entry) {
	if stored != nil {
		c.put(stored)
	}
	c.mu.Lock()
	delete(c.flights, key)
	c.mu.Unlock()
	f.e = answer
	close(f.done)
}

// versionCache holds the last read of the family versions and the register
// fingerprint for cache.versions_ttl. A reader that keeps its read in the
// background (KeptVersions) answers it while that read is younger; else it
// reads when a request asks and the last read is older; while one request
// reads, the others wait for that read, so a burst of identical requests
// neither reads the versions twice nor falls through to the operation.
type versionCache struct {
	reader  VersionReader
	ttl     time.Duration
	now     func() time.Time
	mu      sync.Mutex
	at      time.Time
	vs      provenance.Versions
	read    bool          // vs holds a read
	failed  bool          // the last read failed
	reading chan struct{} // closed when the running read ends; nil when none runs
	waiting int           // requests waiting for the running read now
}

// get returns versions not older than the TTL, or ok false. Every value it
// returns was read before it returns, so versions taken before an operation
// runs are never newer than the data the operation reads.
func (v *versionCache) get(ctx context.Context) (provenance.Versions, bool) {
	if v.reader == nil {
		return provenance.Versions{}, false
	}
	v.mu.Lock()
	if kept, ok := v.reader.(*KeptVersions); ok {
		// A read kept in the background (KeptVersions.Keep) answers when it
		// is younger than the TTL and no older than the last one held, so
		// no request waits on a read while the keeper keeps up.
		if vs, at, ok := kept.kept(); ok && v.now().Sub(at) < v.ttl && (!v.read || !at.Before(v.at)) {
			v.vs, v.at, v.read, v.failed = vs, at, true, false
		}
	}
	if v.read && v.now().Sub(v.at) < v.ttl {
		vs := v.vs
		v.mu.Unlock()
		return vs, true
	}
	if wait := v.reading; wait != nil {
		v.waiting++
		v.mu.Unlock()
		var gone bool
		select {
		case <-wait:
		case <-ctx.Done():
			gone = true
		}
		v.mu.Lock()
		defer v.mu.Unlock()
		v.waiting--
		if gone {
			return provenance.Versions{}, false
		}
		return v.vs, v.read && !v.failed
	}
	done := make(chan struct{})
	v.reading = done
	v.mu.Unlock()
	rctx, cancel := serviceRead(ctx)
	vs, err := v.reader.FreshnessVersions(rctx)
	cancel()
	v.mu.Lock()
	defer v.mu.Unlock()
	v.reading, v.failed = nil, err != nil
	close(done)
	if err != nil {
		return provenance.Versions{}, false
	}
	v.vs, v.at, v.read = vs, v.now(), true
	return vs, true
}

// last returns the versions of the last read that succeeded, however old,
// and whether there was one. A stale answer is held to the register in it:
// while storage cannot answer, the versions cannot be read either, and the
// register the service last knew is the only one an answer may be checked
// against.
func (v *versionCache) last() (provenance.Versions, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.vs, v.read
}

// serviceRead is the context of a read the service makes for every request,
// not for the one that happened to ask: it carries none of that request's
// values, so no caller rides on it and it is admitted as the service's own
// read, never in the asking caller's tier (a shed bulk caller would otherwise
// fail the read for everyone waiting on it). It ends at the asking request's
// deadline at the latest.
func serviceRead(ctx context.Context) (context.Context, context.CancelFunc) {
	if d, ok := ctx.Deadline(); ok {
		return context.WithDeadline(context.Background(), d)
	}
	return context.WithCancel(context.Background())
}

// humaContext names the embedded context: a field called Context would hide
// the interface's Context method.
type humaContext = huma.Context

// bufferedContext holds an operation's answer back so the cache can judge it
// before it is sent.
type bufferedContext struct {
	humaContext
	status int
	header http.Header
	body   bytes.Buffer
}

func (b *bufferedContext) SetStatus(code int)           { b.status = code }
func (b *bufferedContext) Status() int                  { return b.status }
func (b *bufferedContext) SetHeader(name, value string) { b.header.Set(name, value) }
func (b *bufferedContext) AppendHeader(name, value string) {
	b.header.Add(name, value)
}
func (b *bufferedContext) BodyWriter() io.Writer { return &b.body }

// cacheable reports whether op is answered through the cache: the data
// operations, which carry a scope.
// uncachedOperations are the data operations the cache never stores.
// locateSpot is never stored: its input is a precise position in the body,
// which must not be kept anywhere, and which a key of the address alone
// would not tell apart. getMotorwayAround is never stored either: its at is
// a person's position (even on the rounded grid, with how=browser the
// device's), which the answer reads and never keeps.
// heldOperations are the motorway pages' answers (cache.pages_max_age):
// each read of them costs most of a second, and the many families their
// lamps read take a new version every few seconds, so an answer held only
// while every version stands is never replayed (2026-12-16: 1,882
// conditions reads, none revalidated). Each is replayed as of its read for
// cache.pages_max_age, then stale while one request reads it again
// (cache.pages_stale_while_revalidate), with the hash of its data as its
// ETag (dataETag).
//
// Germany now (getGermanyNow) is held the same way under its own settings
// (cache.now_max_age, cache.now_stale_while_revalidate): its tiles read the
// realtime families, whose versions move every few seconds, so its answer
// was built again for nearly every request (2026-12-16: p50 306 ms, 274 ms
// for a 304), while each tile changes at most once a cadence (now_cadence).
var heldOperations = []string{"getMotorwayConditions", "getMotorwayExit", "listMotorwayAlong"}

// germanyNow is Germany now's operation, held under cache.now_max_age.
const germanyNow = "getGermanyNow"

var uncachedOperations = []string{"listFuelOptions", "getFuelStation", "locateSpot", "getMotorwayAround", "getRoadFacts"}

func cacheable(op *huma.Operation) bool {
	scope, ok := op.Metadata[scopeExtension]
	// The ops figures are the service's own, read from memory, and change
	// with every sample, not with the data's versions: never stored, never
	// validated (no-store). Fuel answers are kept out of the shared cache
	// by the steward's ruling of 2026-12-01 (api#345): each is read for the
	// request it answers and sent private, no-store; getRoadFacts lists the
	// filling stations at the road, so it is one. The national fuel board
	// (getFuelBoard) is kept out as a bare route and is the one exception to
	// no-store: sent private with the max-age of cache.fuel_board, by the
	// ruling FB8 as amended 2026-12-11 (fuelBoardCacheControl).
	// listPlaceCards validates its own answer from its cards' (cardsValidator).
	return ok && scope != access.ScopeOps && !slices.Contains(uncachedOperations, op.OperationID) && op.OperationID != "listPlaceCards"
}

// cache is the HTTP cache of the data operations (Performance-and-Caching).
// It runs after the key gates, so a 304 counts against the quota and is
// metered, and before the operation, so a 304 or a stored answer runs no
// feature read. Both read the versions, which the service reads as its own
// read once per cache.versions_ttl (serviceRead), never under the caller's
// tier. The versions are read before the operation runs and its answer is
// tagged with them: an answer is never tagged with versions newer than its
// data.
func (s *server) cache(ctx huma.Context, next func(huma.Context)) {
	if acceptsTerms(ctx) {
		answerPersonally(ctx, next)
		return
	}
	if !s.cfg.Cache.Enabled || !cacheable(ctx.Operation()) {
		next(ctx)
		return
	}
	key := cacheKey(ctx)
	inm := ctx.Header("If-None-Match")
	vs, versioned := s.versions.get(ctx.Context())
	if versioned {
		// The operation's reads see the versions its answer is tagged with,
		// so a read kept in memory answers only when it is no older than
		// they are (the store's status memo).
		ctx = huma.WithContext(ctx, provenance.WithVersions(ctx.Context(), vs))
	}
	now := s.now()
	e := s.results.get(key, now)
	// An answer a text of which is translated since is read anew by one
	// request, and goes on answering the others until that read is there.
	retold := e != nil && now.Sub(e.built) >= s.cfg.Cache.PendingHold && e.translated()
	if (!retold || s.results.flying(key)) && s.replay(ctx, e, key, inm, vs, versioned, now) {
		return
	}
	f, leader := s.results.join(key)
	if !leader {
		if retold && s.replay(ctx, e, key, inm, vs, versioned, now) {
			return
		}
		select {
		case <-f.done:
			if f.e != nil {
				s.sendEntry(ctx, f.e, inm)
				return
			}
			if f.failed && s.serveStale(ctx, key) {
				return
			}
		case <-ctx.Context().Done():
			// The request ended while waiting: it runs no read of its own,
			// and is answered stale when it may be, as a deadline exhausted
			// in its own read would be.
			if s.serveStale(ctx, key) {
				return
			}
			sendProblem(ctx, newProblem(ctx.Context(), SlugDeadlineExhausted, "The request ended while an identical request was being answered.", 1))
			return
		}
		s.run(ctx, next, key, inm, nil, vs, versioned)
		return
	}
	s.run(ctx, next, key, inm, f, vs, versioned)
}

// replay answers a request from its stored answer e when it may: a held
// operation's as replayHeld says, any while its versions are current, by a 304
// or, until its max-age, its body. It reports whether it answered.
func (s *server) replay(ctx huma.Context, e *entry, key, inm string, vs provenance.Versions, versioned bool, now time.Time) bool {
	if _, _, held := s.holdOf(ctx.Operation()); held && s.replayHeld(ctx, e, key, inm, vs, versioned, now) {
		return true
	}
	if e == nil || !versioned || !e.current(vs, s.at()) {
		return false
	}
	if etagMatch(inm, e.etag) {
		s.sendNotModified(ctx, e)
		return true
	}
	if e.body == nil || !now.Before(e.expires) {
		return false
	}
	s.sendEntry(ctx, e, inm)
	return true
}

// acceptsTerms reports whether the request states its end user's acceptance
// of terms (accept_terms) to an operation that reads it: an operation whose
// data a family's terms gate, such as the Toll Collect SID's lorry-park
// occupancy (api#111 A4). Elsewhere the parameter is ignored (strictQuery),
// so it makes nothing personal there.
func acceptsTerms(ctx huma.Context) bool {
	return ctx.Query(access.AcceptParameter) != "" && readsAcceptance(ctx.Operation())
}

// answerPersonally answers a request that accepts terms for that request
// alone (api#111 A4): the figures the terms gate are given only to the person
// who accepted them, so the answer is never stored, never joins or leads an
// identical request's read, is never replayed, carries no validator (no ETag,
// no Last-Modified: a revalidation can never answer 304 with gated figures),
// and is sent no-store and noindex, whatever its status. The operation's own
// Cache-Control was the reason the SID occupancy went out private, max-age
// 60 with an ETag: the result cache replaced it like any data answer's.
func answerPersonally(ctx huma.Context, next func(huma.Context)) {
	b := &bufferedContext{humaContext: ctx, header: http.Header{}}
	next(b)
	h := b.header
	h.Del("ETag")
	h.Del("Last-Modified")
	h.Set("Cache-Control", noStore)
	h.Set("X-Robots-Tag", "noindex")
	send(ctx, b.status, h, b.body.Bytes())
}

// sendProblem writes a problem from the cache layer.
func sendProblem(ctx huma.Context, p *Problem) {
	h := http.Header{}
	for k, vs := range p.headers {
		h[k] = vs
	}
	h.Set("Content-Type", ProblemContentType)
	h.Set("Cache-Control", "no-store")
	body, _ := json.Marshal(p)
	send(ctx, p.Status, h, body)
}

// run answers through the operation and, when the answer is a 200 built from
// source families, gives it an ETag and Cache-Control and stores it. f is the
// flight the run leads, if any, and every such answer is handed to the
// requests waiting on it, stored or not; vs are the versions read before it,
// when versioned.
func (s *server) run(ctx huma.Context, next func(huma.Context), key, inm string, f *flight, vs provenance.Versions, versioned bool) {
	note := &cacheNote{}
	b := &bufferedContext{humaContext: huma.WithContext(ctx, context.WithValue(provenance.WithHeldReads(features.WithPending(ctx.Context(), note.notePending), note.noteHeld), cacheNoteKey{}, note)), header: http.Header{}}
	var stored, answer *entry
	defer func() {
		if f != nil {
			s.results.land(key, f, stored, answer)
		}
	}()
	next(b)
	if storageFailed(b) {
		if f != nil {
			f.failed = true
		}
		if s.serveStale(ctx, key) {
			return
		}
	}
	if b.status != http.StatusOK || (len(note.fams) == 0 && note.empty == "") {
		send(ctx, b.status, b.header, b.body.Bytes())
		return
	}
	e := s.newEntry(ctx.Context(), key, note, vs, versioned, b)
	if maxAge, swr, held := s.holdOf(ctx.Operation()); held {
		hold(e, maxAge, swr)
	}
	answer = e
	if !e.unversioned {
		stored = e
	}
	if !e.unversioned && etagMatch(inm, e.etag) {
		s.sendNotModified(ctx, e)
		return
	}
	setCacheHeaders(b.header, e)
	send(ctx, b.status, b.header, b.body.Bytes())
}

// newEntry builds the entry of an answer. Its family versions and register
// fingerprint are vs, read before the operation ran; without them nothing can
// tell when the answer changes and the entry is unversioned.
func (s *server) newEntry(ctx context.Context, key string, note *cacheNote, vs provenance.Versions, versioned bool, b *bufferedContext) *entry {
	e := &entry{
		key: key, header: b.header.Clone(), body: slices.Clone(b.body.Bytes()), requestID: RequestIDFrom(ctx),
		register: vs.Register, until: note.until, unversioned: !versioned || note.degraded, pending: note.pending,
	}
	seen := map[string]bool{}
	for _, f := range note.fams {
		if seen[f.Source.Family] {
			continue
		}
		seen[f.Source.Family] = true
		version := vs.Families[f.Source.Family]
		e.families = append(e.families, familyVersion{family: f.Source.Family, version: version})
		if version == "" {
			e.unversioned = true
		}
		age := maxAge(s.cfg.Cache.MaxAge, f.Source.Domain)
		if e.maxAge == 0 || age < e.maxAge {
			e.maxAge = age
		}
		stale := maxAge(config.CacheMaxAge(s.cfg.Cache.StaleIfError), f.Source.Domain)
		if len(e.families) == 1 || stale < e.stale {
			e.stale = stale
		}
		if f.DataAsOf != nil && (e.modified == nil || f.DataAsOf.After(*e.modified)) {
			e.modified = f.DataAsOf
		}
	}
	if note.empty != "" && len(e.families) == 0 {
		e.maxAge = min(s.cfg.Cache.EmptyMaxAge, maxAge(s.cfg.Cache.MaxAge, note.empty))
	}
	slices.SortFunc(e.families, func(a, b familyVersion) int { return strings.Compare(a.family, b.family) })
	// The confirmations of every family the answer attributes, in the
	// families' order: a confirmation ends the answer (a family can recover,
	// or turn stale, with no data change).
	for _, f := range e.families {
		e.confirmed = append(e.confirmed, familyVersion{family: f.family, version: vs.Confirmations[f.family]})
	}
	// A family the lamp read changes the answer as much as one it
	// attributes: its versions are kept, and its domain's max-age and stale
	// allowance bound the answer's.
	if note.lamp {
		e.lamp, e.lampReference = true, vs.LampReference
	}
	if note.rules {
		e.rules, e.rulesReference = true, vs.RulesReference
	}
	e.bound = note.bound
	e.sight = s.readFamilies(e, note.sight, func(f string) string { return sightVersion(vs, f) })
	e.read = s.readFamilies(e, note.read, func(f string) string { return vs.Families[f] })
	// until is on the answers' clock, built and expires on the wall clock
	// (they differ only under clock.fixed_now).
	now, at := s.now(), s.at()
	if !e.until.IsZero() && e.until.Sub(at) < e.maxAge {
		e.maxAge = max(e.until.Sub(at), 0)
	}
	if !note.held.IsZero() {
		// Its max-age counts from its oldest held read: held news grow no older.
		e.maxAge = max(min(e.maxAge, note.held.Add(e.maxAge).Sub(now)), 0)
	}
	if end := at.Add(e.maxAge); note.again && (e.until.IsZero() || end.Before(e.until)) {
		e.until = end
	}
	h := sha256.New()
	h.Write([]byte(key))
	for _, f := range e.families {
		h.Write([]byte{0})
		h.Write([]byte(f.family))
		h.Write([]byte{0})
		h.Write([]byte(f.version))
	}
	for _, f := range e.sight {
		h.Write([]byte{3})
		h.Write([]byte(f.family))
		h.Write([]byte{0})
		h.Write([]byte(f.version))
	}
	if e.lamp {
		h.Write([]byte{4})
		h.Write([]byte(e.lampReference))
	}
	for _, f := range e.read {
		h.Write([]byte{5})
		h.Write([]byte(f.family))
		h.Write([]byte{0})
		h.Write([]byte(f.version))
	}
	if e.rules {
		h.Write([]byte{6})
		h.Write([]byte(e.rulesReference))
	}
	for _, f := range e.confirmed {
		h.Write([]byte{7})
		h.Write([]byte(f.family))
		h.Write([]byte{0})
		h.Write([]byte(f.version))
	}
	h.Write([]byte{1})
	h.Write([]byte(e.register))
	for _, v := range note.shown {
		h.Write([]byte{2})
		h.Write([]byte(v))
	}
	if !note.held.IsZero() {
		h.Write([]byte{8})
		h.Write([]byte(note.held.UTC().Format(time.RFC3339Nano)))
	}
	e.etag = `W/"` + base64.RawURLEncoding.EncodeToString(h.Sum(nil)[:18]) + `"`
	e.built, e.expires = now, now.Add(e.maxAge)
	for _, f := range slices.Concat(e.families, e.sight, e.read) {
		if slices.Contains(s.cfg.Cache.NoStale, f.family) {
			e.stale = 0
		}
	}
	e.keep = now.Add(max(e.maxAge, e.stale))
	return e
}

// readFamilies are the families a lamp read, each once at its version, in
// family order. A family the lamp read changes the answer as much as one it
// attributes: its domain's max-age and stale allowance bound e's.
func (s *server) readFamilies(e *entry, fams []sightFamily, version func(string) string) []familyVersion {
	var out []familyVersion
	seen := map[string]bool{}
	for _, f := range fams {
		if !seen[f.family] {
			seen[f.family] = true
			out = append(out, familyVersion{family: f.family, version: version(f.family)})
		}
		if age := maxAge(s.cfg.Cache.MaxAge, f.domain); e.maxAge == 0 || age < e.maxAge {
			e.maxAge = age
		}
		if stale := maxAge(config.CacheMaxAge(s.cfg.Cache.StaleIfError), f.domain); stale < e.stale {
			e.stale = stale
		}
	}
	slices.SortFunc(out, func(a, b familyVersion) int { return strings.Compare(a.family, b.family) })
	return out
}

// maxAge is the Cache-Control max-age of a domain's answers, and, given the
// stale allowances as a CacheMaxAge, the stale allowance of a domain's
// answers.
func maxAge(m config.CacheMaxAge, domain string) time.Duration {
	switch domain {
	case "places":
		return m.Places
	case "roads":
		return m.Roads
	case "energy":
		return m.Energy
	case "parking":
		return m.Parking
	case "transit":
		return m.Transit
	case "accessibility":
		return m.Accessibility
	case "weather":
		return m.Weather
	case "rules":
		return m.Rules
	default:
		return m.Default
	}
}

// setCacheHeaders puts the validator and the freshness of e on h, replacing
// the operation's own Cache-Control. An unversioned answer gets no validator
// and no-store: nothing can tell when it changes, so no one may keep it.
func setCacheHeaders(h http.Header, e *entry) {
	if e.unversioned {
		h.Set("Cache-Control", "no-store")
	} else {
		h.Set("ETag", e.etag)
		cc := "private, max-age=" + strconv.Itoa(int(e.maxAge.Seconds()))
		if e.swr > 0 {
			cc += ", stale-while-revalidate=" + strconv.Itoa(int(e.swr.Seconds()))
		}
		h.Set("Cache-Control", cc)
	}
	h.Set("Vary", varyOn)
	if e.modified != nil {
		h.Set("Last-Modified", e.modified.UTC().Format(http.TimeFormat))
	}
}

// sendNotModified answers a matching validator. It carries no Age: a 304
// tells the client its copy is current now, so its max-age counts from this
// answer. An Age counted from the read the entry was built by would pass
// max-age once the stored body has expired and make every request a
// revalidation.
func (s *server) sendNotModified(ctx huma.Context, e *entry) {
	h := http.Header{}
	setCacheHeaders(h, e)
	send(ctx, http.StatusNotModified, h, nil)
}

// age is the Age header (RFC 9111, section 5.1) of a replay of e: the whole
// seconds since its answer was read. The replayed body keeps the dataAsOf,
// ageS and generatedAt of that read, so a client adds Age to ageS for the
// data's age now, and Cache-Control max-age counts from the read, not from
// the replay.
func (s *server) age(e *entry) string {
	return strconv.FormatInt(int64(max(s.now().Sub(e.built), 0)/time.Second), 10)
}

// sendEntry replays a stored answer under this request's id, with the Age
// of the read it replays, or a 304 when it matches inm.
func (s *server) sendEntry(ctx huma.Context, e *entry, inm string) {
	if !e.unversioned && etagMatch(inm, e.etag) {
		s.sendNotModified(ctx, e)
		return
	}
	h := e.header.Clone()
	setCacheHeaders(h, e)
	h.Set("Age", s.age(e))
	body := e.body
	if id := RequestIDFrom(ctx.Context()); id != e.requestID {
		body = bytes.Replace(body, []byte(`"requestId":"`+e.requestID+`"`), []byte(`"requestId":"`+id+`"`), 1)
	}
	send(ctx, http.StatusOK, h, body)
}

// storageFailed reports whether the operation's answer is a 503 because
// storage could not answer: unavailable, or out of time.
func storageFailed(b *bufferedContext) bool {
	if b.status != http.StatusServiceUnavailable {
		return false
	}
	var p struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(b.body.Bytes(), &p) != nil {
		return false
	}
	return strings.HasSuffix(p.Type, "/problems/"+SlugUpstreamUnavailable) ||
		strings.HasSuffix(p.Type, "/problems/"+SlugDeadlineExhausted)
}

// stale returns the stored answer of key while it may still be served stale
// at now (NFR-RES-004): its body is kept and it was read no longer than its
// allowance ago, and not at or past its bound (cacheNote.bound).
func (c *resultCache) stale(key string, now time.Time) *entry {
	c.mu.Lock()
	defer c.mu.Unlock()
	e := c.entries[key]
	if e == nil || e.body == nil || e.stale <= 0 || now.Sub(e.built) > e.stale || (!e.bound.IsZero() && !now.Before(e.bound)) {
		return nil
	}
	return e
}

// serveStale answers a request storage could not answer with the stored
// answer of key, when it may be served stale: a 200 with the served_stale
// warning and its true Age (PROT-047). It is sent with no-store and no
// validator, so nothing downstream keeps or revalidates it. An answer read
// under another licence register than the one last read successfully is
// never served, nor any answer before a register was read at all: the
// licence gate reads the register from storage, so while storage cannot
// answer this is the only check. It reports whether it answered.
func (s *server) serveStale(ctx huma.Context, key string) bool {
	e := s.results.stale(key, s.now())
	if e == nil {
		return false
	}
	if vs, ok := s.versions.last(); !ok || vs.Register != e.register {
		return false
	}
	age := s.age(e)
	body, ok := withWarning(e.body, DataWarning{
		Code:   "served_stale",
		Detail: "Storage could not answer; this is the answer read " + age + " s ago (see the Age header).",
	})
	if !ok {
		return false
	}
	if id := RequestIDFrom(ctx.Context()); id != e.requestID {
		body = bytes.Replace(body, []byte(`"requestId":"`+e.requestID+`"`), []byte(`"requestId":"`+id+`"`), 1)
	}
	h := e.header.Clone()
	h.Del("ETag")
	h.Set("Cache-Control", "no-store")
	h.Set("Vary", varyOn)
	h.Set("Age", age)
	send(ctx, http.StatusOK, h, body)
	return true
}

// withWarning returns body with w appended to its top-level meta.warnings.
// It reports false when body has no such array.
func withWarning(body []byte, w DataWarning) ([]byte, bool) {
	at, empty, ok := warningsAt(body)
	if !ok {
		return nil, false
	}
	add, _ := json.Marshal(w)
	if !empty {
		add = append([]byte{','}, add...)
	}
	return slices.Concat(body[:at], add, body[at:]), true
}

// warningsAt is the offset of the closing bracket of body's top-level
// meta.warnings array, and whether that array is empty.
func warningsAt(body []byte) (int, bool, bool) {
	d := json.NewDecoder(bytes.NewReader(body))
	if !enter(d) || !member(d, "meta") || !enter(d) || !member(d, "warnings") {
		return 0, false, false
	}
	if t, err := d.Token(); err != nil || t != json.Delim('[') {
		return 0, false, false
	}
	empty := !d.More()
	for d.More() {
		var skip json.RawMessage
		if d.Decode(&skip) != nil {
			return 0, false, false
		}
	}
	// More has skipped the space before the closing bracket.
	at := int(d.InputOffset())
	if at >= len(body) || body[at] != ']' {
		return 0, false, false
	}
	return at, empty, true
}

// enter reads the opening brace of an object.
func enter(d *json.Decoder) bool {
	t, err := d.Token()
	return err == nil && t == json.Delim('{')
}

// member advances d to the value of the member name of the object it is in,
// skipping the members before it.
func member(d *json.Decoder, name string) bool {
	for d.More() {
		t, err := d.Token()
		if err != nil {
			return false
		}
		if t == name {
			return true
		}
		var skip json.RawMessage
		if d.Decode(&skip) != nil {
			return false
		}
	}
	return false
}

// send writes an answer: the headers before the status, which the adapter
// sends at once.
func send(ctx huma.Context, status int, h http.Header, body []byte) {
	for name, vs := range h {
		for i, v := range vs {
			// Vary adds to what the compression layer said.
			if i == 0 && name != "Vary" {
				ctx.SetHeader(name, v)
			} else {
				ctx.AppendHeader(name, v)
			}
		}
	}
	if status == 0 {
		status = http.StatusOK
	}
	ctx.SetStatus(status)
	if len(body) > 0 {
		_, _ = ctx.BodyWriter().Write(body)
	}
}

// etagMatch is the weak comparison of If-None-Match (RFC 9110 §13.1.2).
func etagMatch(inm, etag string) bool {
	if inm == "" {
		return false
	}
	want := strings.TrimPrefix(etag, "W/")
	for tag := range strings.SplitSeq(inm, ",") {
		tag = strings.TrimSpace(tag)
		if tag == "*" || strings.TrimPrefix(tag, "W/") == want {
			return true
		}
	}
	return false
}

// cacheKey is the input every answer of an operation depends on: the
// operation, its path and normalised query, the representation asked for and
// what the key may read. Two keys share an entry only when the licence gate
// would answer them alike, so no answer crosses permissions.
func cacheKey(ctx huma.Context) string {
	u := ctx.URL()
	h := sha256.New()
	for _, part := range []string{
		ctx.Operation().OperationID, u.Path, u.Query().Encode(),
		ctx.Header("Accept"), ctx.Header("Accept-Language"),
		permissions(principalFrom(ctx.Context()).Key),
	} {
		h.Write([]byte(strconv.Itoa(len(part))))
		h.Write([]byte{':'})
		h.Write([]byte(part))
	}
	return string(h.Sum(nil))
}

// permissions is everything of a key the licence gate reads, its audience
// too: the row rule (access.RowPermitted) and the own families answer an
// own key rows a public key is never shown, so the two never share a stored
// answer, a read in flight or a validator. Any audience but AudienceOwn is
// public, as the gate reads it.
func permissions(k access.Record) string {
	audience := access.AudiencePublic
	if k.Audience == access.AudienceOwn {
		audience = access.AudienceOwn
	}
	sources := slices.Sorted(slices.Values(k.Plan.Sources))
	scopes := make([]string, len(k.Plan.Scopes))
	for i, sc := range k.Plan.Scopes {
		scopes[i] = string(sc)
	}
	slices.Sort(scopes)
	return strings.Join([]string{
		string(k.Environment), string(k.Plan.UseClass),
		strings.Join(sources, ","), strconv.FormatBool(k.Plan.Every()), strings.Join(scopes, ","), string(audience),
	}, "|")
}

// holdOf is how op's answers are held: the motorway pages' (heldOperations)
// for cache.pages_max_age, then cache.pages_stale_while_revalidate more;
// Germany now's for cache.now_max_age, then
// cache.now_stale_while_revalidate more. held is false for every other
// operation, and for one whose max-age setting is 0.
func (s *server) holdOf(op *huma.Operation) (maxAge, swr time.Duration, held bool) {
	c := s.cfg.Cache
	switch {
	case op.OperationID == germanyNow:
		maxAge, swr = c.NowMaxAge, c.NowStaleWhileRevalidate
	case slices.Contains(heldOperations, op.OperationID):
		maxAge, swr = c.PagesMaxAge, c.PagesStaleWhileRevalidate
	}
	return maxAge, swr, maxAge > 0
}

// hold makes e a held answer: its ETag the hash of its data (dataETag), its
// max-age maxAge, or its families' and its clock's when shorter
// (newEntry's), then swr more, but never past its stale allowance from its
// read (newEntry's: the smallest cache.stale_if_error of its families'
// domains, 0 when a family it attributes or its lamp read is in
// cache.no_stale_families, so such an answer has no
// stale-while-revalidate at all). Its body is kept that long or its stale
// allowance, whichever is longer. An unversioned answer stays as it is:
// never stored, no-store.
func hold(e *entry, maxAge, swr time.Duration) {
	if e.unversioned {
		return
	}
	e.held, e.etag = true, dataETag(e.key, e.register, e.body)
	e.maxAge = min(e.maxAge, maxAge)
	e.swr = min(swr, max(e.stale-e.maxAge, 0))
	e.expires = e.built.Add(e.maxAge)
	e.keep = e.built.Add(max(e.maxAge+e.swr, e.stale))
}

// dataETag is a held answer's validator: the hash of its key, the licence
// register it was read under and its data member (the whole body when it
// has none), so it changes only when what the answer lists does, not with
// its meta (generatedAt, the freshness of its families, the request id).
func dataETag(key, register string, body []byte) string {
	var env struct {
		Data json.RawMessage `json:"data"`
	}
	data := body
	if json.Unmarshal(body, &env) == nil && env.Data != nil {
		data = env.Data
	}
	h := sha256.New()
	for _, part := range [][]byte{[]byte(key), []byte(register), data} {
		h.Write([]byte(strconv.Itoa(len(part))))
		h.Write([]byte{':'})
		h.Write(part)
	}
	return `W/"` + base64.RawURLEncoding.EncodeToString(h.Sum(nil)[:18]) + `"`
}

// replayHeld answers a held operation's request from its stored answer e
// when it may: read under the licence register the versions show, not at or
// past its bound nor the instant it changes with the clock, its body kept, and either younger than its max-age, or
// within its stale-while-revalidate while another request reads it again
// (that one runs the read; every other is answered from the copy). It
// reports whether it answered.
func (s *server) replayHeld(ctx huma.Context, e *entry, key, inm string, vs provenance.Versions, versioned bool, now time.Time) bool {
	at := s.at()
	if e == nil || !e.held || e.body == nil || !versioned || vs.Register != e.register ||
		(!e.bound.IsZero() && !at.Before(e.bound)) || (!e.until.IsZero() && !at.Before(e.until)) {
		return false
	}
	age := now.Sub(e.built)
	if age >= e.maxAge && (age >= e.maxAge+e.swr || !s.results.flying(key)) {
		return false
	}
	s.sendEntry(ctx, e, inm)
	return true
}

// waiting is how many requests wait for the flights running now: each has
// joined one, so it is answered by that flight's leader.
func (c *resultCache) waiting() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, f := range c.flights {
		n += f.waiters
	}
	return n
}

// flying reports whether a read of key is running.
func (c *resultCache) flying(key string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.flights[key] != nil
}
