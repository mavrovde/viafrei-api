//go:build integration

package store

// The frozen view statement of the place read (legacyReads).

func init() {
	legacyReads["api_place_by_id"] = `
select place_id, name, place_kind, st_y(location), st_x(location), source_ref,
  -- carried on purpose: the Gemeinde's place page slug, which the view has not
  (select s.slug from public.gazetteer_places g join public.place_slugs s on s.ags = g.admin_code
    where g.id::text = place_id and ` + keyedGemeinde + ` and g.part_type is null)
from contract.place
where withdrawn_at is null
  -- carried on purpose (#350): a place page's slug names its Gemeinde, as
  -- the named statement reads it
  and place_id = coalesce((select g.id::text from public.place_slugs s join public.gazetteer_places g on g.admin_code = s.ags
                            where $1::text !~ '^[0-9]{1,18}$' and s.slug = $1::text and ` + keyedGemeinde + ` and g.part_type is null
                            order by g.id limit 1), $1::text)
  -- carried on purpose (#285): a station of the stop families $3 opens too
  and (source_ref = any($2::text[]) or place_kind = 'station_area' and source_ref = any($3::text[])
       and exists (select from public.gazetteer_places g where g.id::text = place_id and g.kind = 'station'))
  and ` + permitted("place")
}
