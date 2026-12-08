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
