package fixtures

import (
	"fmt"
	"io"
	"strings"
	"time"
)

// Planted writes the rows the integration tests plant beside a generated
// set, placed on the same world (its roads, Länder and sources), to be
// loaded after the set's seed.sql. They are kept out of Generate: the set's
// rows are what the parity bundles were answered on, so they never change
// for a planted row. Every planted row is drawn without a random number and
// is active over the whole window.
func Planted(out io.Writer, profile string, seed uint64, contractVersion string) error {
	g, _, err := generate(io.Discard, profile, seed, contractVersion)
	if err != nil {
		return err
	}
	g.w = newSQLWriter(out)
	g.w.write("-- Planted rows, written by fixtures.Planted (integration tests only), viafrei-api fixturegen " + GeneratorVersion +
		". Fictional data, CC0 1.0. Load it after the seed.sql of profile " + profile + ", seed " + fmt.Sprint(seed) + ".\n")
	g.plantRoads()
	g.plantWeather()
	g.w.end()
	g.w.write(mapStationRows)
	if _, err := g.w.close(); err != nil {
		return fmt.Errorf("fixtures: write: %w", err)
	}
	return nil
}

// fresh is the first fresh source of a family, chosen without a random draw.
func (g *gen) fresh(domain, family string) string {
	for _, s := range g.sources[domain] {
		if s.family == family && !s.stale {
			return s.ref
		}
	}
	panic("fixtures: no source " + family + " for " + domain)
}

// TwoPartRef is the reference of the planted road in two parts.
const TwoPartRef = "A990"

// twoPartRoad is the line of the road in two parts, each a straight
// segment: the first across land 06 from west to east, the second across
// land 07, with a gap between them.
func (g *gen) twoPartRoad() [][]lonLat {
	part := func(c bbox) []lonLat {
		lat := (c.s + c.n) / 2
		// float64(...) rounds each product: no fused multiply-add (arm64), so a set is the same on every machine.
		return []lonLat{{c.w + float64((c.e-c.w)*0.2), lat}, {c.w + float64((c.e-c.w)*0.8), lat}}
	}
	return [][]lonLat{part(g.land("06").cell), part(g.land("07").cell)}
}

// PlantedEvent is the contract id of a planted traffic event.
func PlantedEvent(name string) string { return eventID(name) }

// plantRoads plants the road in two parts (a motorway with a gap) with one
// situation in the middle of each part, and, on road 1, an event of a type
// the platform does not know (kind other) and one on a road of no known
// class (ENV-051). The platform reads the severity and the direction of
// every traffic message as other and unknown, so no value of either is
// planted.
func (g *gen) plantRoads() {
	g.w.begin("road", "road_ref")
	g.w.row(str(TwoPartRef))

	g.w.begin("traffic_event", eventColumns...)
	plant := func(name, kind, roadRef, class string, at lonLat) {
		g.w.row(str(eventID(name)), str(kind), str(roadRef), str(class), point(at),
			ts(g.day(0)), null, str(g.fresh("roads", "alpha")), str(name), ts(g.day(0)), ts(g.day(0)), ts(g.day(0)), null)
	}
	rd := g.roads[1]
	plant("ev-u-kind", "other", rd.ref, "motorway", rd.along(0.2))
	plant("ev-u-class", "restriction", "K990", "other", rd.along(0.8))
	for i, part := range g.twoPartRoad() {
		mid := lonLat{(part[0].lon + part[1].lon) / 2, (part[0].lat + part[1].lat) / 2}
		plant(fmt.Sprintf("ev-two-%d", i+1), "roadworks", TwoPartRef, "motorway", mid)
	}
}

// PlantedWarning is the contract id of a planted weather warning.
func PlantedWarning(name string) string {
	return map[string]string{"issued": "dwd:900001", "cancelled": "dwd:900002", "withdrawn": "dwd:900003"}[name]
}

// plantWeather plants, in one warn cell of the first Land (its western
// district) over the first two days, a warning in force, the same warning cancelled, and one withdrawn
// from publication; only the first answers.
func (g *gen) plantWeather() {
	l := g.lands[0]
	ref := g.fresh("weather", "eta")
	from := g.day(0)
	cell, cellName, area := warnCell(l, l.code+"001")
	g.w.begin("weather_warning", warningColumns...)
	for _, w := range []struct{ name, status, withdrawn string }{
		{"issued", "actual", null},
		{"cancelled", "cancelled", null},
		{"withdrawn", "actual", ts(from.Add(time.Hour))},
	} {
		g.w.row(str(PlantedWarning(w.name)), str("ice"), num(2), str("Stufe 2"), str(w.status),
			str("Warnung vor Glätte (Stufe 2)"), ts(from), ts(from.Add(48*time.Hour)),
			ts(from.Add(-30*time.Minute)), str(l.code+"001"), str(ref), ts(from), w.withdrawn, str(cell), str(cellName), area, ts(from))
	}
}

// Report is one charge point report ExamplePlants writes: the point, how
// long before the clock it was made, and the state it reported.
type Report struct {
	Point string
	Age   time.Duration
	State string
}

// ExamplePlants writes the rows the documented examples are answered on
// beside the generated set, to be seeded in the same seed as its rows: every
// Land a junction lies in is covered by the first fresh roads source of
// family alpha (the generated set carries no message coverage), and each of
// reports is a report of its point made Age before at, credited to the
// point's own source. An unknown point is an error. It also writes what
// Germany now reads at at (plantNow).
func ExamplePlants(out io.Writer, profile string, seed uint64, contractVersion string, at time.Time, reports []Report) error {
	g, _, err := generate(io.Discard, profile, seed, contractVersion)
	if err != nil {
		return err
	}
	g.w = newSQLWriter(out)
	g.w.write("-- Example rows, written by fixtures.ExamplePlants (integration tests only). Fictional data, CC0 1.0.\n")
	g.w.begin("message_coverage", "state_code", "source_ref", "coverage_role")
	ref := g.fresh("roads", "alpha")
	for _, code := range g.junctionLands {
		g.w.row(str(code), str(ref), str("own"))
	}
	if len(reports) > 0 {
		g.w.begin("charge_point_state_observation", "point_id", "observed_at", "availability", "source_ref")
		for _, r := range reports {
			src, ok := g.pointRef[r.Point]
			if !ok {
				return fmt.Errorf("fixtures: no charge point %q in profile %s, seed %d", r.Point, profile, seed)
			}
			g.w.row(str(r.Point), ts(at.Add(-r.Age)), str(r.State), str(src))
		}
	}
	g.plantNow(at)
	g.plantPlans(at)
	g.plantRoadPage(at)
	g.plantWebcams(at)
	g.plantMessages(at)
	g.plantContext(at)
	g.plantCity(at)
	g.w.end()
	g.w.write(roadWeatherRows(at))
	g.w.write(crossingRows)
	g.w.write(mapLineRows(at))
	g.w.write(motorwayPageRows)
	g.w.write(mapStationRows)
	g.w.write(mapDelayRows)
	g.w.write(mapStreetRows)
	g.w.write(borderTownRows)
	// The generated statements leave their review day to the column's
	// default, the day the fixture is loaded, so a recorded driving-rules
	// example would drift with the calendar. The examples state the topics'
	// own review day instead; the generated rows (and the parity bundles
	// recorded on their hash) stay as they are.
	g.w.write("update driving_rule_facts set reviewed_on = " + date(time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)) + ";\n")
	if _, err := g.w.close(); err != nil {
		return fmt.Errorf("fixtures: write: %w", err)
	}
	return nil
}

// CrossingRoad is the motorway that meets RoadWeatherRoad at its first
// named interchange or triangle in the examples.
const CrossingRoad = "A102"

// crossingRows are a point of CrossingRoad of the kind and name of the
// first named interchange or triangle of RoadWeatherRoad, 400 m east of it,
// so the examples' crossings card lists one: the generated set holds no two
// motorways that meet.
var crossingRows = "-- " + CrossingRoad + " meets " + RoadWeatherRoad + " (fixtures.crossingRows).\n" +
	"insert into public.tmc_locations (cid, tabcd, lcd, lcl_version, class, tcd, stcd, road_number, junction_no, name, geom)\n" +
	"select 58, 1, 990901, t.lcl_version, t.class, 1, t.stcd, " + str(CrossingRoad) + ", null, t.name,\n" +
	"       st_setsrid(st_makepoint(round((st_x(t.geom::geometry) + 0.0055)::numeric, 6)::float8, st_y(t.geom::geometry)), 4326)::geography\n" +
	"  from public.tmc_locations t where t.cid = 58 and t.tabcd = 1 and t.road_number = " + str(RoadWeatherRoad) + "\n" +
	"   and t.tcd = 1 and t.stcd in (1, 2) and t.name is not null order by t.lcd limit 1;\n"

// MapLineRoad is the motorway whose location-code points the examples'
// live map draws as a line.
const MapLineRoad = "A109"

// mapLineRows are three unnamed location-code points of MapLineRoad, each
// the positive-direction neighbour of the one before, so the examples' live
// map draws one line: the generated set chains no point to a neighbour.
// Unnamed, they are no junction of any register, and the road register
// does not hold the road. With them, the road operator's sweep of the road
// 70 minutes before at, a jam warning and a works, so the live map's frame
// of the hour before at counts the road; no read of now sees a sweep that
// old.
func mapLineRows(at time.Time) string {
	swept := ts(at.Add(-70 * time.Minute))
	pt := func(lon, lat string) string {
		return "st_setsrid(st_makepoint(" + lon + ", " + lat + "), 4326)::geography"
	}
	return "-- " + MapLineRoad + "'s line and an old sweep of it (fixtures.mapLineRows).\n" +
		"insert into public.tmc_locations (cid, tabcd, lcd, lcl_version, class, tcd, stcd, road_number, junction_no, name, pos_off_lcd, geom) values\n" +
		"  (58, 1, 990801, '22.0', 'P', 1, 3, " + str(MapLineRoad) + ", null, null, 990802, " + pt("12.300000", "51.300000") + "),\n" +
		"  (58, 1, 990802, '22.0', 'P', 1, 3, " + str(MapLineRoad) + ", null, null, 990803, " + pt("12.350000", "51.320000") + "),\n" +
		"  (58, 1, 990803, '22.0', 'P', 1, 3, " + str(MapLineRoad) + ", null, null, null, " + pt("12.400000", "51.330000") + ");\n" +
		"select vf_test.ensure_day('public.autobahn_events', " + swept + ");\n" +
		"insert into public.autobahn_events (observed_at, road, kind, ext_id, title, subtitle, abnormal_traffic_type, delay_s, geom, source) values\n" +
		"  (" + swept + ", " + str(MapLineRoad) + ", 'warning', 'ex-m1', '" + MapLineRoad + " | Stau', 'Nord -> Süd', 'QUEUING_TRAFFIC', 600, " + pt("12.350000", "51.320000") + ", 'autobahn'),\n" +
		"  (" + swept + ", " + str(MapLineRoad) + ", 'roadworks', 'ex-m2', '" + MapLineRoad + " | Baustelle', 'Nord -> Süd', null, null, " + pt("12.380000", "51.325000") + ", 'autobahn');\n"
}

// mapStationRows rank and place the register's stations, which the
// generated set leaves unranked and unplaced, so the live map draws them
// (planted and in the examples): Berlin Hbf category 1, Schömpingbach Hbf
// category 2.
const mapStationRows = `-- The register's stations ranked and placed for the live map (fixtures.mapStationRows).
update public.db_stations s set category = v.category, geom = st_setsrid(st_makepoint(v.lon, v.lat), 4326)::geography
from (values ('Berlin Hbf', 1, 13.369402, 52.525084), ('Schömpingbach Hbf', 2, 10.131976, 54.314982)) v(name, category, lon, lat)
where s.name = v.name and s.source_id = 'db_stada';
`

// mapStreetRows are two open OpenStreetMap streets in the examples' street
// frame (x 100, y 200, 12 by 8 km of the maps' km frame: EPSG:25832 east
// 380-392 km, north 5902-5910 km), a trunk road and a secondary road, and
// the street cells refreshed from them, as the streets loader does: the
// generated set holds no street.
var mapStreetRows = "-- Two streets in the examples' street frame (fixtures.mapStreetRows).\n" +
	"insert into public.osm_streets (osm_type, osm_id, cls, geom, geom_lo, extract_date, last_seen_at) values\n" +
	"  ('way', 990001, 2, " + streetGeom(381000, 5905000, 384000, 5905000) + ", " + streetGeom(381000, 5905000, 384000, 5905000) + ", '2026-03-01', '2026-03-29T00:00:00Z'),\n" +
	"  ('way', 990002, 4, " + streetGeom(386000, 5903000, 389000, 5908000) + ", " + streetGeom(386000, 5903000, 389000, 5908000) + ", '2026-03-01', '2026-03-29T00:00:00Z');\n" +
	refreshView + "public.osm_street_tiles;\n" +
	refreshView + "public.osm_street_tiles_lo;\n"

// borderTownRows are the Gemeinde across the Rhine from Strasbourg, the
// position abroad describeLocation's example asks: the nearest German
// Gemeinde it is told (its population below every national list's floor
// and no place page, so no other example lists it).
var borderTownRows = "-- Kehl, across the Rhine from Strasbourg (fixtures.borderTownRows).\n" +
	"insert into public.gazetteer_places (kind, name, name_norm, admin_code, population, source_id, external_id, geom, first_seen_at, last_seen_at) values\n" +
	"  ('city', 'Kehl', 'kehl', '08317057', 900, 'bkg_gvisys', 'ex-08317057', st_setsrid(st_makepoint(7.8153, 48.5717), 4326)::geography, '2026-03-01T00:00:00Z', '2026-03-29T00:00:00Z');\n"

// refreshView starts the statement that refreshes a materialised view.
const refreshView = "refresh materialized view " //nolint:misspell // the SQL keyword

// streetGeom is the line from (e0, n0) to (e1, n1) in EPSG:25832 metres.
func streetGeom(e0, n0, e1, n1 int) string {
	return fmt.Sprintf("st_setsrid(st_makeline(st_makepoint(%d, %d), st_makepoint(%d, %d)), 25832)", e0, n0, e1, n1)
}

// RoadWeatherRoad is the motorway the examples' road weather lies along.
const RoadWeatherRoad = "A101"

// roadWeatherRows are two road-weather stations beside the first two
// location-code points of RoadWeatherRoad, 200 m north of each, with
// forecast hours from an hour before at to 24 hours after of a run an hour
// before at, the second slippery from the third hour; the forecast's check
// is its register freshness (nowSources). The platform's tables carry
// them, not the read contract's.
func roadWeatherRows(at time.Time) string {
	a := ts(at) + "::timestamptz"
	return "-- The road weather along " + RoadWeatherRoad + " (fixtures.roadWeatherRows).\n" +
		"insert into public.road_weather_stations (station_id, raw, source_id, name, segment_type, geom, position_source, inactive, source_feed, closed_at)\n" +
		"select 'EX' || row_number() over (order by t.lcd), '{}', 'dwd_road', 'Glättemeldeanlage ' || row_number() over (order by t.lcd), 2,\n" +
		"       st_setsrid(st_makepoint(st_x(t.geom::geometry), st_y(t.geom::geometry) + 0.0018), 4326)::geography, 'swsKatalog', false, 'dwd_road_catalogue', null\n" +
		"  from (select lcd, geom from public.tmc_locations where cid = 58 and tabcd = 1 and road_number = " + str(RoadWeatherRoad) + " order by lcd limit 2) t;\n" +
		"insert into public.road_weather_forecast (station_id, valid_at, run_at, source_id, rc, ts, tl, rrl1c, rrs1c, source_run_id)\n" +
		"select s, " + a + " + make_interval(hours => h), " + a + " - interval '1 hour', 'dwd_road',\n" +
		"       case when s = 'EX2' and h >= 3 then 4 else 1 end, 1.5 - h * 0.5, 2.0 - h * 0.4, 0, case when s = 'EX2' and h >= 3 then 0.3 else 0 end, 1\n" +
		"  from unnest(array['EX1', 'EX2']) s, generate_series(-1, 24) h;\n"
}

// motorwayPageRows are what the examples' motorway page lists along
// RoadWeatherRoad: an official measuring site 300 m north of its first
// location-code point, an OpenStreetMap camera 300 m north of its second,
// a public car park 210 m east of its first that states everything a car park
// can, one without a name behind it, which is said by its street, and a charging site with one
// point 300 m south of its first; the generated set places none near a
// motorway. The charging site's family is registered as a site source of
// rank 1: the generated set fills no charging source register, which only the
// place-grouped and motorway charging reads take their site sources from.
var motorwayPageRows = "-- Along " + RoadWeatherRoad + " (fixtures.motorwayPageRows).\n" +
	"with p as (select lcd, st_x(geom::geometry) lon, st_y(geom::geometry) lat, row_number() over (order by lcd) n\n" +
	"             from public.tmc_locations where cid = 58 and tabcd = 1 and road_number = " + str(RoadWeatherRoad) + " order by lcd limit 2)\n" +
	"insert into public.speed_enforcement (id, source_feed, source_publisher, external_id, attribution_id, kind, enforces, geom, municipality, street,\n" +
	"                                      max_speed_kmh, data_as_of, first_seen_at, last_seen_at)\n" +
	"select 790001, 'speed_alpha', 'Test', '790001', 'speed_alpha', 'measuring_site', 'speed', st_setsrid(st_makepoint(p.lon, p.lat + 0.0027), 4326)::geography,\n" +
	"       'Autobahngemeinde', 'Autobahn', 120, '2026-03-01', '2026-03-01T00:00:00Z', '2026-03-29T00:00:00Z' from p where p.n = 1;\n" +
	"with p as (select lcd, st_x(geom::geometry) lon, st_y(geom::geometry) lat, row_number() over (order by lcd) n\n" +
	"             from public.tmc_locations where cid = 58 and tabcd = 1 and road_number = " + str(RoadWeatherRoad) + " order by lcd limit 2)\n" +
	"insert into public.osm_speed_cameras (osm_type, osm_id, enforces, geom, max_speed_kmh, name, source_id, extract_date, first_seen_at, last_seen_at)\n" +
	"select 'node', 890001, 'speed', st_setsrid(st_makepoint(p.lon, p.lat + 0.0027), 4326)::geography, 100, 'Blitzer Autobahn', 'osm_speed_cameras',\n" +
	"       '2026-03-01', '2026-03-01T00:00:00Z', '2026-03-29T00:00:00Z' from p where p.n = 2;\n" +
	"with p as (select st_x(geom::geometry) lon, st_y(geom::geometry) lat from public.tmc_locations\n" +
	"            where cid = 58 and tabcd = 1 and road_number = " + str(RoadWeatherRoad) + " order by lcd limit 1)\n" +
	"insert into public.osm_pois (osm_type, osm_id, name, name_norm, category, category_value, street, house_number, geom, source_id, extract_date,\n" +
	"                             opening_hours, phone, website, wheelchair, fee, price_text, payment, facts)\n" +
	"select 'way', v.id, v.name, v.name_norm, 'amenity', 'parking', v.street, v.house, st_setsrid(st_makepoint(p.lon + v.east, p.lat), 4326)::geography, 'osm', '2026-03-01'::date,\n" +
	"       v.hours, v.phone, v.website, v.wheelchair, v.fee, v.price, v.payment::jsonb, v.facts::jsonb\n" +
	"  from p, (values\n" +
	"   (690001, 'Parkplatz Autobahn', 'parkplatz autobahn', 'Rastweg', '1', 0.003, 'Mo-Su 06:00-22:00', '+49 30 5550100', 'https://parken.example/', 'yes', 'yes', '1,50 € je Stunde',\n" +
	"    '{\"cash\": \"yes\", \"cards\": \"no\"}', '{\"capacity\": 60, \"capacity_disabled\": 2, \"max_height_cm\": 210, \"max_stay_min\": 180, \"surface\": \"asphalt\", \"lit\": \"yes\"}'),\n" +
	"   (690002, null, null, null, null, 0.0045, null, null, null, null, 'no', null, null, '{\"surface\": \"gravel\"}'))\n" +
	"   v(id, name, name_norm, street, house, east, hours, phone, website, wheelchair, fee, price, payment, facts);\n" +
	"insert into public.osm_addresses (osm_type, osm_id, street, house_number, street_norm, house_number_norm, postcode, place, place_norm, geom, source_id, extract_date)\n" +
	"select 'node', 690003, 'Rastweg', '3', 'rastweg', '3', '99999', 'Autobahngemeinde', 'autobahngemeinde', st_setsrid(st_makepoint(st_x(t.geom::geometry) + 0.0045, st_y(t.geom::geometry) + 0.0003), 4326)::geography, 'osm', '2026-03-01'\n" +
	"  from public.tmc_locations t where t.cid = 58 and t.tabcd = 1 and t.road_number = " + str(RoadWeatherRoad) + " order by t.lcd limit 1;\n" +
	"insert into public.charging_feed_register (feed_key, source_id, role, site_rank) values ('charge_alpha', 'charge_alpha', 'site', 1);\n" +
	"insert into public.charging_sites (source_feed, site_id, name, operator, geom, first_seen_at, updated_at)\n" +
	"select 'charge_alpha', 'cs-a101', 'Rastanlage Laden', 'Autobahn Strom',\n" +
	"       st_setsrid(st_makepoint(st_x(t.geom::geometry), st_y(t.geom::geometry) - 0.0027), 4326)::geography, '2026-03-01T00:00:00Z', '2026-03-01T00:00:00Z'\n" +
	"  from public.tmc_locations t where t.cid = 58 and t.tabcd = 1 and t.road_number = " + str(RoadWeatherRoad) + " order by t.lcd limit 1;\n" +
	"insert into public.charging_points (source_feed, point_key, site_id, evse_id, current_type, max_power_kw, geom, connector_types)\n" +
	"select s.source_feed, 'cs-a101-1', s.site_id, 'DE*SYN*EA101', 'DC', 150, s.geom, array['iec62196T2COMBO']\n" +
	"  from public.charging_sites s where s.source_feed = 'charge_alpha' and s.site_id = 'cs-a101';\n" +
	"insert into public.fuel_stations (id, name, brand, street, house_no, postcode, city, geom, source_feed)\n" +
	"select 'fs-a101', 'Autobahn Tankstelle', 'Rastbrand', 'Rastweg', '2', '99999', 'Autobahngemeinde',\n" +
	"       st_setsrid(st_makepoint(st_x(t.geom::geometry) - 0.003, st_y(t.geom::geometry)), 4326)::geography, 'tankerkoenig_gamma'\n" +
	"  from public.tmc_locations t where t.cid = 58 and t.tabcd = 1 and t.road_number = " + str(RoadWeatherRoad) + " order by t.lcd limit 1;\n"

// planRows are, on RoadWeatherRoad, the motorway operator's strategy in
// force at at (a detour by CrossingRoad) and two works plans of its
// planning source: one at the road's first named point by its location
// code, with its works name and lanes, starting a day after at; one in
// force at at with no location. Only the plans answer reads them: no other
// example's key reads either source.
func planRows(at time.Time) string {
	t := func(h int) string { return ts(at.Add(time.Duration(h) * time.Hour)) }
	cols := "insert into public.road_events (feed_key, source_id, publication_id, version, payload, event_type, road_number, overall_start, overall_end, source_feed, feed_ts, first_seen_at, updated_at, last_seen_at)\n"
	return "-- The operator's strategy and plans on " + RoadWeatherRoad + " (fixtures.planRows).\n" + cols +
		"values ('routing_bab', 'bab', 'ex-s1', 1, '{\"situationRecord\": [{\"alternativeRoute\": [{\"roadNumber\": {\"#text\": \"" + CrossingRoad + "\"}}], " +
		"\"generalPublicComment\": [{\"comment\": [{\"values\": [{\"value\": [{\"#text\": \"Umleitung über die " + CrossingRoad + "\"}]}]}]}]}]}', 'reroutingManagement', " +
		str(RoadWeatherRoad) + ", " + t(-1) + ", " + t(2) + ", 'routing_bab', " + t(-1) + ", " + t(-1) + ", " + t(-1) + ", " + t(-1) + "),\n" +
		"       ('roadworks_akd', 'mia', 'ex-a2', 1, '{\"situationRecord\": [{}]}', 'MaintenanceWorks', " + str(RoadWeatherRoad) + ", " + t(-2) + ", " + t(3) +
		", 'roadworks_akd', " + t(-1) + ", " + t(-1) + ", " + t(-1) + ", " + t(-1) + ");\n" + cols +
		"select 'roadworks_akd', 'mia', 'ex-a1', 1, jsonb_build_object('situationRecord', jsonb_build_array(jsonb_build_object(\n" +
		"         'groupOfLocations', jsonb_build_array(jsonb_build_object('alertCMethod2PrimaryPointLocation', jsonb_build_array(jsonb_build_object('alertCLocation',\n" +
		"           jsonb_build_array(jsonb_build_object('specificLocation', jsonb_build_array(jsonb_build_object('#text', t.lcd::text)))))),\n" +
		"           'alertCDirectionCoded', jsonb_build_array(jsonb_build_object('#text', 'positive')))),\n" +
		"         'impact', jsonb_build_array(jsonb_build_object('numberOfLanesRestricted', jsonb_build_array(jsonb_build_object('#text', '1')),\n" +
		"           'originalNumberOfLanes', jsonb_build_array(jsonb_build_object('#text', '2')))),\n" +
		"         'roadOrCarriagewayOrLaneManagementType', jsonb_build_array(jsonb_build_object('#text', 'laneClosures')),\n" +
		"         'generalPublicComment', jsonb_build_array(jsonb_build_object('comment', jsonb_build_array(jsonb_build_object('values', jsonb_build_array(jsonb_build_object('value',\n" +
		"           jsonb_build_array(jsonb_build_object('#text', 'Fahrbahnerneuerung " + RoadWeatherRoad + "')))))),\n" +
		"           'commentExtension', jsonb_build_array(jsonb_build_object('commentExtended', jsonb_build_array(jsonb_build_object('commentType2',\n" +
		"             jsonb_build_array(jsonb_build_object('#text', 'roadworksName'))))))))))),\n" +
		"       'MaintenanceWorks', " + str(RoadWeatherRoad) + ", " + t(24) + ", " + t(32) + ", 'roadworks_akd', " + t(-1) + ", " + t(-1) + ", " + t(-1) + ", " + t(-1) + "\n" +
		"  from public.tmc_locations t where t.cid = 58 and t.tabcd = 1 and t.road_number = " + str(RoadWeatherRoad) + " and t.tcd = 1 and t.name is not null order by t.lcd limit 1;\n"
}

// planSources are the motorway operator's strategy source and its planning
// source, which the platform's register lacks, under their real keys and
// use classes: free of charge, no sale or business use. Their offers name
// no standard licence, so the synthetic rows carry one the set already
// registers.
var planSources = []struct{ ref string }{{"routing_bab"}, {"roadworks_akd"}}

// plantPlans registers planSources, each checked a minute before at, and
// writes planRows.
func (g *gen) plantPlans(at time.Time) {
	g.w.begin("source", "source_ref", "domain", "licence_code", "attribution_text", "changes_statement", "terms_url",
		"acceptance_required", "use_classes", "freshness_target_s", "stale_after_s", "review_signed_on", "register_version")
	for _, s := range planSources {
		g.w.row(str(s.ref), str("roads"), str("CC BY 4.0"), str("Synthetic data under the key "+s.ref+", licence CC BY 4.0."), null,
			str("https://"+strings.ReplaceAll(s.ref, "_", "-")+".example/terms"), boolean(false), array("consumer", "non_commercial"), num(900), num(2700),
			date(time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC)), date(time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)))
	}
	g.w.begin("source_freshness", "source_ref", "data_as_of", "confirmed_at", "confirm_interval_s")
	for _, s := range planSources {
		g.w.row(str(s.ref), ts(at.Add(-time.Minute)), ts(at.Add(-time.Minute)), num(900))
	}
	g.w.end()
	g.w.write(planRows(at))
}

// RoadPageSource is a road page family of Bavaria's under its real key,
// the one the road situations example reads; RoadPageRoad is the federal
// road its readings are on.
const (
	RoadPageSource = "roadworks_bayern"
	RoadPageRoad   = "B101"
)

// plantRoadPage registers RoadPageSource, checked a minute before at, and
// writes three readings of RoadPageRoad at the first junction of
// RoadWeatherRoad: works in force closing the road by their words, works
// starting tomorrow, and an accident that ended two days ago. Only the road
// situations answer reads them: no other example's key reads the source.
func (g *gen) plantRoadPage(at time.Time) {
	g.w.begin("source", "source_ref", "domain", "licence_code", "attribution_text", "changes_statement", "terms_url",
		"acceptance_required", "use_classes", "freshness_target_s", "stale_after_s", "review_signed_on", "register_version")
	g.w.row(str(RoadPageSource), str("roads"), str("CC BY 4.0"), str("Synthetic data under the key "+RoadPageSource+", licence CC BY 4.0."), null,
		str("https://"+strings.ReplaceAll(RoadPageSource, "_", "-")+".example/terms"), boolean(false), array("consumer", "non_commercial"), num(900), num(2700),
		date(time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC)), date(time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)))
	g.w.begin("source_freshness", "source_ref", "data_as_of", "confirmed_at", "confirm_interval_s")
	g.w.row(str(RoadPageSource), ts(at.Add(-time.Minute)), ts(at.Add(-time.Minute)), num(900))
	g.w.end()
	t := func(h int) string { return ts(at.Add(time.Duration(h) * time.Hour)) }
	g.w.write("-- Readings of " + RoadPageRoad + " (fixtures.plantRoadPage).\n" +
		"insert into public.road_events (feed_key, source_id, publication_id, version, payload, event_type, road_number, geom, overall_start, overall_end, closed_at, source_feed, feed_ts, first_seen_at, updated_at, last_seen_at)\n" +
		"select r.feed, 'by', r.pub, 1, r.payload::jsonb, r.et, " + str(RoadPageRoad) + ", t.geom::geometry, r.s, r.e, r.c, r.feed, " + t(-1) + ", r.s, " + t(-1) + ", " + t(-1) + "\n" +
		"  from (values ('" + RoadPageSource + "', 'ex-r1', '{\"situationRecord\": [{\"generalPublicComment\": [{\"comment\": {\"values\": {\"value\": [{\"#text\": \"Die Fahrbahn ist voll gesperrt.\"}]}}}]}]}', 'constructionWorks', " + t(-3) + "::timestamptz, " + t(48) + "::timestamptz, null::timestamptz),\n" +
		"               ('" + RoadPageSource + "', 'ex-r2', '{}', 'roadworks', " + t(24) + ", " + t(72) + ", null),\n" +
		"               ('" + RoadPageSource + "', 'ex-r3', '{}', 'accident', " + t(-50) + ", null, " + t(-48) + ")) r(feed, pub, payload, et, s, e, c),\n" +
		"       (select geom from public.tmc_locations where cid = 58 and tabcd = 1 and road_number = " + str(RoadWeatherRoad) + " order by lcd limit 1) t;\n")
	g.w.write(roadCourseRows)
}

// roadCourseRows are three junctions of RoadPageRoad in the location-code
// list, 100 m south of the first three of RoadWeatherRoad, so the road facts
// example meets the motorway and the charging site at the first of them: the
// generated set holds the junctions of motorways alone.
var roadCourseRows = "-- The course of " + RoadPageRoad + " (fixtures.roadCourseRows).\n" +
	"insert into public.tmc_locations (cid, tabcd, lcd, lcl_version, class, tcd, stcd, road_number, junction_no, name, road_lcd, pos_off_lcd, geom)\n" +
	"select 58, 1, 990700 + t.n, t.lcl_version, 'P', 1, 11, " + str(RoadPageRoad) + ", null, (array['Nordkreuzung', 'Marktplatz', 'Südkreuzung'])[t.n], 990700,\n" +
	"       case when t.n < 3 then 990701 + t.n end, st_setsrid(st_makepoint(st_x(t.geom::geometry), st_y(t.geom::geometry) - 0.0009), 4326)::geography\n" +
	"  from (select lcl_version, geom, (row_number() over (order by lcd))::int n from public.tmc_locations\n" +
	"         where cid = 58 and tabcd = 1 and road_number = " + str(RoadWeatherRoad) + " order by lcd limit 3) t;\n"

// WebcamsSource is the camera list of Hamburg's traffic-view cameras,
// under its real key: a list of locations, never an image.
const WebcamsSource = "hh_verkehrskameras"

// webcamRows are two open cameras along RoadWeatherRoad, one 300 m north
// of its first location-code point and one 600 m south of its second, and
// a closed one at the first, so the examples' webcams part lists two; and
// the camera list's hourly cadence in the feed catalogue.
var webcamRows = "-- Cameras along " + RoadWeatherRoad + " (fixtures.webcamRows).\n" +
	"with p as (select lcd, st_x(geom::geometry) lon, st_y(geom::geometry) lat, row_number() over (order by lcd) n\n" +
	"             from public.tmc_locations where cid = 58 and tabcd = 1 and road_number = " + str(RoadWeatherRoad) + " order by lcd limit 2)\n" +
	"insert into public.hh_cameras (camera_id, location_label, note, geom, first_seen_at, last_seen_at, source_feed, source_publisher, closed_at)\n" +
	"select v.id, v.label, null, st_setsrid(st_makepoint(p.lon, p.lat + v.dlat), 4326), '2026-03-01T00:00:00Z', '2026-03-29T00:00:00Z', " + str(WebcamsSource) + ", 'Test', v.closed\n" +
	"  from p join (values (1, 'ex-cam1', 'Autobahn Nord', 0.0027, null::timestamptz), (2, 'ex-cam2', 'Autobahn Süd', -0.0054, null::timestamptz),\n" +
	"                      (1, 'ex-cam0', 'Autobahn alt', 0.0, '2026-03-01T00:00:00Z'::timestamptz)) v(n, id, label, dlat, closed) on v.n = p.n;\n" +
	"insert into public.feed_catalog (feed_key, provider, display_name, licence_id, cadence_s)\n" +
	"select " + str(WebcamsSource) + ", 'Test', 'Verkehrskameras', (select licence_id from public.feed_catalog limit 1), 3600\n" +
	"    on conflict (feed_key) do update set cadence_s = 3600, closed_at = null;\n"

// plantWebcams checks WebcamsSource, which the register holds, a minute
// before at on an hourly cadence, and writes webcamRows.
func (g *gen) plantWebcams(at time.Time) {
	g.w.begin("source_freshness", "source_ref", "data_as_of", "confirmed_at", "confirm_interval_s")
	g.w.row(str(WebcamsSource), ts(at.Add(-time.Minute)), ts(at.Add(-time.Minute)), num(3600))
	g.w.end()
	g.w.write(webcamRows)
}

// PlanPlants writes, beside a generated set, the motorway operator's
// strategy and planning sources with their rows on RoadWeatherRoad at at
// (plantPlans), for a run that loads no ExamplePlants (the benchmarks).
func PlanPlants(out io.Writer, profile string, seed uint64, contractVersion string, at time.Time) error {
	g, _, err := generate(io.Discard, profile, seed, contractVersion)
	if err != nil {
		return err
	}
	g.w = newSQLWriter(out)
	g.w.write("-- Plan rows, written by fixtures.PlanPlants. Fictional data, CC0 1.0.\n")
	g.plantPlans(at)
	if _, err := g.w.close(); err != nil {
		return fmt.Errorf("fixtures: write: %w", err)
	}
	return nil
}
