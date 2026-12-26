package store

import (
	"fmt"
	"slices"
	"strings"
)

// What a source's own configuration states of it (public.source_facts), as
// the register read (sourceCTE) takes a source's terms from it.
//
// Every read of a fact goes through factFields: factOf refuses a path the
// list does not hold (at the package's start), and factsDigest is written
// from the list, so a fact read and forgotten in the digest is not possible.

// factField is one fact the register read or openFamilies asks for: its path
// and, for one that restricts, when its value v is stated as expected. A
// source with a restricting fact that is missing or anything else is held
// (factUnclear).
type factField struct{ path, stated string }

const (
	factFlag = `jsonb_typeof(v) = 'boolean'`
	factText = `jsonb_typeof(v) in ('null', 'string')`

	// factNotesForm is a list of notes, each an object with its kind (the
	// register's two), its language and its text: a note that cannot be told
	// holds its source, as an answer without it would break the source's terms.
	factNotesForm = `jsonb_typeof(v) = 'array' and not jsonb_path_exists(v, '$[*] ? (!(@.type() == "object")
                 || !(@.kind == "condition" || @.kind == "purpose") || !(@.lang.type() == "string") || !(@.body.type() == "string")
                 || @.body like_regex "^\\s*$")')`
)

var factFields = []factField{
	{"display,shown", factFlag},
	{"display,class", `v in ('null', '"open"', '"consumer_only"', '"gated"', '"no_redistribution"', '"withhold"')`},
	{"display,audience", `v in ('"public"', '"own"')`},
	{"display,terms_gate", factText},
	{"display,hold_reason", factText},
	{"display,origin_restriction", factText},
	{"licence,use_classes", `jsonb_typeof(v) = 'array' and v <@ '["consumer", "non_commercial", "commercial"]'`},
	{"licence,consumer_answers_only", factFlag},
	{"licence,no_redistribution", factFlag},
	{"licence,share_alike", factFlag},
	{"licence,share_alike_database", factFlag},
	{"notes", factNotesForm},
	{"topic", `jsonb_typeof(v) = 'string'`},
	{"licence,url", ""},
	{"licence,changes", ""},
	{"licence,may_translate", ""},
	{"answers", ""},
	{"kinds", ""},
	{"name", ""},
	{"publisher", ""},
	{"licence,label", ""},
	{"licence,credit", ""},
}

// factOf is the fact at path of the source_facts row alias, as jsonb.
func factOf(alias, path string) string {
	for _, f := range factFields {
		if f.path == path {
			return alias + `.facts #> '{` + path + `}'`
		}
	}
	panic(fmt.Sprintf("store: the fact %q is not in factFields", path))
}

// factIs is whether the fact at path is the JSON value; never null.
func factIs(path, value string) string {
	return `coalesce(` + factOf("x", path) + ` = '` + value + `', false)`
}

// factTextOf is the fact at path as text, null when it is missing or null.
func factTextOf(path string) string { return `(` + factOf("x", path) + ` #>> '{}')` }

// factUnclear is whether a restricting fact of x is missing or not stated as
// expected.
func factUnclear() string {
	var all []string
	for _, f := range factFields {
		if f.stated != "" {
			all = append(all, `(select `+f.stated+` from (select `+factOf("x", f.path)+` v) f)`)
		}
	}
	return `not coalesce(` + strings.Join(all, "\n                 and ") + `, false)`
}

// The terms the facts of a source state (x, its source_facts row or nulls):
// it is held when they do not say that it is shown, give it a hold, a
// restriction of its origin or the class withhold, or leave a restricting
// fact unclear; it is for ViaFrei's own keys when they say so or that it may
// not be passed on; and for consumers alone when they give it a class of its
// own or say that no other answer may state it.
var (
	// factNoDomain is a source without a register row whose topic (domainJoins)
	// is no domain: it is held.
	factNoDomain = `(x.source_id is not null and g.source_id is null and t.domain is null)`

	// statedUses are the use classes of the source x, g: its facts' where it
	// has facts, else its register row's.
	statedUses = `case when x.source_id is null then coalesce(g.use_classes, '{}') else ` + factUses + ` end`

	// statedChanges is the statement that the data was changed: the facts',
	// else the register row's.
	statedChanges = `coalesce(nullif(btrim(` + factTextOf("licence,changes") + `), ''), nullif(g.changes_statement, ''))`

	factUses = `array(select f.u from jsonb_array_elements_text(case when jsonb_typeof(` + factOf("x", "licence,use_classes") + `) = 'array' then ` +
		factOf("x", "licence,use_classes") + ` else '[]' end) f(u))`
	factConsumerOnly = `(` + factIs("licence,consumer_answers_only", "true") + ` or coalesce(` + factTextOf("display,class") + `, 'open') <> 'open')`
	factOwnOnly      = `(` + factIs("display,audience", `"own"`) + ` or ` + factIs("display,class", `"no_redistribution"`) + ` or ` + factIs("licence,no_redistribution", "true") + `)`
	factOrigin       = `(` + factTextOf("display,origin_restriction") + ` is not null)`
	factShareAlike   = `(` + factIs("licence,share_alike", "true") + ` or ` + factIs("licence,share_alike_database", "true") + `)`

	// factCredit is the credit line of the source s: its facts', else its
	// register row's.
	factCredit = `coalesce(nullif(btrim(` + factTextOf("licence,credit") + `), ''), s.attribution_text)`

	factHold = `case when x.source_id is null then null
              when ` + factUnclear() + ` then 'facts_unclear'
              when ` + factTextOf("display,hold_reason") + ` is not null then ` + factTextOf("display,hold_reason") + `
              when not ` + factIs("display,shown", "true") + ` then 'not_shown'
              when ` + factIs("display,class", `"withhold"`) + ` then 'withheld'
              when ` + factOrigin + ` then 'origin_restricted' end`
)

// The domain of a source, the area of the answers it is read for: its topic,
// which its facts state and which may be any domain of
// contract_source_domains, accessibility (lifts, escalators, step-free stops)
// among them; else that of the first pattern its key matches (p), for a source
// without facts. One topic is no statement against a pattern: accessibility
// is a part of transit, and a source of that topic whose key says
// accessibility stays there.
//
// domainJoins join p and the topic's own domain (t) to the source s and its
// facts x, sourceDomain is the domain, and domainUnstated whether nothing but
// the last pattern, which every key matches, gave it one.
var (
	domainJoins = `
  left join lateral (select d.domain, d.priority = (select max(l.priority) from contract_source_domains l) is_last
                       from contract_source_domains d where s.source_ref ~ d.pattern order by d.priority limit 1) p on true
  left join lateral (select d.domain from contract_source_domains d where d.domain = ` + factTextOf("topic") + ` limit 1) t on true`
	sourceDomain   = `case when t.domain = 'transit' and p.domain = 'accessibility' then p.domain else coalesce(t.domain, p.domain) end`
	domainUnstated = `(t.domain is null and coalesce(p.is_last, false))`
)

// notesRows are the notes of a source as rows (note_kind, lang, body): those
// its facts state (notes, an expression), and of its register row id each
// whose kind the facts do not state in its language, so a note is told once
// and none is lost to facts that say nothing of it.
func notesRows(id, notes string) string {
	return `(select f.n ->> 'kind' note_kind, f.n ->> 'lang' lang, f.n ->> 'body' body
             from jsonb_array_elements(case when jsonb_typeof(` + notes + `) = 'array' then ` + notes + ` else '[]' end) f(n)
            union all
            select r.note_kind, r.lang, r.body from source_register_notes r
             where r.source_id = ` + id + ` and not coalesce(` + notes + ` @> jsonb_build_array(jsonb_build_object('kind', r.note_kind, 'lang', r.lang)), false))`
}

// factsVersions says, of every source, whether the facts answers rest on are
// the ones read before: a hash of the groups factFields lies in. factsDigest
// takes each fact out of each source, measured too dear for a probe
// asked several times a second; this was measured far cheaper, and the sum
// of the sources' hashes cheaper than their list (#566). A source's hash is
// its name's, seeded with that of its facts: PostgreSQL's hash of a row is
// linear in its fields, so a sum of those stays as it was when two sources
// swap a group, a licence say. As
// there, what else the facts hold (the commit, the cadence) moves nothing, and
// it does not rest on updated_at, which a writer may leave as it was. No
// column the service's role may read moves with every write of the facts, so
// they are hashed at every probe.
var factsVersions = func() string {
	var groups []string
	for _, f := range factFields {
		group, _, _ := strings.Cut(f.path, ",")
		if v := `coalesce(o.facts -> '` + group + `', '"-"')`; !slices.Contains(groups, v) {
			groups = append(groups, v)
		}
	}
	return `(select count(*)::text || ':' || coalesce(sum(hashtextextended(o.source_id, jsonb_hash_extended(jsonb_build_array(` + strings.Join(groups, ", ") + `), 0))), 0)::text from public.source_facts o)`
}()

// factsDigest is a digest of every fact of every source that sourceCTE and
// openFamilies ask for (factFields): a source they hold back, or let go,
// changes it, so no answer read before is current after. The facts hold more
// (the commit and the hash of the configuration, the cadence), which changes
// with every release of what writes them and says nothing of an answer, so
// none of it is read. Nor are the rows' versions: the service's role may read
// the columns the table's grant names, never a system column.
var factsDigest = func() string {
	parts := make([]string, len(factFields))
	for i, f := range factFields {
		parts[i] = `coalesce((` + factOf("o", f.path) + `)::text, '-')`
	}
	return `(select md5(string_agg(jsonb_build_array(o.source_id, ` + strings.Join(parts, ",\n     ") + `)::text, ',' order by o.source_id)) from public.source_facts o)`
}()
