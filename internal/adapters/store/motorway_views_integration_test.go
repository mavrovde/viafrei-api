//go:build integration

package store_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// TestTheTimelineReadsTodaysHoursOfTheRoad: the road's hours from the
// first instant to the last, both kept, earliest first; another road's
// hour and an hour outside are not read.
func TestTheTimelineReadsTodaysHoursOfTheRoad(t *testing.T) {
	st, _ := private(t,
		`insert into public.autobahn_jam_hours (hour_start, road, jam_titles, jam_subtitles) values
		 ('2026-03-28 23:00Z', 'A98', array['A98 | Stau', 'A98 | Stau 2'], array['München -> Salzburg', '']),
		 ('2026-03-29 01:00Z', 'A98', array[]::text[], array[]::text[]),
		 ('2026-03-29 02:00Z', 'A98', array['A98 | later'], array['']),
		 ('2026-03-28 22:00Z', 'A98', array['A98 | yesterday'], array['']),
		 ('2026-03-29 00:00Z', 'A97', array['A97 | Stau'], array[''])`)
	from, until := time.Date(2026, 3, 28, 23, 0, 0, 0, time.UTC), time.Date(2026, 3, 29, 2, 0, 0, 0, time.UTC)
	rows, err := st.Timeline(bounded(t), "A98", from, until)
	if err != nil || len(rows) != 3 {
		t.Fatalf("rows %+v %v", rows, err)
	}
	r := rows[0]
	if !r.Start.Equal(from) || r.Start.Location() != time.UTC || len(r.Titles) != 2 || r.Subtitles[0] != "München -> Salzburg" || r.Subtitles[1] != "" {
		t.Errorf("first %+v", r)
	}
	if len(rows[1].Titles) != 0 || !rows[2].Start.Equal(until) {
		t.Errorf("rest %+v", rows[1:])
	}
	if tl := roads.TimelineOf("A98", rows, until); !tl.Hours[0].Observed || tl.Hours[0].Jams != 2 {
		t.Errorf("timeline %+v", tl.Hours[0])
	}
}

// TestATimelineJamWithNoSecondLineIsRead: a NULL element of the ledger's
// second lines is a jam with none (the empty one), not a failed read.
func TestATimelineJamWithNoSecondLineIsRead(t *testing.T) {
	st, _ := private(t,
		`insert into public.autobahn_jam_hours (hour_start, road, jam_titles, jam_subtitles) values
		 ('2026-03-28 23:00Z', 'A98', array['A98 | Stau', 'A98 | Stau 2'], array[null, 'München -> Salzburg'])`)
	at := time.Date(2026, 3, 28, 23, 0, 0, 0, time.UTC)
	rows, err := st.Timeline(bounded(t), "A98", at, at)
	if err != nil || len(rows) != 1 {
		t.Fatalf("rows %+v %v", rows, err)
	}
	if s := rows[0].Subtitles; len(s) != 2 || s[0] != "" || s[1] != "München -> Salzburg" {
		t.Errorf("second lines %q", s)
	}
	if tl := roads.TimelineOf("A98", rows, at); tl.Hours[0].Jams != 2 || tl.Hours[0].Items[0].Subtitle != nil || *tl.Hours[0].Items[1].Subtitle != "München -> Salzburg" {
		t.Errorf("timeline %+v", tl.Hours[0])
	}
}

// motorwayWarningsAt is the instant TestTheWeatherCardReadsTheWarningsOnTheRoad reads at.
var motorwayWarningsAt = time.Date(2103, 1, 1, 0, 0, 0, 0, time.UTC)

// roadWarning plants a warning of the planted warning's family over the
// box from lon w to e and lat s to n, from from to until, as status.
func roadWarning(id string, level int, status, from, until string, w, e, s, n float64) string {
	box := fmt.Sprintf("SRID=4326;POLYGON((%[1]g %[3]g, %[2]g %[3]g, %[2]g %[4]g, %[1]g %[4]g, %[1]g %[3]g))", w, e, s, n)
	return fmt.Sprintf(`insert into vf_seed.weather_warning (warning_id, hazard, warning_level, level_label, message_status, headline,
  valid_from, valid_to, published_at, source_ref, warn_cell_id, area_name, area)
select '%s', 'ice', %d, 'Stufe %d', '%s', 'Glätte', '%s', %s, null, w.source_feed, '808000000', 'Warngebiet', '%s'
from public.weather_warnings w where w.id = 900001`, id, level, level, status, from, until, box)
}

// TestTheWeatherCardReadsTheWarningsOnTheRoad: a warning whose area holds
// a point of the road, a junction or not, in force or starting by the
// look-ahead, is read worst first with the points it holds; one starting
// later, one ended, one cancelled and one away from the road are not; the
// road's junctions come with them, by number.
func TestTheWeatherCardReadsTheWarningsOnTheRoad(t *testing.T) {
	st, _ := private(t, exitsSeed[0],
		`insert into public.tmc_locations (cid, tabcd, lcd, lcl_version, class, tcd, stcd, road_number, junction_no, name, geom) values
		 (58, 1, 980020, '22.0', 'P', 3, 0, 'A98', null, null, vf_test.point(st_setsrid(st_makepoint(7.95, 47.5), 4326)))`,
		roadWarning("dwd:980001", 2, "actual", "2102-12-31T22:00:00Z", "'2103-01-01T06:00:00Z'", 7.65, 7.85, 47.4, 47.6),
		roadWarning("dwd:980002", 3, "actual", "2103-01-01T06:00:00Z", "null", 7.93, 7.97, 47.4, 47.6),
		roadWarning("dwd:980003", 4, "actual", "2103-01-01T13:00:00Z", "null", 7.55, 8.35, 47.4, 47.6),
		roadWarning("dwd:980004", 4, "actual", "2102-12-31T20:00:00Z", "'2102-12-31T23:00:00Z'", 7.55, 8.35, 47.4, 47.6),
		roadWarning("dwd:980005", 4, "cancelled", "2102-12-31T22:00:00Z", "null", 7.55, 8.35, 47.4, 47.6),
		roadWarning("dwd:980006", 4, "actual", "2102-12-31T22:00:00Z", "null", 7.55, 8.35, 48.4, 48.6),
	)
	fams := families(t, st, "weather")
	until := motorwayWarningsAt.Add(12 * time.Hour)
	r, err := st.MotorwayWarnings(bounded(t), "A98", fams, motorwayWarningsAt, until, 20)
	if err != nil || len(r.Warnings) != 2 {
		t.Fatalf("%+v %v", r, err)
	}
	b, a := r.Warnings[0], r.Warnings[1]
	if b.ID != "dwd:980002" || int(b.Level) != 3 || len(b.Points) != 1 || b.Points[0].Lon != 7.95 {
		t.Errorf("the starting one at the unnamed point %+v", b)
	}
	if a.ID != "dwd:980001" || len(a.Points) != 2 || a.Points[0].Lon != 7.70 || a.Points[1].Lon != 7.80 || a.Until == nil {
		t.Errorf("the one in force %+v", a)
	}
	if len(r.Exits) < 6 || r.Exits[0].ID != "58:1:980001" || r.Exits[1].Name != "Lörrach-Süd" {
		t.Errorf("exits %+v", r.Exits)
	}
	if placed := roads.PlaceWarnings(r); placed[1].From == nil || placed[1].From.ID != "58:1:980002" || placed[1].To.ID != "58:1:980003" {
		t.Errorf("placed %+v", placed[1])
	}
	r, err = st.MotorwayWarnings(bounded(t), "A98", fams, motorwayWarningsAt, until, 1)
	if err != nil || len(r.Warnings) != 1 || r.Warnings[0].ID != "dwd:980002" {
		t.Errorf("limit %+v %v", r.Warnings, err)
	}
	r, err = st.MotorwayWarnings(bounded(t), "A97", fams, motorwayWarningsAt, until, 20)
	if err != nil || len(r.Warnings) != 0 || r.Exits != nil {
		t.Errorf("another road %+v %v", r, err)
	}
}

// roadWeatherAt is the instant TestTheRoadWeatherReadsTheStationsAlongTheRoad reads at.
var roadWeatherAt = time.Date(2103, 1, 1, 0, 0, 0, 0, time.UTC)

// roadStation plants an open road-weather station id of family at lon, lat.
func roadStation(id, family string, lon, lat float64, closed bool) string {
	c := "null"
	if closed {
		c = "now()"
	}
	return fmt.Sprintf(`insert into public.road_weather_stations (station_id, raw, source_id, name, segment_type, geom, position_source, inactive, source_feed, closed_at)
	 values ('%[1]s', '{}', 'dwd_road', 'Station %[1]s', 2, st_setsrid(st_makepoint(%[3]g, %[4]g), 4326)::geography, 'swsKatalog', false, '%[2]s', %[5]s)`, id, family, lon, lat, c)
}

// roadWeatherSeed are the stations, hours and the forecast's check
// TestTheRoadWeatherReadsTheStationsAlongTheRoad plants, read at roadWeatherAt.
var roadWeatherSeed = []string{exitsSeed[0],
	roadStation("rw1", "dwd_road_catalogue", 7.70, 47.505, false),
	roadStation("rw2", "dwd_road_catalogue", 7.80, 47.5, false),
	roadStation("rw3", "dwd_road_catalogue", 7.70, 47.52, false),
	roadStation("rw4", "dwd_road_catalogue", 7.90, 47.5, true),
	roadStation("rw5", "other_catalogue", 8.00, 47.5, false),
	roadStation("rw6", "dwd_road_catalogue", 8.10, 47.5, false),
	`insert into public.road_weather_forecast (station_id, valid_at, run_at, source_id, rc, ts, tl, rrl1c, rrs1c, source_run_id)
	 select s, '2103-01-01T00:00:00Z'::timestamptz + make_interval(hours => h), '2103-01-01T00:00:00Z'::timestamptz - interval '1 hour', 'dwd_road', 4, -0.5, -1.5, 0.2, null, 1
	   from unnest(array['rw1','rw2','rw3','rw4','rw5']) s, generate_series(-3, 30) h`,
	`insert into public.road_weather_forecast (station_id, valid_at, run_at, source_id, rc, ts, source_run_id)
	 values ('rw6', '2103-01-01T00:00:00Z'::timestamptz - interval '3 hours', '2103-01-01T00:00:00Z'::timestamptz - interval '4 hours', 'dwd_road', 1, 0, 1)`,
	`insert into public.feed_catalog (feed_key, provider, display_name, licence_id, cadence_s)
	 select 'dwd_road_forecast', 'p', 'dwd_road_forecast', (select licence_id from public.feed_catalog limit 1), 300
	 on conflict (feed_key) do update set cadence_s = 300, closed_at = null`,
	`insert into control.feed_state (ledger, key, last_success_at, last_changed_at, updated_at) values ('feed', 'dwd_road_forecast', '2103-01-01T00:00:00Z'::timestamptz - interval '10 minutes', now(), now())
	 on conflict (ledger, key) do update set last_success_at = excluded.last_success_at`,
}

// TestTheRoadWeatherReadsTheStationsAlongTheRoad: the open stations of the
// families within 1 km of a point of the road, each at its distance to the
// nearest, with their hours from an hour before to 24 hours after, by
// station then hour, with air, rain and snow; a station farther, closed,
// of another family or with no hour in the window is not; the road's
// junctions come with them. Nothing is read while the forecast's last
// check is older than three of its cadences, or its family is not read.
func TestTheRoadWeatherReadsTheStationsAlongTheRoad(t *testing.T) {
	st, _ := private(t, roadWeatherSeed...)
	fams := []string{"dwd_road_catalogue", "dwd_road_forecast"}
	from, until, oldest := roadWeatherAt.Add(-time.Hour), roadWeatherAt.Add(24*time.Hour), roadWeatherAt.Add(-24*time.Hour)
	r, err := st.MotorwayRoadWeather(bounded(t), "A98", fams, roadWeatherAt, from, until, oldest)
	if err != nil || len(r.Stations) != 2 || !r.Checked {
		t.Fatalf("%+v %v", r.Stations, err)
	}
	a, b := r.Stations[0], r.Stations[1]
	if a.ID != "rw1" || a.DistanceM < 500 || a.DistanceM > 600 || a.Family != "dwd_road_catalogue" || a.ForecastFamily != "dwd_road_forecast" ||
		b.ID != "rw2" || b.DistanceM != 0 || a.Location.Lon != 7.70 {
		t.Errorf("stations %+v", r.Stations)
	}
	h := a.Hours
	if len(h) != 26 || !h[0].ValidAt.Equal(from) || !h[25].ValidAt.Equal(until) || !h[0].RunAt.Equal(roadWeatherAt.Add(-time.Hour)) ||
		h[0].Class == nil || *h[0].Class != 4 || h[0].AirTempC == nil || *h[0].AirTempC != -1.5 || h[0].RainMm == nil || *h[0].RainMm != 0.2 || h[0].SnowMm != nil {
		t.Errorf("hours %d %+v", len(h), h[0])
	}
	if len(r.Exits) < 6 || r.Exits[0].ID != "58:1:980001" {
		t.Errorf("exits %+v", r.Exits)
	}
	// The forecast unchecked past three of its five-minute cadences: not
	// offered, as with its family not read; a road with no station along
	// it while the forecast is offered is told apart (Checked).
	later := roadWeatherAt.Add(5*time.Minute + time.Second)
	if r, err := st.MotorwayRoadWeather(bounded(t), "A98", fams, later, from, until, oldest); err != nil || len(r.Stations) != 0 || r.Exits != nil || r.Checked {
		t.Errorf("unchecked %+v %v", r, err)
	}
	if r, err := st.MotorwayRoadWeather(bounded(t), "A98", fams[:1], roadWeatherAt, from, until, oldest); err != nil || len(r.Stations) != 0 || r.Stations == nil || r.Checked {
		t.Errorf("no forecast family %+v %v", r, err)
	}
	if r, err := st.MotorwayRoadWeather(bounded(t), "A97", fams, roadWeatherAt, from, until, oldest); err != nil || len(r.Stations) != 0 || !r.Checked {
		t.Errorf("another road %+v %v", r, err)
	}
	// No hour in the window while the stations along the road hold a run
	// (an hour before roadWeatherAt): offered while that run is not older
	// than the oldest age, not offered once it is.
	ahead, beyond := roadWeatherAt.Add(100*time.Hour), roadWeatherAt.Add(101*time.Hour)
	if r, err := st.MotorwayRoadWeather(bounded(t), "A98", fams, roadWeatherAt, ahead, beyond, roadWeatherAt.Add(-time.Hour)); err != nil || len(r.Stations) != 0 || !r.Checked {
		t.Errorf("a run at the oldest age %+v %v", r, err)
	}
	if r, err := st.MotorwayRoadWeather(bounded(t), "A98", fams, roadWeatherAt, ahead, beyond, roadWeatherAt.Add(-time.Hour+time.Second)); err != nil || len(r.Stations) != 0 || r.Checked {
		t.Errorf("a run past the oldest age %+v %v", r, err)
	}
}
