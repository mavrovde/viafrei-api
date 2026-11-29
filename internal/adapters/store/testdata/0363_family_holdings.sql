-- viafrei-database migration 0363 (family_holdings, viafrei-api #169), the database lane's text at its
-- d928f63 of 2026-11-29, for the private copy of TestTheHoldingsCreditAsTheRowsDo until viafrei-database
-- 0.9.0 is pinned: its tables with their checks, the eight datasets' reads and family queries, the reader's
-- grants, and control.family_holdings_refresh, which the migration runs at its end. Cut from it: the header
-- comment and the grants to the loaders' roles, which the test database does not have.
set local lock_timeout = '5s';

create table if not exists control.family_holdings_datasets (
    dataset  text primary key check (dataset ~ '^[a-z][a-z0-9_]{0,31}$'),
    reads    regclass[] not null check (cardinality(reads) > 0 and array_position(reads, null) is null),
    families text not null check (btrim(families) <> ''),
    checked_at timestamptz
);

-- The road_events family scan reads one index entry per family (35 on prod) instead of every open row (88 457 rows,
-- 104 ms on prod 2026-11-29); the lorry tables use their (source_feed, feature_key) keys the same way.
create index if not exists road_events_source_feed_live on public.road_events (source_feed) where deleted_at is null;

create table if not exists control.family_holdings (
    dataset    text not null references control.family_holdings_datasets (dataset) on delete cascade,
    source_ref text not null check (btrim(source_ref) <> ''),
    ruled      text,
    checked_at timestamptz not null,
    primary key (dataset, source_ref)
);

revoke all on table control.family_holdings_datasets from public;
revoke all on table control.family_holdings from public;

comment on table control.family_holdings_datasets is 'Per answer dataset of viafrei-api: the base tables its answers read (reads) and the query naming each row''s family and the text its source rule is matched with (families). family_holdings_refresh runs it (0363, viafrei-api #169).';
comment on table control.family_holdings is 'Per answer dataset, the source families holding rows of it, as family_holdings_refresh last counted them (checked_at). ruled: the text contract_source_rules is matched with, NULL where the dataset applies no rule (0363, viafrei-api #169).';

insert into control.family_holdings_datasets (dataset, reads, families) values
  ('fuel', array['public.fuel_stations']::regclass[],
   $q$select coalesce(f.source_feed, f.source), coalesce(f.source_feed, f.source, '') from public.fuel_stations f where f.deleted_at is null and f.geom is not null$q$),
  ('zones', array['public.lez_zones']::regclass[],
   $q$select z.source_feed, z.source_feed from public.lez_zones_live z$q$),
  ('lorry', array['public.lorry_long_network', 'public.lorry_sevas', 'public.lorry_ivm', 'public.lorry_hb', 'public.lorry_city']::regclass[],
   $q$select f.s, f.s from (with recursive f(s) as (
  select (select t.source_feed from public.lorry_long_network t where t.source_feed is not null and t.closed_at is null order by t.source_feed limit 1)
  union all
  select (select t.source_feed from public.lorry_long_network t where t.source_feed > f.s and t.closed_at is null order by t.source_feed limit 1)
  from f where f.s is not null)
select s from f where s is not null) f
  union all
select f.s, f.s from (with recursive f(s) as (
  select (select t.source_feed from public.lorry_sevas t where t.source_feed is not null and t.closed_at is null order by t.source_feed limit 1)
  union all
  select (select t.source_feed from public.lorry_sevas t where t.source_feed > f.s and t.closed_at is null order by t.source_feed limit 1)
  from f where f.s is not null)
select s from f where s is not null) f
  union all
select f.s, f.s from (with recursive f(s) as (
  select (select t.source_feed from public.lorry_ivm t where t.source_feed is not null and t.closed_at is null order by t.source_feed limit 1)
  union all
  select (select t.source_feed from public.lorry_ivm t where t.source_feed > f.s and t.closed_at is null order by t.source_feed limit 1)
  from f where f.s is not null)
select s from f where s is not null) f
  union all
select f.s, f.s from (with recursive f(s) as (
  select (select t.source_feed from public.lorry_hb t where t.source_feed is not null and t.closed_at is null order by t.source_feed limit 1)
  union all
  select (select t.source_feed from public.lorry_hb t where t.source_feed > f.s and t.closed_at is null order by t.source_feed limit 1)
  from f where f.s is not null)
select s from f where s is not null) f
  union all
select f.s, f.s from (with recursive f(s) as (
  select (select t.source_feed from public.lorry_city t where t.source_feed is not null and t.closed_at is null order by t.source_feed limit 1)
  union all
  select (select t.source_feed from public.lorry_city t where t.source_feed > f.s and t.closed_at is null order by t.source_feed limit 1)
  from f where f.s is not null)
select s from f where s is not null) f$q$),
  ('speed_cameras', array['public.speed_enforcement', 'public.osm_speed_cameras']::regclass[],
   $q$select s.source_feed, s.source_feed from public.speed_enforcement s where s.closed_at is null
  union all select o.source_id, o.source_id from public.osm_speed_cameras o where o.closed_at is null$q$),
  ('warnings', array['public.weather_warnings']::regclass[],
   $q$select f.s, null::text from (with recursive f(s) as (
  select (select w.source_feed from public.weather_warnings w where w.deleted_at is null and w.valid_from is not null order by w.source_feed limit 1)
  union all
  select (select w.source_feed from public.weather_warnings w where w.source_feed > f.s and w.deleted_at is null and w.valid_from is not null order by w.source_feed limit 1)
  from f where f.s is not null)
select s from f where s is not null) f$q$),
  ('alerts', array['public.delfi_service_alerts']::regclass[],
   $q$select a.source_feed, a.source_feed from public.delfi_service_alerts a where a.closed_at is null$q$),
  ('sharing', array['public.gbfs_stations', 'public.gbfs_vehicles', 'public.gbfs_systems']::regclass[],
   $q$select s.source_feed, s.source_feed from public.gbfs_stations s join public.gbfs_systems y using (system_id)
  where s.closed_at is null and y.admitted and s.geom is not null
  union all
  select v.source_feed, v.source_feed from public.gbfs_vehicles v join public.gbfs_systems y using (system_id)
  where y.admitted and v.geom is not null$q$),
  ('events', array['public.autobahn_events', 'public.autobahn_sweeps', 'public.road_events']::regclass[],
   $q$select e.source, e.source from public.autobahn_events e
  join public.autobahn_sweeps s on s.road = e.road and s.kind = e.kind and s.observed_at = e.observed_at
  where s.observed_at > now() - interval '1 day' and s.kind = any(array['warning', 'roadworks', 'closure', 'closure_entry_exit'])
  union all
  select f.s, f.s from (with recursive f(s) as (
  select (select t.source_feed from public.road_events t where t.source_feed is not null and t.deleted_at is null order by t.source_feed limit 1)
  union all
  select (select t.source_feed from public.road_events t where t.source_feed > f.s and t.deleted_at is null order by t.source_feed limit 1)
  from f where f.s is not null)
select s from f where s is not null) f$q$)
on conflict (dataset) do update set reads = excluded.reads, families = excluded.families;

create or replace function control.family_holdings_refresh(p_tables text[] default null) returns integer
    language plpgsql security definer set search_path = pg_catalog, pg_temp as $$
declare
  d record;
  n integer := 0;
  wrote oid[];
begin
  -- Each name is a SCHEMA-QUALIFIED relation (the search path is pinned): a name that is none is refused, because a
  -- loader naming its table wrong would otherwise refresh nothing, silently.
  -- An empty list is a caller's bug (it names no table it wrote), never a request to recount nothing or everything.
  if p_tables is not null and cardinality(p_tables) = 0 then
    raise exception 'family_holdings_refresh: an empty table list names no written relation (NULL recounts every dataset)' using errcode = '22023';
  end if;
  if p_tables is not null then
    select array_agg(to_regclass(t)::oid) into wrote from unnest(p_tables) t;
    if array_position(wrote, null) is not null then
      raise exception 'family_holdings_refresh: not a schema-qualified relation among %', p_tables using errcode = '42P01';
    end if;
  end if;
  for d in
    select h.dataset, h.families from control.family_holdings_datasets h
     where p_tables is null or h.reads::oid[] && wrote
     order by h.dataset
  loop
    -- Two loaders refreshing one dataset at once take turns; the second recounts after the first committed.
    perform pg_advisory_xact_lock(hashtext('control.family_holdings'), hashtext(d.dataset));
    delete from control.family_holdings h where h.dataset = d.dataset;
    execute format(
      'insert into control.family_holdings (dataset, source_ref, ruled, checked_at)
       select distinct on (r.family) %L, r.family, r.ruled, clock_timestamp()
         from (%s) r(family, ruled)
        where r.family is not null and btrim(r.family) <> %L
        order by r.family, r.ruled', d.dataset, d.families, '');
    update control.family_holdings_datasets h set checked_at = clock_timestamp() where h.dataset = d.dataset;
    n := n + 1;
  end loop;
  return n;
end $$;

revoke all on function control.family_holdings_refresh(text[]) from public;
grant select on table control.family_holdings to api_reader;
-- The API reads each dataset's checked_at (a dataset holding no family still says when it was counted); the
-- query text and the reads stay the loaders' and this file's.
grant select (dataset, checked_at) on table control.family_holdings_datasets to api_reader;

comment on function control.family_holdings_refresh(text[]) is 'Recount the source families of every answer dataset that reads any of the given relations (every dataset when NULL) and replace their rows of control.family_holdings, in the caller''s transaction; returns the number of datasets recounted. Called by each loader after it wrote (0363, viafrei-api #169).';

select control.family_holdings_refresh(null);
