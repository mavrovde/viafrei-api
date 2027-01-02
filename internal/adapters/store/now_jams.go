package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/now"
)

// autobahnRawResolved is the road operator item's stored payload resolved
// (a repeated payload is stored once, under its hash), read only by its
// named fields.
const autobahnRawResolved = `cross join lateral (select autobahn_raw_resolve(e.raw, e.raw_hash, e.ext_id, e.observed_at) as raw offset 0) rr`

// nowJamsPolice are the police jam messages within $5 metres of each city
// ($1 longitudes, $2 latitudes, in the tile's order; $9 their municipality
// keys, whose place of the gazetteers $10 each row names), as the current site
// renderer reads them: of the sources $3 checked within $7 of their
// cadences at $4 (answered as the current ones, with their newest check),
// open, publishable and in force at $4, a jam record active by the
// publisher's own status, no all-clear in its own words without a jam
// beside it, a version at most $8 seconds old; nearest first, at most $6 a
// city, each city's whole count beside them. A city without one is one row
// without a message.
var nowJamsPolice = named("api_now_jams_police", `
with cur as (
    select coalesce(array_agg(f.feed_key order by f.feed_key), '{}'::text[]) as keys,
           max(f.checked_at) as checked_at
      from feed_checks f
     where f.feed_key = any((`+ruledFamilies("$3::text[]")+`)::text[])
       and (f.checked_at >= $4::timestamptz - make_interval(secs => $7::float8 * f.cadence_s) or (f.paused and f.checked_at is not null))
  )
  select c.ord::int as city, cur.keys as current_feeds, cur.checked_at,
         (select g.id::text from gazetteer_places g where g.kind = 'city' and g.source_id = any((`+ruledFamilies("$10::text[]")+`)::text[]) and g.closed_at is null and g.admin_code = ($9::text[])[c.ord] order by g.id limit 1) as place_id,
         j.feed_key, j.publication_id, j.overall_start, j.version_at, j.lat::float8, j.lon::float8, j.distance_m, j.total_rows, j.jam_type, j.length_affected, j.detail_text
    from unnest($1::float8[], $2::float8[]) with ordinality as c(lon, lat, ord)
   cross join cur
    left join lateral (
  with m as (
    select e.id, e.feed_key, e.source_id, e.publication_id, e.overall_start, e.last_seen_at,
           ST_Y(ST_PointOnSurface(e.geom)) as lat, ST_X(ST_PointOnSurface(e.geom)) as lon,
           ST_Distance(e.geom::geography, ST_SetSRID(ST_MakePoint(c.lon, c.lat), 4326)::geography)::int as distance_m,
           v.version_at
    from road_events e
    cross join lateral (
      select coalesce(case when x.vt is not null and pg_input_is_valid(x.vt, 'timestamptz') then x.vt::timestamptz end, e.first_seen_at) as version_at,
             coalesce(x.txt, '') as txt
        from (select jsonb_path_query_first(e.payload, '$.situationVersionTime."#text"') #>> '{}' as vt,
                     jsonb_path_query_first(e.payload, '$.situationRecord.generalPublicComment ? (!exists(@.commentType) || @.commentType."#text" == "description").comment.values.value."#text"') #>> '{}' as txt) x
      offset 0
    ) v
    where e.closed_at is null and e.deleted_at is null
      and `+keptMessages("e", "cur.keys")+`
      and e.geom is not null
      and e.geom && ST_Expand(ST_SetSRID(ST_MakePoint(c.lon, c.lat), 4326), $5::float8 / 60000.0)
      and ST_DWithin(e.geom::geography, ST_SetSRID(ST_MakePoint(c.lon, c.lat), 4326)::geography, $5::float8)
      and (e.overall_start is null or e.overall_start <= $4::timestamptz)
      and (e.overall_end is null or e.overall_end >= $4::timestamptz)
      and jsonb_path_exists(e.payload, '$.situationRecord[*] ? (@.abnormalTrafficType[*]."#text" like_regex "^(stationaryTraffic|queuingTraffic|slowTraffic|heavyTraffic)$" && @.validity[*].validityStatus[*]."#text" == "active")')
      and not (v.txt ~* '(besteht nicht mehr|beseitigt|geräumt|wieder (frei|offen|in Betrieb|in Kraft|befahrbar|verfügbar|planmäßig)|normalisiert|aufgehoben|beendet|nicht mehr zu rechnen|kein Zeitverlust mehr|keine Verkehrsbehinderung mehr|störungsfreier Verkehr|gebessert|verbessert|repariert)' and v.txt !~* '(stau|stockend|zähfließend|dichter verkehr)')
      and v.version_at >= $4::timestamptz - make_interval(secs => $8::float8)
  )
  select m.feed_key, m.publication_id, m.overall_start, m.version_at, m.last_seen_at, m.lat, m.lon, m.distance_m,
         (count(*) over ())::int as total_rows,
         t.jam_type, t.length_affected, t.detail_text
  from m
  left join lateral (
    select jsonb_path_query_first(x.payload, '$.situationRecord[*].abnormalTrafficType[*] ? (@."#text" like_regex "^(stationaryTraffic|queuingTraffic|slowTraffic|heavyTraffic)$")."#text"') #>> '{}' as jam_type,
           jsonb_path_query_first(x.payload, '$.situationRecord[*] ? (@.abnormalTrafficType[*]."#text" like_regex "^(stationaryTraffic|queuingTraffic|slowTraffic|heavyTraffic)$").groupOfLocations.**.lengthAffected."#text"') #>> '{}' as length_affected,
           `+wordsTold("x", "x.payload", "$4::timestamptz")+` as detail_text
      from road_events x
    where x.deleted_at is null and x.source_id = m.source_id and x.publication_id = m.publication_id and `+messageFree("x")+`
  ) t on true
  order by m.distance_m, m.version_at desc, m.publication_id
  limit $6::int
    ) j on true
   order by c.ord, j.distance_m, j.version_at desc, j.publication_id`, "float8[]", "float8[]", "text[]", "timestamptz", "float8", "int", "float8", "float8", "text[]", "text[]")

// jamsSeen are the operator's messages seen in the $7 seconds to $6, snapshots
// where where holds, messages of road_events where state does.
func jamsSeen(where, state string) operatorAsked {
	const at, window = "$6::timestamptz", "make_interval(secs => $7::int)"
	return operatorAsked{now: at, window: window, where: seenWithin(at, window) + ` and ` + where, state: state}
}

// jamsNewest are, of them, those of the newest reading of each road of the
// statement's roads.
var jamsNewest = func() operatorAsked {
	q := jamsSeen(`a.road in (select road from roads)`, `r.road_number in (select road from roads)`)
	q.from = `autobahn_events a
      join (select a.road, max(a.observed_at) as t from autobahn_events a where ` + q.where + ` group by a.road) p on p.road = a.road and p.t = a.observed_at`
	q.sited = true
	return q
}()

// nowJamsAutobahn are the road operator's jam warnings within $3 metres of
// each city ($1 longitudes, $2 latitudes) of the sources $5, at each road's
// newest sweep of the $7 seconds to $6, in force at $6, the segments of one
// site one jam; nearest first, at most $4 a city, each city's whole count
// beside them. A city without one is one row without a warning.
//
//nolint:misspell // materialized is the SQL keyword
var nowJamsAutobahn = namedOpaque("api_now_jams_autobahn", `
select c.ord::int as city, j.feed_key, j.road, j.ext_id, j.title, j.subtitle, j.abnormal_traffic_type, j.delay_s, j.lat::float8, j.lon::float8, j.distance_m, j.start_ts, j.total_rows
    from unnest($1::float8[], $2::float8[]) with ordinality as c(lon, lat, ord)
    left join lateral (
  with near as materialized (
    select e.road, e.geom from `+operatorMessages(jamsSeen("true", "true"))+` e
     where e.geom is not null
       and e.kind = 'warning' and e.abnormal_traffic_type = any(array['QUEUING_TRAFFIC', 'STATIONARY_TRAFFIC', 'SLOW_TRAFFIC', 'HEAVY_TRAFFIC']::text[])
       and e.place && ST_Expand(ST_SetSRID(ST_MakePoint(c.lon, c.lat), 4326), $3::float8 / 60000.0)
  ),
  roads as (
    select distinct n.road from near n
     where ST_DWithin(n.geom, ST_SetSRID(ST_MakePoint(c.lon, c.lat), 4326)::geography, $3::float8)
  ),
  m as (
    select distinct on (e.ext_id)
           e.source as feed_key, (select case when p is null or p ~ ('(^|[^0-9])' || substr(e.road, 2) || '([^0-9]|$)') then e.road else 'A' || substring(p from 'A\s?([0-9]{1,3})') end from substring(coalesce(e.title, '') from '^\s*(A\s?[0-9]{1,3}[a-z]?(?:(?:\s*[-,/_&+]\s*|\s+(?:und\s+)?)A\s?[0-9]{1,3}[a-z]?)*)') as p) as road, e.ext_id, e.title, e.subtitle, e.abnormal_traffic_type, e.delay_s,
           ST_Y(e.geom::geometry) as lat, ST_X(e.geom::geometry) as lon,
           ST_Distance(e.geom, ST_SetSRID(ST_MakePoint(c.lon, c.lat), 4326)::geography)::int as distance_m,
           rr.raw->>'startTimestamp' as start_ts,
           k.site
    from `+operatorMessages(jamsNewest)+` e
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
    cross join lateral (select (case when e.derived_site_key is not null and e.road is not null then e.derived_site_key else md5((jsonb_build_array(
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
    where e.kind = 'warning'
      and e.abnormal_traffic_type = any(array['QUEUING_TRAFFIC', 'STATIONARY_TRAFFIC', 'SLOW_TRAFFIC', 'HEAVY_TRAFFIC']::text[])
      and e.source = any((`+ruledFamilies("$5::text[]")+`)::text[])
      and e.geom is not null
      and ST_DWithin(e.geom, ST_SetSRID(ST_MakePoint(c.lon, c.lat), 4326)::geography, $3::float8)
      and not ((s.future or coalesce(s.starts_at > $6::timestamptz, false)) or (case
      when e.states_validity is false then false
      when e.validity_at_write is not null and $6::timestamptz >= e.observed_at and $6::timestamptz < e.validity_next_change then not e.validity_at_write
      else coalesce(not autobahn_validity_overlaps(rr.raw->'description', $6::timestamptz, $6::timestamptz), false) end))
    order by e.ext_id, e.observed_at desc
  ),
  f as (
    select m.feed_key, m.road, m.ext_id, m.title, m.subtitle, m.abnormal_traffic_type, m.delay_s, m.lat, m.lon, m.distance_m, m.start_ts,
           row_number() over (partition by m.site order by m.distance_m, m.ext_id) as rn
    from m
  )
  select m.feed_key, m.road, m.ext_id, m.title, m.subtitle, m.abnormal_traffic_type, m.delay_s, m.lat, m.lon,
         m.distance_m, m.start_ts, (count(*) over ())::int as total_rows
  from f as m
  where m.rn = 1
  order by m.distance_m, m.delay_s desc nulls last, m.ext_id
  limit $4::int
    ) j on true
   order by c.ord, j.distance_m, j.delay_s desc nulls last, j.ext_id`, "double precision[]", "double precision[]", "double precision", "integer", "text[]", "timestamp with time zone", "integer")

func jamPoints() (lons, lats []float64, ags []string) {
	for _, c := range now.JamCities {
		lons, lats, ags = append(lons, c.Lon), append(lats, c.Lat), append(ags, c.AGS)
	}
	return lons, lats, ags
}

// NowJamsPolice reads the police jam messages around the cities of the
// police sources families, each city's place of the gazetteers places.
//
// From the kept read when it holds one (nowKeptRead).
func (s *Store) NowJamsPolice(ctx context.Context, families, places []string, at time.Time) ([]now.PoliceJamRow, error) {
	return nowKeptRead(ctx, s, "jams_police", [][]string{families, places}, at, func(ctx context.Context, at time.Time) ([]now.PoliceJamRow, error) {
		return s.nowJamsPoliceAt(ctx, families, places, at)
	})
}

// nowJamsPoliceAt reads the police jam messages around the cities at at.
func (s *Store) nowJamsPoliceAt(ctx context.Context, families, places []string, at time.Time) ([]now.PoliceJamRow, error) {
	lons, lats, ags := jamPoints()
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]now.PoliceJamRow, error) {
		rows, _ := run(ctx, tx, nowJamsPolice, lons, lats, families, at, float64(now.JamRadiusM), now.JamRows,
			float64(now.JamCheckedIntervals), float64(now.JamSilenceS), ags, places)
		return pgx.CollectRows(rows, func(r pgx.CollectableRow) (now.PoliceJamRow, error) {
			var x now.PoliceJamRow
			var id *string
			var version *time.Time
			var lat, lon *float64
			var dist, total *int
			err := r.Scan(&x.City, &x.CurrentFeeds, &x.CheckedAt, &x.PlaceID, &x.Family, &id, &x.Start, &version, &lat, &lon, &dist, &total,
				&x.JamType, &x.Length, &x.Text)
			if err == nil && x.Family != nil {
				x.ID, x.VersionAt, x.Lat, x.Lon, x.DistanceM, x.Total = *id, *version, *lat, *lon, *dist, *total
			}
			return x, err
		})
	})
}

// NowJamsMotorway reads the road operator's jam warnings around the cities
// of the sources families.
//
// From the kept read when it holds one (nowKeptRead).
func (s *Store) NowJamsMotorway(ctx context.Context, families []string, at time.Time) ([]now.MotorwayJamRow, error) {
	return nowKeptRead(ctx, s, "jams_motorway", [][]string{families}, at, func(ctx context.Context, at time.Time) ([]now.MotorwayJamRow, error) {
		return s.nowJamsMotorwayAt(ctx, families, at)
	})
}

// nowJamsMotorwayAt reads the road operator's jam warnings around the
// cities at at.
func (s *Store) nowJamsMotorwayAt(ctx context.Context, families []string, at time.Time) ([]now.MotorwayJamRow, error) {
	lons, lats, _ := jamPoints()
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]now.MotorwayJamRow, error) {
		rows, _ := run(ctx, tx, nowJamsAutobahn, lons, lats, float64(now.JamRadiusM), now.JamRows, families, at, now.JamSweepS)
		return pgx.CollectRows(rows, func(r pgx.CollectableRow) (now.MotorwayJamRow, error) {
			var x now.MotorwayJamRow
			var road, id *string
			var lat, lon *float64
			var dist, total *int
			err := r.Scan(&x.City, &x.Family, &road, &id, &x.Title, &x.Subtitle, &x.JamType, &x.DelayS, &lat, &lon, &dist, &x.Start, &total)
			if err == nil && x.Family != nil {
				x.Road, x.ID, x.Lat, x.Lon, x.DistanceM, x.Total = *road, *id, *lat, *lon, *dist, *total
			}
			return x, err
		})
	})
}
