package store

// motorwayCountsEvery reads, for every road of $1 swept at its tick of $2,
// its situations by kind in force at $3, as the platform's motorway summary
// counts them at the live map's past frames (its summary shape over the
// latest ticks, the page's rows): the rows of the tool's counts statement
// (motorwayCounts), in a shape that answers every motorway at once. The
// tool's shape joins every foreign-titled row of the instant to every
// road asked, with a regular expression a pair: on prod, read-only, all 97
// motorways swept at two past instants, 7 to 11 s against 0.3 to 0.5 s for
// this one, which answered the same 158 rows. A site is counted once, by
// the key the page folds by: the stored one of a row filed on its own road,
// else the same key computed; in force is the stored validity where it is
// current, else the description's.
var motorwayCountsEvery = countsEvery("api_motorway_counts_every", ``)

// motorwayCountsNow is motorwayCountsEvery with the delay the first item of the
// kind states: a jam before another warning, then in the order of the page
// (motorwayEvents).
var motorwayCountsNow = countsEvery("api_motorway_counts_now", `,
         (array_agg(e.delay_s order by e.abnormal_traffic_type is null,
                    case e.abnormal_traffic_type when 'QUEUING_TRAFFIC' then 0 when 'STATIONARY_TRAFFIC' then 1 when 'HEAVY_TRAFFIC' then 2 when 'SLOW_TRAFFIC' then 3 else 4 end,
                    e.delay_s desc nulls last, e.title, e.ext_id) filter (where not nf.off))[1] as worst_delay_s`)

// countsEvery is the statement of motorwayCountsEvery, named name, with more
// columns.
func countsEvery(name, more string) stmt {
	return namedOpaque(name, `
  select e.road, e.kind,
         (count(distinct k.site) filter (where not nf.off))::int as n,
         (count(distinct k.site) filter (where e.abnormal_traffic_type is not null and not nf.off))::int as jams,
         (count(distinct k.site) filter (where nf.off and ((s.future or coalesce(s.starts_at > $3::timestamptz, false)) or not coalesce(not autobahn_validity_overlaps(rr.raw->'description', $3::timestamptz, 'infinity'::timestamptz), false))))::int as announced,
         min(s.starts_at) filter (where s.starts_at > $3::timestamptz) as announced_from`+more+`
  from (
`+motorwayFrameRows+`
`+autobahnRawResolved+`
  cross join lateral (
    select e.derived_starts_at as starts_at, e.derived_future as future where e.derived_future is not null
    union all
    select x.starts_at, x.future from (
    select coalesce(
             case when rr.raw->>'startTimestamp' is not null and pg_input_is_valid(rr.raw->>'startTimestamp', 'timestamptz')
                  then (rr.raw->>'startTimestamp')::timestamptz end,
             (select case when ph is not null
                               and pg_input_is_valid(format('20%s-%s-%s %s:%s', ph[3], ph[2], ph[1], ph[4], ph[5]), 'timestamp')
                          then format('20%s-%s-%s %s:%s', ph[3], ph[2], ph[1], ph[4], ph[5])::timestamp at time zone 'Europe/Berlin' end
                from regexp_match(
                       case when jsonb_typeof(rr.raw->'description') = 'array'
                            then concat_ws(' ', rr.raw->'description'->>0, rr.raw->'description'->>1, rr.raw->'description'->>2, rr.raw->'description'->>3) end,
                       '(?:gültig:|Beginn:)[[:space:]]*([0-9]{1,2})[.]([0-9]{1,2})[.](?:20)?([0-9]{2})[[:space:]]+(?:(?:um|von)[[:space:]]+)?([0-9]{1,2}):([0-9]{2})') as ph)
           ) as starts_at,
           coalesce(rr.raw->>'future', '') = 'true' as future
    offset 0) x where e.derived_future is null) s
  cross join lateral (select (case when e.derived_site_key is not null and e.filed_road = e.road then e.derived_site_key else md5((jsonb_build_array(
      e.road, e.kind, regexp_replace(e.ext_id, '[.]de[0-9]+$', ''),
      e.title, e.subtitle,
      case when coalesce(btrim(e.title), '') = '' and coalesce(btrim(e.subtitle), '') = '' then e.extent end,
      e.abnormal_traffic_type, e.delay_s,
      rr.raw->>'isBlocked', rr.raw->>'averageSpeed', s.starts_at, s.future,
      case when rr.raw->>'startTimestamp' is null then null
           when pg_input_is_valid(rr.raw->>'startTimestamp', 'timestamptz') then ((rr.raw->>'startTimestamp')::timestamptz)::text
           else 'unreadable:' || (rr.raw->>'startTimestamp') end,
      (with d as (
              select a.o, a.x, case when jsonb_typeof(a.x) = 'string' then regexp_replace((a.x #>> '{}'), '^[\t\n\v\f\r\u0020\u00a0\u1680\u2000-\u200a\u2028\u2029\u202f\u205f\u3000\ufeff]+|[\t\n\v\f\r\u0020\u00a0\u1680\u2000-\u200a\u2028\u2029\u202f\u205f\u3000\ufeff]+$', '', 'g') else '' end as t
              from jsonb_array_elements(case when jsonb_typeof(rr.raw->'description') = 'array' then rr.raw->'description' else '[]'::jsonb end)
                   with ordinality as a(x, o)),
            maybe_dropped as (select o from d where t <> '' and t ~* '^Beginn:|seit[\t\n\v\f\r\u0020\u00a0\u1680\u2000-\u200a\u2028\u2029\u202f\u205f\u3000\ufeff]+[0-9]'),
            printed as (
              select d.o from d
              where d.t <> '' and d.o not in (select o from maybe_dropped)
                and (d.t !~ ':$'
                     or coalesce((select n.t <> '' from d as n
                                   where n.o > d.o and n.o not in (select o from maybe_dropped)
                                   order by n.o limit 1), false)))
       select coalesce(jsonb_agg(d.x order by d.o), '[]'::jsonb)
       from d
       where d.o < coalesce((select min(b.o) from d as b
                              where b.t = '' and b.o > (select o from printed order by o offset 1 limit 1)), 2147483647))))::text)::uuid end) as site offset 0) k
  cross join lateral (select ((s.future or coalesce(s.starts_at > $3::timestamptz, false)) or (case
      when e.states_validity is false then false
      when e.validity_at_write is not null and $3::timestamptz >= e.observed_at and $3::timestamptz < e.validity_next_change then not e.validity_at_write
      else coalesce(not autobahn_validity_overlaps(rr.raw->'description', $3::timestamptz, $3::timestamptz), false) end)) as off offset 0) nf
  where e.road = any($1::text[])
  group by e.road, e.kind`, "text[]", "timestamptz[]", "timestamptz")
}

// motorwayFrameTicks are the roads of $1 with a reading in the half hour before
// the past instant $2, each with its newest (motorwayLatest at that instant).
var motorwayFrameTicks = namedOpaque("api_motorway_frame_ticks", operatorReadingsAt("$1::text[]", "$2::timestamptz"), "text[]", "timestamptz")

// motorwayFrameRows are the page's rows of every road of $1 at its tick of
// $2 (the platform's autobahnRowsAtTicks), each row filed on its road and
// each row whose title names another road of $1 as well, with its stored
// derivations (the statement resolves the payload, autobahnRawResolved): the counts
// derive their fields from the payload as the platform does, and never
// answer it.
var motorwayFrameRows = `
      select distinct on (u.road, u.ext_id)
             u.source, u.road, u.filed_road, u.kind, u.ext_id, u.title, u.subtitle, u.abnormal_traffic_type,
             u.delay_s, u.extent, u.geom, u.raw, u.raw_hash, u.observed_at, u.derived_starts_at, u.derived_future, u.derived_site_key, u.states_validity, u.validity_at_write, u.validity_next_change
        from (
          select a.source, a.road, a.road as filed_road, a.kind, a.ext_id, a.title, a.subtitle, a.abnormal_traffic_type,
                 a.delay_s, a.extent, a.geom, a.raw, a.raw_hash, a.observed_at, a.derived_starts_at, a.derived_future, a.derived_site_key, a.states_validity, a.validity_at_write, a.validity_next_change, 0 as foreign_rank
            from ` + frameFiled + ` a
           where (select p is null or p ~ ('(^|[^0-9])' || substr(a.road, 2) || '([^0-9]|$)') from substring(coalesce(a.title, '') from '^\s*(A\s?[0-9]{1,3}[a-z]?(?:(?:\s*[-,/_&+]\s*|\s+(?:und\s+)?)A\s?[0-9]{1,3}[a-z]?)*)') as p)
          union all
          select a.source, q.road, a.road as filed_road, a.kind, a.ext_id, a.title, a.subtitle, a.abnormal_traffic_type,
                 a.delay_s, a.extent, a.geom, a.raw, a.raw_hash, a.observed_at, a.derived_starts_at, a.derived_future, a.derived_site_key, a.states_validity, a.validity_at_write, a.validity_next_change, 1 as foreign_rank
            from ` + frameNamed + ` a
            cross join lateral (select distinct 'A' || m[1] as road from regexp_matches(substring(coalesce(a.title, '') from '^\s*(A\s?[0-9]{1,3}[a-z]?(?:(?:\s*[-,/_&+]\s*|\s+(?:und\s+)?)A\s?[0-9]{1,3}[a-z]?)*)'), 'A\s?([0-9]{1,3})', 'g') as m) q
           where q.road <> a.road and q.road = any($1::text[]) and (select p is not null and p ~ ('(^|[^0-9])' || substr(q.road, 2) || '([^0-9]|$)') from substring(coalesce(a.title, '') from '^\s*(A\s?[0-9]{1,3}[a-z]?(?:(?:\s*[-,/_&+]\s*|\s+(?:und\s+)?)A\s?[0-9]{1,3}[a-z]?)*)') as p)
        ) u
       order by u.road, u.ext_id, u.foreign_rank, u.filed_road) e`

// frameFiled are the operator's messages of the roads of $1 at the instant $3,
// the snapshots at each road's reading of $2.
var frameFiled = operatorMessagesAt("$3::timestamptz", `unnest($1::text[], $2::timestamptz[]) as p(road, t)
            cross join lateral (select a0.* from autobahn_events a0 where a0.road = p.road and a0.observed_at = p.t offset 0) a`,
	`true`, `r.road_number = any($1::text[])`)

// frameNamed are those of every road with a title that names another road of $1.
var frameNamed = operatorMessagesAt("$3::timestamptz", `(select lt.road,
                         coalesce((select p.t from unnest($1::text[], $2::timestamptz[]) as p(road, t) where p.road = lt.road limit 1), lt.t) as t
                    from (select lt0.road, max(lt0.observed_at) as t from autobahn_events lt0
                           where lt0.observed_at > $3::timestamptz - interval '30 minutes' and lt0.observed_at <= $3::timestamptz
                           group by lt0.road) lt
                   where exists (select 1 from autobahn_events c0
                                 cross join lateral (select distinct 'A' || m[1] as road from regexp_matches(substring(coalesce(c0.title, '') from '^\s*(A\s?[0-9]{1,3}[a-z]?(?:(?:\s*[-,/_&+]\s*|\s+(?:und\s+)?)A\s?[0-9]{1,3}[a-z]?)*)'), 'A\s?([0-9]{1,3})', 'g') as m) n0
                                  where c0.road = lt.road and c0.observed_at = lt.t
                                    and n0.road <> c0.road and n0.road = any($1::text[])
                                    and (select p is not null and p ~ ('(^|[^0-9])' || substr(n0.road, 2) || '([^0-9]|$)') from substring(coalesce(c0.title, '') from '^\s*(A\s?[0-9]{1,3}[a-z]?(?:(?:\s*[-,/_&+]\s*|\s+(?:und\s+)?)A\s?[0-9]{1,3}[a-z]?)*)') as p))) ft
            cross join lateral (select a1.* from autobahn_events a1 where a1.road = ft.road and a1.observed_at = ft.t offset 0) a`,
	`true`, `true`)
