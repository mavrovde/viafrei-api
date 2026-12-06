//go:build integration

package store_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// motorwayPlacesSeed is neighboursSeed with the A98 and the A99 in the
// operator's register and Mittel's website held (Wikidata, checked).
var motorwayPlacesSeed = append(slices.Clone(neighboursSeed),
	`insert into public.autobahn_roads (road) values ('A98'), ('A99') on conflict do nothing`,
	`insert into public.place_websites (ags, url, source_id, wikidata_id, retrieved_at, checked_at)
	 values ('08998003', 'https://mittel.example', 'wikidata', 'Q1', '2102-01-01T00:00:00Z', '2102-01-01T00:00:00Z')`,
)

// TestTheTownsAlongAMotorwayAreAtTheirNearestExit: the platform's towns
// card (MOTORWAY_CITIES_SQL, citiesOf): every open Gemeinde within its
// class's reach of an exit of the road, at its nearest exit, in the order
// of the road then the larger first; a small town beyond 3 km, a closed one
// and one beyond every reach left out; each with its website where one is
// held, and the motorways it is along with their lamp pages.
func TestTheTownsAlongAMotorwayAreAtTheirNearestExit(t *testing.T) {
	req.Covers(t, "FR-ROAD-004")
	st, cp := private(t, motorwayPlacesSeed...)
	ctx := bounded(t)
	fams := roads.Families{Roads: []string{"autobahn"}}
	read, err := st.MotorwayPlaces(ctx, "A98", fams, crossingsNow)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, p := range read.Places {
		got = append(got, fmt.Sprintf("%s@%d", p.Place.Name, p.ExitCode))
	}
	// Mitte (50,000, 5.25 km) and Mittel (30,000, 0.75 km) at Mittel-Ost,
	// the larger first; Gross (200,000) 13.5 km from Weiter; Klein (5,000)
	// 3.75 km off, Zu closed, Fern 58 km off.
	if strings.Join(got, ",") != "Mitte@980001,Mittel@980001,Gross@980002" {
		t.Fatalf("towns %v", got)
	}
	mitte, mittel, gross := read.Places[0], read.Places[1], read.Places[2]
	if e := mittel.Exit; e.ID != "58:1:980001" || e.Name != "Mittel-Ost" || e.Order == nil || *e.Order != 1 || e.Kind != "junction" {
		t.Fatalf("Mittel's exit %+v", e)
	}
	if gross.Exit.Order == nil || *gross.Exit.Order != 2 || gross.ExitM < 13400 || gross.ExitM > 13600 || roads.TownClass(gross.Place.Population) != "big" {
		t.Fatalf("Gross %+v", gross)
	}
	if mittel.Website == nil || *mittel.Website != "https://mittel.example" || mitte.Website != nil || mittel.ExitM < 700 || mittel.ExitM > 800 {
		t.Fatalf("websites and distances %+v %+v", mitte, mittel)
	}
	p := mittel.Place
	if p.OfficialKey == nil || *p.OfficialKey != "08998003" || p.Kind != "municipality" || p.RegionCode == nil || p.Population == nil || *p.Population != 30000 || p.Slug != nil {
		t.Fatalf("Mittel %+v", p)
	}
	if gross.Place.Slug == nil || *gross.Place.Slug != "gross-probe" {
		t.Fatalf("Gross's slug %+v", gross.Place)
	}
	if len(mittel.Roads) == 0 || mittel.Roads[0].Road != "A98" || mittel.Roads[0].Code != 980001 {
		t.Fatalf("Mittel along %+v", mittel.Roads)
	}
	if at := read.Pages[roads.JunctionRef{Road: "A98", Code: 980001}]; len(at.Messages) != 1 || len(at.Sources) == 0 {
		t.Fatalf("Mittel-Ost's page %+v", at)
	}
	// The A99, whose towns' nearest exit is its unnamed one (no junction of
	// its register, so a link to it would lead nowhere), and a road the
	// register does not hold.
	for _, road := range []string{"A99", "A999"} {
		if read, err := st.MotorwayPlaces(ctx, road, fams, crossingsNow); err != nil || len(read.Places) != 0 || len(read.Pages) != 0 {
			t.Errorf("%s: %+v %v", road, read, err)
		}
	}
	// Every statement of the read failing fails it.
	fst, f := faultyOn(t, cp.ReaderURL)
	call := func(ctx context.Context, s *store.Store) error {
		_, err := s.MotorwayPlaces(ctx, "A98", fams, crossingsNow)
		return err
	}
	failEach(t, fst, f, "MotorwayPlaces", call)
}

// TestATownHeldTwiceIsAlongByTheRowNearTheRoad: a Gemeinde the gazetteer
// holds as two rows is along the road by the row near its exit, while the
// motorways it is along are read from its first row by external id, as the
// platform's statements do; when that row lies beyond every reach, the town
// is along no motorway and no lamp page is read.
func TestATownHeldTwiceIsAlongByTheRowNearTheRoad(t *testing.T) {
	req.Covers(t, "FR-ROAD-004")
	st, _ := private(t, append(slices.Clone(motorwayPlacesSeed),
		`insert into public.autobahn_roads (road) values ('A96') on conflict do nothing`,
		`insert into public.gazetteer_places (kind, name, name_norm, source_id, external_id, admin_code, population, geom) values
		   ('city', 'Doppel', 'doppel', 'bkg_gvisys', 'vfr-08998009a', '08998009', 1000, st_setsrid(st_makepoint(8.0, 49.5), 4326)::geography),
		   ('city', 'Doppel', 'doppel', 'bkg_gvisys', 'vfr-08998009b', '08998009', 1000, st_setsrid(st_makepoint(8.0, 48.5), 4326)::geography)`,
		`insert into public.tmc_locations (cid, tabcd, lcd, lcl_version, class, tcd, stcd, road_number, junction_no, name, pos_off_lcd, geom) values
		   (58, 1, 960001, '22.0', 'P', 1, 3, 'A96', null, 'Doppel-Ost', null, vf_test.point(st_setsrid(st_makepoint(8.0065, 48.5), 4326)))`)...)
	read, err := st.MotorwayPlaces(bounded(t), "A96", roads.Families{Roads: []string{"autobahn"}}, crossingsNow)
	if err != nil || len(read.Places) != 1 || read.Places[0].Place.Name != "Doppel" || read.Places[0].ExitCode != 960001 ||
		len(read.Places[0].Roads) != 0 || len(read.Pages) != 0 {
		t.Fatalf("%+v %v", read, err)
	}
}
