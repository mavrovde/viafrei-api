//go:build integration

package store_test

import (
	"context"
	"regexp"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// plantSpeedCut plants, far from every fixture area, three Gemeinden in a
// row 10 km apart (west, middle, east), an official fixed camera in the west
// one and a mobile check in the east one, and OpenStreetMap's cameras: one
// in each Gemeinde.
func plantSpeedCut(t *testing.T) {
	t.Helper()
	for _, r := range speedCutRows {
		plant(t, r)
	}
	// the read contract takes no delete; the rows lie far from every
	// fixture area and stay, as the planted departures do
}

// speedCutRows are plantSpeedCut's rows.
var speedCutRows = []string{
	`insert into vf_seed.place (place_id, place_kind, name, location, official_key, prominence, source_ref, origin_key, recorded_at, changed_at)
values ('99000001', 'municipality', 'Westdorf', st_setsrid(st_makepoint(-20.0, 75.0), 4326), '99000001', 1, 'bkg_gvisys', 'cut:w', '2026-03-28T00:00:00Z', '2026-03-28T00:00:00Z'),
       ('99000002', 'municipality', 'Mitteldorf', st_setsrid(st_makepoint(-19.65, 75.0), 4326), '99000002', 1, 'bkg_gvisys', 'cut:m', '2026-03-28T00:00:00Z', '2026-03-28T00:00:00Z'),
       ('99000003', 'municipality', 'Ostdorf', st_setsrid(st_makepoint(-19.3, 75.0), 4326), '99000003', 1, 'bkg_gvisys', 'cut:e', '2026-03-28T00:00:00Z', '2026-03-28T00:00:00Z')`,
	`insert into vf_seed.speed_camera (camera_id, camera_kind, enforces, location, max_speed_kmh, name, street, data_as_of, valid_from, valid_to, source_ref, recorded_at)
values ('se:990001', 'fixed', 'speed', st_setsrid(st_makepoint(-20.01, 75.0), 4326), 50, 'Westdorf', 'Hauptstraße', '2026-03-01', null, null, 'speed_alpha', '2026-03-28T00:00:00Z'),
       ('se:990002', 'mobile_announced', 'speed', st_setsrid(st_makepoint(-19.31, 75.0), 4326), 50, 'Ostdorf', 'Ring', '2026-03-01', '2026-03-28', '2026-04-30', 'speed_alpha', '2026-03-28T00:00:00Z'),
       ('osm:node990011', 'fixed', 'speed', st_setsrid(st_makepoint(-19.98, 75.0), 4326), 50, 'Blitzer West', null, '2026-03-01', null, null, 'osm_speed_cameras', '2026-03-28T00:00:00Z'),
       ('osm:node990012', 'fixed', 'speed', st_setsrid(st_makepoint(-19.66, 75.0), 4326), 50, 'Blitzer Mitte', null, '2026-03-01', null, null, 'osm_speed_cameras', '2026-03-28T00:00:00Z'),
       ('osm:node990013', 'fixed', 'speed', st_setsrid(st_makepoint(-19.29, 75.0), 4326), 50, 'Blitzer Ost', null, '2026-03-01', null, null, 'osm_speed_cameras', '2026-03-28T00:00:00Z')`,
}

func TestOSMCamerasAreCutByGemeindeAsThePlatformCutsThem(t *testing.T) {
	st := seeded(t)
	plantSpeedCut(t)
	fams := families(t, st, "roads")
	q := roads.SpeedQuery{At: geo.Point{Lat: 75.0, Lon: -19.65}, RadiusM: 30000, Today: time.Date(2026, 3, 30, 0, 0, 0, 0, time.UTC), Limit: 10}
	got, err := st.SpeedCameras(bounded(t), q, fams)
	if err != nil {
		t.Fatal(err)
	}
	var osm []string
	for _, c := range got.OSM {
		osm = append(osm, c.ID)
	}
	// the west Gemeinde has an official fixed camera: its OpenStreetMap
	// camera is cut; a mobile check covers no Gemeinde
	if !slices.Equal(osm, []string{"osm:node990012", "osm:node990013"}) || got.OSMTotal != 2 || got.OfficialTotal != 2 {
		t.Errorf("kept %v (total %d), official %d", osm, got.OSMTotal, got.OfficialTotal)
	}
	// without the official family nothing is cut
	if got, err := st.SpeedCameras(bounded(t), q, slices.DeleteFunc(slices.Clone(fams), func(f string) bool { return f == "speed_alpha" })); err != nil || got.OSMTotal != 3 {
		t.Errorf("without the official list: %+v %v", got.OSM, err)
	}
}

// OpenStreetMap's cameras come by name (none first) and then by the
// numeric OSM id, as today's statement orders them: ids of different digit
// counts in numeric order (the text id would put node12230389900 before
// node1277236977), ids beyond 32 bits among them.
func TestOSMCamerasComeByNameThenNumericID(t *testing.T) {
	st := seeded(t)
	plant(t, `insert into vf_seed.place (place_id, place_kind, name, location, official_key, prominence, source_ref, origin_key, recorded_at, changed_at)
values ('99000004', 'municipality', 'Nordfeld', st_setsrid(st_makepoint(-19.65, 76.0), 4326), '99000004', 1, 'bkg_gvisys', 'order:n', '2026-03-28T00:00:00Z', '2026-03-28T00:00:00Z')`)
	plant(t, `insert into vf_seed.speed_camera (camera_id, camera_kind, enforces, location, max_speed_kmh, name, street, data_as_of, valid_from, valid_to, source_ref, recorded_at)
values ('osm:node12230389900', 'fixed', 'speed', st_setsrid(st_makepoint(-19.651, 76.0), 4326), 50, 'Blitzer', null, '2026-03-01', null, null, 'osm_speed_cameras', '2026-03-28T00:00:00Z'),
       ('osm:node1277236977', 'fixed', 'speed', st_setsrid(st_makepoint(-19.652, 76.0), 4326), 50, 'Blitzer', null, '2026-03-01', null, null, 'osm_speed_cameras', '2026-03-28T00:00:00Z'),
       ('osm:node4294967296', 'fixed', 'speed', st_setsrid(st_makepoint(-19.653, 76.0), 4326), 50, null, null, '2026-03-01', null, null, 'osm_speed_cameras', '2026-03-28T00:00:00Z'),
       ('osm:node99', 'fixed', 'speed', st_setsrid(st_makepoint(-19.654, 76.0), 4326), 50, null, null, '2026-03-01', null, null, 'osm_speed_cameras', '2026-03-28T00:00:00Z'),
       ('osm:node5', 'fixed', 'speed', st_setsrid(st_makepoint(-19.655, 76.0), 4326), 50, null, null, '2026-03-01', null, null, 'osm_speed_cameras', '2026-03-28T00:00:00Z')`)
	q := roads.SpeedQuery{At: geo.Point{Lat: 76.0, Lon: -19.65}, RadiusM: 2000, Today: time.Date(2026, 3, 30, 0, 0, 0, 0, time.UTC), Limit: 10}
	got, err := st.SpeedCameras(bounded(t), q, families(t, st, "roads"))
	if err != nil {
		t.Fatal(err)
	}
	var osm []string
	for _, c := range got.OSM {
		osm = append(osm, c.ID)
	}
	want := []string{"osm:node5", "osm:node99", "osm:node4294967296", "osm:node1277236977", "osm:node12230389900"}
	if !slices.Equal(osm, want) {
		t.Errorf("order %v, want %v", osm, want)
	}
}

// The Gemeinden the official lists cover are kept under the versions of the
// official families and the gazetteer, as today's speed card keeps them: an
// official camera written while the versions stay does not move the cut;
// once its family's version moves, the next read cuts by it. Before a
// versions read states the gazetteer's, every read reads them.
func TestTheOfficialCellsAreKeptUnderTheirFamiliesVersions(t *testing.T) {
	// A closed official camera in the middle Gemeinde: the platform's live
	// view drops it, so a read that loses the filter cuts that Gemeinde.
	st, cp := private(t, append(slices.Clone(speedCutRows), `create temp table c0 as select * from speed_enforcement s where s.source_feed = 'speed_alpha' and s.kind = 'fixed' limit 1;
	      update c0 set id = 990776, external_id = 'cells-990776', closed_at = now() - interval '1 day', geom = st_setsrid(st_makepoint(-19.64, 75.0), 4326)::geography;
	      insert into speed_enforcement select * from c0`)...)
	fams := families(t, st, "roads")
	q := roads.SpeedQuery{At: geo.Point{Lat: 75.0, Lon: -19.65}, RadiusM: 30000, Today: time.Date(2026, 3, 30, 0, 0, 0, 0, time.UTC), Limit: 10}
	exec := func(sql string) {
		t.Helper()
		conn, err := cp.Owner(bounded(t))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = conn.Close(context.Background()) }()
		if _, err := conn.Exec(bounded(t), sql); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	kept := func() []string {
		t.Helper()
		got, err := st.SpeedCameras(bounded(t), q, fams)
		if err != nil {
			t.Fatal(err)
		}
		var osm []string
		for _, c := range got.OSM {
			osm = append(osm, c.ID)
		}
		return osm
	}
	exec(`insert into control.feed_state (ledger, key, updated_at, last_changed_at)
	      values ('ingest', 'gazetteer', now(), now() - interval '1 day'), ('feed', 'speed_alpha', now(), now() - interval '1 day') on conflict do nothing`)
	if _, err := st.FreshnessVersions(bounded(t)); err != nil {
		t.Fatal(err)
	}
	if got := kept(); !slices.Equal(got, []string{"osm:node990012", "osm:node990013"}) {
		t.Fatalf("kept %v", got)
	}
	// An official fixed camera in the middle Gemeinde, its family's version unchanged.
	exec(`create temp table c1 as select * from speed_enforcement s where s.source_feed = 'speed_alpha' and s.kind = 'fixed' limit 1;
	      update c1 set id = 990777, external_id = 'cells-990777', geom = st_setsrid(st_makepoint(-19.64, 75.0), 4326)::geography;
	      insert into speed_enforcement select * from c1`)
	if got := kept(); !slices.Equal(got, []string{"osm:node990012", "osm:node990013"}) {
		t.Fatalf("with the versions unchanged the kept cells answer: kept %v", got)
	}
	exec(`update control.feed_state set last_changed_at = now() + interval '1 minute' where key = 'speed_alpha'`)
	if _, err := st.FreshnessVersions(bounded(t)); err != nil {
		t.Fatal(err)
	}
	if got := kept(); !slices.Equal(got, []string{"osm:node990013"}) {
		t.Fatalf("after the family's version moved: kept %v, want the east camera alone", got)
	}
	// A failed cells read fails the answer.
	exec(`update control.feed_state set last_changed_at = now() + interval '2 minutes' where key = 'speed_alpha'`)
	if _, err := st.FreshnessVersions(bounded(t)); err != nil {
		t.Fatal(err)
	}
	revoke(t, cp, "speed_enforcement")
	if _, err := st.SpeedCameras(bounded(t), q, fams); err == nil {
		t.Fatal("a cameras read whose official cells cannot be read succeeded")
	}
}

// Hamburg's traffic cameras are traffic-view webcams, no enforcement point
// (#301): a webcam planted beside OpenStreetMap's middle camera is neither
// listed as an official camera nor cuts that camera, under a key that holds
// the webcams' family.
func TestTrafficWebcamsAreNoSpeedCameras(t *testing.T) {
	st, _ := private(t, append(slices.Clone(speedCutRows),
		`insert into vf_seed.speed_camera (camera_id, location, name, location_text, source_ref, recorded_at)
		 values ('hh:990021', st_setsrid(st_makepoint(-19.655, 75.0), 4326), 'A1 AK Testkreuz', 'Jede Kamera kann mehrere Blickrichtungen einnehmen.',
		         'hh_verkehrskameras', '2026-03-28T00:00:00Z')`)...)
	fams := append(families(t, st, "roads"), "hh_verkehrskameras")
	q := roads.SpeedQuery{At: geo.Point{Lat: 75.0, Lon: -19.65}, RadiusM: 30000, Today: time.Date(2026, 3, 30, 0, 0, 0, 0, time.UTC), Limit: 10}
	got, err := st.SpeedCameras(bounded(t), q, fams)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range got.Official {
		if c.Family == "hh_verkehrskameras" {
			t.Errorf("a webcam listed as an official camera: %+v", c)
		}
	}
	if got.OfficialTotal != 2 || got.OSMTotal != 2 || !slices.ContainsFunc(got.OSM, func(c roads.SpeedCamera) bool { return c.ID == "osm:node990012" }) {
		t.Errorf("official %d, OSM %+v (total %d)", got.OfficialTotal, got.OSM, got.OSMTotal)
	}
}

// The official read orders by the kinds the enforcement table admits, and
// by no other (#301: a webcam's 'fixed' came from no such row): the kinds
// its statement names equal, in its order, the set the table's check
// (speed_enforcement_kind, read from the schema, not the rows) admits.
func TestTheOfficialKindsAreTheEnforcementTablesKinds(t *testing.T) {
	var check string
	if !fixtureRow(t, `select pg_get_constraintdef(c.oid) from pg_constraint c
		where c.conrelid = 'public.speed_enforcement'::regclass and c.conname = 'speed_enforcement_kind'`, &check) {
		t.Fatal("the enforcement table has no check of its kinds")
	}
	quoted := regexp.MustCompile(`'([a-z_]+)'`)
	var admitted []string
	for _, m := range quoted.FindAllStringSubmatch(check, -1) {
		admitted = append(admitted, m[1])
	}
	var named []string
	for _, r := range store.NamedReads() {
		if r.Name != "api_speed_official" {
			continue
		}
		order := regexp.MustCompile(`array_position\(array\[([^\]]*)\], c\.kind\)`).FindStringSubmatch(r.SQL)
		if order == nil {
			t.Fatalf("the official read orders by no kind list: %s", r.SQL)
		}
		for _, m := range quoted.FindAllStringSubmatch(order[1], -1) {
			named = append(named, m[1])
		}
	}
	want := []string{"fixed", "section_control", "mobile_announced", "measuring_site"}
	if !slices.Equal(admitted, want) || !slices.Equal(named, admitted) {
		t.Errorf("the check admits %v, the read names %v", admitted, named)
	}
}

// A place with only a webcam in reach holds no speed camera: both lists
// are empty, the counts 0 (the answer's notice, carried listed or not, is
// the handler's: TestSpeedCamerasNoneHeld).
func TestAPlaceWithOnlyAWebcamHoldsNoCamera(t *testing.T) {
	st, _ := private(t, `insert into vf_seed.speed_camera (camera_id, location, name, location_text, source_ref, recorded_at)
		 values ('hh:990031', st_setsrid(st_makepoint(-10.0, 75.0), 4326), 'A7 AS Testdorf', 'Jede Kamera kann mehrere Blickrichtungen einnehmen.',
		         'hh_verkehrskameras', '2026-03-28T00:00:00Z')`)
	fams := append(families(t, st, "roads"), "hh_verkehrskameras")
	q := roads.SpeedQuery{At: geo.Point{Lat: 75.0, Lon: -10.0}, RadiusM: 5000, Today: time.Date(2026, 3, 30, 0, 0, 0, 0, time.UTC), Limit: 10}
	got, err := st.SpeedCameras(bounded(t), q, fams)
	if err != nil || len(got.Official) != 0 || got.OfficialTotal != 0 || len(got.OSM) != 0 || got.OSMTotal != 0 {
		t.Errorf("%+v %v", got, err)
	}
}

// A place page's read (q.AGS) also holds its Gemeinde's official rows that
// have no point, as today's place statement reads them: ordered and counted
// with the located rows of the circle; a row of another Gemeinde with no
// point is not read, and without the key none is.
func TestAPlacePageReadsItsGemeindesUnlocatedRows(t *testing.T) {
	st := seeded(t)
	plant(t, `insert into vf_seed.speed_camera (camera_id, camera_kind, enforces, location, max_speed_kmh, name, street, admin_code, data_as_of, valid_from, valid_to, source_ref, recorded_at)
values ('se:990101', 'fixed', 'speed', st_setsrid(st_makepoint(-18.0, 77.0), 4326), 50, 'Suedfeld', 'Am Markt', '99000101', '2026-03-01', null, null, 'speed_alpha', '2026-03-28T00:00:00Z'),
       ('se:990102', 'fixed', 'speed', null, 30, 'Suedfeld', 'Bahnhofstraße', '99000101', '2026-03-01', null, null, 'speed_alpha', '2026-03-28T00:00:00Z'),
       ('se:990103', 'fixed', 'speed', null, 30, 'Anderswo', 'Lindenweg', '99000102', '2026-03-01', null, null, 'speed_alpha', '2026-03-28T00:00:00Z')`)
	q := roads.SpeedQuery{At: geo.Point{Lat: 77.0, Lon: -18.0}, RadiusM: 5000, Today: time.Date(2026, 3, 30, 0, 0, 0, 0, time.UTC), Limit: 200}
	fams := families(t, st, "roads")
	ids := func(q roads.SpeedQuery) ([]string, int) {
		t.Helper()
		got, err := st.SpeedCameras(bounded(t), q, fams)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, c := range got.Official {
			out = append(out, c.ID)
			if c.ID == "se:990102" && c.Location != nil {
				t.Errorf("an unlocated row has a location: %+v", c.Location)
			}
		}
		if want := map[string]int{"": 0, "99000101": 1}[q.AGS]; got.OfficialWithoutPoint != want {
			t.Errorf("%d without a point, want %d", got.OfficialWithoutPoint, want)
		}
		return out, got.OfficialTotal
	}
	if got, n := ids(q); !slices.Equal(got, []string{"se:990101"}) || n != 1 {
		t.Errorf("without a key: %v (%d)", got, n)
	}
	q.AGS = "99000101"
	// by kind, first day, then street: Am Markt before Bahnhofstraße
	if got, n := ids(q); !slices.Equal(got, []string{"se:990101", "se:990102"}) || n != 2 {
		t.Errorf("with the key: %v (%d)", got, n)
	}
	q.Limit = 1
	if got, n := ids(q); !slices.Equal(got, []string{"se:990101"}) || n != 2 {
		t.Errorf("limit 1: %v (%d)", got, n)
	}
}

// A town's statistic of measuring sites is listed with the most cases first,
// each with its period, and the facts a source writes under the common names
// are read; rows without a count keep their order by street after them.
func TestMeasuringSitesComeByTheirCases(t *testing.T) {
	st := seeded(t)
	plant(t, `insert into vf_seed.speed_camera (camera_id, camera_kind, enforces, location, max_speed_kmh, name, street, admin_code, data_as_of, valid_from, valid_to, source_ref, recorded_at)
values ('se:990201', 'measuring_site', 'speed', null, null, 'Messdorf', 'Am Anger', '99000201', '2024-12-31', '2024-01-01', '2024-12-31', 'speed_alpha', '2026-03-28T00:00:00Z'),
       ('se:990202', 'measuring_site', 'speed', null, null, 'Messdorf', 'Bergweg', '99000201', '2024-12-31', '2024-01-01', '2024-12-31', 'speed_alpha', '2026-03-28T00:00:00Z'),
       ('se:990203', 'measuring_site', 'speed', null, null, 'Messdorf', 'Allee', '99000201', '2024-12-31', '2024-01-01', '2024-12-31', 'speed_alpha', '2026-03-28T00:00:00Z')`)
	plant(t, `update public.speed_enforcement s set extras = v.x::jsonb
  from (values (990201, '{"cases": 9}'), (990202, '{"cases": 13071, "reason": "Schulweg", "officePhone": "0123/4567"}')) v(id, x) where s.id = v.id`)
	got, err := st.SpeedCameras(bounded(t), roads.SpeedQuery{At: geo.Point{Lat: 78.0, Lon: -17.0}, RadiusM: 5000, Today: time.Date(2026, 3, 30, 0, 0, 0, 0, time.UTC), Limit: 200, AGS: "99000201"}, families(t, st, "roads"))
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Official) != 3 || got.Official[0].ID != "se:990202" || got.Official[1].ID != "se:990201" || got.Official[2].ID != "se:990203" {
		t.Fatalf("order %+v", got.Official)
	}
	first := got.Official[0]
	if c := first.Counts; c == nil || c.Cases == nil || *c.Cases != 13071 || c.From != "2024-01-01" || c.To != "2024-12-31" || *first.Reason != "Schulweg" || *first.OfficePhone != "0123/4567" {
		t.Errorf("facts %+v", first)
	}
	if last := got.Official[2]; last.Counts != nil || last.Reason != nil {
		t.Errorf("a row that states nothing: %+v", last)
	}
}

// Every official location is reached page by page, each once, in one order; the
// totals and OpenStreetMap's block are the same on every page, past the last
// one too.
func TestTheOfficialLocationsComeByPages(t *testing.T) {
	st := seeded(t)
	plant(t, `insert into vf_seed.speed_camera (camera_id, camera_kind, enforces, location, max_speed_kmh, name, street, admin_code, data_as_of, valid_from, valid_to, source_ref, recorded_at)
select 'se:' || 990300 + n, 'measuring_site', 'speed', case when n > 2 then st_setsrid(st_makepoint(-18.0, 76.0), 4326) end, null, 'Messdorf', 'Am Anger', '99000301', '2024-12-31', null, null, 'speed_alpha', '2026-03-28T00:00:00Z'
from generate_series(1, 7) n`)
	fams := families(t, st, "roads")
	for ags, want := range map[string][2]int{"": {5, 0}, "99000301": {7, 2}} {
		seen := map[string]bool{}
		for offset := 0; offset <= 9; offset += 3 {
			got, err := st.SpeedCameras(bounded(t), roads.SpeedQuery{At: geo.Point{Lat: 76.0, Lon: -18.0}, RadiusM: 5000, Today: time.Date(2026, 3, 30, 0, 0, 0, 0, time.UTC), Limit: 3, AGS: ags, Offset: offset}, fams)
			if err != nil || got.OfficialTotal != want[0] || got.OfficialWithoutPoint != want[1] || len(got.Official) != max(0, min(3, want[0]-offset)) {
				t.Fatalf("%q from %d: %d of %d, %d without a point, %v", ags, offset, len(got.Official), got.OfficialTotal, got.OfficialWithoutPoint, err)
			}
			for _, c := range got.Official {
				if seen[c.ID] {
					t.Errorf("%q: %s on two pages", ags, c.ID)
				}
				seen[c.ID] = true
			}
		}
		if len(seen) != want[0] {
			t.Errorf("%q: %d of %d reached", ags, len(seen), want[0])
		}
	}
}
