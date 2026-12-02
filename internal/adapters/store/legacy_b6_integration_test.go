//go:build integration

package store

import (
	"fmt"
	"strings"

	"github.com/mavrovde/viafrei-api/internal/domain/energy"
)

// The frozen view statements of the charging reads (legacyReads).
//
// The columns the view never had, a site's address, its page slug (the
// site key's statements, slugs) and a point's plugs (added in this API:
// the site's charging pages), are read from the platform's own rows of the
// same site and point, as the named statements read them, so the frozen
// read still compares every column the view has.
//
//nolint:misspell // materialized is the SQL keyword
func legacyChargingSites(byID, slugs bool) string {
	q := `
with here as (select st_setsrid(st_makepoint($2, $1), 4326)::geography g),
near as (
  select c.site_id, c.source_ref, c.name, c.operator_name, c.access, c.origin_key,
         st_y(c.location) lat, st_x(c.location) lon,
         round(st_distance(c.location::geography, here.g))::int dist,
         c.location::geography <-> here.g d
  from contract.charging_site c, here
  where c.withdrawn_at is null
    and (c.source_ref = any($3)) is true
    and ` + permitted("c") + `
    and st_dwithin(c.location::geography, here.g, $4) and $14::text = ''
    and ($5::text[] is null or c.access = any($5))
    and ($11::text is null or coalesce(` + energy.OperatorKeySQL("c.operator_name") + `, '` + energy.NoOperatorKey + `') = $11)
    and (not $12::boolean or exists (
          select 1 from contract.charge_point p
          where p.site_id = c.site_id and ` + pointFilter + ` and ` + permitted("p") + `))
  order by c.location::geography <-> here.g
  fetch first $7 rows with ties),
sites as (
  select n.site_id, n.source_ref, n.name, n.operator_name, n.access, n.lat, n.lon, n.dist, n.origin_key,
         row_number() over (order by n.d, n.source_ref, n.origin_key) rn
  from near n
  order by rn
  limit $7),
own as (
  select s.site_id, r.street, r.house_number, r.postcode, r.city, r.geom
  from sites s join ` + chargingSiteRows + ` r on r.site_id = s.site_id),
pages as materialized (
  select k.source_ref, k.lat, k.lon, ` + chargingPageSlug("k") + ` slug
  from (select distinct on (n.source_ref, n.lat, n.lon) n.source_ref, n.lat, n.lon, o.geom, n.origin_key
        from sites n join own o on o.site_id = n.site_id order by n.source_ref, n.lat, n.lon, n.origin_key) k),
total as (
  select count(*)::int n
  from contract.charging_site c, here
  where c.withdrawn_at is null
    and (c.source_ref = any($3)) is true
    and ` + permitted("c") + `
    and st_dwithin(c.location::geography, here.g, $4))
select s.site_id, s.source_ref, s.name, s.operator_name, s.access, s.lat, s.lon, s.dist,
       p.point_id, p.current_kind, p.power_max_kw::float8, o.availability, o.observed_at, o.source_ref,
       nx.next_at, (select t.n from total t),
       w.street, w.house_number, w.postcode, w.city, g.slug, pc.connector_types
from sites s
left join own w on w.site_id = s.site_id
left join pages g on g.source_ref = s.source_ref and g.lat = s.lat and g.lon = s.lon
left join contract.charge_point p on p.site_id = s.site_id and ` + pointFilter + ` and ` + permitted("p") + `
left join lateral (
  select r.connector_types from ` + chargePointRows + ` r
  where r.point_id = p.point_id and r.source_feed || ':' || r.raw_site = s.site_id
  limit 1) pc on true
left join lateral (
  select availability, observed_at, source_ref
  from contract.charge_point_state_observation o
  where o.point_id = p.point_id and o.source_ref = any($3) and o.observed_at <= $8 and ` + permitted("o") + `
  order by o.observed_at desc
  limit 1) o on true
left join lateral (
  select min(o.observed_at) next_at
  from contract.charge_point_state_observation o
  where o.point_id = p.point_id and o.source_ref = any($3) and o.observed_at > $8 and ` + permitted("o") + `) nx on true
order by s.rn = $7, s.dist, s.site_id, p.point_id`
	if byID {
		q = replaceOnce(q, "st_dwithin(c.location::geography, here.g, $4) and $14::text = ''", "c.site_id = $14::text and $4::float8 >= 0")
	}
	if !slugs {
		// Every key but the site's reads no page: the slug is null.
		q = replaceOnce(q, "w.city, g.slug, pc.connector_types", "w.city, null::text, pc.connector_types")
	}
	return q
}

// replaceOnce rewrites a frozen read and panics when the text it rewrites is gone, so a changed query
// can never leave a frozen read silently unrewritten.
func replaceOnce(q, old, repl string) string {
	if strings.Count(q, old) != 1 {
		panic(fmt.Sprintf("frozen read: %q occurs %d times, want 1", old, strings.Count(q, old)))
	}
	return strings.Replace(q, old, repl, 1)
}

func init() {
	legacyReads["api_charging_near"] = legacyChargingSites(false, false)
	legacyReads["api_charging_by_id"] = legacyChargingSites(true, false)
	legacyReads["api_charging_near_pages"] = legacyChargingSites(false, true)
	legacyReads["api_charging_by_id_pages"] = legacyChargingSites(true, true)
	legacyReads["api_charging_in_radius"] = `select count(*)::int
from contract.charging_site c
where c.withdrawn_at is null
  and (c.source_ref = any($3::text[])) is true
  and ` + permitted("c") + `
  and st_dwithin(c.location::geography, st_setsrid(st_makepoint($2::float8, $1::float8), 4326)::geography, $4::float8)`
}
