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

// placeRegister is the road register with the location code list and the
// municipalities.
var placeRegister = append(slices.Clone(roadRegister),
	access.Terms{Family: features.CorridorFamily, Domain: "roads", UseClasses: all, Version: "v1"},
	access.Terms{Family: "bkg_gvisys", Domain: "places", UseClasses: all, Version: "v1"})

func placedSituations() []roads.Situation {
	placed := roads.Placement{From: &roads.RegisterJunction{Name: "Nord"}, To: &roads.RegisterJunction{Name: "Süd"}, Town: &roads.Town{Name: "Alpha"}}
	return []roads.Situation{{ID: "a", Family: "r1", Place: placed}, {ID: "b", Family: "r1"}, {ID: "c", Family: "r1", Place: placed}}
}

func placeService(f *roadFake) *features.Service {
	f.fake = &fake{}
	f.reg = placeRegister
	return features.New(features.Repositories{Register: f, Roads: f},
		features.Settings{Language: "en", EndedRetention: 24 * time.Hour, MunicipalityReads: 5}, func() time.Time { return now })
}

// A situation's junctions are read only by a key that may read the
// location code list, its town only by one that may also read the
// municipalities, and each is credited once when it names one, on one
// situation (the situation's family first) and on a road's conditions (by
// name).
func TestPlacementsAreGatedAndCredited(t *testing.T) {
	req.Covers(t, "FR-ROAD-002", "FR-ROAD-003", "SEC-030")
	ctx := context.Background()
	scopes := []access.Scope{"roads", "places"}
	for _, c := range []struct {
		name           string
		sources        []string
		placed, towned bool
		fams           []string
	}{
		{"both", []string{"r1", features.CorridorFamily, "bkg_gvisys"}, true, true, []string{"r1", features.CorridorFamily, "bkg_gvisys"}},
		{"the list alone", []string{"r1", features.CorridorFamily}, true, false, []string{"r1", features.CorridorFamily}},
		{"the towns alone", []string{"r1", "bkg_gvisys"}, false, false, []string{"r1"}},
	} {
		f := &roadFake{sits: placedSituations()[:1]}
		a, err := placeService(f).RoadSituation(ctx, key("commercial", scopes, c.sources...), "ev-1")
		if err != nil {
			t.Fatal(c.name, err)
		}
		p := a.Items[0].Place
		if p.Placed() != c.placed || (p.Town != nil) != c.towned || !slices.Equal(names(a.Families), c.fams) {
			t.Errorf("%s: one: %+v %v", c.name, p, names(a.Families))
		}
		f = &roadFake{road: roads.Road{Ref: "A8", Class: roads.ClassMotorway}, sits: placedSituations()}
		m, err := placeService(f).MotorwayConditions(ctx, key("commercial", scopes, c.sources...), roads.CorridorQuery{Road: "A8"})
		if err != nil {
			t.Fatal(c.name, err)
		}
		if p := m.Items[2].Place; p.Placed() != c.placed || (p.Town != nil) != c.towned || !slices.Equal(names(m.Families), slices.Sorted(slices.Values(c.fams))) {
			t.Errorf("%s: conditions: %+v %v", c.name, p, names(m.Families))
		}
	}
	// Placed nowhere: nothing credited.
	f := &roadFake{sits: []roads.Situation{{ID: "b", Family: "r1"}}}
	a, _ := placeService(f).RoadSituation(ctx, key("commercial", scopes, "r1", features.CorridorFamily, "bkg_gvisys"), "ev-1")
	if !slices.Equal(names(a.Families), []string{"r1"}) {
		t.Errorf("unplaced: %v", names(a.Families))
	}
}

// A situation with a point and on no stretch between junctions names the
// municipality near it, credited, for a key that may read the register; one
// that is placed, or has no point, asks none.
func TestTheMunicipalityNearASituation(t *testing.T) {
	req.Covers(t, "FR-ROAD-002", "FR-ROAD-003", "SEC-030")
	ctx := context.Background()
	scopes := []access.Scope{"roads", "places"}
	at := geo.Point{Lat: 52.35, Lon: 9.7}
	sits := func() []roads.Situation {
		v := placedSituations()
		land := "03"
		v[0].Location, v[1].Location, v[1].State = &at, &at, &land
		return append(v, roads.Situation{ID: "d", Family: "r1", Location: &at, State: &land})
	}
	near := &roads.NearMunicipality{Town: roads.Town{ID: "7", AGS: "03241001", Name: "Musterstadt"}, DistanceM: 900}
	every := key("commercial", scopes, "r1", features.CorridorFamily, "bkg_gvisys")
	f := &roadFake{road: roads.Road{Ref: "B6", Class: roads.ClassFederal}, sits: sits(), near: near}
	m, err := placeService(f).MotorwayConditions(ctx, every, roads.CorridorQuery{Road: "B6"})
	if err != nil {
		t.Fatal(err)
	}
	if i := m.Items; i[0].Near != nil || i[1].Near == nil || i[1].Near.Name != "Musterstadt" || i[2].Near != nil || i[3].Near == nil || len(f.gotNear) != 1 ||
		!slices.Contains(names(m.Families), "bkg_gvisys") {
		t.Errorf("conditions %+v, asked %v, credited %v", i, f.gotNear, names(m.Families))
	}
	one := func(f *roadFake, k access.Record) (*roads.NearMunicipality, []string, error) {
		f.sits = sits()[1:2]
		a, err := placeService(f).RoadSituation(ctx, k, "ev-1")
		if err != nil {
			return nil, nil, err
		}
		return a.Items[0].Near, names(a.Families), nil
	}
	if n, fams, err := one(&roadFake{near: near}, every); err != nil || n == nil || !slices.Equal(fams, []string{"r1", "bkg_gvisys"}) {
		t.Errorf("one: %+v %v %v", n, fams, err)
	}
	if n, fams, err := one(&roadFake{near: near}, key("commercial", scopes, "r1")); err != nil || n != nil || !slices.Equal(fams, []string{"r1"}) {
		t.Errorf("a key without the register: %+v %v %v", n, fams, err)
	}
	if n, fams, err := one(&roadFake{}, every); err != nil || n != nil || !slices.Equal(fams, []string{"r1"}) {
		t.Errorf("none near: %+v %v %v", n, fams, err)
	}
	// Named by an address, the address is credited too.
	named := *near
	named.Inside, named.AddressFamily = true, "addr"
	if n, fams, err := one(&roadFake{near: &named}, every); err != nil || n == nil || !n.Inside || !slices.Equal(fams, []string{"r1", "bkg_gvisys", "addr"}) {
		t.Errorf("by the address: %+v %v %v", n, fams, err)
	}
	if _, _, err := one(&roadFake{nearErr: errStore}, every); !errors.Is(err, errStore) {
		t.Errorf("a failed read: %v", err)
	}
	f = &roadFake{sits: sits(), nearErr: errStore}
	if _, err := placeService(f).RoadConditions(ctx, every, roads.AreaQuery{At: at, RadiusM: 1000, Limit: 5}); !errors.Is(err, errStore) {
		t.Errorf("a failed read of the conditions: %v", err)
	}
}
