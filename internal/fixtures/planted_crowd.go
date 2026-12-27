package fixtures

import "strings"

// CrowdSource is the source of CrowdedContext's rows.
const CrowdSource = "crowd"

// Crowd is how many rows CrowdedContext plants of each kind.
const Crowd = "5000"

// CrowdedContext are the statements that plant Crowd wide rows of each of the
// kinds of the road context around 53.55, 9.99, all within ten kilometres: the
// most crowded place its read is planned and timed at. The rows are planted
// with the row triggers off: those take longer than the rows; the table is
// vacuumed as a table with a history is.
func CrowdedContext(kinds []string) []string {
	return []string{
		`insert into public.feed_catalog (feed_key, provider, display_name, licence_id, cadence_s) select '` + CrowdSource + `', 'p', 'crowd', licence_id, 3600 from public.feed_catalog limit 1`,
		`insert into control.feed_state (ledger, key, updated_at, last_success_at) values ('feed', '` + CrowdSource + `', now(), now())`,
		`set session_replication_role = replica`,
		`insert into public.road_context_features (source_feed, source_publisher, feature_id, kind, variant, name, detail_text, props, geom, anchor, content_hash, first_seen_at, last_seen_at)
		 select '` + CrowdSource + `', 'p', k.kind || i, k.kind, coalesce('{"detour": ["motor_vehicles", "cars"], "motorway_detour": ["signed", "signed"], "winter_service": ["priority_1", "priority_2"], "loading_zone": ["load_deliver", "alternating"], "pedestrian_zone_access": ["pedestrian_zone", "no_entry"], "traffic_signal": ["acoustic", "plain"], "signal_installation": ["junction", "other"], "border_crossing": ["federal", "other"]}'::jsonb -> k.kind ->> (i % 3 = 0)::int, case when i % 3 = 0 then 'covered' else 'plain' end), 'Platz ' || i, repeat('x', 60), jsonb_build_object('note', repeat('y', 200)), g.g, g.g, k.kind || i, now(), now()
		   from unnest('{` + strings.Join(kinds, ",") + `}'::text[]) k(kind) cross join generate_series(1, ` + Crowd + `) i
		  cross join lateral (select st_setsrid(st_makepoint(9.99 + ((i % 71) - 35) * 0.003, 53.55 + ((i % 73) - 36) * 0.0018), 4326) g) g`,
		`reset session_replication_role`,
		`create index if not exists road_context_features_feed_kind_open on public.road_context_features (source_feed, kind) where closed_at is null`,
		`vacuum analyze public.road_context_features`, //nolint:misspell // the SQL keyword
	}
}
