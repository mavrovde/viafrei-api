package store

var (
	// motorwayExitSummary is the road's motorway summary row as the
	// platform's motorway page reads it: when the worker last read the road
	// operator, the sweep it summed up and its counts.
	motorwayExitSummary = named("api_motorway_exit_summary", `
  select s.read_at, s.tick, s.closures, s.jams, s.warnings, s.roadworks
  from motorway_summary s
  where s.road = $1::text`, "text")
	// autobahnNewestTick is the road operator's newest sweep of any road in
	// the half hour before $1 (the platform's AUTOBAHN_NEWEST_TICK_SQL).
	autobahnNewestTick = named("api_autobahn_newest_tick", `
  select max(observed_at) as t
  from autobahn_events
  where observed_at > $1::timestamptz - interval '30 minutes' and observed_at <= $1::timestamptz`, "timestamptz")
)
