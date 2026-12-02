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
