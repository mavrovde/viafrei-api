//go:build integration

package store_test

import (
	"errors"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/catalogue"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
)

// TestAStationTheOSMMatchDecidedIsMarked: a timetable station that exists
// only by a decisive underground OpenStreetMap match is marked OSM-decided,
// in the catalogue and as a station page's record, and its record is
// answered only to families holding the match's family; a register station
// with the same match and a timetable station whose match is not decisive
// are not marked, with or without that family.
func TestAStationTheOSMMatchDecidedIsMarked(t *testing.T) {
	var rows []string
	rows = append(rows, regStation("0000011", "db_stada", "de:99999:11", "vfo-a", false)...)
	rows = append(rows, regStation("de:99999:12", "delfi_static", "de:99999:12", "vfo-b", false)...)
	rows = append(rows, regStation("de:99999:13", "delfi_static", "de:99999:13", "vfo-c", false)...)
	rows = append(rows, metroMatch("de:99999:11", 11, true), metroMatch("de:99999:12", 12, true), metroMatch("de:99999:13", 13, false))
	st, _ := private(t, rows...)
	with := []string{"db_stada", "delfi_static", transit.OSMStationsFamily}
	without := []string{"db_stada", "delfi_static"}
	marked := map[string]bool{}
	for _, e := range readAs(t, st, access.AudiencePublic, catalogue.Stations, with, time.Now()).Items {
		marked[e.Slug] = e.OSMDecided
	}
	if want := map[string]bool{"vfo-a": false, "vfo-b": true, "vfo-c": false}; marked["vfo-a"] != want["vfo-a"] || !marked["vfo-b"] || marked["vfo-c"] {
		t.Errorf("catalogue marks %v, want %v", marked, want)
	}
	for id, want := range map[string]bool{"0000011": false, "de:99999:12": true, "de:99999:13": false} {
		r, err := st.StationRecord(bounded(t), id, with)
		if err != nil || r.OSMDecided != want {
			t.Errorf("%s with the match's family: osm %v, %v; want %v", id, r.OSMDecided, err, want)
		}
	}
	if _, err := st.StationRecord(bounded(t), "de:99999:12", without); !errors.Is(err, transit.ErrNotFound) {
		t.Errorf("an OSM-decided station without the match's family: %v", err)
	}
	for _, id := range []string{"0000011", "de:99999:13"} {
		if r, err := st.StationRecord(bounded(t), id, without); err != nil || r.OSMDecided {
			t.Errorf("%s without the match's family: %+v %v", id, r, err)
		}
	}
}

// TestAClosedStationSaysWhenItClosedToWhoReadItOpen: the closing time of a
// closed station is told to the families that would have read it open, by
// its register number alone: not one of another family, nor one of the
// timetable without the OpenStreetMap match's family, whether its match is
// still held or gone with it; an open station, one open again and a number
// nobody has tell none.
func TestAClosedStationSaysWhenItClosedToWhoReadItOpen(t *testing.T) {
	var rows []string
	rows = append(rows, regStation("0000021", "db_stada", "de:99999:21", "vfc-a", false)...)
	rows = append(rows, regStation("de:99999:22", "delfi_static", "de:99999:22", "vfc-b", false)...)
	rows = append(rows, regStation("de:99999:23", "delfi_static", "de:99999:23", "vfc-c", false)...)
	rows = append(rows, metroMatch("de:99999:22", 22, true),
		`update public.db_stations set closed_at = '2026-01-02T03:04:05Z' where station_no in ('0000021', 'de:99999:22')`)
	st, pdb := private(t, rows...)
	with := []string{"db_stada", "delfi_static", transit.OSMStationsFamily}
	without := []string{"db_stada", "delfi_static"}
	when := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	ask := func(no string, fams []string, closed bool) {
		t.Helper()
		rec, at, err := st.ClosedStation(bounded(t), no, fams)
		if err != nil || (at != nil) != closed || (closed && (!at.Equal(when) || rec.StationNo != no || rec.Slug == nil || rec.LastReported == nil || !rec.LastReported.Equal(rec.SeenAt))) {
			t.Errorf("%s of %v: closed %v, %v; want closed %v", no, fams, at, err, closed)
		}
	}
	ask("0000021", without, true)
	ask("0000021", []string{"delfi_static"}, false)
	ask("de:99999:22", with, true)
	ask("de:99999:22", without, false)
	ownerExec(t, pdb, `delete from public.station_metro_osm where dhid = 'de:99999:22'`)
	ask("de:99999:22", with, true)
	ask("de:99999:22", without, false)
	ask("de:99999:23", with, false)
	ask("nobody", with, false)
	ask("vfc-a", with, false)
	// Its slug still names it, and it has no record until it is open again.
	if no, err := st.StationOfSlug(bounded(t), "vfc-a"); err != nil || no != "0000021" {
		t.Errorf("the slug names %q, %v", no, err)
	}
	if _, err := st.StationRecord(bounded(t), "0000021", with); !errors.Is(err, transit.ErrNotFound) {
		t.Errorf("closed: %v", err)
	}
	ownerExec(t, pdb, `update public.db_stations set closed_at = null where station_no = '0000021'`)
	ask("0000021", with, false)
	if r, err := st.StationRecord(bounded(t), "0000021", with); err != nil || r.StationNo != "0000021" {
		t.Errorf("open again: %+v %v", r, err)
	}
}
