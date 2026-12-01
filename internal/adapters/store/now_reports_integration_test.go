//go:build integration

package store_test

import (
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/now"
)

// reportEvent is a road operator's row on the A97, observed ago before now.
func reportEvent(ago, kind, id, lon string) string {
	return `insert into public.autobahn_events (observed_at, road, kind, ext_id, title, subtitle, geom, source)
	 values (now() - interval '` + ago + `', 'A97', '` + kind + `', '` + id + `', 'A97 | AS Eins - AS Zwei', 'Nord -> Süd',
	         st_setsrid(st_makepoint(` + lon + `, 47.6), 4326)::geography, 'autobahn')`
}

// TestNowReadsTheReportsInForce: the road operator's items of its sweep at
// most half an hour old are in force, an older one is not, a family not
// asked reads nothing; the nearest named junction of the road is found
// within its radius, never one of another road or farther; the
// location-code list names the road's junctions in code order.
func TestNowReadsTheReportsInForce(t *testing.T) {
	st, _ := private(t,
		reportEvent("1 minute", "closure", "r1", "9.001"),
		reportEvent("2 minutes", "roadworks", "r2", "9.101"),
		reportEvent("2 hours", "closure", "r3", "9.201"),
		`insert into public.gazetteer_places (kind, name, name_norm, source_id, external_id, road, geom) values
		   ('junction', 'AS Eins', 'as eins', 'autobahn', 'j-970001', 'A97', st_setsrid(st_makepoint(9.0, 47.6), 4326)::geography),
		   ('junction', 'AS Fremd', 'as fremd', 'autobahn', 'j-970002', 'A96', st_setsrid(st_makepoint(9.1, 47.6), 4326)::geography)`,
		`insert into public.tmc_locations (cid, tabcd, lcd, lcl_version, class, tcd, stcd, road_number, junction_no, name, geom) values
		   (58, 1, 970002, '22.0', 'P', 1, 3, 'A97', '2', 'Zwei', vf_test.point(st_setsrid(st_makepoint(9.1, 47.6), 4326))),
		   (58, 1, 970001, '22.0', 'P', 1, 1, 'A97', '1', ' Eins ', vf_test.point(st_setsrid(st_makepoint(9.0, 47.6), 4326))),
		   (58, 1, 970003, '22.0', 'P', 1, 3, 'A97', null, '', vf_test.point(st_setsrid(st_makepoint(9.2, 47.6), 4326)))`)
	ctx := access.WithAudience(bounded(t), access.AudienceOwn)
	rows, err := st.NowReports(ctx, []string{"autobahn"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, r := range rows {
		if r.Road != nil && *r.Road == "A97" {
			keys = append(keys, r.SourceKey)
		}
	}
	slices.Sort(keys)
	if !slices.Equal(keys, []string{"r1", "r2"}) {
		t.Fatalf("in force %v of %+v", keys, rows)
	}
	if none, err := st.NowReports(ctx, []string{"nms_events"}, time.Now()); err != nil || slices.ContainsFunc(none, func(r now.ReportRow) bool { return r.Origin == "autobahn" }) {
		t.Errorf("of another family: %+v %v", none, err)
	}
	road, far := "A97", "A96"
	lon, lat, lon2 := 9.001, 47.6, 9.5
	near, err := st.NowReportPlaces(ctx, []now.Event{{Road: &road, Lon: &lon, Lat: &lat}, {Road: &far, Lon: &lon2, Lat: &lat}, {Road: &road, Lon: &lon2, Lat: &lat}})
	if err != nil || len(near) != 3 || near[0].Ord != 1 || near[0].Name == nil || *near[0].Name != "AS Eins" || *near[0].Source != "autobahn" ||
		*near[0].Metres < 50 || *near[0].Metres > 100 || !near[0].Loaded || near[1].Name != nil || near[2].Name != nil {
		t.Errorf("places %+v %v", near, err)
	}
	js, err := st.NowJunctions(ctx, []string{"A97"})
	if err != nil || len(js) != 2 || js[0] != (now.Junction{Road: "A97", No: "1", Name: "Eins", Subtype: 1}) || js[1] != (now.Junction{Road: "A97", No: "2", Name: "Zwei", Subtype: 3}) {
		t.Errorf("junctions %+v %v", js, err)
	}
}
