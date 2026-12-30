package fixtures

import "time"

// citySources are the sources of cityRows, which the platform's register
// holds, under their real keys: a city's measured street state, its
// counting sites and their counts, its winter service, and the share-alike
// coach timetable with its predictions; the cameras' is WebcamsSource,
// which plantWebcams checks.
var citySources = []string{"hh_verkehrslage", "hh_verkehrszaehlstellen", "hh_verkehrszaehlung", "karlsruhe_winterdienst",
	"flix-agencies", "flix-routes", "flix-service-dates", "flix-stop-times", "flix-stops", "flix-trip-updates", "flix-trips"}

// cityRows are, around 48.388, 7.521 and as of at: two street segments that
// are not flowing, measured four minutes before; a cross-section counted in
// both directions in the quarter hour that ended ten minutes before, with
// the same quarter hour's counts of the eight days before; two streets of a
// winter service, a detour running now and a camera; and a coach station
// with a coach predicted five minutes late, a cancelled one and a train.
// So the examples of listCityTraffic, listRoadContext and
// listCoachDepartures each list what they document.
func cityRows(at time.Time) string {
	now := ts(at) + "::timestamptz"
	count := "(date_bin('15 minutes', " + now + " - interval '10 minutes', '2000-01-01Z') - interval '15 minutes')"
	return "-- The streets, coaches and road context of a town (fixtures.cityRows).\n" +
		"insert into public.city_traffic_segments (id, segment_key, road_class, geom, first_seen_at, last_seen_at, source_feed, source_publisher)\n" +
		"select v.id, 'ex-' || v.id, v.class, st_setsrid(st_makeline(st_makepoint(7.519, 48.388 + v.d), st_makepoint(7.523, 48.388 + v.d)), 4326)::geography, " + now + ", " + now + ", 'hh_verkehrslage', 'Test'\n" +
		"  from (values (990001, 'Hauptverkehrsstraße', 0.002), (990002, 'Sammelstraße', 0.004)) v(id, class, d);\n" +
		"insert into public.city_traffic_pulls (feed_key, observed_at, measured_at, segments, listing) values ('hh_verkehrslage', " + now + " - interval '2 minutes', " + now + " - interval '4 minutes', 2, 'not_free')\n" +
		"    on conflict (feed_key) do update set observed_at = excluded.observed_at, measured_at = excluded.measured_at, listing = excluded.listing;\n" +
		"insert into public.city_traffic_state (segment_id, status, level, status_since, last_seen_at, source_feed, source_publisher)\n" +
		"values (990001, 'dicht', 'heavy', " + now + " - interval '20 minutes', " + now + " - interval '2 minutes', 'hh_verkehrslage', 'Test'),\n" +
		"       (990002, 'zäh', 'congested', " + now + " - interval '9 minutes', " + now + " - interval '2 minutes', 'hh_verkehrslage', 'Test');\n" +
		"insert into public.traffic_count_sites (id, source_feed, site_key, location_key, section_key, scope, name, direction, geom, vehicles_stream, first_seen_at, last_seen_at, source_publisher)\n" +
		"select v.id, 'hh_verkehrszaehlstellen', 'ex-' || v.id, 'ex', 'ex:1', v.scope, v.name, v.dir, st_setsrid(st_makepoint(7.521, 48.389 + v.d), 4326)::geography, 's', " + now + ", " + now + ", 'Test'\n" +
		"  from (values (990011, 'both', 'Zählstelle Sausneskamp', null, 0.0), (990012, 'one', 'Zählstelle Sausneskamp 1', 'Nord nach Süd', 0.0001), (990013, 'one', 'Zählstelle Sausneskamp 2', 'Süd nach Nord', 0.0002)) v(id, scope, name, dir, d);\n" +
		"insert into public.feed_catalog (feed_key, provider, display_name, licence_id) values ('hh_verkehrszaehlung', 'test', 'Verkehrszählung Kfz Hamburg', 'hh_verkehrszaehlung') on conflict (feed_key) do nothing;\n" +
		"insert into public.traffic_count_latest (site_id, measure, interval_start, interval_end, vehicles, result_time, observed_at, source_feed, source_publisher)\n" +
		"select v.id, v.m, " + count + ", " + count + " + interval '15 minutes', v.n, " + now + ", " + now + ", 'hh_verkehrszaehlung', 'Test'\n" +
		"  from (values (990011, 'vehicles', 64), (990011, 'heavy', 5), (990012, 'vehicles', 29), (990013, 'vehicles', 35)) v(id, m, n);\n" +
		"insert into public.traffic_count_ticks (observed_at, site_id, measure, interval_start, interval_end, vehicles, result_time, source_feed)\n" +
		"select now() - make_interval(secs => d), v.id, 'vehicles', s.s, s.s + interval '15 minutes', v.n + d, s.s, 'hh_verkehrszaehlung'\n" +
		"  from generate_series(1, 8) d\n" +
		"  cross join lateral (select (((" + count + " at time zone 'Europe/Berlin') - make_interval(days => d)) at time zone 'Europe/Berlin') s) s\n" +
		"  cross join (values (990011, 90), (990012, 45), (990013, 45)) v(id, n);\n" +
		"insert into public.road_context_features (source_feed, source_publisher, feature_id, kind, variant, name, props, geom, anchor, content_hash, first_seen_at, last_seen_at)\n" +
		"select 'karlsruhe_winterdienst', 'Test', v.id, v.kind, v.variant, v.name, v.props::jsonb, g.g, g.g, v.id, " + now + ", " + now + " - interval '1 hour'\n" +
		"  from (values ('ex-w1', 'winter_service', 'priority_1', 'Hauptstraße', '{}', 0.001), ('ex-w2', 'winter_service', 'priority_2', 'Brückenweg', '{}', 0.002),\n" +
		"               ('ex-d1', 'detour', 'motor_vehicles', 'B 5, Ortsdurchfahrt', '{\"valid_from\": \"2026-03-01\", \"valid_to\": \"2026-04-30\", \"extra_km\": 9.1, \"extra_min\": 9}', 0.003)) v(id, kind, variant, name, props, d)\n" +
		"  cross join lateral (select st_setsrid(st_makepoint(7.521, 48.388 + v.d), 4326) g) g;\n" +
		"insert into public.hh_cameras (camera_id, location_label, geom, first_seen_at, last_seen_at, source_feed, source_publisher)\n" +
		"values ('ex-1', 'Hauptstraße / Brückenweg', st_setsrid(st_makepoint(7.521, 48.39), 4326), " + now + ", " + now + " - interval '1 hour', 'hh_verkehrskameras', 'Test');\n" +
		coachRows(now) +
		"insert into public.feed_catalog (feed_key, provider, display_name, licence_id, cadence_s)\n" +
		"select k, 'Test', k, (select licence_id from public.feed_catalog limit 1), 86400 from unnest(array['karlsruhe_winterdienst', 'flix-trip-updates']) k\n" +
		"    on conflict (feed_key) do update set cadence_s = 86400, closed_at = null;\n"
}

// coachRows are the coach station of cityRows, now an SQL instant.
func coachRows(now string) string {
	day := "(" + now + " at time zone 'UTC')::date"
	secs := func(minutes string) string {
		return "extract(epoch from " + now + " + interval '" + minutes + " minutes' - (" + day + "::timestamp at time zone 'UTC'))::int"
	}
	return "insert into domains.transit_agencies_odbl (source_id, external_id, agency_name, agency_timezone, feed_version) values ('flix-agencies', 'ex', 'Reisebus Beispiel', 'UTC', 'ex');\n" +
		"insert into domains.transit_stops_odbl (source_id, external_id, stop_name, geom, feed_version)\n" +
		"values ('flix-stops', 'ex-zob', 'Sausneskamp ZOB', st_setsrid(st_makepoint(7.524, 48.387), 4326), 'ex'), ('flix-stops', 'ex-end', 'Fernhafen', st_setsrid(st_makepoint(9.9, 53.5), 4326), 'ex');\n" +
		"insert into domains.transit_routes_odbl (source_id, external_id, agency_id, route_short_name, route_type, feed_version)\n" +
		"values ('flix-routes', 'ex-bus', 'ex', 'Reisebus N05', 3, 'ex'), ('flix-routes', 'ex-rail', 'ex', 'Reisezug X10', 2, 'ex');\n" +
		"insert into domains.transit_trips_odbl (source_id, external_id, route_id, service_id, feed_version)\n" +
		"values ('flix-trips', 'ex-t1', 'ex-bus', 'ex', 'ex'), ('flix-trips', 'ex-t2', 'ex-bus', 'ex', 'ex'), ('flix-trips', 'ex-t3', 'ex-rail', 'ex', 'ex');\n" +
		"insert into domains.transit_service_dates_odbl (source_id, external_id, service_id, service_date, feed_version) values ('flix-service-dates', 'ex', 'ex', " + day + ", 'ex');\n" +
		"insert into domains.transit_stop_times_odbl (source_id, external_id, trip_id, stop_sequence, stop_id, departure_s, arrival_s, feed_version)\n" +
		"select 'flix-stop-times', v.t || v.n, v.t, v.n, v.stop, v.s, v.s, 'ex'\n" +
		"  from (values ('ex-t1', 1, 'ex-zob', " + secs("20") + "), ('ex-t2', 1, 'ex-zob', " + secs("50") + "), ('ex-t3', 1, 'ex-zob', " + secs("80") + "),\n" +
		"               ('ex-t1', 2, 'ex-end', " + secs("300") + "), ('ex-t2', 2, 'ex-end', " + secs("300") + "), ('ex-t3', 2, 'ex-end', " + secs("300") + ")) v(t, n, stop, s);\n" +
		"insert into domains.transit_trip_updates_odbl (source_id, external_id, entity_id, trip_id, start_date, trip_relationship, trip_delay_s, observed_at)\n" +
		"values ('flix-trip-updates', 'ex-t1', 'ex-t1', 'ex-t1', " + day + ", 'SCHEDULED', 300, " + now + " - interval '1 minute'),\n" +
		"       ('flix-trip-updates', 'ex-t2', 'ex-t2', 'ex-t2', " + day + ", 'CANCELED', null, " + now + " - interval '30 minutes');\n"
}

// cityRegisterRows catalogue those of citySources the register holds under
// another entry, each linked to it: the counting sites and the timetable's
// parts.
const cityRegisterRows = "-- The sources of the city rows kept under another entry (fixtures.cityRegisterRows).\n" +
	"insert into public.feed_catalog (feed_key, provider, display_name, licence_id, cadence_s)\n" +
	"select v.k, 'Test', v.n, (select licence_id from public.feed_catalog limit 1), 86400\n" +
	"  from (values ('hh_verkehrszaehlstellen', 'Zählstellen'), ('flix-agencies', 'Fernbus: Betreiber'), ('flix-routes', 'Fernbus: Linien'), ('flix-service-dates', 'Fernbus: Betriebstage'),\n" +
	"               ('flix-stop-times', 'Fernbus: Zeiten'), ('flix-stops', 'Fernbus: Halte'), ('flix-trip-updates', 'Fernbus: Prognosen'), ('flix-trips', 'Fernbus: Fahrten')) v(k, n)\n" +
	"    on conflict (feed_key) do nothing;\n" +
	"insert into public.feed_source_links (feed_key, source_id)\n" +
	"select k, case when k like 'flix-%' then 'flix_transit' else 'hh_verkehrszaehlung' end from unnest(array['hh_verkehrszaehlstellen', 'flix-agencies', 'flix-routes', 'flix-service-dates',\n" +
	"       'flix-stop-times', 'flix-stops', 'flix-trip-updates', 'flix-trips']) k\n" +
	"    on conflict do nothing;\n"

// plantCity catalogues the sources of cityRegisterRows, checks citySources a minute before at on a daily cadence and
// writes cityRows.
func (g *gen) plantCity(at time.Time) {
	g.w.write(cityRegisterRows)
	g.w.begin("source_freshness", "source_ref", "data_as_of", "confirmed_at", "confirm_interval_s")
	for _, s := range citySources {
		g.w.row(str(s), ts(at.Add(-time.Minute)), ts(at.Add(-time.Minute)), num(86400))
	}
	g.w.end()
	g.w.write(cityRows(at))
}
