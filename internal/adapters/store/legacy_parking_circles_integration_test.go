//go:build integration

package store

import "strconv"

// The circles' read is every circle's own two reads: the frozen list and next
// report of a position read, each asked with that circle's radius, kind and
// limit. A circle that lists no site answers one row of its number and its
// next report, the site's columns empty.
func init() {
	at := func(sql string, of ...string) string {
		return legacyParam.ReplaceAllStringFunc(sql, func(p string) string {
			n, _ := strconv.Atoi(p[1:])
			return of[n-1]
		})
	}
	const (
		kind = `nullif(a.kind, '')::text`
		none = `null::text[]`
	)
	next, list := legacyParking(false)
	next = at(next, "$1", "$2", "$3", "$4", "a.radius", "$8::timestamptz", kind, none, "''::text", "$9")
	list = at(list, "$1", "$2", "$3", "$4", "a.radius", "0", "$8::timestamptz", kind, none, "''::text", "a.most", "$9")
	legacyReads["api_parking_circles"] = `
select a.n::int, x.at, l.id, coalesce(l.family, ''), l.name, l.operator, coalesce(l.kind, 'other'), coalesce(l.lat, 0), coalesce(l.lon, 0),
       coalesce(l.metres, 0), l.free, l.total, l.status, l.observed_at, l.source_ref, l.has, l.lacks, coalesce(l.stored_kind, ''), l.external_id,
       coalesce(l.share_alike, false), l.stale, l.road, l.capacity_truck, l.percent, l.unchanged_since,
       l.opening, l.address, l.capacity_total, l.capacity_disabled, l.updated_at, l.read_at,
       l.phone, l.website, l.wheelchair, l.fee, l.price_text, l.payment, l.facts, l.facts_stated_on
from unnest($5::float8[], $6::text[], $7::bigint[]) with ordinality a(radius, kind, most, n)
cross join lateral (` + next + `) x(at)
left join lateral (` + list + `) l(id, family, name, operator, kind, lat, lon, metres, free, total, status, observed_at, source_ref,
  has, lacks, stored_kind, external_id, share_alike, stale, road, capacity_truck, percent, unchanged_since,
  opening, address, capacity_total, capacity_disabled, updated_at, read_at,
  phone, website, wheelchair, fee, price_text, payment, facts, facts_stated_on) on true
order by a.n, l.metres, l.id`
	_, list = legacyParking(false)
	list = at(list, "$1", "$2", "$3", "'{}'::text[]", "$4::float8", "0", "now()", "nullif($5::text, '')::text", none, "''::text", "$6", "'{}'::text[]")
	legacyReads["api_parking_near_families"] = `
select l.family
from (` + list + `) l(id, family, name, operator, kind, lat, lon, metres, free, total, status, observed_at, source_ref,
  has, lacks, stored_kind, external_id, share_alike, stale, road, capacity_truck, percent, unchanged_since,
  opening, address, capacity_total, capacity_disabled, updated_at, read_at,
  phone, website, wheelchair, fee, price_text, payment, facts, facts_stated_on)
order by l.metres, l.id`
}
