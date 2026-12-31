package features_test

import (
	"context"
	"errors"
	"math"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

func TestCarParksAlongFoldsAndPlacesOpenStreetMapsCarParks(t *testing.T) {
	r := &roadFake{road: roads.Road{Ref: "A3"}, fake: &fake{}}
	r.reg = append(slices.Clone(motorwayRegister), access.Terms{Family: parking.OSMFamily, Domain: "places", UseClasses: all, Version: "v1"})
	s := features.New(features.Repositories{Register: r, Roads: r, Parking: r.fake}, features.Settings{Language: "en"}, func() time.Time { return now })
	ctx := context.Background()
	r.carParks = roads.CarParksAlong{Exits: exitsOf3(), CarParks: []roads.JunctionCarPark{
		{Junction: 2, ID: "node/1", Name: sp("Rasthof Gräfenhausen"), At: geo.Point{Lat: 50.2, Lon: 8.0}, Metres: 10},
		{Junction: 2, ID: "node/2", Name: sp(" Parkplatz Rasthof Gräfenhausen "), At: geo.Point{Lat: 50.2005, Lon: 8.0}, Metres: 60},
		{Junction: 0, ID: "node/3", Name: sp("Zeppelin"), At: geo.Point{Lat: 50.0, Lon: 8.0}, Metres: 5, AtJunction: 3},
		{Junction: 0, ID: "node/4", Name: sp("Ahorn"), At: geo.Point{Lat: 50.001, Lon: 8.0}, Metres: 100, AtJunction: 3},
	}}
	k := key("commercial", []access.Scope{"parking"}, parking.OSMFamily, features.CorridorFamily)
	a, err := s.CarParksAlong(ctx, k, "a3")
	if err != nil || r.gotCarRoad != "A3" || !slices.Equal(r.gotCarFams, []string{parking.OSMFamily}) {
		t.Fatalf("asked %q %v: %v", r.gotCarRoad, r.gotCarFams, err)
	}
	ids := func(a features.CarParksAlongAnswer) (out []string) {
		for _, c := range a.CarParks {
			out = append(out, c.ID+"@"+c.Exit.ID)
		}
		return out
	}
	// one per parking name within 150 m, then by junction and distance
	if want := []string{"node/3@j1", "node/4@j1", "node/1@j3"}; a.Road != "A3" || !slices.Equal(ids(a), want) || !a.Junctions ||
		!slices.Equal(famNames(a.Meta.Families), []string{features.CorridorFamily, parking.OSMFamily}) || a.Meta.Partial {
		t.Fatalf("answer %v %v %+v", ids(a), famNames(a.Meta.Families), a)
	}
	// Without the junctions' register the junctions are not named or credited.
	a, err = s.CarParksAlong(ctx, key("commercial", []access.Scope{"parking"}, parking.OSMFamily), "A3")
	if err != nil || a.Junctions || len(a.CarParks) != 3 || !slices.Equal(famNames(a.Meta.Families), []string{parking.OSMFamily}) || !a.Meta.Partial {
		t.Fatalf("no register: %+v %v", a, err)
	}
	// Without OpenStreetMap nothing is read, and the answer is partial.
	r.gotCarRoad = ""
	a, err = s.CarParksAlong(ctx, key("commercial", []access.Scope{"parking"}, features.CorridorFamily), "A3")
	if err != nil || r.gotCarRoad != "" || a.CarParks != nil || len(a.Meta.Families) != 0 || !a.Meta.Partial {
		t.Fatalf("no osm: %+v %v", a, err)
	}
	// None read: none credited.
	r.carParks = roads.CarParksAlong{}
	if a, err = s.CarParksAlong(ctx, k, "A3"); err != nil || len(a.CarParks) != 0 || len(a.Meta.Families) != 0 {
		t.Fatalf("none: %+v %v", a, err)
	}
	r.carParksErr = errStore
	if _, err = s.CarParksAlong(ctx, k, "A3"); !errors.Is(err, errStore) {
		t.Fatalf("store: %v", err)
	}
	r.carParksErr, r.regErr = nil, errStore
	if _, err = s.CarParksAlong(ctx, k, "A3"); !errors.Is(err, errStore) {
		t.Fatalf("register: %v", err)
	}
	r.regErr, r.roadErr = nil, roads.ErrUnknownRoad
	if _, err = s.CarParksAlong(ctx, k, "A999"); !errors.Is(err, roads.ErrUnknownRoad) {
		t.Fatalf("unknown road: %v", err)
	}
}

func TestACarParkPageIsReadByItsKeys(t *testing.T) {
	f := &fake{streets: []*string{sp("Ring")}}
	s := features.New(features.Repositories{Parking: f}, features.Settings{StreetLookups: 60}, func() time.Time { return now })
	page := []roads.PlacedCarPark{{JunctionCarPark: roads.JunctionCarPark{Key: 7, Name: sp("Mitte")}}, {JunctionCarPark: roads.JunctionCarPark{Key: 8, At: geo.Point{Lat: 50, Lon: 9}}}}
	got, err := s.CarParkPage(context.Background(), page, 0, len(page))
	if err != nil || len(got) != 2 || got[0].NearStreet != nil || *got[1].NearStreet != "Ring" || !slices.Equal(f.gotKeys, []int64{7, 8}) || !slices.Equal(f.gotStreets, []geo.Point{{Lat: 50, Lon: 9}}) {
		t.Errorf("page %+v %v, asked %v %v", got, err, f.gotKeys, f.gotStreets)
	}
	f.streetsErr = errStore
	if _, err = s.CarParkPage(context.Background(), page, 0, len(page)); !errors.Is(err, errStore) {
		t.Errorf("a failed read: %v", err)
	}
	if got, err = s.CarParkPage(context.Background(), nil, 0, 0); err != nil || got != nil {
		t.Errorf("an empty page reads nothing: %v %v", got, err)
	}
}

// The pages of a motorway's car parks are the parts of one list, too: the spaces
// along one street of a junction are on the page of the first of them alone.
func TestThePagesOfAMotorwaysCarParksAreOneList(t *testing.T) {
	var list []roads.PlacedCarPark
	for i := range 40 {
		list = append(list, roads.PlacedCarPark{JunctionCarPark: roads.JunctionCarPark{ID: strconv.Itoa(i), Key: int64(i), Junction: i / 13, StreetSide: i%13 > 3,
			At: geo.Point{Lat: 50 + float64(i)*0.0005, Lon: 9}}})
	}
	f := &fake{streetAt: func(p geo.Point) *string { return sp("Weg " + strconv.Itoa(int(math.Round((p.Lat-50)/0.0005))%3)) }}
	s := features.New(features.Repositories{Parking: f}, features.Settings{StreetLookups: 60}, func() time.Time { return now })
	pages := func(limit int) (out []string) {
		for from := 0; from < len(list); from += limit {
			got, err := s.CarParkPage(context.Background(), list, from, min(from+limit, len(list)))
			if err != nil {
				t.Fatal(err)
			}
			for _, c := range got {
				out = append(out, c.ID+" "+*c.NearStreet)
			}
		}
		return out
	}
	whole := pages(len(list))
	if len(whole) != 3*4+3*3+1 {
		t.Fatalf("whole %q", whole)
	}
	for _, limit := range []int{1, 3, 20} {
		if got := pages(limit); !slices.Equal(got, whole) {
			t.Errorf("limit %d: %q, want %q", limit, got, whole)
		}
	}
}
