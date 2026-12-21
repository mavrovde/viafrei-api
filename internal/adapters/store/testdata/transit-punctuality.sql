-- A copy of the statement the platform computes domains.transit_punctuality with, once a minute (its
-- derive/transit-punctuality.sql). The store's tests plant a snapshot with it and compare the snapshot's rows with the
-- area punctuality definition at the snapshot's instant (punctuality_definition_test.go). Change both together.
-- The punctuality of every area at one instant, for domains.transit_punctuality (viafrei-database 0397;
-- viafrei-api #507). The derive protocol runs this one statement, read only, as the platform's writer role; the state write
-- then upserts its rows and closes this source's rows it did not list, in the run's one write transaction.
--
-- It is viafrei-api's area punctuality definition (relTransitPunctuality, asked for 'de': all sixteen Länder) with
-- now() replaced by the run's instant, computed for two windows at that instant:
--   current   transit_delays.observed_at in [at - 30 min, at]      (the API's current statement)
--   previous  transit_delays.observed_at in [at - 60 min, at - 30 min)  (its previous statement)
-- and without the two filters the API keeps at read (the contract rule's visibility and "observed anything").
-- Every row carries the instant as snapshot_at. The instant is now() cut to the millisecond, as the engine's dates
-- carry it: the windows are computed at exactly the instant stored, so the API's parity holds at snapshot_at. A change to the API's definition is a change here, in the same
-- release pair; viafrei-api's parity test compares the two.
with i as materialized (
  select date_trunc('milliseconds', now()) as at
), win as materialized (
  select v.time_window, i.at - v.lo as lo, i.at - v.hi as hi, v.incl, i.at
    from i cross join (values ('current', interval '30 minutes', interval '0', true),
                              ('previous', interval '60 minutes', interval '30 minutes', false)) v(time_window, lo, hi, incl)
)
select r.time_window || ':' || r.area as external_id,
       r.time_window,
       r.level as area_level,
       r.area as area_code,
       r.name as area_name,
       r.trips_observed,
       r.trips_late,
       r.trips_skipped_stop,
       r.trips_untimed,
       r.median_worst_delay_s,
       r.stops_seen,
       r.newest as newest_at,
       'tripupdates' as source_ref,
       r.at as snapshot_at
  from win cross join lateral (
    with per_land as materialized (
      select l.land, x.level, x.area, x.trip_id, x.trips_observed, x.trips_late, x.trips_skipped_stop, x.trips_untimed,
             x.median_worst_delay_s, x.stops_seen, x.newest, x.late, x.worst, x.skipped, x.timed, x.untimed
        from unnest(array['01', '02', '03', '04', '05', '06', '07', '08', '09', '10', '11', '12', '13', '14', '15', '16']) l(land)
       cross join lateral (
         with w as materialized (
           select d0.trip_id, d0.stop_id, d0.delay_s, d0.schedule_relationship, d0.observed_at,
                  left(split_part(d0.stop_id, ':', 2), 5) as kreis
             from public.transit_delays d0
            where left(case when d0.stop_id ~* '^de:[0-9]+(:|$)' and length(split_part(d0.stop_id, ':', 2)) = any (array[2, 3, 5, 8])
                            then split_part(d0.stop_id, ':', 2) end, 2) = l.land
              and d0.observed_at >= win.lo and d0.observed_at <= win.hi and (win.incl or d0.observed_at < win.hi)
              and d0.source = 'delfi_rt_tu'
              and (d0.delay_s is not null or d0.schedule_relationship = 'SKIPPED')
         ), tk as (
           select w.trip_id, w.kreis, bool_or(w.delay_s > 300) as late, max(w.delay_s) as worst,
                  bool_or(w.schedule_relationship = 'SKIPPED') as skipped, bool_or(w.delay_s is not null) as timed,
                  max(w.observed_at) as newest
             from w group by w.trip_id, w.kreis
         ), t0 as (
           select tk.trip_id, bool_or(tk.late) as late, max(tk.worst) as worst, bool_or(tk.skipped) as skipped,
                  bool_or(tk.timed) as timed, max(tk.newest) as newest
             from tk group by tk.trip_id
         ), t as (
           select t.trip_id, t.late, t.worst, t.skipped, t.timed, t.newest,
                  case when t.timed then exists (select 1 from public.gtfs_untimed_trips u where u.gtfs_feed_key = 1 and u.trip_id = t.trip_id)
                       else false end as untimed
             from t0 t
         ), st as (
           select ds.kreis, count(*)::integer as stops
             from (select distinct w.kreis, w.stop_id from w where w.stop_id is not null) ds
            group by ds.kreis
         )
         select 'land' as level, l.land as area, null::text as trip_id,
                count(*) filter (where t.timed and not t.untimed)::integer as trips_observed,
                count(*) filter (where t.timed and t.late and not t.untimed)::integer as trips_late,
                count(*) filter (where t.skipped)::integer as trips_skipped_stop,
                count(*) filter (where t.untimed)::integer as trips_untimed,
                percentile_cont(0.5) within group (order by t.worst::double precision) filter (where not t.untimed)::integer as median_worst_delay_s,
                coalesce((select sum(s.stops) from st s), 0)::integer as stops_seen,
                max(t.newest) as newest,
                null::boolean as late, null::integer as worst, null::boolean as skipped, null::boolean as timed, null::boolean as untimed
           from t
         union all
         select 'kreis', tk.kreis, null::text,
                count(*) filter (where tk.timed and not tu.untimed)::integer,
                count(*) filter (where tk.timed and tk.late and not tu.untimed)::integer,
                count(*) filter (where tk.skipped)::integer,
                count(*) filter (where tu.untimed)::integer,
                percentile_cont(0.5) within group (order by tk.worst::double precision) filter (where not tu.untimed)::integer,
                coalesce((select s.stops from st s where s.kreis = tk.kreis), 0),
                max(tk.newest),
                null::boolean, null::integer, null::boolean, null::boolean, null::boolean
           from tk join t tu on tu.trip_id = tk.trip_id
          group by tk.kreis
         union all
         select 'trip', l.land, t.trip_id,
                null::integer, null::integer, null::integer, null::integer, null::integer, null::integer,
                t.newest, t.late, t.worst, t.skipped, t.timed, t.untimed
           from t
       ) x
    ), nation as (
      select bool_or(p.late) as late, max(p.worst) as worst, bool_or(p.skipped) as skipped, bool_or(p.timed) as timed,
             bool_or(p.untimed) as untimed, max(p.newest) as newest
        from per_land p where p.level = 'trip' group by p.trip_id
    ), kreis_rows as materialized (
      select p.* from per_land p where p.level = 'kreis'
    ), cities as materialized (
      select left(g.admin_code, 5) as kreis, min(g.name) as name
        from public.gazetteer_places g
       where g.source_id = 'bkg_gvisys' and g.kind = 'city' and g.closed_at is null and g.admin_code ~ '^[0-9]{5}000$'
       group by left(g.admin_code, 5)
    ), districts as materialized (
      select g.admin_code as kreis, min(g.name) as name
        from public.gazetteer_places g
       where g.source_id = 'bkg_gvisys' and g.kind = 'district' and g.closed_at is null and g.admin_code ~ '^[0-9]{5}$'
       group by g.admin_code
    )
    select win.time_window, win.at, 'all' as level, 'de' as area, null::text as name,
           count(*) filter (where n.timed and not n.untimed)::integer as trips_observed,
           count(*) filter (where n.timed and n.late and not n.untimed)::integer as trips_late,
           count(*) filter (where n.skipped)::integer as trips_skipped_stop,
           count(*) filter (where n.untimed)::integer as trips_untimed,
           percentile_cont(0.5) within group (order by n.worst::double precision) filter (where not n.untimed)::integer as median_worst_delay_s,
           (select coalesce(sum(p.stops_seen), 0)::integer from per_land p where p.level = 'land') as stops_seen,
           max(n.newest) as newest
      from nation n
    union all
    select win.time_window, win.at, 'land', p.area, null::text, p.trips_observed, p.trips_late, p.trips_skipped_stop, p.trips_untimed,
           p.median_worst_delay_s, p.stops_seen, p.newest
      from per_land p where p.level = 'land'
    union all
    select win.time_window, win.at, 'city', p.area, c.name, p.trips_observed, p.trips_late, p.trips_skipped_stop, p.trips_untimed,
           p.median_worst_delay_s, p.stops_seen, p.newest
      from kreis_rows p join cities c on c.kreis = p.area
    union all
    select win.time_window, win.at, 'kreis', p.area, d.name, p.trips_observed, p.trips_late, p.trips_skipped_stop, p.trips_untimed,
           p.median_worst_delay_s, p.stops_seen, p.newest
      from kreis_rows p join districts d on d.kreis = p.area
     where not exists (select 1 from cities c where c.kreis = p.area)
  ) r
 order by r.time_window, r.level, r.area
