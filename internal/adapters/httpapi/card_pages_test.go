package httpapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/httpapi"
	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/buildinfo"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// cardRig answers the motorway card lists from n entries each, with the
// families' versions read from versions (nil: none read).
func cardRig(t *testing.T, n int, versions *fakeVersions) (http.Handler, *fakeFeatures) {
	return cardRigWith(t, n, versions, func(f *fakeFeatures) httpapi.Features { return f })
}

func cardRigWith(t *testing.T, n int, versions *fakeVersions, wrap func(*fakeFeatures) httpapi.Features) (http.Handler, *fakeFeatures) {
	t.Helper()
	f := everyAnswer()
	meta := features.Answer[struct{}]{Families: []provenance.Family{transitFamily}, At: fixedNow}
	f.carParks = features.CarParksAlongAnswer{Road: "A3", Meta: meta}
	f.mwCrossings = features.CrossingsAnswer{Meta: meta}
	f.mcharging = features.MotorwayChargingAnswer{Road: "A3", Meta: meta}
	f.mwPlaces = features.PlacesAlongAnswer{Road: "A3", Meta: meta}
	for i := range n {
		f.carParks.CarParks = append(f.carParks.CarParks, roads.PlacedCarPark{JunctionCarPark: roads.JunctionCarPark{ID: fmt.Sprintf("node/%d", i), Name: "P", At: geo.Point{Lat: 50, Lon: 7}}})
		f.mwCrossings.Crossings = append(f.mwCrossings.Crossings, roads.Crossing{Junction: roads.Junction{ID: fmt.Sprintf("58:1:%d", i), Kind: "interchange"}})
		f.mwPlaces.Places = append(f.mwPlaces.Places, roads.AlongPlace{Place: places.Place{ID: fmt.Sprint(i), Name: "Ort", Kind: "municipality"}, Exit: roads.Junction{ID: "58:1:1", Kind: "junction"}})
		f.mcharging.Sites = append(f.mcharging.Sites, features.MotorwayChargingSite{Judged: energy.Judged{Record: energy.PlaceRecord{Source: "src-alpha-energy", SiteID: fmt.Sprintf("s%d", i), Location: geo.Point{Lat: 52, Lon: 7}}}})
	}
	cfg := config.Defaults()
	cfg.Cache.Enabled = false
	deps := httpapi.Deps{Config: cfg, Build: buildinfo.Info{Version: "t", Commit: "c"}, ContractVersion: "0.1", Now: func() time.Time { return fixedNow },
		Auth: &lockedAuth{p: featureScopes()}, Sources: &fakeSources{register: fixtureRegister}, Features: wrap(f)}
	if versions != nil {
		deps.Versions = versions
	}
	h, err := httpapi.NewHandler(deps)
	if err != nil {
		t.Fatal(err)
	}
	return h, f
}

type changingCardFeatures struct {
	*fakeFeatures
	change func()
}

func (f *changingCardFeatures) CarParksAlong(ctx context.Context, key access.Record, road string) (features.CarParksAlongAnswer, error) {
	a, err := f.fakeFeatures.CarParksAlong(ctx, key, road)
	f.change()
	return a, err
}

func (f *changingCardFeatures) MotorwayCharging(ctx context.Context, key access.Record, road string) (features.MotorwayChargingAnswer, error) {
	a, err := f.fakeFeatures.MotorwayCharging(ctx, key, road)
	f.change()
	return a, err
}

func TestCardListVersionChangesDuringRead(t *testing.T) {
	for _, path := range []string{"/v1/motorways/A3/car-parks", "/v1/motorways/A3/charging"} {
		for _, changeVersion := range []struct {
			name   string
			change func(*fakeVersions)
		}{
			{"contributing", func(v *fakeVersions) { v.vs["src-alpha-transit"] = "t2" }},
			{"non-contributing", func(v *fakeVersions) { v.vs["other"] = "v2" }},
			{"register", func(v *fakeVersions) { v.register = "reg-2" }},
		} {
			t.Run(path+"/"+changeVersion.name, func(t *testing.T) {
				v := &fakeVersions{vs: map[string]string{"src-alpha-transit": "t1", "other": "v1"}, register: "reg-1"}
				change := func() {}
				h, _ := cardRigWith(t, 3, v, func(f *fakeFeatures) httpapi.Features {
					return &changingCardFeatures{fakeFeatures: f, change: func() { change() }}
				})
				first := cardGet(t, h, path+"?limit=1")
				cursor := *first.Meta.Page.NextCursor
				change = func() { v.change(changeVersion.change) }
				assertProblem(t, do(t, h, http.MethodGet, path+"?limit=1", bearer), 409, "cursor-stale")
				assertProblem(t, do(t, h, http.MethodGet, path+"?limit=1&cursor="+cursor, bearer), 409, "cursor-stale")
				change = func() {}
				assertProblem(t, do(t, h, http.MethodGet, path+"?limit=1&cursor="+cursor, bearer), 409, "cursor-stale")
				if p := cardGet(t, h, path+"?limit=1").Meta.Page; p.NextCursor == nil || *p.NextCursor == cursor {
					t.Fatalf("new version: %+v", p)
				}
			})
		}
	}
}

func TestCardListVersionUnavailableAfterRead(t *testing.T) {
	for _, path := range []string{"/v1/motorways/A3/car-parks", "/v1/motorways/A3/charging"} {
		t.Run(path, func(t *testing.T) {
			v := &fakeVersions{vs: map[string]string{"src-alpha-transit": "t1"}, register: "reg-1"}
			h, _ := cardRigWith(t, 3, v, func(f *fakeFeatures) httpapi.Features {
				return &changingCardFeatures{fakeFeatures: f, change: func() {
					v.change(func(v *fakeVersions) { v.err = errors.New("versions unread") })
				}}
			})
			if p := cardGet(t, h, path+"?limit=1").Meta.Page; p.NextCursor == nil || *p.NextCursor != "1" {
				t.Fatalf("versions unread after list: %+v", p)
			}
		})
	}
}

type cardBody struct {
	Data json.RawMessage `json:"data"`
	Meta struct {
		Page struct {
			Limit      int     `json:"limit"`
			HasMore    bool    `json:"hasMore"`
			NextCursor *string `json:"nextCursor"`
			Total      int     `json:"total"`
		} `json:"page"`
	} `json:"meta"`
}

func cardGet(t *testing.T, h http.Handler, target string) cardBody {
	t.Helper()
	w := do(t, h, http.MethodGet, target, bearer)
	if w.Code != http.StatusOK {
		t.Fatalf("%s: %d %s", target, w.Code, w.Body)
	}
	var b cardBody
	if err := json.Unmarshal(w.Body.Bytes(), &b); err != nil {
		t.Fatal(err)
	}
	return b
}

// items are a card list's data items, each as its JSON text: data itself
// when it is the list, else the one list data holds beside the road.
func items(t *testing.T, b cardBody) []string {
	t.Helper()
	var raw []json.RawMessage
	if json.Unmarshal(b.Data, &raw) != nil {
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(b.Data, &fields); err != nil {
			t.Fatalf("data is neither a list nor an object: %s", b.Data)
		}
		lists := 0
		for _, f := range fields {
			var l []json.RawMessage
			if json.Unmarshal(f, &l) == nil && l != nil {
				raw, lists = l, lists+1
			}
		}
		if lists != 1 {
			t.Fatalf("data holds %d lists, want the one the page cuts: %s", lists, b.Data)
		}
	}
	out := make([]string, len(raw))
	for i, r := range raw {
		out[i] = string(r)
	}
	return out
}

// A card list pages by limit and cursor: the cursor carries the versions of
// the list's families, a cursor of other versions is refused 409
// cursor-stale, one past the end 400; without a limit the whole rest is one
// page, and without versions the cursor is the offset alone.
func TestMotorwayCardListsPageByCursor(t *testing.T) {
	req.Covers(t, "ENV-020", "ENV-022", "ENV-040")
	v := &fakeVersions{vs: map[string]string{"src-alpha-transit": "t1"}, register: "reg-1"}
	h, _ := cardRig(t, 5, v)
	for _, path := range []string{"/v1/motorways/A3/car-parks", "/v1/motorways/A3/crossings", "/v1/motorways/A3/charging", "/v1/motorways/A3/places"} {
		t.Run(path, func(t *testing.T) {
			whole := cardGet(t, h, path)
			if p := whole.Meta.Page; p.Limit != 5 || p.HasMore || p.NextCursor != nil || p.Total != 5 {
				t.Fatalf("one page: %+v", p)
			}
			first := cardGet(t, h, path+"?limit=2")
			p := first.Meta.Page
			if p.Limit != 2 || !p.HasMore || p.NextCursor == nil || !strings.HasPrefix(*p.NextCursor, "2.") || len(*p.NextCursor) != 10 || p.Total != 5 {
				t.Fatalf("first page: %+v", p)
			}
			second := cardGet(t, h, path+"?limit=2&cursor="+*p.NextCursor)
			if q := second.Meta.Page; q.NextCursor == nil || !strings.HasPrefix(*q.NextCursor, "4.") || !q.HasMore {
				t.Fatalf("second page: %+v", q)
			}
			last := cardGet(t, h, path+"?limit=2&cursor="+*second.Meta.Page.NextCursor)
			if q := last.Meta.Page; q.HasMore || q.NextCursor != nil || q.Limit != 2 {
				t.Fatalf("last page: %+v", q)
			}
			// The pages walked in turn are the whole list, item for item:
			// a total, stable order neither repeats nor skips an item.
			walked := append(append(items(t, first), items(t, second)...), items(t, last)...)
			all := items(t, whole)
			if len(slices.Compact(slices.Sorted(slices.Values(all)))) != 5 {
				t.Fatalf("the list's items are not five distinct ones, so no order is proven: %q", all)
			}
			if !slices.Equal(walked, all) {
				t.Errorf("the pages walked\n %q\nthe whole list\n %q", walked, all)
			}
			// A plain offset is still read.
			if q := cardGet(t, h, path+"?cursor=3").Meta.Page; q.Limit != 2 || q.HasMore {
				t.Errorf("plain offset: %+v", q)
			}
			assertProblem(t, do(t, h, http.MethodGet, path+"?cursor=5", bearer), 400, "invalid-parameter")
			assertProblem(t, do(t, h, http.MethodGet, path+"?cursor=2.00000000", bearer), 409, "cursor-stale")
			for _, bad := range []string{"?cursor=x", "?cursor=2.zz", "?limit=0", "?limit=501"} {
				assertProblem(t, do(t, h, http.MethodGet, path+bad, bearer), 400, "invalid-parameter")
			}
		})
	}
	// A new version of a family the list rests on makes its cursors stale.
	next := *cardGet(t, h, "/v1/motorways/A3/car-parks?limit=2").Meta.Page.NextCursor
	v.mu.Lock()
	v.vs["src-alpha-transit"] = "t2"
	v.mu.Unlock()
	h2, _ := cardRig(t, 5, v)
	assertProblem(t, do(t, h2, http.MethodGet, "/v1/motorways/A3/car-parks?limit=2&cursor="+next, bearer), 409, "cursor-stale")

	// Without versions read, the cursor is the offset alone and never stale.
	h3, _ := cardRig(t, 3, nil)
	if p := cardGet(t, h3, "/v1/motorways/A3/car-parks?limit=2").Meta.Page; p.NextCursor == nil || *p.NextCursor != "2" {
		t.Fatalf("no versions: %+v", p)
	}
	if p := cardGet(t, h3, "/v1/motorways/A3/car-parks?limit=2&cursor=2.00000000").Meta.Page; p.HasMore {
		t.Fatalf("no versions, tagged cursor: %+v", p)
	}
	// A failed versions read mints the offset alone too.
	h5, _ := cardRig(t, 3, &fakeVersions{err: errors.New("versions unread")})
	if p := cardGet(t, h5, "/v1/motorways/A3/charging?limit=1").Meta.Page; p.NextCursor == nil || *p.NextCursor != "1" {
		t.Fatalf("versions unread: %+v", p)
	}
	// An empty list answers its first page, and refuses any later one.
	h4, _ := cardRig(t, 0, v)
	if p := cardGet(t, h4, "/v1/motorways/A3/crossings").Meta.Page; p.Total != 0 || p.HasMore {
		t.Fatalf("empty: %+v", p)
	}
	assertProblem(t, do(t, h4, http.MethodGet, "/v1/motorways/A3/crossings?cursor=1", bearer), 400, "invalid-parameter")
}
