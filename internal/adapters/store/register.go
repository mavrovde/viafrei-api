package store

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/app/admission"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
)

// Register reads the licence terms of every source family the read contract
// publishes: what the licence gate decides on (SEC-030), with the family's
// licence envelope: its audience, its hold and the terms a key accepts (the
// envelope's terms gate, else the register's version).
//
// With a snapshot (db.register_snapshot_ttl), a register read within the snapshot's lifetime
// is answered from that read, without a storage read and so without a
// second admission of the request (RATE-011).
func (s *Store) Register(ctx context.Context) ([]access.Terms, error) {
	if s.reg.ttl <= 0 {
		items, err := s.readRegister(ctx)
		if err == nil {
			s.sayDifferences(ctx)
		}
		return items, err
	}
	// On the status reads' connection, as the background's (refreshRegister):
	// a read everyone waits for is not refused with the request that asked first.
	return s.reg.get(onStatus(admission.Own(ctx)), s.nowFn, s.readRegister)
}

// registerSnapshot is the last register read and when it was read. The
// read contract's source register is a view over the platform's register,
// catalogue and rule tables (a pattern match per family), tens of
// milliseconds a read where the contract stub's table took under one; read
// on every request, between the request's admission to its register read and
// its admission to its feature read, it put a shed request's refusal that
// much past the tier's queue_max_wait (RATE-011).
type registerSnapshot = snapshot[access.Terms]

// snapshot is the last read of a slowly changing set of rows and when it was
// read, renewed off the request path every ttl and answered while younger
// than staleFor.
type snapshot[T any] struct {
	ttl      time.Duration
	staleFor time.Duration
	// limit is the bound of one read, its own and never a request's
	// (db.snapshot_timeout); 0 leaves it at a request's (ReadValue).
	limit time.Duration

	mu     sync.Mutex
	items  []T
	at     time.Time
	flight *flight[T]
	// floor is the instant a read must have begun at or after to answer
	// (since).
	floor time.Time

	// waiting, when set (tests), is called by a caller that waits for
	// another's read, before it waits.
	waiting func()
}

// flight is a read in progress, which callers arriving meanwhile wait for
// instead of reading again.
type flight[T any] struct {
	at    time.Time // when it began
	done  chan struct{}
	run   func()
	items []T
	err   error
}

// WithRegisterSnapshot answers Register from a read no older than staleFor,
// which KeepRegister renews every ttl; ttl 0 reads storage every time
// (db.register_snapshot_ttl and db.register_stale_for). A change of a
// family's terms or hold reaches answers within ttl plus one read, and never
// later than staleFor.
func (s *Store) WithRegisterSnapshot(ttl, staleFor time.Duration) *Store {
	s.reg.ttl, s.reg.staleFor = ttl, max(ttl, staleFor)
	return s
}

// RegisterSnapshot reports how often the register is read again and how
// long a read answers at most: the bound on a terms change or hold reaching
// answers.
func (s *Store) RegisterSnapshot() (ttl, staleFor time.Duration) {
	return s.reg.ttl, s.reg.staleFor
}

// get answers the snapshot while it is younger than staleFor (KeepRegister
// replaces it every ttl), so no request waits for the register. Without a
// snapshot that young it waits for a read (join), no longer than its own
// context. A failed read is not kept.
func (r *snapshot[T]) get(ctx context.Context, now func() time.Time, read func(context.Context) ([]T, error)) ([]T, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r.mu.Lock()
	if r.answers(now()) {
		items := slices.Clone(r.items)
		r.mu.Unlock()
		return items, nil
	}
	return r.join(ctx, now, read)
}

// answers reports whether the last read still answers at now; r.mu is held.
func (r *snapshot[T]) answers(now time.Time) bool {
	return r.items != nil && now.Sub(r.at) < r.staleFor && !r.at.Before(r.floor)
}

// since has no read answer that began before at, however young: the rows are
// known to have changed by then.
func (r *snapshot[T]) since(at time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if at.After(r.floor) {
		r.floor = at
	}
}

// trusted answers the last read while it is younger than staleFor, not to be
// changed by the caller, and false without one: it never reads.
func (r *snapshot[T]) trusted(now func() time.Time) ([]T, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.answers(now()) {
		return nil, false
	}
	return r.items, true
}

// renew reads again, or answers the read in progress as get does: the
// background's read, which the reads that follow it in that background step
// depend on.
func (r *snapshot[T]) renew(ctx context.Context, now func() time.Time, read func(context.Context) ([]T, error)) ([]T, error) {
	r.mu.Lock()
	return r.join(ctx, now, read)
}

// join waits, no longer than ctx, for the read in progress, or for one it
// starts: one at a time, however many wait and whatever fails. The read is
// nobody's: it goes on when the caller that started it leaves, within its own
// limit. When the read a caller found in progress fails, it waits for the
// next, which it starts unless another did; when that fails too, or the one it
// started itself, storage failed within the caller's own time, and that is
// its answer. One that began before the floor (since) answers nobody. Were each to read for itself then, the reads of all who waited
// would make the next one fail as well (2026-12-31, the register). r.mu is held and is released.
func (r *snapshot[T]) join(ctx context.Context, now func() time.Time, read func(context.Context) ([]T, error)) ([]T, error) {
	for found := true; ; found = false {
		f := r.flight
		own := f == nil
		if own {
			f = r.start(context.WithoutCancel(ctx), now, read)
			go f.run()
		}
		floor := r.floor
		r.mu.Unlock()
		if !own && r.waiting != nil {
			r.waiting()
		}
		select {
		case <-f.done:
		case <-ctx.Done():
			return nil, ended(ctx, ctx.Err())
		}
		if f.err == nil {
			if !f.at.Before(floor) {
				return slices.Clone(f.items), nil
			}
			r.mu.Lock()
			continue
		}
		if own || !found {
			if rp, ok := errors.AsType[*ReadPanic](f.err); ok && own {
				panic(rp) // on the request's goroutine, where the handler's recovery answers it (ERR-008)
			}
			return nil, f.err
		}
		r.mu.Lock()
	}
}

// KeepRegister reads the register at once and again every ttl until ctx
// ends, so requests find a snapshot younger than ttl and none reads the
// register itself: a register read on a request's path is a second admission
// of the request after its first, and a shed request's refusal would come
// that read's time past the tier's queue_max_wait (RATE-011). A failed read
// is logged at warn and tried again at the next tick. A no-op without
// WithRegisterSnapshot.
func (s *Store) KeepRegister(ctx context.Context) {
	if s.reg.ttl <= 0 {
		return
	}
	var kinds sync.WaitGroup
	kinds.Go(func() {
		keepEvery(ctx, s.reg.ttl, s.refreshRowKinds, s.log, "store: which kinds of rows each source has was not read; the last read is kept")
	})
	defer kinds.Wait()
	s.reg.keep(ctx, s.refreshRegister, s.log, "store: the background register read failed; the snapshot answers until it is db.register_stale_for old")
}

// refreshRegister is one background read of the register (KeepRegister),
// on the status reads' own connection (onStatus, db.status_pool_max,
// #339): the probe every db.register_snapshot_ttl and the register's own
// read every few minutes keep their plans there, where each request
// connection planned the few-minute read at its every run. A read a
// request started (Register with no snapshot, or past db.register_stale_for)
// goes there too: it is the one read all wait for, and takes no request's
// permit.
func (s *Store) refreshRegister(ctx context.Context) error {
	err := s.reg.refresh(onStatus(ctx), s.nowFn, s.readRegister)
	s.regFailed.Store(err != nil)
	return err
}

// RegisterRefreshed reports whether the last background read of the
// register (refreshRegister) succeeded: after one that failed the sources,
// their terms and how they are answered are those of the last good read. It
// is false too while a table of the kinds of rows cannot be read
// (readRowKinds).
func (s *Store) RegisterRefreshed() bool { return !s.regFailed.Load() && !s.rowsUnread.Load() }

// RegisterRead reports whether the register was read at least once, or is
// read by every request itself (db.register_snapshot_ttl 0): before, no
// request with a key can be answered. With HoldForStart the attribution in the
// languages named and the versions are read by then too. What was read once
// stays read.
func (s *Store) RegisterRead() bool {
	if s.startRead.Load() {
		return true
	}
	ok := (s.reg.ttl <= 0 || s.regRead.Load()) && s.provSnap.filled() && (!s.holdVersions || s.refs.hasRead())
	if ok {
		s.startRead.Store(true)
	}
	return ok
}

// HoldForStart has an instance ready (RegisterRead) only once what every
// answer needs is read: the attribution in langs, which KeepProvenance then
// reads from its first round on, and the freshness versions. A new instance
// was ready before, and its first requests all asked for them at once. Call it
// before the keepers start.
func (s *Store) HoldForStart(langs []string) {
	s.holdVersions = true
	if s.provSnap.ttl > 0 {
		for _, l := range langs {
			s.provSnap.of(l)
		}
	}
}

// SharedReads reports the bound of a read all requests share
// (db.snapshot_timeout) and the least time between two reads of the kinds of
// rows while the register keeps changing (db.register_gather).
func (s *Store) SharedReads() (limit, gather time.Duration) { return s.reg.limit, s.refs.gather }

// answeredUnder is the register fingerprint the answers are tagged with
// (registerMoved).
type answeredUnder struct {
	mu          sync.Mutex
	fingerprint string
	permits     map[string]string // of the newest versions read
	// next is a newer fingerprint, seen at since, that the kept register or an
	// attribution is still older than; empty when there is none.
	next  string
	since time.Time
}

// registerMoved is told the register's fingerprint and what the terms permit by
// every versions read, and answers the fingerprint to tag answers with: never a
// newer one than the kept register and attribution are, or an answer credited
// with the old line would stay current.
//
// When something is taken back (takenBack) no copy from before answers from
// then on (snapshot.since): the new fingerprint is told at once, and while the
// register cannot be read again nothing is answered. The register is read here
// first, for half of the time ctx leaves, so that requests seldom wait for it.
// Any other change, a new source or another credit, takes no answer away: the
// copies go on answering under the old fingerprint until the keepers have read
// them again, or until they are db.register_stale_for old.
func (s *Store) registerMoved(ctx context.Context, fingerprint string, permits map[string]string) string {
	if s.reg.ttl <= 0 {
		return fingerprint
	}
	u, now := &s.under, s.nowFn()
	u.mu.Lock()
	if u.fingerprint == "" || takenBack(u.permits, permits) {
		u.mu.Unlock()
		s.readAfter(ctx, now)
		s.nothingBefore(now)
		u.mu.Lock()
		defer u.mu.Unlock()
		u.fingerprint, u.permits, u.next = fingerprint, permits, ""
		return fingerprint
	}
	defer u.mu.Unlock()
	u.permits = permits
	if u.next != "" && (s.allReadSince(u.since) || now.Sub(u.since) >= s.reg.staleFor) {
		s.nothingBefore(u.since)
		u.fingerprint, u.next = u.next, ""
	}
	if u.next == "" && fingerprint != u.fingerprint {
		u.next, u.since = fingerprint, now
	}
	return u.fingerprint
}

// takenBack reports whether a source is gone or permits less than before: one
// of the words of what it permitted (referenceVersions, kind h) is no more
// among them.
func takenBack(before, now map[string]string) bool {
	for family, was := range before {
		is := strings.Split(now[family], ",")
		for word := range strings.SplitSeq(was, ",") {
			if !slices.Contains(is, word) {
				return true
			}
		}
	}
	return false
}

// readAfter reads the register until a read that began at or after at, or one
// that fails: requests then wait for the next (nothingBefore).
func (s *Store) readAfter(ctx context.Context, at time.Time) {
	if end, ok := ctx.Deadline(); ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Until(end)/2)
		defer cancel()
	}
	for !s.reg.readSince(at) {
		if _, err := s.reg.renew(onStatus(ctx), s.nowFn, s.readRegister); err != nil {
			return
		}
	}
}

// nothingBefore has no register and no attribution read before at answer.
func (s *Store) nothingBefore(at time.Time) {
	s.reg.since(at)
	for _, sn := range s.provSnap.asked() {
		sn.since(at)
	}
}

// allReadSince reports whether the register and every attribution kept were
// read at or after at.
func (s *Store) allReadSince(at time.Time) bool {
	for _, sn := range s.provSnap.asked() {
		if !sn.readSince(at) {
			return false
		}
	}
	return s.reg.readSince(at)
}

// readSince reports whether the last read began at or after at.
func (r *snapshot[T]) readSince(at time.Time) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return !r.at.Before(at)
}

// hasItems reports whether a read is kept, however old.
func (r *snapshot[T]) hasItems() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.items != nil
}

// keep is the loop of KeepRegister and KeepRoads: step at once and every
// ttl until ctx ends; a failed step is logged at warn with the message warn.
func (r *snapshot[T]) keep(ctx context.Context, step func(context.Context) error, log *slog.Logger, warn string) {
	keepEvery(ctx, r.ttl, step, log, warn)
}

// keepEvery steps at once and every ttl until ctx ends; a failed step is
// logged at warn with the message warn.
func keepEvery(ctx context.Context, ttl time.Duration, step func(context.Context) error, log *slog.Logger, warn string) {
	tick := time.NewTicker(ttl)
	defer tick.Stop()
	// The loop's goroutine is no request's: a read's panic, raised there,
	// would end the process. It fails the step instead, logged at error
	// with its stack, and the next tick reads again.
	safeStep := func() (err error) {
		defer func() {
			if p := recover(); p != nil {
				err = asReadPanic(p)
			}
		}()
		return step(ctx)
	}
	// The end is looked for before every step: of an end and a due tick a
	// select takes either.
	for ctx.Err() == nil {
		err := safeStep()
		if rp, ok := errors.AsType[*ReadPanic](err); ok {
			log.Error(warn, "panic", rp.Value, "stack", string(rp.Stack))
		} else if err != nil && ctx.Err() == nil {
			log.Warn(warn, "err", err)
		}
		select {
		case <-ctx.Done():
		case <-tick.C:
		}
	}
}

// refresh reads the register again unless a read is in progress, and
// answers that read's failure.
func (r *snapshot[T]) refresh(ctx context.Context, now func() time.Time, read func(context.Context) ([]T, error)) error {
	r.mu.Lock()
	if r.flight != nil {
		r.mu.Unlock()
		return nil
	}
	f := r.start(ctx, now, read)
	r.mu.Unlock()
	f.run()
	return f.err
}

// start registers a read as the flight; r.mu is held. The caller runs it
// (f.run) once r.mu is released.
func (r *snapshot[T]) start(ctx context.Context, now func() time.Time, read func(context.Context) ([]T, error)) *flight[T] {
	f := &flight[T]{at: now(), done: make(chan struct{})}
	f.run = func() {
		if r.limit > 0 {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, r.limit)
			defer cancel()
		}
		func() {
			// A read's panic ends this read as its failure, so the flight
			// is cleared and the next read starts; the caller on a
			// request's goroutine raises it again (join), the background
			// loop logs it (keep).
			defer func() {
				if p := recover(); p != nil {
					f.items, f.err = nil, asReadPanic(p)
				}
			}()
			f.items, f.err = read(ctx)
		}()
		r.mu.Lock()
		if f.err == nil {
			r.items, r.at = slices.Clone(f.items), f.at
		}
		r.flight = nil
		r.mu.Unlock()
		close(f.done)
	}
	r.flight = f
	return f
}

// srcColumns is how much of a source sourceCTE reads.
type srcColumns int

const (
	srcTerms srcColumns = iota
	srcAttribution
	srcFreshness
)

// sourceCTE is the source families the read contract publishes, as its
// source register held them: each registered source (contract_sources) with
// its register row, its domain (domainJoins) and its source rule
// (contract_source_rules, the first by priority); an excluded family and
// one whose licence is pending are not published.
// What a source's own configuration states of it (source_facts) decides its
// use classes, its credit and the page this links to, the statement that its
// data was changed and its notes, where a licence ruling is written first; the register row stands for
// a source without facts, and for a credit, a statement or a note the facts
// leave out (statedUses, factCredit, sourcePage, statedChanges, notesRows). Of every other
// term that both state the stricter one is taken, and a source rule holds back
// what it names whatever the facts say: a family it does not give openly is
// for consumers alone. A source with neither permits no use, so the gate
// refuses it.
// A family's terms page is its own terms link, else its register row's
// source page, as today's credit line links it (the FlixBus and FlixTrain
// parts link the dataset's page, the register row they share).
// cols adds what the register's own read does not need: srcAttribution the
// changes statement, the review date, the display class, the origin
// restriction, the publisher's website, the register row's id and the
// register's own cadence (the stale bound's first choice, before the data
// status's); srcFreshness these and the freshness target (the register's cadence, else the
// feed status's) and the stale bound (three of it), which read the status of
// every family (measured as a good part of the read).
func sourceCTE(with srcColumns) string {
	cols, joins := "", ""
	if with >= srcAttribution {
		cols = `,
         ` + statedChanges + ` changes_statement, ` + factOf("x", "notes") + ` fact_notes,
         g.verified_on review_signed_on, coalesce(k.display_class, 'open') display_class, k.origin_restriction,
         ` + sourcePage + ` website, s.cadence_s register_cadence_s, s.register_id`
	}
	if with >= srcFreshness {
		cols += `,
         coalesce(s.cadence_s, f.cadence_s) freshness_target_s, 3 * coalesce(s.cadence_s, f.cadence_s) stale_after_s`
		joins = `
  left join ` + feedStatus + ` f on f.key = s.source_ref`
	}
	return `src as (
  select s.source_ref, ` + sourceDomain + ` as domain, ` + domainUnstated + ` domain_unstated, s.licence_code, ` + factCredit + ` attribution_text, s.terms_url, s.publisher_name,
         coalesce(nullif(s.terms_url, ''), g.source_url) terms_page,
         case when ` + shareAlike("s", "g") + ` or ` + factShareAlike + ` then 'https://viafrei.de/impressum' end share_alike_offer_url,
         s.acceptance_required or coalesce(k.terms_gate, ` + factTextOf("display,terms_gate") + `) is not null acceptance_required,
         array(select u.u from unnest(` + statedUses + `) with ordinality u(u, n)
                where (u.u = 'consumer' or coalesce(k.display_class, 'open') = 'open' and not ` + factConsumerOnly + `)
                order by u.n) use_classes,
         coalesce(g.register_version, (select max(v.register_version) from source_register v)) register_version,
         case when coalesce(k.audience, 'public') <> 'public' then k.audience when ` + factOwnOnly + ` then 'own' else 'public' end audience,
         coalesce(k.terms_gate, ` + factTextOf("display,terms_gate") + `) terms_gate,
         coalesce(k.hold_reason, ` + factHold + `, case when ` + factNoDomain + ` then 'topic_unknown' end) hold_reason,
         ` + factTextOf("licence,url") + ` fact_licence_url` + cols + `
  from contract_sources s
  left join source_register g on g.source_id = s.register_id
  left join public.source_facts x on x.source_id = s.source_ref` + joins + domainJoins + `
  left join lateral (select k.excluded, k.display_class, k.audience, k.terms_gate, k.hold_reason, k.origin_restriction
                       from contract_source_rules k where s.source_ref ~ k.pattern order by k.priority limit 1) k on true
  where not coalesce(k.excluded, false) and coalesce(s.licence_code, '') !~* '^pending')`
}

// shareAlike is the register's predicate of a share-alike source: its
// register row says so, or its licence code names a share-alike licence;
// k is the contract_sources row, g its source_register row (either may be
// null, and is then not share-alike by that half). A pending licence is
// no licence: the readers refuse it beside this predicate.
func shareAlike(k, g string) string {
	return `(coalesce(` + g + `.share_alike, false) or coalesce(` + k + `.licence_code, '') ~* '(BY-SA|ODbL|Open Database License)')`
}

// sourceRows is sourceCTE without the freshness and review columns.
var sourceRows = sourceCTE(srcTerms)

// licenceURL is the link of the licence code (an expression), as the
// platform links it: the licence text's, the known licence's, the one terms
// link every published family under it shares, or a register row's.
func licenceURL(code string) string {
	return `coalesce((select t.url from licence_texts t where t.licence_label = ` + code + `),
                case when ` + code + ` ~* '^CC BY-SA 4\.0' then 'https://creativecommons.org/licenses/by-sa/4.0/'
                     when ` + code + ` ~* '^CC BY 4\.0' then 'https://creativecommons.org/licenses/by/4.0/'
                     when ` + code + ` ~* '^CC BY 3\.0 DE' then 'https://creativecommons.org/licenses/by/3.0/de/'
                     when ` + code + ` ~* '(^CC0|Creative Commons Zero)' then 'https://creativecommons.org/publicdomain/zero/1.0/'
                     when ` + code + ` ~* '(ODbL|Open Database License)' then 'https://opendatacommons.org/licenses/odbl/1-0/'
                     when ` + code + ` ~* '(dl-de/zero|Datenlizenz Deutschland – Zero)' then 'https://www.govdata.de/dl-de/zero-2-0'
                     when ` + code + ` ~* '(dl-de/by|Datenlizenz Deutschland – Namensnennung)' then 'https://www.govdata.de/dl-de/by-2-0'
                     when ` + code + ` ~* 'GeoNutzV' then 'https://www.gesetze-im-internet.de/geonutzv/' end,
                (select min(o.terms_url) from src o where o.licence_code = ` + code + ` having count(distinct o.terms_url) = 1),
                (select min(g.source_url) from source_register g where g.licence_label = ` + code + `))`
}

// registerRead is every published family's licence terms and envelope. The
// kinds of rows it has are read beside it (readRowKinds) and are not in the
// probe the register is kept under: a source's first row of a kind is known
// within db.reference_versions_ttl.
var registerRead = named("api_register", `
with `+sourceRows+`
select src.source_ref, src.domain, src.use_classes, src.acceptance_required,
       coalesce(src.terms_gate, src.register_version::text, ''), src.audience, coalesce(src.hold_reason, ''), src.domain_unstated
from src order by src.source_ref`)

// registerDiffers names the terms on which a source's own facts and its
// register row with its rule do not agree, of every published source that has
// both, and "topic" where its topic is not the domain it is answered for: what
// the register read takes then (sourceCTE) readRegisterRows says in the log.
var registerDiffers = named("api_register_differences", `
select d.source_ref, d.terms from (
  select s.source_ref, array_remove(array[
           case when not (coalesce(g.use_classes, '{}') @> `+factUses+` and `+factUses+` @> coalesce(g.use_classes, '{}')) then 'use_classes' end,
           case when `+shareAlike("s", "g")+` <> `+factShareAlike+` then 'share_alike' end,
           case when (coalesce(k.audience, 'public') <> 'public') <> `+factOwnOnly+` then 'audience' end,
           case when (coalesce(k.display_class, 'open') <> 'open') <> `+factConsumerOnly+` then 'display_class' end,
           case when (k.hold_reason is not null) <> (`+factHold+` is not null) then 'hold' end,
           case when (k.origin_restriction is not null) <> `+factOrigin+` then 'origin_restriction' end,
           case when k.terms_gate is distinct from `+factTextOf("display,terms_gate")+` then 'terms_gate' end,
           case when `+factTextOf("topic")+` is distinct from `+sourceDomain+` then 'topic' end], null) terms
    from contract_sources s
    join source_register g on g.source_id = s.register_id
    join public.source_facts x on x.source_id = s.source_ref`+domainJoins+`
    left join lateral (select k.excluded, k.display_class, k.audience, k.terms_gate, k.hold_reason, k.origin_restriction
                         from contract_source_rules k where s.source_ref ~ k.pattern order by k.priority limit 1) k on true
   where not coalesce(k.excluded, false)) d
 where d.terms <> '{}'
 order by d.source_ref`)

// sourcesRead is the attribution of the families $1: the publisher, the
// attribution text, the licence (its name, its link: the licence text's,
// the known licence's, the one terms link every family under it shares, or
// a register row's) and whether it is share-alike.
var sourcesRead = named("api_sources", `
with `+sourceRows+`
select s.source_ref, s.domain, s.publisher_name, s.attribution_text, s.licence_code,
       coalesce(`+licenceURL("s.licence_code")+`, s.fact_licence_url),
       s.share_alike_offer_url is not null, s.share_alike_offer_url, s.terms_page
from src s
where s.source_ref = any((select $1::text[])::text[]) and s.publisher_name is not null and s.licence_code is not null
order by s.source_ref`, "text[]")

// termsTexts are the texts of the terms gates $1, every language.
var termsTexts = named("api_terms_texts", `
select t.terms_gate, t.terms_id, t.terms_version, t.effective_on, x.lang, x.binding, x.heading, x.body, x.terms_url, t.provider_terms_url
from source_terms t
join source_terms_texts x on x.terms_gate = t.terms_gate
where t.terms_gate = any((select $1::text[])::text[])
order by t.terms_gate, x.binding desc, x.lang`, "text[]")

// registerProbeRead is the probe of the rows the register is read from
// (registerProbe).
var registerProbeRead = named("api_register_probe", `select `+registerProbe)

// registerKept is the last register read and the probe it was read under.
type registerKept struct {
	mu    sync.Mutex
	probe string
	at    time.Time
	items []access.Terms
	// unstated are the families of items nothing but the last pattern gave a
	// domain; nil before the first read.
	unstated []string
	// said is when the sources' differences were last read (sayDifferences).
	said time.Time
	// kinds are the kinds of rows of each family (readRowKinds), nil before
	// their first read, kindsAt when they were read and kindsProbe the probe
	// that called for it.
	kinds      map[string][]string
	kindsProbe string
	kindsAt    time.Time
}

// readRegister reads the terms of every source and how it is answered, once a
// second (db.register_snapshot_ttl) in the background: the probe of the rows
// they are read from (docs/perf/sql-plans.md) decides first. While it stays and
// the last read is younger than db.reference_versions_ttl the last read is the
// answer; one that moved is followed at once, whatever moves it and however
// often, for every hold is among them. The kinds of rows each source has cost
// more than all of it and hold nothing back: refreshRowKinds reads them, but
// for the first read and where no keeper does (db.register_snapshot_ttl 0).
func (s *Store) readRegister(ctx context.Context) ([]access.Terms, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]access.Terms, error) {
		var probe string
		if err := scanOne(run(ctx, tx, registerProbeRead))(&probe); err != nil {
			return nil, err
		}
		at := s.nowFn()
		k := &s.regKept
		k.mu.Lock()
		if k.items != nil && k.probe == probe && at.Sub(k.at) < s.refs.ttl {
			items := slices.Clone(k.items)
			k.mu.Unlock()
			return items, nil
		}
		changed, before, kinds := k.probe != probe, k.unstated, k.kinds != nil && s.reg.ttl > 0
		k.mu.Unlock()
		items, unstated, err := s.readRegisterRows(ctx, tx)
		if err != nil {
			return nil, err
		}
		if !kinds {
			if err := s.readRowKinds(ctx, tx, probe, at); err != nil {
				return nil, err
			}
		}
		s.regKept.putKinds(items)
		if err := s.readAnswers(ctx, tx, items, changed); err != nil {
			return nil, err
		}
		if changed {
			s.sayUnstated(unstated, before)
		}
		s.regRead.Store(true)
		k.mu.Lock()
		k.probe, k.at, k.items, k.unstated = probe, at, slices.Clone(items), unstated
		k.mu.Unlock()
		return items, nil
	})
}

// putKinds puts the kinds of rows last read into items.
func (k *registerKept) putKinds(items []access.Terms) {
	k.mu.Lock()
	defer k.mu.Unlock()
	for i := range items {
		items[i].Rows = slices.Clone(k.kinds[items[i].Family])
	}
}

// refreshRowKinds is the keeper's read of the kinds of rows, apart from the
// one the answers wait for: when the register moved, but no more than once in
// db.register_gather while it keeps moving, and every db.reference_versions_ttl.
// Kinds that changed have the register read again at the keeper's next step.
// Then what only the log is told is read (sayDifferences).
func (s *Store) refreshRowKinds(ctx context.Context) error {
	k, at := &s.regKept, s.nowFn()
	k.mu.Lock()
	probe, before := k.probe, k.kinds
	due := before != nil && !s.refs.stillRead(k.kindsProbe == probe, at.Sub(k.kindsAt))
	k.mu.Unlock()
	if due {
		ctx, cancel := context.WithTimeout(ctx, max(s.reg.limit, time.Second))
		defer cancel()
		if err := s.Read(onStatus(ctx), func(ctx context.Context, tx pgx.Tx) error { return s.readRowKinds(ctx, tx, probe, at) }); err != nil {
			s.rowsUnread.Store(true)
			return err
		}
		k.mu.Lock()
		if !maps.EqualFunc(before, k.kinds, slices.Equal) {
			k.at = time.Time{}
		}
		k.mu.Unlock()
	}
	s.sayDifferences(onStatus(ctx))
	return nil
}

// sayUnstated counts, once for each version of the register, the families
// nothing but the last pattern gave a domain, and names those that were not
// among them before. The first read of a process has no before (nil) and
// names none: most of them are sources of the last pattern's own domain.
func (s *Store) sayUnstated(unstated, before []string) {
	joined := []string{}
	if before != nil {
		joined = slices.DeleteFunc(slices.Clone(unstated), func(f string) bool { return slices.Contains(before, f) })
	}
	if len(unstated) > 0 {
		s.log.Warn("store: sources are answered under the domain of the last pattern, which every key matches: their facts state no topic that is a domain and no other contract_source_domains pattern matches their key; new are those not among them at the register read before",
			slog.Int("count", len(unstated)), slog.Any("new", joined))
	}
}

// readRegisterRows reads every published family's licence terms and
// envelope (registerRead), and which of them nothing but the last pattern
// gave a domain (never nil without an error).
func (s *Store) readRegisterRows(ctx context.Context, tx pgx.Tx) ([]access.Terms, []string, error) {
	unstated := []string{}
	// A failed query surfaces through CollectRows (pgx returns it from
	// rows.Err as well).
	rows, _ := run(ctx, tx, registerRead)
	items, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (access.Terms, error) {
		var (
			t       access.Terms
			classes []string
			domain  *string
			byLast  bool
		)
		var audience string
		err := r.Scan(&t.Family, &domain, &classes, &t.AcceptanceRequired, &t.Version, &audience, &t.HoldReason, &byLast)
		t.Domain = textOf(domain)
		if err == nil {
			s.warnNoDomain(registerRead.Name, t.Family, t.Domain)
		}
		if byLast {
			unstated = append(unstated, t.Family)
		}
		t.Audience = access.Audience(audience)
		for _, c := range classes {
			t.UseClasses = append(t.UseClasses, access.UseClass(c))
		}
		return t, err
	})
	if err != nil {
		return nil, nil, err
	}
	return items, unstated, nil
}

// sayDifferences logs the sources whose facts and register row state different
// terms (registerDiffers), at most once in db.reference_versions_ttl after the
// register was read anew: no answer waits for it. One that fails is logged and
// made again after the next new read.
func (s *Store) sayDifferences(ctx context.Context) {
	k, now := &s.regKept, s.nowFn()
	k.mu.Lock()
	due := k.said.IsZero() || !k.said.After(k.at) && now.Sub(k.said) >= s.refs.ttl
	if due {
		k.said = now
	}
	k.mu.Unlock()
	if !due {
		return
	}
	err := s.Read(ctx, s.readDifferences)
	if err != nil {
		s.log.Warn("store: whether the sources' facts and their register rows state the same terms was not read", "err", err)
	}
}

func (s *Store) readDifferences(ctx context.Context, tx pgx.Tx) error {
	rows, _ := run(ctx, tx, registerDiffers)
	var (
		family string
		terms  []string
	)
	_, err := pgx.ForEachRow(rows, []any{&family, &terms}, func() error {
		s.log.Warn("store: a source's own facts and its register row state different terms: its facts decide its use classes, its topic its domain unless it is no domain or its key names a part of it, and of every other term the stricter one is applied",
			slog.String("family", family), slog.Any("terms", terms))
		return nil
	})
	return err
}

// Sources reads the attribution of the given families only: the allowed set
// is applied inside the read, so a family outside it is never read (SEC-031).
func (s *Store) Sources(ctx context.Context, allowed []string) ([]access.Source, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]access.Source, error) {
		// A failed query surfaces through CollectRows (pgx returns it from
		// rows.Err as well).
		rows, _ := run(ctx, tx, sourcesRead, allowed)
		return pgx.CollectRows(rows, func(r pgx.CollectableRow) (access.Source, error) {
			var (
				v                         access.Source
				link, domain, attribution *string
			)
			err := r.Scan(&v.Family, &domain, &v.Publisher, &attribution, &v.Licence, &link, &v.ShareAlike, &v.ShareAlikeOffer, &v.TermsURL)
			v.LicenceURL, v.Domain, v.AttributionText = textOf(link), textOf(domain), textOf(attribution)
			if err == nil {
				s.warnGaps(sourcesRead.Name, v)
			}
			return v, err
		})
	})
}

// TermsTexts reads the texts of the given terms gates, every language, from
// the read contract's terms: the text a gated answer returns verbatim. The
// rows the licence envelope permits a key are read, as everywhere.
func (s *Store) TermsTexts(ctx context.Context, gates []string) ([]access.TermsText, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]access.TermsText, error) {
		rows, _ := run(ctx, tx, termsTexts, gates)
		return pgx.CollectRows(rows, func(r pgx.CollectableRow) (access.TermsText, error) {
			var v access.TermsText
			err := r.Scan(&v.Gate, &v.ID, &v.Version, &v.EffectiveOn, &v.Lang, &v.Binding, &v.Heading, &v.Body, &v.URL, &v.ProviderURL)
			return v, err
		})
	})
}
