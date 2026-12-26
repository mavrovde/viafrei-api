select s.ord::int as site, c.name, c.operator_name, c.source_feed, c.lat, c.lon, c.metres, c.power_max_kw
  from unnest((select $1::float8[]), (select $2::float8[])) with ordinality as s(lon, lat, ord)
  cross join lateral (
    select n.name, n.operator_name, n.source_feed, st_y(n.geom::geometry) as lat, st_x(n.geom::geometry) as lon,
           round(st_distance(n.geom, st_setsrid(st_makepoint(s.lon, s.lat), 4326)::geography))::int as metres,
           p.power_max_kw
      from (
  select s.source_feed || ':' || s.site_id site_id, s.source_feed, s.site_id origin_key, s.name, s.operator operator_name,
         case when s.access_private then 'restricted' else 'public' end access, s.geom,
         s.street, s.house_number, s.postcode, s.city, s.source_version
  from charging_sites s
  where s.deleted_at is null and s.closed_at is null and s.geom is not null
    and coalesce(s.confidentiality, 'noRestriction') = 'noRestriction' and s.access_private is not true) n
      cross join lateral (
        select max(p.power_max_kw)::float8 as power_max_kw, count(*) as points
          from (
  select coalesce(p.evse_id, p.source_feed || ':' || p.point_key) point_id, p.provider_point_id, p.source_feed, p.site_id raw_site,
         case when p.current_type ~* '^ac' then 'ac' when p.current_type ~* '^dc' then 'dc' when p.current_type is not null then 'other' end current_kind,
         p.max_power_kw::numeric(7,2) power_max_kw, p.connector_types,
         array_remove(array[
           case when p.connector_types && array['iec62196T2COMBO', 'iec62196T2Combo', 'iec62196t2combo', 'combo', 'ccs'] then 'ccs2' end,
           case when p.connector_types && array['iec62196T2', 'iec62196t2', 'type2'] then 'type2' end,
           case when p.connector_types && array['chademo', 'chaDemo', 'CHAdeMO'] then 'chademo' end,
           case when p.connector_types && array['mcs'] then 'mcs' end], null) connectors,
         p.price_per_kwh, p.price_adhoc_zero, p.price_last_updated price_updated_at,
         charging_register_opening_hours(p.extras) opening_hours_kind, charging_register_payment_card(p.extras) payment_card,
         charging_register_free_of_charge(p.extras) free_of_charge, charging_register_parking(p.extras) parking_access,
         (coalesce(price_per_minute > 0, false) or coalesce(price_per_session > 0, false) or coalesce(jsonb_path_exists(extras, '$.windowed_fees[*] ? (@.value > 0)'), false)) further_fee, jsonb_build_object('perKwh', price_per_kwh, 'perMinute', price_per_minute, 'perSession', price_per_session, 'taxIncluded', price_tax_included,
           'taxRate', price_tax_rate, 'currency', price_currency, 'updatedAt', price_last_updated, 'fees', case when jsonb_typeof(extras -> 'windowed_fees') = 'array' then extras -> 'windowed_fees' end) prices
  from charging_points p
  where p.deleted_at is null and p.site_id is not null and coalesce(p.confidentiality, 'noRestriction') = 'noRestriction') p
         where p.source_feed = n.source_feed and p.raw_site = n.origin_key) p
     where (n.source_feed = any((select coalesce(array_agg(x.f), '{}') f from unnest((select $4::text[])) x(f) where coalesce(strpos((select coalesce(nullif(current_setting('viafrei_api.family_rulings', true), ''), '{}')::jsonb) ->> x.f, 'r') = 0, coalesce((select not coalesce(k.excluded, false) and coalesce(k.display_class, 'open') <> 'withhold'
      and (coalesce(k.audience, 'public') = 'public' or coalesce(current_setting('viafrei_api.own_key', true), 'off') = 'on')
    from contract_source_rules k where x.f ~ k.pattern order by k.priority limit 1), true)))::text[])) is true
       and st_dwithin(n.geom, st_setsrid(st_makepoint(s.lon, s.lat), 4326)::geography, (select $3::float8))
       and p.points > 0
     order by n.geom <-> st_setsrid(st_makepoint(s.lon, s.lat), 4326)::geography, n.source_feed, n.origin_key
     limit 1
  ) c
 order by s.ord
