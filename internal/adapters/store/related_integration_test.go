//go:build integration

package store_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// relatedPoint is a location-code point of road of subtype stcd (1 a
// motorway crossing, 3 an exit) named name at lat, lon, its positive
// neighbour next (0 for none).
func relatedPoint(road, stcd, lcd, name, lat, lon, next string) string {
	if next == "0" {
		next = "null"
	}
	return `(58, 1, ` + lcd + `, '22.0', 'P', 1, ` + stcd + `, '` + road + `', null, '` + name + `', ` + next + `,
	  vf_test.point(st_setsrid(st_makepoint(` + lon + `, ` + lat + `), 4326)))`
}

// relatedSeed: the A86 runs east along 47.6 N from 7.56 to 7.72 E. The
// A85 starts 667 m north of its point at 7.68 E and runs north, away from
// it: a spur. The A84 starts 667 m south of its point at 7.60 E and runs
// south, both points there the interchange Kreuz Süd: a spur beyond the
// crossing, still related. The A83 runs north along 7.64 E, broken for
// 2.2 km across the A86, which bridges it; both points there are the
// interchange Kreuz Mitte: crossed, so neither is related to the other.
// The points lie in the Land 08 of the one municipality planted.
var relatedSeed = []string{
	`insert into public.tmc_locations (cid, tabcd, lcd, lcl_version, class, tcd, stcd, road_number, junction_no, name, pos_off_lcd, geom) values ` +
		strings.Join(append(relatedMain(),
			relatedPoint("A85", "3", "850001", "Nord Eins", "47.606", "7.68", "850002"),
			relatedPoint("A85", "3", "850002", "Nord Zwei", "47.62", "7.68", "850003"),
			relatedPoint("A85", "3", "850003", "Nord Drei", "47.64", "7.68", "0"),
			relatedPoint("A84", "1", "840001", "Kreuz Süd", "47.594", "7.60", "840002"),
			relatedPoint("A84", "3", "840002", "Süd Zwei", "47.58", "7.60", "840003"),
			relatedPoint("A84", "3", "840003", "Süd Drei", "47.56", "7.60", "0"),
			relatedPoint("A83", "3", "830001", "Mitte Eins", "47.56", "7.64", "830002"),
			relatedPoint("A83", "3", "830002", "Mitte Zwei", "47.57", "7.64", "830003"),
			relatedPoint("A83", "3", "830003", "Mitte Drei", "47.58", "7.64", "830004"),
			relatedPoint("A83", "1", "830004", "Kreuz Mitte", "47.59", "7.64", "0"),
			relatedPoint("A83", "3", "830005", "Mitte Fünf", "47.61", "7.64", "830006"),
			relatedPoint("A83", "3", "830006", "Mitte Sechs", "47.62", "7.64", "830007"),
			relatedPoint("A83", "3", "830007", "Mitte Sieben", "47.63", "7.64", "830008"),
			relatedPoint("A83", "3", "830008", "Mitte Acht", "47.64", "7.64", "0"),
		), ", "),
	`insert into public.gazetteer_places (kind, name, name_norm, source_id, external_id, admin_code, population, geom)
	 values ('city', 'Spurstadt', 'spurstadt', 'bkg_gvisys', 'vfr-08999002', '08999002', 5000, st_setsrid(st_makepoint(7.64, 47.6), 4326)::geography)`,
}

// relatedMain is the A86's nine points, its points at 7.60 and 7.64 E the
// interchanges Kreuz Süd and Kreuz Mitte.
func relatedMain() []string {
	lons := []string{"7.56", "7.58", "7.60", "7.62", "7.64", "7.66", "7.68", "7.70", "7.72"}
	out := make([]string, len(lons))
	for i, lon := range lons {
		stcd, name, next := "3", "Ost "+lon, "86000"+string(rune('2'+i))
		switch i {
		case 2:
			stcd, name = "1", "Kreuz Süd"
		case 4:
			stcd, name = "1", "Kreuz Mitte"
		}
		if i == len(lons)-1 {
			next = "0"
		}
		out[i] = relatedPoint("A86", stcd, "86000"+string(rune('1'+i)), name, "47.6", lon, next)
	}
	return out
}

// TestARoadsRelatedMotorwaysAreLitAtTheirJunctionThere: the platform's
// related motorways of a road, from the national points: the spurs and the
// road they join, each with the other's junction there and its Land, whose
// lamp page is read with the crossings'; a spur it crosses stays (beyond
// the crossing), a bridge it crosses is none; read live
// (db.road_snapshot_ttl 0s) as from the snapshot.
func TestARoadsRelatedMotorwaysAreLitAtTheirJunctionThere(t *testing.T) {
	req.Covers(t, "FR-ROAD-004")
	st, cp := private(t, relatedSeed...)
	fams := roads.Families{Roads: families(t, st, "roads"), Weather: families(t, st, "weather")}
	check := func(t *testing.T, s *store.Store) {
		read, err := s.MotorwayCrossings(bounded(t), "A86", fams, crossingsNow)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, e := range read.Related {
			got = append(got, string(e.Kind)+" "+e.Road)
		}
		if !slices.Equal(got, []string{"spur A84", "spur A85"}) {
			t.Fatalf("the A86's related: %v", got)
		}
		e := read.Related[1]
		if e.Here == nil || e.Here.Code != 860007 || e.There == nil || e.There.Code != 850001 || e.There.Name != "Nord Eins" ||
			e.ThereLand == nil || *e.ThereLand != "08" || !e.BeyondCrossing {
			t.Fatalf("the spur: %+v here %+v there %+v", e, e.Here, e.There)
		}
		// Each spur's lamp page, at its junction there, in its Land.
		for _, k := range []roads.JunctionRef{{Road: "A84", Code: 840001}, {Road: "A85", Code: 850001}} {
			if p, ok := read.Pages[k]; !ok || !slices.Equal(p.States, []string{"08"}) || len(p.Sources) == 0 {
				t.Errorf("the page of %v: %+v", k, p)
			}
		}
		read, err = s.MotorwayCrossings(bounded(t), "A85", fams, crossingsNow)
		if err != nil || len(read.Related) != 1 || read.Related[0].Kind != roads.RelatedJoins || read.Related[0].Road != "A86" ||
			read.Related[0].There.Code != 860007 {
			t.Fatalf("the A85's related: %+v %v", read.Related, err)
		}
		if read, err = s.MotorwayCrossings(bounded(t), "A83", fams, crossingsNow); err != nil || len(read.Related) != 0 {
			t.Fatalf("the A83's related: %+v %v", read.Related, err)
		}
	}
	t.Run("snapshot", func(t *testing.T) { check(t, st) })
	// The background read renews them with the road shapes.
	if err := st.WarmRoads(bounded(t)); err != nil {
		t.Fatal(err)
	}
	t.Run("renewed", func(t *testing.T) { check(t, st) })
	t.Run("live", func(t *testing.T) { check(t, st.WithRoadSnapshot(0, 0)) })
	// Each statement of the related read failing fails the read: the
	// national points (their second run, the first the road shapes'), the
	// crossed pairs and the junction Länder.
	fst, f := faultyOn(t, cp.ReaderURL)
	for name, nth := range map[string]int{"api_road_points": 2, "api_motorway_meets": 1, "api_junction_lands": 1} {
		t.Run(name, func(t *testing.T) {
			f.armNamedAt(name, nth)
			ctx, cancel := context.WithTimeout(context.Background(), testBound)
			defer cancel()
			_, err := fst.MotorwayCrossings(ctx, "A86", fams, crossingsNow)
			fired := f.hasFired()
			f.arm(0)
			if !fired || err == nil {
				t.Errorf("%s failed (%v) and the read answered %v", name, fired, err)
			}
		})
	}
}
