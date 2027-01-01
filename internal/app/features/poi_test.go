package features_test

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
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
	// asked are the names searched, in any order; second and secondErr answer
	// the name secondName.
	mu         sync.Mutex
	asked      []string
	secondName string
	second     []places.Poi
	secondErr  error
	byKeyErr   error
}

func (f *poiFake) Poi(_ context.Context, key int64, families []string) (places.PoiPick, error) {
	f.gotKey, f.gotFams = key, families
	return f.pick, f.err
}

func (f *poiFake) PoisByKey(context.Context, []int64, []string) (map[int64]places.Poi, error) {
	return f.byKey, cmp.Or(f.err, f.byKeyErr)
}

func (f *poiFake) Pois(_ context.Context, q places.PoiQuery, _ []string) ([]places.Poi, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, q.Name)
	if f.secondName != "" && q.Name == f.secondName {
		return f.second, f.secondErr
	}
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
		many[i] = places.Poi{ID: fmt.Sprint(i), Key: int64(i), Family: "f1"}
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

// A text that is a kind finds the places of the kind beside those of the name,
// and a company is found without the legal form asked; each read's failure is
// the search's.
func TestPoisByKindAndCompany(t *testing.T) {
	req.Covers(t, "FR-PLACE-002")
	full := key("commercial", []access.Scope{"places"}, "f1")
	m, far := 300, 120.4
	own, other := "adesso", "adesso Pizza"
	at := &geo.Point{Lat: 52, Lon: 9}
	ask := func(f *poiFake, r *resolveFake, q places.PoiQuery) ([]int64, error) {
		f.fake = &fake{}
		f.reg = registerOf("places")
		r.fake = f.fake
		q.Limit = 10
		a, err := features.New(features.Repositories{Register: f, Pois: f, Resolver: r}, features.Settings{Language: "en"}, func() time.Time { return now }).Pois(context.Background(), full, q)
		var keys []int64
		for _, p := range a.Pois {
			keys = append(keys, p.Key)
		}
		return keys, err
	}
	kind := places.PoiQuery{Name: "Messe", At: at, RadiusM: 5000}
	named := []places.Poi{{Key: 1, Family: "f1", DistanceM: &m}}
	hits := []places.PoiHit{{ID: "2", DistanceM: &far}, {ID: "1", DistanceM: &far}, {ID: "9"}}
	held := map[int64]places.Poi{2: {Key: 2, Family: "f1"}, 1: {Key: 1, Family: "f1"}}
	if got, err := ask(&poiFake{v: named, byKey: held}, &resolveFake{hits: hits}, kind); err != nil || !slices.Equal(got, []int64{2, 1}) {
		t.Errorf("a kind: %v %v", got, err)
	}
	company := places.PoiQuery{Name: "adesso SE", In: "Ort"}
	f := &poiFake{secondName: "adesso", second: []places.Poi{{Key: 3, Family: "f1", Name: &own}, {Key: 4, Family: "f1", Name: &other}}}
	if got, err := ask(f, &resolveFake{}, company); err != nil || !slices.Equal(got, []int64{3}) || !slices.Equal(slices.Sorted(slices.Values(f.asked)), []string{"adesso", "adesso SE"}) {
		t.Errorf("a company: %v %v, asked %v", got, err, f.asked)
	}
	for name, c := range map[string]struct {
		f *poiFake
		r *resolveFake
		q places.PoiQuery
	}{
		"the company": {&poiFake{secondName: "adesso", secondErr: errStore}, &resolveFake{}, company},
		"the kind":    {&poiFake{}, &resolveFake{hitsErr: errStore}, kind},
		"the places":  {&poiFake{byKeyErr: errStore}, &resolveFake{}, kind},
	} {
		if _, err := ask(c.f, c.r, c.q); !errors.Is(err, errStore) {
			t.Errorf("a failed read of %s: %v", name, err)
		}
	}
}
