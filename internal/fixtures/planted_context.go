package fixtures

import "time"

// contextSources are Brandenburg's register of the road border crossings,
// Hamburg's signed motorway detours and Baden-Württemberg's standing
// detours, which the platform's register holds, under their real keys.
var contextSources = []string{"bb_grenzuebergaenge", "hh_bedarfsumleitungen", "bw_bedarfsumleitungen"}

// contextRows are, near RoadWeatherRoad's first location-code point, a
// border crossing on the road itself and one on another road; two pieces
// of one signed detour route, the nearer 220 m off the line, and a second
// route 440 m off it; two standing detours of the road, one from its first
// junction to a junction it does not have, one with no ends; a closed one;
// and the three sources' daily cadence in the feed catalogue. So the
// examples' borders part lists one crossing and its detours part two routes
// and two standing detours.
var contextRows = "-- Road context along " + RoadWeatherRoad + " (fixtures.contextRows).\n" +
	"insert into public.road_context_features (source_feed, source_publisher, feature_id, kind, variant, name, ref, detail_text, props, geom, anchor,\n" +
	"    content_hash, first_seen_at, last_seen_at)\n" +
	"select v.feed, 'Test', v.id, v.kind, v.variant, v.name, v.ref, v.detail, v.props::jsonb, g.g, g.g, v.id, '2026-03-01T00:00:00Z', '2026-03-29T00:00:00Z'\n" +
	"  from (select geom from public.tmc_locations where cid = 58 and tabcd = 1 and road_number = " + str(RoadWeatherRoad) + " order by lcd limit 1) t\n" +
	"  cross join (values\n" +
	"    ('bb_grenzuebergaenge', 'ex-g1', 'border_crossing', 'motorway', 'Grenzübergang Nord', " + str(RoadWeatherRoad) + ", 'Rund um die Uhr geöffnet', '{}', 0.0009),\n" +
	"    ('bb_grenzuebergaenge', 'ex-g2', 'border_crossing', 'federal', 'Grenzübergang Ost', 'B1', null, '{}', 0.0009),\n" +
	"    ('hh_bedarfsumleitungen', 'ex-u1', 'motorway_detour', 'signed', 'U 7', null, null, '{\"valid_from\": \"2026-01-01\"}', 0.002),\n" +
	"    ('hh_bedarfsumleitungen', 'ex-u2', 'motorway_detour', 'signed', 'U 7', null, null, '{}', 0.0035),\n" +
	"    ('hh_bedarfsumleitungen', 'ex-u3', 'motorway_detour', 'signed', 'U 9', null, null, '{}', 0.004)\n" +
	"  ) v(feed, id, kind, variant, name, ref, detail, props, dlat)\n" +
	"  cross join lateral (select st_setsrid(st_makepoint(st_x(t.geom::geometry), st_y(t.geom::geometry) + v.dlat), 4326) g) g;\n" +
	"insert into public.bw_detours (version_date, source_url, sheet_row, autobahn, autobahn_raw, direction, extra, u_number,\n" +
	"    from_junction_no, from_junction, to_junction_no, to_junction, route, first_seen_at, last_seen_at, closed_at, source_feed, source_publisher)\n" +
	"select '2026-03-01', 'https://bw-bedarfsumleitungen.example/u.xlsx', v.n, " + str(RoadWeatherRoad) + ", 'A 101', v.dir, v.extra, v.u, v.fno, v.f, v.tno, v.t, v.route,\n" +
	"       '2026-03-01T00:00:00Z', '2026-03-29T00:00:00Z', v.closed, 'bw_bedarfsumleitungen', 'Test'\n" +
	"  from (values (2, 'Süd', null, 'U 12', '1', 'Sausneskamp', '9', 'Fernhafen', 'Über die B 101 und die L 3', null::timestamptz),\n" +
	"               (3, 'Nord', 'nur Lkw', 'U 14', null, null, null, null, null, null),\n" +
	"               (4, 'Süd', null, 'U 10', '1', 'Sausneskamp', null, null, null, '2026-03-01T00:00:00Z')\n" +
	"  ) v(n, dir, extra, u, fno, f, tno, t, route, closed);\n" +
	"insert into public.feed_catalog (feed_key, provider, display_name, licence_id, cadence_s)\n" +
	"select k, 'Test', k, (select licence_id from public.feed_catalog limit 1), 86400 from unnest(array['bb_grenzuebergaenge', 'hh_bedarfsumleitungen', 'bw_bedarfsumleitungen']) k\n" +
	"    on conflict (feed_key) do update set cadence_s = 86400, closed_at = null;\n"

// plantContext checks contextSources, each a minute before at
// on a daily cadence, and writes contextRows.
func (g *gen) plantContext(at time.Time) {
	g.w.begin("source_freshness", "source_ref", "data_as_of", "confirmed_at", "confirm_interval_s")
	for _, s := range contextSources {
		g.w.row(str(s), ts(at.Add(-time.Minute)), ts(at.Add(-time.Minute)), num(86400))
	}
	g.w.end()
	g.w.write(contextRows)
}
