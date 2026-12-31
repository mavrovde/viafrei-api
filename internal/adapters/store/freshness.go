package store

import (
	"context"
	"maps"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
)

// referenceVersions reads, in one statement, one row (kind r) carrying the
// register fingerprint: a digest of every row the licence gate, the
// attribution and the notes of an answer are read from, and of each source's
// own facts, which hold its rows back inside a read (openFamilies); one row
// (kind l) carrying the fingerprint of the road lamp's reference rows: which
// families cover each state's traffic messages, and each junction's state; and one row
// (kind u) carrying the fingerprint of the curated rule rows, every topic and
// every rule; and one row a source (kind h) with what its terms permit
// (takenBack). The register and the reference rows are small tables, never an
// observation, so they are read whole: about 200 ms on prod (2026-11-25), so
// the versions read reads them only when one of the tables they are read
// from has a changed row (referenceProbe) or the last read is
// db.reference_versions_ttl old.
var referenceVersions = named("api_reference_versions", `
with `+sourceCTE(srcFreshness)+`,
lic as (`+licenceRows+`)
select 'r', '', md5(concat_ws('|',
  (select string_agg(t::text, ',' order by t::text) from (
     select row(s.source_ref, s.domain, s.source_ref, s.licence_code, s.attribution_text, s.changes_statement, s.terms_url,
                s.share_alike_offer_url, s.acceptance_required, s.use_classes, s.freshness_target_s, s.stale_after_s,
                s.review_signed_on, s.register_version, s.display_class, s.audience, s.terms_gate, s.hold_reason,
                s.origin_restriction) t from src s) t),
  (select string_agg(t::text, ',' order by t::text) from (`+sourceNotes+`) t),
  (select string_agg(t::text, ',' order by t::text) from (
     select row(l.licence_code, l.licence_name, l.licence_url, l.licence_category, l.share_alike, l.attribution_required) t from lic l) t),
  (select string_agg(t::text, ',' order by t::text) from (`+publisherRows+`) t),
  `+factsDigest+`))
union all
select 'h', s.source_ref, concat_ws(',', array_to_string(s.use_classes, ','), case when s.audience = 'public' then 'public' end,
       case when s.hold_reason is null and s.display_class <> 'withhold' then 'shown' end,
       case when s.acceptance_required then 'terms ' || coalesce(s.terms_gate, s.register_version::text, '') else 'free' end,
       case when s.origin_restriction is null and not `+factOrigin+` then 'anywhere' end)
  from src s left join public.source_facts x on x.source_id = s.source_ref
union all
select 'l', '', md5(concat_ws('|',
  (select string_agg(t::text, ',' order by t::text) from (
     select row(m.state_code, m.source_ref, m.coverage_role, m.current_only, m.measured_on, 'open'::text, 'public'::text) t
     from message_coverage_sources m) t),
  `+junctionLandInputs+`))
union all
select 'u', '', md5(concat_ws('|',
  (select string_agg(t::text, ',' order by t::text) from (
     select row(t.topic_code, t.title_de, t.reviewed_on, t.title_en, 'viafrei_rules'::text, array['viafrei_rules'::text], 'open'::text, 'public'::text) t
     from driving_rule_topics t) t),
  (select string_agg(t::text, ',' order by t::text) from (
     select row(f.fact_key, f.topic_code, f.position, f.body_de, f.source_name, f.body_en, f.source_url, f.source_note_de,
                f.source_note_en, f.to_verify_de, f.to_verify_en, f.reviewed_on, f.headline, 'viafrei_rules'::text,
                array['viafrei_rules'::text], 'open'::text, 'public'::text) t
     from driving_rule_facts f) t)))`)

// rowVersions is a digest of the row versions (ctid and xmin: a row written
// anew has another, the columns are never read) of the table t: how many
// there are and the sum of their hashes, which needs neither their text nor
// their order (#566: the probe is asked several times a second).
func rowVersions(t string) string {
	return `(select count(*)::text || ':' || coalesce(sum(hash_record_extended(row(t.ctid, t.xmin), 0)), 0)::text from ` + t + ` t)`
}

// registerProbe is a digest of the row versions of every table the source
// families of the register are read from (sourceCTE: the feed catalogue, the
// registered sources, the register and the source rules), of the sources'
// own facts (factsVersions) and of the definitions of the views
// in between (their rewrite rows: a view replaced has a new one), so a
// register read that would read the same rows is not run again.
var registerProbe = `md5(concat_ws('|',
  ` + rowVersions("feed_catalog") + `,
  ` + rowVersions("ingestor.sources") + `,
  ` + rowVersions("source_register") + `,
  ` + rowVersions("source_rules") + `,
  ` + factsVersions + `,
  (select string_agg(c.relname || ':' || r.xmin::text, ',' order by c.relname, r.oid)
     from pg_rewrite r join pg_class c on c.oid = r.ev_class join pg_namespace n on n.oid = c.relnamespace
    where n.nspname = 'public' and c.relname = any(array['contract_sources', 'registered_sources', 'contract_source_rules', 'contract_source_domains']))))`

// referenceProbe is the probe of the rows referenceVersions reads: the
// register's (registerProbe), the row versions of the notes, the licence
// texts, the coverage of traffic messages and the curated rules, and each
// family's interval, which the register's freshness target is derived from.
// A row that changes changes the probe, so the reference fingerprints are
// read again; a row rewritten unchanged (a vacuum full, an update to the
// same values) only reads them once more. The location code list and the
// gazetteer the junctions' states are derived from are not probed, too
// large to probe on every versions read (11 000 rows): a reload of them
// reaches the lamp's fingerprint within db.reference_versions_ttl. The
// intervals are put together in the order of the families' bytes, whatever
// order the status rows are read in.
var referenceProbe = `md5(concat_ws('|', ` + registerProbe + `,
  ` + rowVersions("source_register_notes") + `,
  ` + rowVersions("licence_texts") + `,
  ` + rowVersions("message_coverage_sources") + `,
  ` + rowVersions("driving_rule_topics") + `,
  ` + rowVersions("driving_rule_facts") + `,
  (select string_agg(f.source_ref || '=' || coalesce(f.confirm_interval_s::text, ''), ',' order by f.source_ref collate "C") from fresh f)))`

// statusShape is, over the feed status as f (freshnessRows) grouped by
// family, how many status rows the family has and the interval of its own
// (count@seconds): the interval api_provenance_fresh reads (the largest of
// the family's own status rows), empty for a family read from another's row
// (statusOf).
const statusShape = `count(*)::text || '@' || coalesce(max(case when f.own then f.confirm_interval_s end)::text, '')`

// freshnessVersions reads, in one statement, a row per source family with its
// version (kind f, familyVersion), with the version of its newest
// confirmation (kind c, confirmationVersion) and with the shape of its status
// (kind s, statusShape), and one row (kind p) carrying
// the probe of the reference rows (referenceProbe). It reads the feed status
// and the row versions of small tables only: the versions read the cache
// waits for every cache.versions_ttl (2.5 s).
var freshnessVersions = named("api_freshness_versions", `
with fresh as (`+freshnessRows+`)
select 'f', f.source_ref::text, `+familyVersion+` from fresh f
union all
select 'c', f.source_ref::text, `+confirmationVersion+` from fresh f
union all
select 's', f.source_ref::text, `+statusShape+` from fresh f group by f.source_ref
union all
select 'p', '', `+referenceProbe)

// junctionLandInputs fingerprints what each junction's state is derived
// from, not the derived states: contract_junction_land gives a junction the
// Land of the nearest municipality of the BKG gazetteer within 20 km, so the
// junctions (their key and position) and those municipalities (their id,
// Land and position) decide every junction's state, and the fingerprint
// moves whenever any of them does (a state that stays put may move it too:
// a cached lamp then ends early, never late). Deriving every motorway
// junction's state on each read was a nearest-neighbour search per junction,
// about 3 000 of them: 230 ms of a versions read the cache waits for once a
// second (cache.versions_ttl), before every answer.
const junctionLandInputs = `(select md5(string_agg(t.cid || ':' || t.tabcd || ':' || t.lcd || '@' || md5(st_asbinary(t.geom)), ',' order by t.cid, t.tabcd, t.lcd))
     from tmc_locations t
     where t.cid = 58 and t.tabcd = 1 and t.tcd = 1 and t.road_number ~ '^A[1-9][0-9]{0,2}$' and t.geom is not null and t.name is not null),
  (select md5(string_agg(g.id::text || '=' || left(g.admin_code, 2) || '@' || md5(st_asbinary(g.geom)), ',' order by g.id))
     from gazetteer_places g
     where g.closed_at is null and g.source_id = 'bkg_gvisys' and g.kind = 'city' and g.admin_code ~ '^[0-9]{8}$' and g.geom is not null)`

// statusOf are the families whose freshness is the status row of the
// extract they are loaded from, as (family, status row): the OpenStreetMap
// places of interest (the car parks around a position among them) are the
// POI extract's.
const statusOf = `(values ('osm', 'osm_pois'))`

// confirmedLast is the order of the status rows x of one key by which the
// first is the source's status. The platform's status view
// (control.data_status) has a row per key and ledger: a source that moves
// from one loader to another keeps the row of the loader it left, which is
// confirmed no more. The row confirmed last is the source's status, its
// interval and its pause among it; a row never confirmed is the status only
// of a key that has no other. Every statement reads the view by this order,
// through feedStatus or feedStatusOf (TestOneStatusPerKey).
const confirmedLast = `x.held_since desc nulls last, x.last_changed_at desc nulls last, x.ledger`

// feedStatus is the status of every key (confirmedLast), one row a key, as a
// table. The keys are sorted by their bytes, which is a third of the time
// their language's order takes.
const feedStatus = `(select distinct on (x.key) x.key, x.last_changed_at, x.held_since, x.cadence_s, x.paused
          from (select s.key collate "C" as key, s.ledger, s.last_changed_at, s.held_since, s.cadence_s, s.paused from control.data_status s) x
         order by x.key, ` + confirmedLast + `)`

// feedStatusOf is the status of one key (confirmedLast), an expression, as a
// table of one row or none.
func feedStatusOf(key string) string {
	return `(select x.key, x.last_changed_at, x.held_since, x.cadence_s, x.paused from control.data_status x where x.key = ` + key + ` order by ` + confirmedLast + ` limit 1)`
}

// feedCadence is the interval (seconds) of the status of one key, as a
// value.
func feedCadence(key string) string {
	return `(select v.cadence_s from ` + feedStatusOf(key) + ` v)`
}

// freshnessRows are each family's feed status (feedStatus) whose source rule does not exclude it: the
// instant its data last changed and its version, its last confirmation,
// the interval and whether its updates are paused.
// A family's rule is the first matching one by priority (the priorities are
// distinct): it excludes the family when an excluding rule matches and no
// rule before it does, so each key is matched against the excluding rules
// first and against the others only then (one rule of six excludes:
// 304 keys took 10.9 ms matched against all six, 3.9 ms so, on prod
// 2026-11-25).
// A family the platform keeps no status row of its own for reads the row
// of the extract it is loaded from (statusOf).
// It ends in its where clause: provenanceFreshRead appends "and d.key = any(...)"
// to it, so a change that ends it otherwise breaks that statement.
const freshnessRows = `select d.key source_ref, d.last_changed_at data_as_of,
       coalesce(extract(epoch from d.last_changed_at)::bigint::text, '0') freshness_version,
       d.held_since confirmed_at, d.cadence_s confirm_interval_s, d.paused updates_paused, d.own
  from (select x.key, x.last_changed_at, x.held_since, x.cadence_s, x.paused, true own from ` + feedStatus + ` x
        union all
        select a.family, x.last_changed_at, x.held_since, x.cadence_s, x.paused, false
          from ` + statusOf + ` a(family, status)
          join ` + feedStatus + ` x on x.key = a.status
         where not exists (select from control.data_status y where y.key = a.family)) d
 where not exists (select from contract_source_rules k where k.excluded and d.key ~ k.pattern
                      and not exists (select from contract_source_rules j where j.priority < k.priority and d.key ~ j.pattern))`

// sourceNotes are the register notes of every family its rule does not
// exclude, as rows (family, kind, language, text); those its own facts state
// (notesRows) are in factsDigest.
const sourceNotes = `select row(s.source_ref, n.note_kind, n.lang, n.body) t
  from contract_sources s
  join source_register_notes n on n.source_id = s.register_id
 where not coalesce((select k.excluded from contract_source_rules k where s.source_ref ~ k.pattern order by k.priority limit 1), false)`

// publisherRows are the publisher of every family its rule does not
// exclude, as rows (family, name, website).
const publisherRows = `select row(s.source_ref, s.publisher_name, coalesce(g.source_url, s.terms_url)) t
  from contract_sources s
  left join source_register g on g.source_id = s.register_id
 where s.publisher_name is not null
   and not coalesce((select k.excluded from contract_source_rules k where s.source_ref ~ k.pattern order by k.priority limit 1), false)`

// licenceRows are every licence a published family names or a licence text
// holds, with its link, category, share-alike and attribution, over src.
var licenceRows = `select l.code licence_code, l.code licence_name, ` + licenceURL("l.code") + ` licence_url,
       case when l.code ~* '(CC0|Creative Commons Zero|zero-2-0|Datenlizenz Deutschland – Zero)' then 'public_domain'
            when l.code ~* '(BY-SA|ODbL|Open Database License)' then 'share_alike'
            when l.code ~* '(CC BY|Namensnennung|by-2-0|GeoNutzV)' then 'attribution'
            else 'terms' end licence_category,
       l.code ~* '(BY-SA|ODbL|Open Database License)' share_alike,
       not l.code ~* '(CC0|Creative Commons Zero|zero-2-0|Datenlizenz Deutschland – Zero)' attribution_required
  from (select s.licence_code code from src s where s.licence_code is not null union select t.licence_label from licence_texts t) l`

// confirmationVersion is the version of a family's newest confirmation, over
// the feed status as f (freshnessRows): the instant, the interval and whether its
// updates are paused. The road lamp judges a family's sight by them, so a
// confirmation that recovers a family, or a changed interval, ends a cached
// lamp; a confirmation lapsing with the clock alone is an instant the answer
// notes instead. Kept apart from familyVersion, so an answer that does not
// judge confirmations is not ended by every one.
const confirmationVersion = `coalesce(extract(epoch from f.confirmed_at)::text, '') || '@' || coalesce(f.confirm_interval_s::text, '') || '@' || f.updates_paused::text`

// familyVersion is the version of a family's data that the HTTP cache
// compares and an ETag is built from, over the status row as f (freshnessRows):
// the freshness version AND the instant of the data's last change
// (data_as_of). An answer renders Last-Modified from data_as_of, so a moved
// data_as_of must end a cached answer even when the freshness version
// stayed the same (a source clock that was wrong and is corrected, say).
// It does not move with a confirmation: an answer dates its freshness entry
// at the later of the change and the newest confirmation
// (provenance.Family.KnownCurrent), and a cached answer that states a family
// stale is also ended by that family's next confirmation (its
// confirmationVersion), while a fresh one ends when it turns stale.
// Empty when the family has published nothing; Provenance reads the same
// expression, so an answer is tagged with the version this read compares.
const familyVersion = `coalesce(f.freshness_version || '@' || coalesce(extract(epoch from f.data_as_of)::text, ''), '')`

// references is the last read of the reference fingerprints
// (referenceVersions): the probe it was read under and when it was read.
type references struct {
	ttl time.Duration
	// gather is the least time between two reads of the kinds of rows while
	// the register's probe moves (db.register_gather, stillRead).
	gather time.Duration

	mu       sync.Mutex
	read     bool
	probe    string
	at       time.Time
	register string
	permits  map[string]string
	lamp     string
	rules    string

	// seenProbe is the probe of the newest versions read, seenAt when that
	// read began and seenBy when it had answered, whether or not the
	// fingerprints were read after it. It is empty after two reads at one
	// time found different ones, until the next: which snapshot is the newer
	// one is not known.
	seenProbe      string
	seenAt, seenBy time.Time
}

// stillRead reports whether the last read of the kinds of rows, made age ago,
// still answers. While the register's probe is the same it does for ttl. After
// one that moved they are read at once when the last read is gather old, else
// when it is: a loader that writes hundreds of sources one by one moves the
// probe at each. What may hold a source back is never gathered.
func (r *references) stillRead(same bool, age time.Duration) bool {
	return age < r.ttl && (same || age < r.gather)
}

// hasRead reports whether the fingerprints were read once.
func (r *references) hasRead() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.read
}

// see notes the probe a versions read found that began at at, before it
// waited for anything, and answered at by, before the fingerprints it may
// still fail to read.
func (r *references) see(probe string, at, by time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	switch {
	case probe == r.seenProbe:
	case at.After(r.seenBy):
		r.seenProbe = probe
	default:
		r.seenProbe = ""
	}
	if at.After(r.seenAt) {
		r.seenAt = at
	}
	if by.After(r.seenBy) {
		r.seenBy = by
	}
}

// confirmed is the probe of the newest versions read, empty when that read
// began more than within before now, there was none, or it is not known.
func (r *references) confirmed(now time.Time, within time.Duration) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.seenAt.IsZero() || now.Sub(r.seenAt) > within {
		return ""
	}
	return r.seenProbe
}

// ReferenceVersions reports how long the reference fingerprints are kept
// while their probe stays (db.reference_versions_ttl).
func (s *Store) ReferenceVersions() time.Duration { return s.refs.ttl }

// FreshnessVersions reads the freshness version and the confirmation version
// of every source family, the register fingerprint and the lamp's and the
// rules' reference fingerprints, in one snapshot. The family rows are read
// every time, from the feed status, a small table; the fingerprints, an
// aggregate over every register row, are read again in the same snapshot
// only when the probe of the rows they are read from moved or the last read
// is db.reference_versions_ttl old, and are the last read's otherwise
// (Performance-and-Caching). It runs on the status reads' own connections
// (onStatus, db.status_pool_max).
//
// Its register fingerprint is the one the register and the attribution that
// answer are as new as (registerMoved).
func (s *Store) FreshnessVersions(ctx context.Context) (provenance.Versions, error) {
	r, err := s.readFreshnessVersions(ctx)
	if err == nil {
		r.vs.Register = s.registerMoved(ctx, r.vs.Register, r.permits)
	}
	return r.vs, err
}

// versionsRead is one read of the versions and of what the terms of each
// source permit.
type versionsRead struct {
	vs      provenance.Versions
	permits map[string]string
}

func (s *Store) readFreshnessVersions(ctx context.Context) (versionsRead, error) {
	// Before any wait for a connection or a slot: the read is never taken for
	// newer than its snapshot.
	began := s.nowFn()
	return ReadValue(onStatus(ctx), s, func(ctx context.Context, tx pgx.Tx) (versionsRead, error) {
		// Built inside the read and handed back only to a caller still
		// waiting: nothing the caller holds is written past its deadline.
		out := provenance.Versions{Families: map[string]string{}, Confirmations: map[string]string{}, Statuses: map[string]string{}}
		var kind, family, version, probe string
		// A failed query surfaces through ForEachRow.
		rows, _ := run(ctx, tx, freshnessVersions)
		_, err := pgx.ForEachRow(rows, []any{&kind, &family, &version}, func() error {
			switch kind {
			case "p":
				probe = version
			case "f":
				out.Families[family] = version
			case "s":
				out.Statuses[family] = version
			default:
				out.Confirmations[family] = version
			}
			return nil
		})
		if err != nil {
			return versionsRead{vs: out}, err
		}
		at := s.nowFn()
		s.refs.see(probe, began, at)
		s.cells.noteVersions(maps.Clone(out.Families))
		// The data status as of this read answers the reads of no answer
		// for db.provenance_status_ttl (freshHeld.latest).
		s.freshHeld.noteVersions(out, at)
		r := &s.refs
		r.mu.Lock()
		kept := r.read && r.probe == probe && at.Sub(r.at) < r.ttl
		out.Register, out.LampReference, out.RulesReference = r.register, r.lamp, r.rules
		permits := r.permits
		r.mu.Unlock()
		if kept {
			return versionsRead{out, permits}, nil
		}
		permits = map[string]string{}
		rows, _ = run(ctx, tx, referenceVersions)
		_, err = pgx.ForEachRow(rows, []any{&kind, &family, &version}, func() error {
			switch kind {
			case "r":
				out.Register = version
			case "h":
				permits[family] += version + ","
			case "l":
				out.LampReference = version
			default:
				out.RulesReference = version
			}
			return nil
		})
		if err != nil {
			return versionsRead{vs: out}, err
		}
		r.mu.Lock()
		r.read, r.probe, r.at, r.register, r.permits, r.lamp, r.rules = true, probe, at, out.Register, permits, out.LampReference, out.RulesReference
		r.mu.Unlock()
		return versionsRead{out, permits}, nil
	})
}
