package fixtures

import (
	"fmt"
	"strings"
	"time"
)

// nowSources are the families Germany now reads that the platform's
// register lacks, registered under their real keys with their real licences
// and use classes (the read contract maps tripupdates to the transit domain,
// nms_events to roads). The register already holds the others the tiles
// read: the road operator (autobahn), the location-code list (bast_lcl), the
// gazetteer (bkg_gvisys), the timetable (delfi_static) and the station
// register (db_stada).
var nowSources = []struct {
	ref, domain, licence string
	uses                 []string
	cadenceS             int
}{
	// DELFI's realtime Trip Updates: share-alike, not for commercial use.
	{"tripupdates", "transit", "CC BY-SA 4.0", []string{"consumer", "non_commercial"}, 60},
	// The police traffic messages relayed nationwide.
	{"nms_events", "roads", "dl-de/zero-2-0", []string{"consumer", "non_commercial", "commercial"}, 300},
	// The road-weather stations and their forecast (roadWeatherRows), not
	// read by Germany now, registered here with the others the platform's
	// register lacks.
	{"dwd_road_catalogue", "weather", "CC BY 4.0", []string{"consumer", "non_commercial", "commercial"}, 86400},
	{"dwd_road_forecast", "weather", "CC BY 4.0", []string{"consumer", "non_commercial", "commercial"}, 900},
	// The estimated timetables the live map's rail delays count
	// (mapDelayRows): share-alike. The platform's map takes a call only of a
	// source checked within three cadences by the database's own clock, so
	// this one's cadence spans the years between the set's clock and any
	// run's.
	{MapDelaySource, "transit", "CC BY-SA 4.0", []string{"consumer", "non_commercial", "commercial"}, mapDelayCadenceS},
}

// nowLicences are the licences of nowSources the set's families do not
// already name.
var nowLicences = []string{"dl-de/zero-2-0"}

// NowStation is the main station the examples' station tile reports on, and
// NowRoad the motorway their reports and jams lie on (no generated road's:
// those are numbered from A100).
const (
	NowStation = "de:11000:900003201"
	NowRoad    = "A10"
)

// nowCities are the ten jam cities' municipalities, as the gazetteer
// names, places and counts them, each with its place page's slug.
var nowCities = []struct {
	name, ags, slug string
	lat, lon        float64
	population      int
}{
	{"Berlin", "11000000", "berlin", 52.51767, 13.40554, 3755251}, {"Hamburg", "02000000", "hamburg", 53.55068, 9.99697, 1892122},
	{"München", "09162000", "muenchen", 48.14344, 11.5736, 1512491}, {"Köln", "05315000", "koeln", 50.93811, 6.95707, 1084831},
	{"Frankfurt am Main", "06412000", "frankfurt-am-main", 50.11088, 8.68243, 775790}, {"Düsseldorf", "05111000", "duesseldorf", 51.22422, 6.78007, 631217},
	{"Stuttgart", "08111000", "stuttgart", 48.77582, 9.17773, 633484}, {"Leipzig", "14713000", "leipzig", 51.33829, 12.37793, 619879},
	{"Dortmund", "05913000", "dortmund", 51.51417, 7.46416, 595471}, {"Essen", "05113000", "essen", 51.45584, 7.01258, 586608},
}

// plantNow writes what Germany now reads at the clock at: the register rows
// of nowSources and their freshness (and the road operator's), the main
// station's stop with Trip Updates reports of the half hour before at, the
// road operator's closure and jam warning of its sweep a minute before at
// with the named junctions near them, a police jam message near Berlin of a
// publisher checked a minute before at, and each jam city's gazetteer
// municipality. Every value is fixed: no random draw, no read of the wall
// clock.
func (g *gen) plantNow(at time.Time) {
	g.w.begin("licence", "licence_code", "licence_url")
	for _, c := range nowLicences {
		g.w.row(str(c), str(licenceURL(c)))
	}
	g.w.begin("source", "source_ref", "domain", "licence_code", "attribution_text", "changes_statement", "terms_url",
		"acceptance_required", "use_classes", "freshness_target_s", "stale_after_s", "review_signed_on", "register_version")
	for _, s := range nowSources {
		g.w.row(str(s.ref), str(s.domain), str(s.licence), str("Synthetic data under the key "+s.ref+", licence "+s.licence+"."), null,
			str("https://"+strings.ReplaceAll(s.ref, "_", "-")+".example/terms"), boolean(false), array(s.uses...), num(s.cadenceS), num(3*s.cadenceS),
			date(time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC)), date(time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)))
	}
	ago := func(m int) time.Time { return at.Add(-time.Duration(m) * time.Minute) }
	g.w.begin("source_freshness", "source_ref", "data_as_of", "confirmed_at", "confirm_interval_s")
	for _, s := range nowSources {
		g.w.row(str(s.ref), ts(ago(1)), ts(ago(1)), num(s.cadenceS))
	}
	g.w.row(str("autobahn"), ts(ago(1)), ts(ago(1)), num(60))
	// The location-code list's junctions of the road, around the reports.
	g.w.begin("junction", "junction_id", "road_ref", "number", "name", "junction_kind", "location", "state_code")
	for i, j := range []struct {
		name string
		at   lonLat
	}{{"Dreieck Havelland", lonLat{13.0631, 52.5935}}, {"Falkensee", lonLat{13.0938, 52.5739}}, {"Berlin-Spandau", lonLat{13.1365, 52.5622}}} {
		kind := "junction"
		if i == 0 {
			kind = "triangle"
		}
		g.w.row(str(fmt.Sprintf("58:1:%d", 990001+i)), str(NowRoad), str(num(i+26)), str(j.name), str(kind), point(j.at), null)
	}
	// The main station in the first timetable, in DB's station register
	// (which gives it its slug).
	g.w.begin("stop_place", "stop_place_id", "name", "location", "source_ref", "municipality_name")
	g.w.row(str("1:"+NowStation), str("Berlin Hbf"), point(lonLat{13.369545, 52.525592}), str("delfi_static"), str("Berlin"))
	g.w.end()
	g.w.write(nowRows(at))
}

// nowRows are plantNow's rows no relation of the read contract carries,
// written to the platform's tables as the platform's loaders write them:
// Trip Updates reports with no planned timetable behind them (a call
// observation is seeded only on a planned trip, and seed_call_observation
// coalesces a null delay to 0, which would turn the SKIPPED report below into
// a timed trip), the road operator's sweep
// (the contract's traffic view shows only the sweeps of the last day by the
// database's own clock, not the service clock's), the road operator's named
// junctions on their road, a police message with its message payload, and the
// Gemeinden with their population and place page slugs.
func nowRows(at time.Time) string {
	t := func(m int) string { return ts(at.Add(-time.Duration(m) * time.Minute)) }
	pt := func(lon, lat float64) string {
		return "st_setsrid(st_makepoint(" + coord(lon) + ", " + coord(lat) + "), 4326)"
	}
	road := str(NowRoad)
	// The gazetteer's rows are loaded with the set, as the junctions' cities
	// are (the coverage states each kind's newest load).
	loaded := ts(ReferenceInstant)
	var b strings.Builder
	w := func(parts ...string) { b.WriteString(strings.Join(parts, "")) }
	w("-- Germany now (fixtures.plantNow).\n")
	// The main station's reports of the half hour.
	w("select vf_test.ensure_day('public.transit_delays', ", t(20), ");\n")
	w("insert into public.transit_delays (observed_at, feed_ts, trip_id, stop_id, stop_sequence, delay_s, schedule_relationship, source) values\n")
	for i, d := range []struct {
		trip       string
		ago        int
		delay, rel string
	}{{"ex-t1", 20, "120", "SCHEDULED"}, {"ex-t2", 12, "480", "SCHEDULED"}, {"ex-t3", 6, "0", "SCHEDULED"}, {"ex-t4", 3, "null", "SKIPPED"}} {
		if i > 0 {
			w(",\n")
		}
		w("  (", t(d.ago), ", ", t(d.ago), ", ", str(d.trip), ", ", str(NowStation), ", 1, ", d.delay, ", ", str(d.rel), ", 'delfi_rt_tu')")
	}
	w(";\n")
	// The road operator's sweep a minute before at: a closure, and a jam
	// warning near Berlin.
	w("select vf_test.ensure_day('public.autobahn_events', ", t(1), ");\n")
	w("insert into public.autobahn_roads (road) values (", road, ") on conflict do nothing;\n")
	w("insert into public.autobahn_events (observed_at, road, kind, ext_id, title, subtitle, abnormal_traffic_type, delay_s, geom, source) values\n")
	w("  (", t(1), ", ", road, ", 'closure', 'ex-c1', 'A10 | AS Falkensee - AS Berlin-Spandau', 'Dreieck Havelland -> Dreieck Oranienburg', null, null, ",
		pt(13.1150, 52.5680), "::geography, 'autobahn'),\n")
	w("  (", t(1), ", ", road, ", 'warning', 'ex-w1', 'A10 | AS Berlin-Spandau - AS Falkensee', 'Dreieck Oranienburg -> Dreieck Havelland', 'QUEUING_TRAFFIC', 900, ",
		pt(13.1250, 52.5650), "::geography, 'autobahn');\n")
	// The junctions' neighbour links, as the location-code list chains a
	// road's points (the junction relation carries none): Dreieck Havelland,
	// Falkensee, Berlin-Spandau, each the positive neighbour of the one
	// before, so the road's line runs through them and a report's place
	// along it is measured.
	w("update public.tmc_locations set pos_off_lcd = lcd + 1 where cid = 58 and tabcd = 1 and road_number = ", road, " and lcd in (990001, 990002);\n")
	// The road operator's named junctions, which a report is placed by.
	w("insert into public.gazetteer_places (kind, name, name_norm, source_id, external_id, road, geom, first_seen_at, last_seen_at) values\n")
	w("  ('junction', 'AS Falkensee', 'as falkensee', 'autobahn', 'ex-j-falkensee', ", road, ", ", pt(13.0938, 52.5739), "::geography, ", loaded, ", ", loaded, "),\n")
	w("  ('junction', 'AS Berlin-Spandau', 'as berlin-spandau', 'autobahn', 'ex-j-berlin-spandau', ", road, ", ", pt(13.1365, 52.5622), "::geography, ", loaded, ", ", loaded, ");\n")
	// The police relay's jam message near Berlin, its version five minutes
	// before at.
	w("insert into public.road_events (feed_key, source_id, publication_id, version, payload, event_type, road_number, geom,\n",
		"    overall_start, overall_end, source_feed, feed_ts, first_seen_at, updated_at, last_seen_at) values\n",
		"  ('nms_events', 'nms', 'ex-p1', 1, jsonb_build_object('situationVersionTime', jsonb_build_object('#text', ", t(5), "),\n",
		"    'situationRecord', jsonb_build_array(jsonb_build_object(\n",
		"      'abnormalTrafficType', jsonb_build_array(jsonb_build_object('#text', 'queuingTraffic')),\n",
		"      'validity', jsonb_build_array(jsonb_build_object('validityStatus', jsonb_build_array(jsonb_build_object('#text', 'active')))),\n",
		"      'generalPublicComment', jsonb_build_object('comment', jsonb_build_object('values', jsonb_build_object('value',\n",
		"        jsonb_build_object('#text', 'A10 Berliner Ring Richtung Dreieck Havelland, zwischen Berlin-Spandau und Falkensee 2 km Stau'))))))),\n",
		"    'AbnormalTraffic', ", road, ", ", pt(13.1400, 52.5600), ", ", t(60), ", null, 'nms_events', ", t(5), ", ", t(5), ", ", t(5), ", ", t(5), ");\n")
	// Each jam city's municipality in the gazetteer, and its place page.
	w("insert into public.gazetteer_places (kind, name, name_norm, admin_code, population, source_id, external_id, geom, first_seen_at, last_seen_at) values\n")
	for i, c := range nowCities {
		if i > 0 {
			w(",\n")
		}
		w("  ('city', ", str(c.name), ", ", str(strings.ToLower(c.name)), ", ", str(c.ags), ", ", num(c.population), ", 'bkg_gvisys', ", str("ex-"+c.ags), ", ",
			pt(c.lon, c.lat), "::geography, ", loaded, ", ", loaded, ")")
	}
	w(";\n")
	w("insert into public.place_slugs (ags, slug, name) values\n")
	for i, c := range nowCities {
		if i > 0 {
			w(",\n")
		}
		w("  (", str(c.ags), ", ", str(c.slug), ", ", str(c.name), ")")
	}
	w("\non conflict do nothing;\n")
	return b.String()
}
