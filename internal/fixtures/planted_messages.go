package fixtures

import (
	"strings"
	"time"
)

// messageSources are Schleswig-Holstein's police messages and its bridge
// states, which the platform's register lacks, under their real keys. The
// synthetic rows carry a licence the set already registers. The national
// relay (nms_events), registered by plantNow, lists nothing on the road:
// Germany now reads its every message.
var messageSources = []string{"traffic_sh", "bridges_sh"}

// messageRows are, at RoadWeatherRoad's first location-code point, a
// police accident message and a police obstruction message with its place
// in the publisher's words, both filed under the road, and a bridge's
// closure with its name and state text, each in force since
// an hour before at; so the examples' messages part lists two messages and
// its bridges part one bridge.
func messageRows(at time.Time) string {
	t := func(m int) string { return ts(at.Add(-time.Duration(m) * time.Minute)) }
	comment := func(kind, text string) string {
		c := "jsonb_build_object('comment', jsonb_build_object('values', jsonb_build_object('value', jsonb_build_object('#text', " + str(text) + "))))"
		if kind == "" {
			return c
		}
		return c + " || jsonb_build_object('commentType', jsonb_build_object('#text', " + str(kind) + "))"
	}
	payload := func(comments ...string) string {
		return "jsonb_build_object('situationRecord', jsonb_build_array(jsonb_build_object('generalPublicComment', jsonb_build_array(" + strings.Join(comments, ", ") + "))))"
	}
	var b strings.Builder
	b.WriteString("-- Messages and a bridge along " + RoadWeatherRoad + " (fixtures.messageRows).\n")
	b.WriteString("insert into public.road_events (feed_key, source_id, publication_id, version, payload, event_type, road_number, geom,\n" +
		"    overall_start, overall_end, source_feed, feed_ts, first_seen_at, updated_at, last_seen_at)\n")
	b.WriteString("select v.feed, v.feed, v.id, 1, v.payload, v.kind, v.road, t.geom::geometry, " + t(60) + ", null, v.feed, " + t(5) + ", " + t(60) + ", " + t(5) + ", " + t(5) + "\n")
	b.WriteString("  from (select geom from public.tmc_locations where cid = 58 and tabcd = 1 and road_number = " + str(RoadWeatherRoad) + " order by lcd limit 1) t\n")
	b.WriteString("  cross join (values\n")
	b.WriteString("    ('traffic_sh', 'ex-m1', 'accident', " + str(RoadWeatherRoad) + ", " + payload(comment("", "Unfall, rechter Fahrstreifen blockiert")) + "),\n")
	b.WriteString("    ('traffic_sh', 'ex-m2', 'vehicleObstruction', " + str(RoadWeatherRoad) + ", " + payload(comment("locationDescriptor", RoadWeatherRoad+" Richtung Süd"), comment("", "Gegenstände auf der Fahrbahn")) + "),\n")
	b.WriteString("    ('bridges_sh', 'ex-b1', 'roadOrCarriagewayOrLaneManagement', null, " + payload(comment("locationDescriptor", "Autobahnbrücke Nord"), comment("", "Sperrung für Fahrzeuge über 7,5 t")) + ")\n")
	b.WriteString("  ) v(feed, id, kind, road, payload);\n")
	return b.String()
}

// plantMessages registers messageSources, each checked a minute before at
// on a five-minute cadence, and writes messageRows.
func (g *gen) plantMessages(at time.Time) {
	g.w.begin("source", "source_ref", "domain", "licence_code", "attribution_text", "changes_statement", "terms_url",
		"acceptance_required", "use_classes", "freshness_target_s", "stale_after_s", "review_signed_on", "register_version")
	for _, s := range messageSources {
		g.w.row(str(s), str("roads"), str("dl-de/by-2-0"), str("Synthetic data under the key "+s+", licence dl-de/by-2-0."), null,
			str("https://"+strings.ReplaceAll(s, "_", "-")+".example/terms"), boolean(false), array("consumer", "non_commercial", "commercial"), num(300), num(900),
			date(time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC)), date(time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)))
	}
	g.w.begin("source_freshness", "source_ref", "data_as_of", "confirmed_at", "confirm_interval_s")
	for _, s := range messageSources {
		g.w.row(str(s), ts(at.Add(-time.Minute)), ts(at.Add(-time.Minute)), num(300))
	}
	g.w.end()
	g.w.write(messageRows(at))
}
