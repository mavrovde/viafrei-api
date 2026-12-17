package store

var (
	// motorwayExitSummary is the road's motorway summary row as the
	// platform's motorway page reads it: when the worker last read the road
	// operator, the sweep it summed up, its counts, and whether the worker
	// wrote the page's lists beside it at that sweep (page_listing and
	// page_warnings, both or neither read).
	motorwayExitSummary = namedOpaque("api_motorway_exit_summary", `
  select s.read_at, s.tick, s.closures, s.jams, s.warnings, s.roadworks,
         s.page_listing is not null and s.page_warnings is not null as held
  from motorway_summary s
  where s.road = $1::text`, "text")
	// motorwayExitHeldListing is the page's closures and works the summary
	// worker wrote beside the road's row at its sweep (page_listing: the
	// listing's rows as the road status listing gives them, at most its
	// page's share per class), in their order, as roadStatusAutobahn's
	// columns.
	motorwayExitHeldListing = namedOpaque("api_motorway_exit_held_listing", `
  select x.feed_key, x.road, x.kind, x.ext_id, x.title, x.subtitle, x.extent, x.lat, x.lon, x.is_blocked, x.start_ts,
         x.description, x.observed_at, x.distance_m, x.segments, x.total_rows, x.total_closed, x.near_rows, x.near_closed,
         x.feed_keys, x.class_rn
  from motorway_summary s
  cross join lateral jsonb_array_elements(coalesce(s.page_listing, '[]'::jsonb)) with ordinality as a(row, o)
  cross join lateral jsonb_to_record(a.row) as x(feed_key text, road text, kind text, ext_id text, title text, subtitle text, extent text,
         lat float8, lon float8, is_blocked text, start_ts text, description jsonb, observed_at timestamptz, distance_m int, segments int,
         total_rows int, total_closed int, near_rows int, near_closed int, feed_keys text[], class_rn bigint)
  where s.road = $1::text
  order by a.o`, "text")
	// motorwayExitHeldWarnings is the page's warnings the summary worker
	// wrote beside the road's row at its sweep (page_warnings: the road's
	// first warnings of the events statement), in their order, as
	// motorwayEvents' columns.
	motorwayExitHeldWarnings = namedOpaque("api_motorway_exit_held_warnings", `
  select x.road, x.kind, x.ext_id, x.title, x.subtitle, x.abnormal_traffic_type, x.delay_s, x.extent, x.lat, x.lon,
         x.start_ts, x.starts_at, x.description, x.is_blocked, x.avg_speed, x.segments, x.filed_road,
         x.site_ext_ids, x.site_extents, x.route_recommendation
  from motorway_summary s
  cross join lateral jsonb_array_elements(coalesce(s.page_warnings, '[]'::jsonb)) with ordinality as a(row, o)
  cross join lateral jsonb_to_record(a.row) as x(road text, kind text, ext_id text, title text, subtitle text, abnormal_traffic_type text,
         delay_s int, extent text, lat float8, lon float8, start_ts text, starts_at timestamptz, description jsonb, is_blocked text,
         avg_speed text, segments int, filed_road text, site_ext_ids text[], site_extents text[], route_recommendation jsonb)
  where s.road = $1::text
  order by a.o`, "text")
	// autobahnNewestTick is the road operator's newest sweep of any road in
	// the half hour before $1 (the platform's AUTOBAHN_NEWEST_TICK_SQL).
	autobahnNewestTick = named("api_autobahn_newest_tick", `
  select max(observed_at) as t
  from autobahn_events
  where observed_at > $1::timestamptz - interval '30 minutes' and observed_at <= $1::timestamptz`, "timestamptz")
)
