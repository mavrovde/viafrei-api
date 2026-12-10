package fixtures

// MapDelaySource is the estimated-timetable source of the examples' rail
// delay layer (mapDelayRows), registered with the other planted sources
// (nowSources).
const MapDelaySource = "delfi_et_ex"

// mapDelayCadenceS is MapDelaySource's cadence: about three years, so its
// check at the set's clock stays within three cadences of any run's.
const mapDelayCadenceS = 100_000_000

// mapDelayRows are a cancelled and a late call at the live map's first
// station (Berlin Hbf, mapStationRows) in the next hour of the database's
// own clock, of MapDelaySource: the platform's map counts its stations'
// next hour by the database's clock, not the service's, so the rows are
// planted relative to now(); what the answer shows of them (the station,
// its state, the source's register row and freshness) is fixed. The
// station gets the IFOPT the calls name when the register holds none.
const mapDelayRows = `-- The live map's rail delays at Berlin Hbf (fixtures.mapDelayRows).
update public.db_stations set ifopt = 'de:11000:900003201:ex'
 where name = 'Berlin Hbf' and source_id = 'db_stada' and ifopt is null;
insert into public.delfi_siri_et_calls_latest (stop_ref, service_day, journey_ref, visit, source_feed, observed_at, line,
                                               aimed_dep, expected_dep, delay_s, recorded, cancelled, journey_cancelled)
select s.ifopt, (v.at at time zone 'Europe/Berlin')::date, v.journey, 1, '` + MapDelaySource + `', now() - interval '1 minute', v.line,
       v.at, v.at + make_interval(secs => coalesce(v.delay, 0)), v.delay, false, v.cancelled, false
  from public.db_stations s,
       (values ('ex-rail-1', 'ICE 1', date_trunc('minute', now()) + interval '10 minutes', null::int, true),
               ('ex-rail-2', 'RE 1', date_trunc('minute', now()) + interval '20 minutes', 600, false),
               ('ex-rail-3', 'S 5', date_trunc('minute', now()) + interval '30 minutes', 0, false)) v(journey, line, at, delay, cancelled)
 where s.name = 'Berlin Hbf' and s.source_id = 'db_stada';
`
