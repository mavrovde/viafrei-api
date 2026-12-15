//go:build integration

package store_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// With the road snapshot on, a road is answered from the snapshot's last
// read exactly as the live statement answers it: every road of the
// register, one the platform draws no shape for (no length, no Länder),
// and references no road has. A road registered after the snapshot's read
// is unknown until the snapshot is read again (db.road_snapshot_ttl): the
// road is not read live.
func TestARoadIsAnsweredFromTheRoadSnapshotAsTheLiveReadAnswersIt(t *testing.T) {
	req.Covers(t, "FR-ROAD-001")
	st, db := private(t,
		`insert into public.autobahn_roads (road) values ('A990'), ('A992'), ('A994') on conflict do nothing`,
		plantTown("09999001", "Formort", "100", "10.0"),
		// A992 runs through Formort past two named junctions; A994 has
		// points with no name, so a length and no Land; A990 has none.
		`insert into public.tmc_locations (cid, tabcd, lcd, lcl_version, class, tcd, stcd, road_number, junction_no, name, pos_off_lcd, geom) values
		 (58, 1, 992010, '22.0', 'P', 1, 3, 'A992', '1', 'Formort-Nord', 992011, vf_test.point(st_setsrid(st_makepoint(10.00, 50.840925), 4326))),
		 (58, 1, 992011, '22.0', 'P', 1, 3, 'A992', '2', 'Formort-Süd', null, vf_test.point(st_setsrid(st_makepoint(10.05, 50.840925), 4326))),
		 (58, 1, 994010, '22.0', 'P', 1, 3, 'A994', null, null, 994011, vf_test.point(st_setsrid(st_makepoint(11.00, 50.0), 4326))),
		 (58, 1, 994011, '22.0', 'P', 1, 3, 'A994', null, null, null, vf_test.point(st_setsrid(st_makepoint(11.05, 50.0), 4326)))`)
	ctx := bounded(t)
	conn, err := db.Owner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	rows, err := conn.Query(ctx, `select road from public.autobahn_roads order by road`)
	if err != nil {
		t.Fatal(err)
	}
	asked := []string{"A999", "a101", "A 101", ""}
	for rows.Next() {
		var r string
		if err := rows.Scan(&r); err != nil {
			t.Fatal(err)
		}
		asked = append(asked, strings.ToUpper(strings.ReplaceAll(r, " ", "")))
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	type answer struct {
		road roads.Road
		err  error
	}
	read := func() map[string]answer {
		out := map[string]answer{}
		for _, ref := range asked {
			r, err := st.Road(ctx, ref)
			out[ref] = answer{r, err}
		}
		return out
	}
	// The live answers with the snapshot off (the settings' default has it
	// on), then the snapshot's.
	st.WithRoadSnapshot(0, 0)
	live := read()
	st.WithRoadSnapshot(time.Minute, time.Hour)
	// The snapshot's first read fails with the request: the road is not
	// unknown, the read failed.
	ended, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := st.Road(ended, "A992"); err == nil || errors.Is(err, roads.ErrUnknownRoad) {
		t.Errorf("a road whose snapshot read failed: %v", err)
	}
	kept := read()
	shaped, bare, unnamed := 0, 0, 0
	for _, ref := range asked {
		l, k := live[ref], kept[ref]
		if !reflect.DeepEqual(l.road, k.road) || !errors.Is(k.err, l.err) || (l.err == nil) != (k.err == nil) {
			t.Errorf("%q: live %+v %v, from the snapshot %+v %v", ref, l.road, l.err, k.road, k.err)
		}
		switch {
		case l.err != nil:
		case l.road.States != nil && l.road.LengthKm != nil:
			shaped++
		case l.road.States == nil && l.road.LengthKm == nil:
			bare++
		case l.road.States == nil:
			unnamed++
		}
	}
	if shaped == 0 || bare == 0 || unnamed == 0 || !errors.Is(live["A999"].err, roads.ErrUnknownRoad) {
		t.Fatalf("the seed reads no road with a shape (%d), none without (%d), none without a Land (%d), or knows A999 (%v)", shaped, bare, unnamed, live["A999"].err)
	}
	if _, err := conn.Exec(ctx, `insert into public.autobahn_roads (road) values ('A993')`); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Road(ctx, "A993"); !errors.Is(err, roads.ErrUnknownRoad) {
		t.Errorf("a road registered after the snapshot's read: %v, want unknown until the next read", err)
	}
	if r, err := st.WithRoadSnapshot(0, 0).Road(ctx, "A993"); err != nil || r.Ref != "A993" {
		t.Errorf("A993 read live: %+v, %v", r, err)
	}
}
