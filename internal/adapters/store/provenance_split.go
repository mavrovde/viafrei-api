package store

import (
	"context"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
)

// The provenance read in two halves (db.provenance_snapshot_ttl): the
// attribution of every family in a language, read from the register's rows
// only and kept for the snapshot's lifetime, and the data status of the
// families an answer credits, read on every read. Together they answer the
// rows of provenanceRead and provenanceAllRead: the register's half is what
// those statements read from the register, the status half what they read
// from the data status (TestTheSplitProvenanceReadAnswersAsTheOneStatement).
// The register's half was most of the one statement's time, and its rows
// change only with the register.

// provenanceStaticRead is every published family's attribution with its
// register's cadence and its notes in $1: provenanceRows' register half,
// without the data status.
var provenanceStaticRead = named("api_provenance_static", `
with `+sourceCTE(srcAttribution)+`
select s.source_ref, s.domain, s.publisher_name, s.attribution_text, s.licence_code, coalesce(`+licenceURL("s.licence_code")+`, s.fact_licence_url),
       s.share_alike_offer_url is not null, s.share_alike_offer_url, s.terms_page, s.website, s.register_cadence_s,
       `+noteArrays("$1::text")+`
from src s
where s.publisher_name is not null and s.licence_code is not null
order by s.source_ref`, "text")

// provenanceFreshRead is the data status of each family of $1, one row per
// family (one without a status has a row of nulls), as
// provenanceRows reads it: the status interval the stale bound falls back
// to, the instant the data last changed, the last confirmation and the
// family's version and its confirmation's version (freshnessVersions', ” for
// a family without a status row), the versions freshHeld keeps it under.
var provenanceFreshRead = named("api_provenance_fresh", `
with fresh as (`+freshnessRows+`
   and d.key = any((select $1::text[])::text[]))
select k.ref, case when f.own then f.confirm_interval_s end,
       f.data_as_of, f.confirmed_at, `+familyVersion+`, coalesce(`+confirmationVersion+`, '')
from unnest((select $1::text[])::text[]) k(ref)
left join fresh f on f.source_ref = k.ref`, "text[]")

// provenanceStaticProbeRead is the probe of every row provenanceStaticRead
// is read from: the register's (registerProbe: the catalogue of families, the
// registered sources, the register and the views in between) and the row
// versions of the notes and of the licence texts. A row that changes
// changes the probe; the rows read are those tables' alone, so while the
// probe stays a read of the register half answers the same rows.
var provenanceStaticProbeRead = named("api_provenance_static_probe", `select md5(concat_ws('|', `+registerProbe+`,
  `+rowVersions("source_register_notes")+`,
  `+rowVersions("licence_texts")+`))`)

// staticKept is the last register half read of a language and the probe it
// was read under.
type staticKept struct {
	probe string
	at    time.Time
	items []staticFamily
}

// staticFamily is a family's row of provenanceStaticRead: its provenance
// without the data status, and the register's cadence.
type staticFamily struct {
	fam     provenance.Family
	cadence *int64
}

// freshRow is a row of provenanceFreshRead.
type freshRow struct {
	cadence      *int64
	asOf, readAt *time.Time
	version      string
	// confirmation is the version of the family's newest confirmation.
	confirmation string
}

// provenanceSnapshots are the register halves of the provenance read, one
// snapshot per language asked. The languages are the ones the HTTP layer
// accepts (features.Languages) and the instance's own, so the map stays that
// small. KeepProvenance renews every language asked every ttl, off the
// request path; a request answers from its language's snapshot while it is
// younger than staleFor, and reads it itself only on the language's first
// ask or once the renewals have failed for staleFor.
type provenanceSnapshots struct {
	ttl, staleFor time.Duration
	limit         time.Duration // of one read (snapshot.limit)

	mu     sync.Mutex
	byLang map[string]*snapshot[staticFamily]
	// kept is the last read of each language and its probe
	// (readProvenanceStatic).
	kept map[string]staticKept
}

// keptOf is the last read of lang while it still answers at at under probe
// (references.stillRead).
func (p *provenanceSnapshots) keptOf(lang, probe string, at time.Time, stillRead func(same bool, age time.Duration) bool) ([]staticFamily, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	k, ok := p.kept[lang]
	if !ok || !stillRead(k.probe == probe, at.Sub(k.at)) {
		return nil, false
	}
	return slices.Clone(k.items), true
}

// keep records items as the read of lang under probe at at.
func (p *provenanceSnapshots) keep(lang, probe string, at time.Time, items []staticFamily) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.kept == nil {
		p.kept = map[string]staticKept{}
	}
	p.kept[lang] = staticKept{probe: probe, at: at, items: slices.Clone(items)}
}

// of is the snapshot of lang, made on its first ask.
func (p *provenanceSnapshots) of(lang string) *snapshot[staticFamily] {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.byLang == nil {
		p.byLang = map[string]*snapshot[staticFamily]{}
	}
	sn, ok := p.byLang[lang]
	if !ok {
		sn = &snapshot[staticFamily]{ttl: p.ttl, staleFor: p.staleFor, limit: p.limit}
		p.byLang[lang] = sn
	}
	return sn
}

// filled reports whether every language asked so far was read.
func (p *provenanceSnapshots) filled() bool {
	for _, sn := range p.asked() {
		if !sn.hasItems() {
			return false
		}
	}
	return true
}

// asked is the snapshot of every language asked so far, by language.
func (p *provenanceSnapshots) asked() map[string]*snapshot[staticFamily] {
	p.mu.Lock()
	defer p.mu.Unlock()
	return maps.Clone(p.byLang)
}

// ProvenanceSnapshot reports how often the attribution half of a provenance
// read is read again off the request path (db.provenance_snapshot_ttl) and
// how long a read of it answers at most (db.provenance_stale_for); ttl 0
// reads the whole provenance in one statement every time.
func (s *Store) ProvenanceSnapshot() (ttl, staleFor time.Duration) {
	return s.provSnap.ttl, s.provSnap.staleFor
}

// ProvenanceStatus reports how long one read of a family set's data status
// answers the provenance reads and the roads' sources of the same set
// (db.provenance_status_ttl); 0 reads it every time.
func (s *Store) ProvenanceStatus() time.Duration { return s.freshHeld.ttl }

// KeepProvenance reads the attribution half of every language asked so far
// again every db.provenance_snapshot_ttl until ctx ends, so no request
// waits for that read: an inline renewal held every request of a language
// for the length of the read once a ttl, and under load released them
// together into the admission queue, which refused their next read after
// they had already been served once. A failed read is logged at warn; the
// snapshot answers until it is db.provenance_stale_for old. A no-op with
// the one statement (ttl 0).
func (s *Store) KeepProvenance(ctx context.Context) {
	if s.provSnap.ttl <= 0 {
		return
	}
	keepEvery(ctx, s.provSnap.ttl, s.renewProvenance, s.log, "store: the background provenance read failed; the snapshot answers until it is db.provenance_stale_for old")
}

// renewProvenance reads the attribution half of every language asked again,
// each unless a read of it is in progress; the first failure is its error.
// One probe of the rows it is read from answers every language of the
// renewal (staticProbe): the languages' checks ran a probe each, two a
// renewal on prod (#339), where the second answered what the first had
// read a moment before. The renewal runs on the status reads' own
// connection (onStatus, db.status_pool_max, #339): its probe every
// db.provenance_snapshot_ttl and the attribution's own read every few
// minutes keep their plans there, where each request connection planned
// the few-minute read at its every run. The read of a language's first ask,
// or one past db.provenance_stale_for, goes there too: all wait for it.
func (s *Store) renewProvenance(ctx context.Context) error {
	var first error
	probe := &staticProbe{}
	for lang, sn := range s.provSnap.asked() {
		err := sn.refresh(ctx, s.nowFn, func(ctx context.Context) ([]staticFamily, error) {
			return s.readProvenanceStatic(onStatus(ctx), lang, probe)
		})
		if first == nil {
			first = err
		}
	}
	return first
}

// provenanceSplit answers the provenance read in lang of the families want
// holds (every family when want is nil): the register's half from the
// language's snapshot (KeepProvenance renews it), the data status half read
// now. The rows are those the one statement answers,
// in its order; a family no family of want names reads no data status.
func (s *Store) provenanceSplit(ctx context.Context, lang string, want map[string]bool) ([]provenance.Family, error) {
	statics, err := s.provSnap.of(lang).get(onStatus(ctx), s.nowFn, func(ctx context.Context) ([]staticFamily, error) {
		return s.readProvenanceStatic(ctx, lang, nil)
	})
	if err != nil {
		return nil, err
	}
	var (
		picked []staticFamily
		refs   []string
		seen   = map[string]bool{}
	)
	for _, st := range statics {
		name := st.fam.Source.Family
		if want != nil && !want[name] {
			continue
		}
		picked = append(picked, st)
		if !seen[name] {
			seen[name] = true
			refs = append(refs, name)
		}
	}
	out := []provenance.Family{}
	if len(picked) == 0 {
		return out, nil
	}
	live, err := s.readProvenanceFresh(ctx, refs)
	if err != nil {
		return nil, err
	}
	for _, st := range picked {
		for _, r := range live[st.fam.Source.Family] {
			f := st.fam
			f.Notes = slices.Clone(f.Notes)
			f.DataAsOf, f.ReadAt, f.Version = r.asOf, r.readAt, r.version
			f.StaleAfter, f.NeverStale = threshold(staleAfter(st.cadence, r.cadence))
			out = append(out, f)
		}
	}
	return out, nil
}

// wanted is families as a set.
func wanted(families []string) map[string]bool {
	out := make(map[string]bool, len(families))
	for _, f := range families {
		out[f] = true
	}
	return out
}

// staleAfter is the stale bound in seconds, as sourceCTE states it: three
// of the register's cadence, else of the data status's; nil without either.
func staleAfter(register, status *int64) *int64 {
	c := register
	if c == nil {
		c = status
	}
	if c == nil {
		return nil
	}
	v := 3 * *c
	return &v
}

// staticProbe is the probe of the register half (provenanceStaticProbeRead)
// one renewal read, shared by its languages: the first language that reads
// it keeps it, and the later ones take it, so every language's check of
// the renewal compares the same probe, read before any of their rows. A
// nil staticProbe shares nothing: the read probes for itself.
type staticProbe struct {
	mu    sync.Mutex
	read  bool
	probe string
}

// get is the probe the renewal read, and whether it read one.
func (p *staticProbe) get() (string, bool) {
	if p == nil {
		return "", false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.probe, p.read
}

// set keeps probe as the renewal's.
func (p *staticProbe) set(probe string) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.read, p.probe = true, probe
}

// readProvenanceStatic reads the register half of every family's
// provenance in lang, about 100 ms on prod (2026-12-15), which each
// instance's keeper renews every db.provenance_snapshot_ttl (2 s): the
// probe of the rows it is read from (about 1 ms; the renewal's, when
// shared holds one) decides first, and while it stays and the last read
// of lang is younger than db.reference_versions_ttl the last read is the
// answer, as a read would return the same rows (readRegister's rule). A
// probe read before the rows is never newer than them: a row that changes
// in between moves the next probe, which reads the rows again.
// It runs on the pool ctx names: the renewal's on the status connection
// (renewProvenance).
func (s *Store) readProvenanceStatic(ctx context.Context, lang string, shared *staticProbe) ([]staticFamily, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]staticFamily, error) {
		probe, ok := shared.get()
		if !ok {
			if err := scanOne(run(ctx, tx, provenanceStaticProbeRead))(&probe); err != nil {
				return nil, err
			}
			shared.set(probe)
		}
		at := s.nowFn()
		if items, ok := s.provSnap.keptOf(lang, probe, at, s.refs.stillRead); ok {
			return items, nil
		}
		items, err := readProvenanceStaticRows(ctx, tx, lang)
		if err != nil {
			return nil, err
		}
		for _, it := range items {
			s.warnGaps(provenanceStaticRead.Name, it.fam.Source)
		}
		s.provSnap.keep(lang, probe, at, items)
		return items, nil
	})
}

// readProvenanceStaticRows reads the register half of every family's
// provenance in lang (provenanceStaticRead).
func readProvenanceStaticRows(ctx context.Context, tx pgx.Tx, lang string) ([]staticFamily, error) {
	// A failed query surfaces through CollectRows.
	rows, _ := run(ctx, tx, provenanceStaticRead, lang)
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (staticFamily, error) {
		var (
			st                  staticFamily
			v                   access.Source
			kinds, texts, langs []string
			link, domain        *string
			attribution         *string
		)
		err := r.Scan(&v.Family, &domain, &v.Publisher, &attribution, &v.Licence, &link,
			&v.ShareAlike, &v.ShareAlikeOffer, &v.TermsURL, &v.SourceURL, &st.cadence, &kinds, &texts, &langs)
		v.LicenceURL, v.Domain, v.AttributionText = textOf(link), textOf(domain), textOf(attribution)
		st.fam.Source = v
		st.fam.Notes = notesOf(kinds, texts, langs)
		return st, err
	})
}

// readProvenanceFresh answers the data status of the families refs, by
// family, from the versions the request's answer is tagged with: they are
// one read of every family's status (api_freshness_versions, once per
// cache.versions_ttl), so the status is the one the tag was read with,
// never older or newer, and the database reads none for it. A read no answer
// is tagged for takes the service's newest versions read while it is younger
// than db.provenance_status_ttl (freshHeld.latest). A family the versions do
// not hold whole (fromVersions), and every family when there is no such
// read, is read or answered from its read held within that interval at the
// same versions (freshHeld). The map answered shares its rows with the held
// reads: a caller reads them and never changes them. With
// db.provenance_status_ttl 0 every family is read.
func (s *Store) readProvenanceFresh(ctx context.Context, refs []string) (map[string][]freshRow, error) {
	if s.freshHeld.ttl <= 0 {
		return s.readProvenanceFreshNow(ctx, refs)
	}
	vs, keyed := provenance.VersionsIn(ctx)
	if !keyed {
		if vs, keyed = s.freshHeld.latest(s.nowFn()); !keyed {
			return s.readProvenanceFreshNow(ctx, refs)
		}
	}
	out := map[string][]freshRow{}
	miss := fromVersions(refs, vs, out)
	if len(miss) == 0 {
		return out, nil
	}
	read, err := s.freshHeld.get(ctx, miss, vs, s.nowFn, s.readProvenanceFreshNow)
	if err != nil {
		return nil, err
	}
	for f, rows := range read {
		out[f] = rows
	}
	return out, nil
}

// readProvenanceFreshNow reads the data status of the families refs, by
// family, from storage, on the status reads' own connections (onStatus,
// db.status_pool_max).
func (s *Store) readProvenanceFreshNow(ctx context.Context, refs []string) (map[string][]freshRow, error) {
	type keyed struct {
		ref string
		row freshRow
	}
	read, err := ReadValue(onStatus(ctx), s, func(ctx context.Context, tx pgx.Tx) ([]keyed, error) {
		// A failed query surfaces through CollectRows. Each row scans into
		// its own values: a pointer scanned into again would be reused.
		rows, _ := run(ctx, tx, provenanceFreshRead, refs)
		return pgx.CollectRows(rows, func(r pgx.CollectableRow) (keyed, error) {
			var k keyed
			err := r.Scan(&k.ref, &k.row.cadence, &k.row.asOf, &k.row.readAt, &k.row.version, &k.row.confirmation)
			return k, err
		})
	})
	out := map[string][]freshRow{}
	for _, k := range read {
		out[k.ref] = append(out[k.ref], k.row)
	}
	return out, err
}

// notesOf are the notes of a family from their kinds, texts and languages, in
// order.
func notesOf(kinds, texts, langs []string) []provenance.Note {
	var out []provenance.Note
	for i := range min(len(kinds), len(texts), len(langs)) {
		out = append(out, provenance.Note{Kind: provenance.MapNoteKind(kinds[i]), Text: texts[i], Lang: langs[i]})
	}
	return out
}
