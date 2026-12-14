package store

import (
	"strings"
	"testing"
)

// TestTheNationalPictureNeverReadsTheGatedParkingTables: no statement of
// the national picture names a parking table the licence register keeps out
// of every aggregate (Trucklounge, ODbL; P+R NRW, CC BY-SA) or one whose
// rows leave the server only behind its terms (the Toll Collect SID-only
// sites); the parking part reads the platform's own parking table.
func TestTheNationalPictureNeverReadsTheGatedParkingTables(t *testing.T) {
	for domain, s := range nationalSQL {
		for _, table := range []string{"parking_facilities_odbl", "parking_facilities_sid", "parking_facilities_bysa", "parking_occupancy_sid"} {
			if strings.Contains(s.SQL, table) {
				t.Errorf("%s reads %s", domain, table)
			}
		}
	}
	if !strings.Contains(nationalSQL["parking"].SQL, "from parking_facilities p") {
		t.Error("the parking part does not read the platform's parking table")
	}
}

// TestTheNationalMotorwayCountFoldsTheSectionCopies: the national counts
// take an Autobahn GmbH situation's section copies as one site (its stored
// site key, else the database's key of its payload), and the motorway count
// reads only the families the motorway reports read, on a stated road.
func TestTheNationalMotorwayCountFoldsTheSectionCopies(t *testing.T) {
	roads := nationalSQL["roads"].SQL
	for _, want := range []string{
		"count(distinct e.site)", "coalesce(e.site_key, e.event_id) site", "e.derived_site_key", "autobahn_site_key(",
		"a.site_key\n", "NULL::text AS site_key", "b.site_key,\n",
		"e.road_ref is not null", "'autobahn', 'roadworks_bast', 'ald_14d', 'nms_events', 'bab_messages'",
	} {
		if !strings.Contains(roads, want) {
			t.Errorf("the national roads statement lacks %s", want)
		}
	}
	if strings.Contains(roads, "regexp_replace(e.origin_key") {
		t.Error("the national roads statement folds by a coarser key than the site")
	}
	if strings.Contains(roads, "count(*)") {
		t.Error("the national roads statement counts rows, not situations")
	}
}
