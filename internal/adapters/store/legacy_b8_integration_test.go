//go:build integration

package store

import "strings"

// The frozen view statements of the freshness and provenance reads
// (legacyReads).

func init() {
	// The junctions' part of the 'l' row fingerprints what their states are
	// derived from (junctionLandInputs), not each derived state: on purpose,
	// the derived states took the read to 0.6 to 1.5 s on prod (fault 2).
	// The reference rows (r, l, u) moved to their own read (#227), which a
	// due reference read runs; the freshness read keeps the family rows and
	// states the reference probe, the row versions of what they are read
	// from (no view states row versions: the probe is the statement's own).
	legacyReads["api_reference_versions"] = `
select 'r', '', md5(concat_ws('|',
  (select string_agg(t::text, ',' order by t::text) from contract.source t),
  (select string_agg(t::text, ',' order by t::text) from contract.source_note t),
  (select string_agg(t::text, ',' order by t::text) from contract.licence t),
  (select string_agg(t::text, ',' order by t::text) from contract.publisher t)))
union all
select 'h', s.source_ref, concat_ws(',', array_to_string(s.use_classes, ','), case when s.audience = 'public' then 'public' end,
       case when s.hold_reason is null and s.display_class <> 'withhold' then 'shown' end,
       case when s.acceptance_required then 'terms ' || coalesce(s.terms_gate, s.register_version::text, '') else 'free' end,
       case when s.origin_restriction is null and not ` + factOrigin + ` then 'anywhere' end)
  from contract.source s left join public.source_facts x on x.source_id = s.source_ref
union all
select 'l', '', md5(concat_ws('|',
  (select string_agg(t::text, ',' order by t::text) from contract.message_coverage t),
  ` + junctionLandInputs + `))
union all
select 'u', '', md5(concat_ws('|',
  (select string_agg(t::text, ',' order by t::text) from contract.rule_topic t),
  (select string_agg(t::text, ',' order by t::text) from contract.rule_statement t)))`
	// the status shape (kind s) over the frozen view: each family's rows and
	// their largest interval (the frozen view carries no own column).
	legacyReads["api_freshness_versions"] = `
with fresh as (select * from contract.source_freshness)
select 'f', f.source_ref::text, ` + familyVersion + ` from fresh f
union all
select 'c', f.source_ref::text, ` + confirmationVersion + ` from fresh f
union all
select 's', f.source_ref::text, count(*)::text || '@' || coalesce(max(f.confirm_interval_s)::text, '') from fresh f group by f.source_ref
union all
select 'p', '', ` + referenceProbe
	// carried on purpose, as api_sources: share-alike is the register's one
	// predicate, set exactly with the offer.
	legacyReads["api_provenance"] = `
select s.source_ref, s.domain, p.display_name, s.attribution_text, l.licence_name, l.licence_url,
       s.share_alike_offer_url is not null, s.share_alike_offer_url, ` + legacyTermsPage + `, p.website, s.stale_after_s, f.data_as_of, f.confirmed_at,
       ` + familyVersion + `,
       array(select n.note_kind from contract.source_note n
             where n.source_ref = s.source_ref and ` + legacyNoteTold + ` order by n.note_kind, n.body),
       array(select n.body from contract.source_note n
             where n.source_ref = s.source_ref and ` + legacyNoteTold + ` order by n.note_kind, n.body),
       array(select n.lang from contract.source_note n
             where n.source_ref = s.source_ref and ` + legacyNoteTold + ` order by n.note_kind, n.body)
from contract.source s
join contract.publisher p using (publisher_id)
join contract.licence l using (licence_code)
left join contract.source_freshness f using (source_ref)
where s.source_ref = any($1::text[])
order by s.source_ref`
	// every family's provenance, as a page's cards read it once (FR-PLACE-009):
	// the frozen read without its family filter, the notes' language in $1.
	all := strings.ReplaceAll(strings.Replace(legacyReads["api_provenance"],
		"where s.source_ref = any($1::text[])\n", "", 1), "$2::text", "$1::text")
	if strings.Contains(all, "source_ref = any(") || strings.Contains(all, "$2") || !strings.Contains(all, "array[$1::text, ") {
		panic("api_provenance_all: the frozen read kept its family filter or its $2")
	}
	legacyReads["api_provenance_all"] = all
}

// legacyNoteTold is the view's notes as the provenance read takes them: a
// purpose note is the provider's own German clause (api#111 K5 B5, data
// steward 2026-12-22), every other note is told in the language $2 asks, and
// one the source has no such text of in German, else in English (#584).
const legacyNoteTold = `not exists (select from contract.source_note m, (select case n.note_kind when 'purpose' then array['de', 'en'] else array[$2::text, 'de', 'en'] end) o(langs)
                                where m.source_ref = n.source_ref and m.note_kind = n.note_kind
                                  and array_position(o.langs, m.lang) < array_position(o.langs, n.lang))`
