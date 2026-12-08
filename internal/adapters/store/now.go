package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/now"
)

// The reads of Germany now: the live tiles of the site's home, each one
// statement on the platform's tables.

// nowPunctuality is the punctuality of the nation (level all), every Land
// and every kreisfreie Stadt (level city) over the platform's window, of
// the families $2, read from the Länder of $1 ('de': all sixteen,
// areaBound), each city with its place page's slug (the Gemeinde of its
// Kreis key and 000).
var nowPunctuality = namedOpaque("api_now_punctuality", `select p.area_level, p.area_code, p.area_name, p.trips_observed, p.trips_late, p.trips_skipped_stop,
       p.trips_untimed, p.median_worst_delay_s, p.stops_seen, p.observed_at,
       (select s.slug from place_slugs s where p.area_level = 'city' and s.ags = p.area_code || '000')
from (`+areaBound(relTransitPunctuality)+`) p
where p.area_level in ('all', 'land', 'city') and p.source_ref = any($2) and `+permitted("p")+`
order by p.area_level, p.area_code`, "text", "text[]")

// nowStations is each main station's last half hour of the realtime trip
// reports at its stops (the platform's station punctuality: trips, not
// reports; late past 300 s at least once; a trip whose timetable gives
// every stop one time left out as untimed), in the stations' order (their
// cities' population), each with its station page's slug and the family
// of the register's row it came from (rows of the families $1 the source
// rules let the audience read), over the half hour up to $2.
//
//nolint:misspell // MATERIALIZED is the SQL keyword
var nowStations = namedOpaque("api_now_stations", `SELECT s.ord, s.dhids[1] AS dhid, s.name, z.stops_known, z.trips_observed, z.trips_late, z.trips_skipped_stop,
       z.trips_untimed, z.median_worst_delay_s, z.newest, reg.slug, reg.source_id
  FROM ( VALUES (1,ARRAY['de:11000:900003201'::text],'Berlin Hbf'::text), (2,ARRAY['de:02000:10950'::text],'Hamburg Hbf'::text),
                (3,ARRAY['de:09162:100'::text],'München Hbf'::text), (4,ARRAY['de:05315:11201'::text],'Köln Hbf'::text),
                (5,ARRAY['de:06412:10'::text],'Frankfurt (Main) Hbf'::text), (6,ARRAY['de:08111:6115'::text],'Stuttgart Hbf'::text),
                (7,ARRAY['de:05111:18235'::text],'Düsseldorf Hbf'::text),
                (8,ARRAY['de:14713:8010205'::text, 'de:14713:8098205'::text],'Leipzig Hbf'::text)) s(ord, dhids, name)
  CROSS JOIN LATERAL ( WITH ids AS MATERIALIZED (
          SELECT st.id
            FROM unnest(s.dhids) h(dhid)
            JOIN stops st ON st.gtfs_feed_key = 1 AND st.deleted_at IS NULL AND (st.id = h.dhid OR st.id ~>=~ (h.dhid || ':'::text) AND st.id ~<~ (h.dhid || ';'::text) OR st.id ~>=~ (h.dhid || '_'::text) AND st.id ~<~ (h.dhid || '`+"`"+`'::text))
         ), w AS MATERIALIZED (
          SELECT d.trip_id, d.delay_s, d.schedule_relationship, d.observed_at
            FROM transit_delays d
           WHERE (d.stop_id IN ( SELECT ids.id FROM ids)) AND d.observed_at >= ($2::timestamptz - '00:30:00'::interval) AND d.observed_at <= $2::timestamptz
             AND d.source = 'delfi_rt_tu'::text AND (d.delay_s IS NOT NULL OR d.schedule_relationship = 'SKIPPED'::text)
         ), t0 AS (
          SELECT w.trip_id, bool_or(w.delay_s > 300) AS late, max(w.delay_s) AS worst,
                 bool_or(w.schedule_relationship = 'SKIPPED'::text) AS skipped, bool_or(w.delay_s IS NOT NULL) AS timed, max(w.observed_at) AS newest
            FROM w
           GROUP BY w.trip_id
         ), t AS (
          SELECT t_1.trip_id, t_1.late, t_1.worst, t_1.skipped, t_1.timed, t_1.newest,
                 CASE WHEN t_1.timed THEN (EXISTS ( SELECT 1 FROM gtfs_untimed_trips u WHERE u.gtfs_feed_key = 1 AND u.trip_id = t_1.trip_id)) ELSE false END AS untimed
            FROM t0 t_1
         )
  SELECT (( SELECT count(*) AS count FROM ids))::integer AS stops_known,
         count(*) FILTER (WHERE t.timed AND NOT t.untimed)::integer AS trips_observed,
         count(*) FILTER (WHERE t.timed AND t.late AND NOT t.untimed)::integer AS trips_late,
         count(*) FILTER (WHERE t.skipped)::integer AS trips_skipped_stop,
         count(*) FILTER (WHERE t.untimed)::integer AS trips_untimed,
         percentile_cont(0.5::double precision) WITHIN GROUP (ORDER BY (t.worst::double precision)) FILTER (WHERE t.timed AND NOT t.untimed)::integer AS median_worst_delay_s,
         max(t.newest) AS newest
    FROM t) z
  LEFT JOIN LATERAL (SELECT g.slug, r.source_id
          FROM db_stations r
          JOIN LATERAL (SELECT g.slug FROM station_slugs g WHERE g.station_no = r.station_no ORDER BY g.assigned_at DESC, g.slug LIMIT 1) g ON true
         WHERE r.ifopt = s.dhids[1] AND r.closed_at IS NULL AND r.source_id = ANY((`+ruledFamilies("$1::text[]")+`)::text[])
         ORDER BY (r.source_id = 'db_stada') DESC, r.station_no
         LIMIT 1) reg ON true
 ORDER BY s.ord`, "text[]", "timestamp with time zone")

// NowPunctuality reads every area's punctuality of the families
// (features.Now), from the kept read when it holds one (nowKeptRead).
func (s *Store) NowPunctuality(ctx context.Context, families []string) ([]now.AreaRow, error) {
	return nowKeptRead(ctx, s, "punctuality", [][]string{families}, s.nowFn(), func(ctx context.Context, _ time.Time) ([]now.AreaRow, error) {
		return s.nowPunctualityNow(ctx, families)
	})
}

// nowPunctualityNow reads every area's punctuality of the families now.
func (s *Store) nowPunctualityNow(ctx context.Context, families []string) ([]now.AreaRow, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]now.AreaRow, error) {
		rows, _ := run(ctx, tx, nowPunctuality, "de", families)
		return pgx.CollectRows(rows, func(r pgx.CollectableRow) (now.AreaRow, error) {
			var a now.AreaRow
			err := r.Scan(&a.Level, &a.Area, &a.Name, &a.Observed, &a.Late, &a.Skipped, &a.Untimed, &a.MedianWorstS, &a.Stops, &a.Newest, &a.Slug)
			return a, err
		})
	})
}

// NowStations reads the main stations' last half hour, each named by the
// register's rows of the families (features.Now), from the kept read when
// it holds one (nowKeptRead).
func (s *Store) NowStations(ctx context.Context, families []string, at time.Time) ([]now.StationRow, error) {
	return nowKeptRead(ctx, s, "stations", [][]string{families}, at, func(ctx context.Context, at time.Time) ([]now.StationRow, error) {
		return s.nowStationsAt(ctx, families, at)
	})
}

// nowStationsAt reads the main stations' half hour up to at.
func (s *Store) nowStationsAt(ctx context.Context, families []string, at time.Time) ([]now.StationRow, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]now.StationRow, error) {
		rows, _ := run(ctx, tx, nowStations, families, at)
		return pgx.CollectRows(rows, func(r pgx.CollectableRow) (now.StationRow, error) {
			var x now.StationRow
			err := r.Scan(&x.Ord, &x.Dhid, &x.Name, &x.StopsKnown, &x.Observed, &x.Late, &x.Skipped, &x.Untimed, &x.MedianWorstS, &x.Newest, &x.Slug, &x.SlugFamily)
			return x, err
		})
	})
}
