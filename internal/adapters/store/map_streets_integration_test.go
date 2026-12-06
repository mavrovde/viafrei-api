//go:build integration

package store_test

import (
	"context"
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/streets"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// streetLine is an open OpenStreetMap way of class cls from (e0, n0) to
// (e1, n1) in EPSG:25832 metres, its 40 m geometry the same line for a
// class up to 4 (the database keeps none for a smaller street).
func streetLine(id, cls, e0, n0, e1, n1 string) string {
	g := `st_setsrid(st_makeline(st_makepoint(` + e0 + `, ` + n0 + `), st_makepoint(` + e1 + `, ` + n1 + `)), 25832)`
	lo := g
	if cls > "4" {
		lo = `null`
	}
	return `('way', ` + id + `, ` + cls + `, ` + g + `, ` + lo + `, '2102-01-01', '2102-01-01T00:00:00Z', null)`
}

// mapStreetsSeed: in the frame x 100, y 200, 12 by 8 km (EPSG:25832 east
// 380-392 km, north 5902-5910 km) a trunk road and a residential street
// inside it, a secondary road leaving it, a motorway (class 1, never drawn)
// and a closed primary road; a trunk road 30 km east, outside it. The cells
// are refreshed from the ways, as the streets loader does.
var mapStreetsSeed = []string{
	`insert into public.osm_streets (osm_type, osm_id, cls, geom, geom_lo, extract_date, last_seen_at, closed_at) values ` +
		strings.Join([]string{
			streetLine("9001", "2", "381000", "5905000", "384000", "5905000"),
			streetLine("9002", "6", "386000", "5906000", "386500", "5906500"),
			streetLine("9003", "4", "390000", "5904000", "396000", "5904000"),
			streetLine("9004", "1", "382000", "5903000", "388000", "5903000"),
			streetLine("9006", "2", "420000", "5905000", "421000", "5905000"),
		}, ", "),
	`insert into public.osm_streets (osm_type, osm_id, cls, geom, geom_lo, extract_date, last_seen_at, closed_at) values ` +
		strings.Replace(streetLine("9005", "3", "383000", "5907000", "385000", "5907000"), "null)", "'2102-01-01T00:00:00Z')", 1),
	`refresh materialized view public.osm_street_tiles`,    //nolint:misspell // the SQL keyword
	`refresh materialized view public.osm_street_tiles_lo`, //nolint:misspell // the SQL keyword
}

// TestTheStreetsOfAFrameAreItsBandsClasses: the platform's street read per
// band: the open ways of the band's classes meeting the frame, merged per
// class and written as SVG path data in the maps' km frame; never a
// motorway, a closed way or a way off the frame.
func TestTheStreetsOfAFrameAreItsBandsClasses(t *testing.T) {
	req.Covers(t, "FR-PLACE-001")
	st, cp := private(t, mapStreetsSeed...)
	ctx := bounded(t)
	classes := func(f streets.Frame) map[int]streets.Class {
		rows, err := st.MapStreets(ctx, f)
		if err != nil {
			t.Fatal(err)
		}
		out := map[int]streets.Class{}
		for _, r := range rows {
			out[r.Class] = r
		}
		return out
	}
	place := classes(streets.Frame{X: 100, Y: 200, W: 12, H: 8})
	if len(place) != 3 || place[2].Ways != 1 || place[4].Ways != 1 || place[6].Ways != 1 {
		t.Fatalf("the place band %+v", place)
	}
	// The trunk road from 381/5905 to 384/5905 km: x 101-104, y 205 (the
	// maps' km frame runs south from the origin's 6110 km north).
	if d := place[2].D; d == nil || *d != "M 101 205 L 104 205" || place[2].Bytes != len(*d) {
		t.Fatalf("the trunk road's path %q (%d bytes)", *place[2].D, place[2].Bytes)
	}
	// The secondary road leaving the frame is drawn whole: the client clips.
	if d := place[4].D; d == nil || !strings.Contains(*d, "116") {
		t.Fatalf("the secondary road's path %v", place[4])
	}
	// A radius frame draws classes 2 to 4, a wider one the trunk roads.
	radius := classes(streets.Frame{X: 90, Y: 190, W: 50, H: 30})
	if len(radius) != 2 || radius[2].Ways != 2 || radius[4].Ways != 1 {
		t.Fatalf("the radius band %+v", radius)
	}
	for _, f := range []streets.Frame{{X: 0, Y: 100, W: 200, H: 200}, {X: 0, Y: 0, W: 640, H: 870}} {
		if road := classes(f); len(road) != 1 || road[2].Ways != 2 {
			t.Fatalf("%v: %+v", f, road)
		}
	}
	// A frame with no street.
	if none := classes(streets.Frame{X: 500, Y: 500, W: 5, H: 5}); len(none) != 0 {
		t.Fatalf("none %+v", none)
	}
	fst, f := faultyOn(t, cp.ReaderURL)
	failEach(t, fst, f, "MapStreets", func(ctx context.Context, s *store.Store) error {
		_, err := s.MapStreets(ctx, streets.Frame{X: 100, Y: 200, W: 12, H: 8})
		return err
	})
}
