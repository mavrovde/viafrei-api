package features_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// registerOf is a register of two families answering domain: f1 for every use
// class, f2 for consumers only.
func registerOf(domain string) []access.Terms {
	return []access.Terms{
		{Family: "f1", Domain: domain, UseClasses: all, Version: "v1"},
		{Family: "f2", Domain: domain, UseClasses: []access.UseClass{"consumer"}, Version: "v1"},
	}
}

type speedFake struct {
	*fake
	v        roads.SpeedCameras
	err      error
	gotQ     roads.SpeedQuery
	gotFams  []string
	along    roads.SpeedAlong
	gotAlong roads.SpeedAlongQuery
}

func (f *speedFake) SpeedCameras(_ context.Context, q roads.SpeedQuery, fams []string) (roads.SpeedCameras, error) {
	f.gotQ, f.gotFams = q, fams
	return f.v, f.err
}

func speedService(f *speedFake) *features.Service {
	if f.fake == nil {
		f.fake = &fake{}
	}
	f.reg = registerOf("roads")
	return features.New(features.Repositories{Register: f, Speed: f}, features.Settings{Language: "en"}, func() time.Time { return now })
}

func TestSpeedCamerasBothBlocksOnTheBerlinDay(t *testing.T) {
	req.Covers(t, "SEC-030")
	k := key("commercial", []access.Scope{"roads"}, "f1", "f2")
	f := &speedFake{v: roads.SpeedCameras{Official: []roads.SpeedCamera{{ID: "se:1", Family: "f1"}}, OfficialTotal: 3,
		OSM: []roads.SpeedCamera{{ID: "osm:node1", Family: "f1"}}, OSMTotal: 1}}
	a, err := speedService(f).SpeedCameras(context.Background(), k, roads.SpeedQuery{Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	// 01:30 UTC on 29 March is 03:30 in Berlin, the same day.
	if !slices.Equal(f.gotFams, []string{"f1"}) || f.gotQ.Today.Format(time.DateOnly) != "2026-03-29" ||
		a.OfficialTotal != 3 || len(a.OSM) != 1 || !a.Meta.Partial || !a.Meta.At.Equal(now) {
		t.Errorf("answer %+v asked %+v", a, f.gotQ)
	}
}

func TestSpeedCamerasRefusals(t *testing.T) {
	req.Covers(t, "SEC-030", "SEC-033")
	full := key("commercial", []access.Scope{"roads"}, "f1")
	for name, c := range map[string]struct {
		f    *speedFake
		k    access.Record
		want error
	}{
		"register":   {&speedFake{fake: &fake{regErr: errStore}}, full, errStore},
		"none":       {&speedFake{}, key("commercial", []access.Scope{"roads"}, "f2"), access.ErrNonePermitted},
		"read":       {&speedFake{err: errStore}, full, errStore},
		"post-check": {&speedFake{v: roads.SpeedCameras{OSM: []roads.SpeedCamera{{Family: "f2"}}}}, full, features.ErrGateViolation},
		"provenance": {&speedFake{fake: &fake{provErr: errStore}}, full, errStore},
	} {
		if _, err := speedService(c.f).SpeedCameras(context.Background(), c.k, roads.SpeedQuery{Limit: 5}); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
}

func (f *speedFake) SpeedAlong(_ context.Context, q roads.SpeedAlongQuery, fams []string) (roads.SpeedAlong, error) {
	f.gotAlong, f.gotFams = q, fams
	return f.along, f.err
}

func TestSpeedAlongPlacesEachLocationAtItsJunction(t *testing.T) {
	r := &roadFake{road: roads.Road{Ref: "A3"}, fake: &fake{}}
	r.reg = motorwayRegister
	f := &speedFake{fake: r.fake}
	s := features.New(features.Repositories{Register: r, Roads: r, Speed: f}, features.Settings{Language: "en"}, func() time.Time { return now })
	ctx := context.Background()
	at := func(lat float64) *geo.Point { return &geo.Point{Lat: lat, Lon: 8.0} }
	f.along = roads.SpeedAlong{Exits: exitsOf3(), SpeedCameras: roads.SpeedCameras{
		Official: []roads.SpeedCamera{{ID: "se:1", Family: "r1", Location: at(50.19)}, {ID: "se:2", Family: "r1"}}, OfficialTotal: 5,
		OSM: []roads.SpeedCamera{{ID: "osm:node1", Family: roads.MotorwayFamily, Location: at(60)}}, OSMTotal: 1}}
	k := key("commercial", []access.Scope{"roads"}, "r1", roads.MotorwayFamily, features.CorridorFamily)
	a, err := s.SpeedAlong(ctx, k, roads.SpeedAlongQuery{Road: "a3", Limit: 200})
	if err != nil || f.gotAlong.Road != "A3" || f.gotAlong.Limit != 200 || f.gotAlong.Today.Format(time.DateOnly) != "2026-03-29" ||
		!slices.Equal(f.gotFams, []string{roads.MotorwayFamily, features.CorridorFamily, "r1"}) {
		t.Fatalf("asked %+v %v: %v", f.gotAlong, f.gotFams, err)
	}
	if a.Road != "A3" || a.OfficialTotal != 5 || a.OSMTotal != 1 || a.Official[0].Junction == nil || a.Official[0].Junction.ID != "j3" ||
		a.Official[1].Junction != nil || a.OSM[0].Junction != nil || a.Notice == "" ||
		!slices.Equal(famNames(a.Meta.Families), []string{roads.MotorwayFamily, features.CorridorFamily, "r1"}) {
		t.Fatalf("answer %+v families %v", a, famNames(a.Meta.Families))
	}
	// Without the junctions' register nothing is placed, and it is not credited.
	a, err = s.SpeedAlong(ctx, key("commercial", []access.Scope{"roads"}, "r1", roads.MotorwayFamily), roads.SpeedAlongQuery{Road: "A3"})
	if err != nil || a.Official[0].Junction != nil || slices.Contains(famNames(a.Meta.Families), features.CorridorFamily) {
		t.Fatalf("no register: %+v %v", a, err)
	}
	// Placed nowhere: the register is not credited.
	f.along.Exits = nil
	if a, err = s.SpeedAlong(ctx, k, roads.SpeedAlongQuery{Road: "A3"}); err != nil || slices.Contains(famNames(a.Meta.Families), features.CorridorFamily) {
		t.Fatalf("unplaced: %v %v", famNames(a.Meta.Families), err)
	}
	// None listed: none credited.
	f.along = roads.SpeedAlong{}
	if a, err = s.SpeedAlong(ctx, k, roads.SpeedAlongQuery{Road: "A3"}); err != nil || len(a.Meta.Families) != 0 || a.Notice == "" {
		t.Fatalf("none: %+v %v", a, err)
	}
	f.err = errStore
	if _, err = s.SpeedAlong(ctx, k, roads.SpeedAlongQuery{Road: "A3"}); !errors.Is(err, errStore) {
		t.Fatalf("store: %v", err)
	}
	f.err, r.regErr = nil, errStore
	if _, err = s.SpeedAlong(ctx, k, roads.SpeedAlongQuery{Road: "A3"}); !errors.Is(err, errStore) {
		t.Fatalf("register: %v", err)
	}
	r.regErr, r.roadErr = nil, roads.ErrUnknownRoad
	if _, err = s.SpeedAlong(ctx, k, roads.SpeedAlongQuery{Road: "A999"}); !errors.Is(err, roads.ErrUnknownRoad) {
		t.Fatalf("unknown road: %v", err)
	}
}
