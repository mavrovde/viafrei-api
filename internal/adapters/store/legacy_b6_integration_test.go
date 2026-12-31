//go:build integration

package store

import (
	"github.com/mavrovde/viafrei-api/internal/domain/energy"
)

// The frozen view statements of the charging reads (legacyReads).
//
// The columns the view never had, a site's address, its page slug (the
// site key's statements, slugs) and a point's plugs (added in this API:
// the site's charging pages), are read from the platform's own rows of the
// same site and point, as the named statements read them, so the frozen
// read still compares every column the view has. The four frozen reads
// (the ring or the site $14, with or without the slug) are one, as the
// named statement is: the site when $14 names one, the slug under $15.
//
//nolint:misspell // materialized is the SQL keyword
func legacyChargingSites() string {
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
          select 1 from ` + legacyChargePoints + ` p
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
  select s.site_id, r.street, r.house_number, r.postcode, r.city, r.source_version, r.geom, ` + chargingStated("r") + `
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
       w.street, w.house_number, w.postcode, w.city, g.slug, pc.connector_types,
       ` + termsHeld + `, ` + termsSaid + `, w.source_version,
       -- carried on purpose: the view states no time of the source's own.
       (select coalesce(t.feed_ts, t.last_updated) from charging_point_status t
        where t.evse_id = o.point_id and t.observed_at = o.observed_at and t.source_feed = o.source_ref),
       coalesce(p.further_fee, false), p.prices,
       -- carried on purpose: the view holds open sites alone, so one the
       -- source lists no more ($16) is never its answer.
       case when false then $16::timestamptz end,
       -- what the site states of itself, which the view never had
       ` + chargingStated("w") + `
from sites s
left join own w on w.site_id = s.site_id
left join pages g on g.source_ref = s.source_ref and g.lat = s.lat and g.lon = s.lon
left join ` + legacyChargePoints + ` p on p.site_id = s.site_id and ` + pointFilter + ` and ` + permitted("p") + `
left join lateral (
  select r.connector_types from ` + chargePointRows + ` r
  where r.point_id = p.point_id and r.source_feed || ':' || r.raw_site = s.site_id
  limit 1) pc on true
left join lateral (
  select availability, observed_at, source_ref, point_id
  from contract.charge_point_state_observation o
  where (o.point_id = p.point_id
    -- carried on purpose: a report filed under the provider's own id of the
    -- point by the status source the register pairs with the point's site
    -- source is the point's too, as the place read matches it; the view
    -- knows a report by the point's id alone.
    or exists (select 1 from charging_points cp
               join charging_feed_register fr on fr.points_from = cp.source_feed
               where cp.source_feed || ':' || cp.site_id = s.site_id
                 and coalesce(cp.evse_id, cp.source_feed || ':' || cp.point_key) = p.point_id
                 and cp.deleted_at is null and fr.role <> 'site'
                 and o.point_id = cp.provider_point_id and o.source_ref = fr.feed_key)
    -- carried on purpose: and by the status source paired with another site
    -- source that holds an open point of the same provider's UUID, the
    -- place read's twin.
    or exists (select 1 from charging_points cp
               join charging_points h on h.provider_point_id = cp.provider_point_id and h.source_feed <> cp.source_feed
               join charging_feed_register fr on fr.points_from = h.source_feed
               where cp.source_feed || ':' || cp.site_id = s.site_id
                 and coalesce(cp.evse_id, cp.source_feed || ':' || cp.point_key) = p.point_id
                 and cp.deleted_at is null and fr.role <> 'site'
                 and cp.provider_point_id ~* '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$'
                 and h.deleted_at is null and h.closed_at is null and coalesce(h.confidentiality, 'noRestriction') = 'noRestriction'
                 and o.point_id = cp.provider_point_id and o.source_ref = fr.feed_key))
    and o.source_ref = any($3) and o.observed_at <= $8 and ` + permitted("o") + `
  order by o.observed_at desc
  limit 1) o on true
left join lateral (
  select min(o.observed_at) next_at
  from contract.charge_point_state_observation o
  where (o.point_id = p.point_id
    -- carried on purpose: a report filed under the provider's own id of the
    -- point by the status source the register pairs with the point's site
    -- source is the point's too, as the place read matches it; the view
    -- knows a report by the point's id alone.
    or exists (select 1 from charging_points cp
               join charging_feed_register fr on fr.points_from = cp.source_feed
               where cp.source_feed || ':' || cp.site_id = s.site_id
                 and coalesce(cp.evse_id, cp.source_feed || ':' || cp.point_key) = p.point_id
                 and cp.deleted_at is null and fr.role <> 'site'
                 and o.point_id = cp.provider_point_id and o.source_ref = fr.feed_key)
    -- carried on purpose: and by the status source paired with another site
    -- source that holds an open point of the same provider's UUID, the
    -- place read's twin.
    or exists (select 1 from charging_points cp
               join charging_points h on h.provider_point_id = cp.provider_point_id and h.source_feed <> cp.source_feed
               join charging_feed_register fr on fr.points_from = h.source_feed
               where cp.source_feed || ':' || cp.site_id = s.site_id
                 and coalesce(cp.evse_id, cp.source_feed || ':' || cp.point_key) = p.point_id
                 and cp.deleted_at is null and fr.role <> 'site'
                 and cp.provider_point_id ~* '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$'
                 and h.deleted_at is null and h.closed_at is null and coalesce(h.confidentiality, 'noRestriction') = 'noRestriction'
                 and o.point_id = cp.provider_point_id and o.source_ref = fr.feed_key))
    and o.source_ref = any($3) and o.observed_at > $8 and ` + permitted("o") + `) nx on true
order by s.rn = $7, s.dist, s.site_id, p.point_id`
	q = replaceOnce(q, "st_dwithin(c.location::geography, here.g, $4) and $14::text = ''",
		"((st_dwithin(c.location::geography, here.g, $4) and $14::text = '') or ($14::text <> '' and c.site_id = $14::text and $4::float8 >= 0))")
	// The slug is read under $15 alone; without it, null.
	q = replaceOnce(q, "w.city, g.slug, pc.connector_types", "w.city, case when $15::boolean then g.slug end, pc.connector_types")
	return q
}

// legacyChargePoints are the view's charge points with a fact it never had
// (legacyFurtherFee), which the terms read: a point with a further fee is not
// free.
var legacyChargePoints = `(select q.*, ` + legacyFurtherFee("f.source_feed || ':' || f.site_id = q.site_id and coalesce(f.evse_id, f.source_feed || ':' || f.point_key) = q.point_id") + ` further_fee, ` + legacyPrices("f.source_feed || ':' || f.site_id = q.site_id and coalesce(f.evse_id, f.source_feed || ':' || f.point_key) = q.point_id") + ` prices
        from contract.charge_point q)`

func init() {
	legacyReads["api_charging_near"] = legacyChargingSites()
	legacyReads["api_charging_in_radius"] = `select count(*)::int
from contract.charging_site c
where c.withdrawn_at is null
  and (c.source_ref = any($3::text[])) is true
  and ` + permitted("c") + `
  and st_dwithin(c.location::geography, st_setsrid(st_makepoint($2::float8, $1::float8), 4326)::geography, $4::float8)`
}
