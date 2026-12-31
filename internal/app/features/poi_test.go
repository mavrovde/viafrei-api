package features_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

type poiFake struct {
	*fake
	v       []places.Poi
	err     error
	pick    places.PoiPick
	gotKey  int64
	gotFams []string
	byKey   map[int64]places.Poi
}

func (f *poiFake) Poi(_ context.Context, key int64, families []string) (places.PoiPick, error) {
	f.gotKey, f.gotFams = key, families
	return f.pick, f.err
}

func (f *poiFake) PoisByKey(context.Context, []int64, []string) (map[int64]places.Poi, error) {
	return f.byKey, f.err
}

func (f *poiFake) Pois(context.Context, places.PoiQuery, []string) ([]places.Poi, error) {
	return f.v, f.err
}

func poiService(f *poiFake) *features.Service {
	if f.fake == nil {
		f.fake = &fake{}
	}
	f.reg = registerOf("places")
	return features.New(features.Repositories{Register: f, Pois: f}, features.Settings{Language: "en"}, func() time.Time { return now })
}

func TestPoisPagesWithinTheReach(t *testing.T) {
	req.Covers(t, "SEC-030")
	full := key("commercial", []access.Scope{"places"}, "f1")
	many := make([]places.Poi, places.PoiReach+1)
	for i := range many {
		many[i] = places.Poi{ID: fmt.Sprint(i), Family: "f1"}
	}
	a, err := poiService(&poiFake{v: many}).Pois(context.Background(), full, places.PoiQuery{Limit: 10, Offset: 45})
	if err != nil || len(a.Pois) != 5 || a.Pois[0].ID != "45" || a.Total != places.PoiReach || !a.Beyond || len(a.Meta.Families) != 1 {
		t.Errorf("last page %+v %v", a, err)
	}
	if a, err = poiService(&poiFake{v: many[:3]}).Pois(context.Background(), full, places.PoiQuery{Limit: 10, Offset: 5}); err != nil || len(a.Pois) != 0 || a.Total != 3 || a.Beyond || len(a.Meta.Families) != 0 {
		// A page that states no place credits no family, as the platform's search credits the rows it states.
		t.Errorf("past the end %+v %v", a, err)
	}
	for name, c := range map[string]struct {
		f    *poiFake
		want error
	}{
		"read":       {&poiFake{err: errStore}, errStore},
		"post-check": {&poiFake{v: []places.Poi{{Family: "f2"}}}, features.ErrGateViolation},
	} {
		if _, err := poiService(c.f).Pois(context.Background(), full, places.PoiQuery{Limit: 10}); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
}

// A picked place of interest is read by its key under the permitted
// families and credits its own family and, when its town is the nearest
// Gemeinde's, the gazetteer's; one not found, or a failed read, fails.
func TestAPoiIsPickedByItsKey(t *testing.T) {
	req.Covers(t, "SEC-030")
	full := key("consumer", []access.Scope{"places"}, "f1", "f2")
	town := "Musterstadt"
	f := &poiFake{pick: places.PoiPick{Poi: places.Poi{Key: 7, Family: "f1"}, Town: &town}}
	a, err := poiService(f).Poi(context.Background(), full, 7)
	if err != nil || f.gotKey != 7 || len(f.gotFams) == 0 || a.Poi.Key != 7 || *a.Poi.Town != town || len(a.Meta.Families) != 1 || a.Meta.Families[0].Source.Family != "f1" {
		t.Errorf("own town: %+v %v (%v)", a, f.gotFams, err)
	}
	f = &poiFake{pick: places.PoiPick{Poi: places.Poi{Key: 7, Family: "f1"}, Town: &town, TownFamily: "f2"}}
	if a, err = poiService(f).Poi(context.Background(), full, 7); err != nil || len(a.Meta.Families) != 2 {
		t.Errorf("the Gemeinde's town: %+v (%v)", a.Meta.Families, err)
	}
	for name, c := range map[string]struct {
		f    *poiFake
		want error
	}{
		"not found":  {&poiFake{err: places.ErrNotFound}, places.ErrNotFound},
		"read":       {&poiFake{err: errStore}, errStore},
		"post-check": {&poiFake{pick: places.PoiPick{Poi: places.Poi{Family: "f3"}}}, features.ErrGateViolation},
	} {
		if _, err := poiService(c.f).Poi(context.Background(), full, 1); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
}
