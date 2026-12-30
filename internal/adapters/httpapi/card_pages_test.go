package httpapi_test

import (
	"context"
	"encoding/json"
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

// cardFeatures answers the motorway card lists as fakeFeatures does, each
// answer resting on the transit family at version as its read observes it
// (empty: the family states none); afterRead, when set, runs once a read
// has answered, as a refresh that lands after the list was read.
type cardFeatures struct {
	*fakeFeatures
	version   string
	afterRead func()
}

// observed is the answer's meta as a read at the current version states it,
// and then lets afterRead land.
func (f *cardFeatures) observed() features.Answer[struct{}] {
	fam := transitFamily
	fam.Version = f.version
	if after := f.afterRead; after != nil {
		f.afterRead = nil
		defer after()
	}
	return features.Answer[struct{}]{Families: []provenance.Family{fam}, At: fixedNow}
}

func (f *cardFeatures) CarParksAlong(ctx context.Context, key access.Record, road string) (features.CarParksAlongAnswer, error) {
	a, err := f.fakeFeatures.CarParksAlong(ctx, key, road)
	a.Meta = f.observed()
	return a, err
}

func (f *cardFeatures) MotorwayCrossings(ctx context.Context, key access.Record, road string) (features.CrossingsAnswer, error) {
	a, err := f.fakeFeatures.MotorwayCrossings(ctx, key, road)
	a.Meta = f.observed()
	return a, err
}

func (f *cardFeatures) MotorwayCharging(ctx context.Context, key access.Record, road string, hf energy.HeldFilter) (features.MotorwayChargingAnswer, error) {
	a, err := f.fakeFeatures.MotorwayCharging(ctx, key, road, hf)
	a.Meta = f.observed()
	return a, err
}

func (f *cardFeatures) MotorwayPlaces(ctx context.Context, key access.Record, road string) (features.PlacesAlongAnswer, error) {
	a, err := f.fakeFeatures.MotorwayPlaces(ctx, key, road)
	a.Meta = f.observed()
	return a, err
}

// cardRig answers the motorway card lists from n entries each, read at the
// transit family's version; the platform's versions read states versions
// (nil: none), which no cursor consults.
func cardRig(t *testing.T, n int, version string, versions *fakeVersions) (http.Handler, *cardFeatures) {
	t.Helper()
	f := &cardFeatures{fakeFeatures: everyAnswer(), version: version}
	f.carParks = features.CarParksAlongAnswer{Road: "A3"}
	f.mwCrossings = features.CrossingsAnswer{}
	f.mcharging = features.MotorwayChargingAnswer{Road: "A3"}
	f.mwPlaces = features.PlacesAlongAnswer{Road: "A3"}
	for i := range n {
		f.carParks.CarParks = append(f.carParks.CarParks, roads.PlacedCarPark{JunctionCarPark: roads.JunctionCarPark{ID: fmt.Sprintf("node/%d", i), Name: sp("P"), At: geo.Point{Lat: 50, Lon: 7}}})
		f.mwCrossings.Crossings = append(f.mwCrossings.Crossings, roads.Crossing{Junction: roads.Junction{ID: fmt.Sprintf("58:1:%d", i), Kind: "interchange"}})
		f.mwPlaces.Places = append(f.mwPlaces.Places, roads.AlongPlace{Place: places.Place{ID: fmt.Sprint(i), Name: "Ort", Kind: "municipality"}, Exit: roads.Junction{ID: "58:1:1", Kind: "junction"}})
		f.mcharging.Sites = append(f.mcharging.Sites, features.MotorwayChargingSite{Judged: energy.Judged{Record: energy.PlaceRecord{Source: "src-alpha-energy", SiteID: fmt.Sprintf("s%d", i), Location: geo.Point{Lat: 52, Lon: 7}}}})
	}
	cfg := config.Defaults()
	cfg.Cache.Enabled = false
	deps := httpapi.Deps{Config: cfg, Build: buildinfo.Info{Version: "t", Commit: "c"}, ContractVersion: "0.1", Now: func() time.Time { return fixedNow },
		Auth: &lockedAuth{p: featureScopes()}, Sources: &fakeSources{register: fixtureRegister}, Features: f}
	if versions != nil {
		deps.Versions = versions
	}
	h, err := httpapi.NewHandler(deps)
	if err != nil {
		t.Fatal(err)
	}
	return h, f
}

var cardPaths = []string{"/v1/motorways/A3/car-parks", "/v1/motorways/A3/crossings", "/v1/motorways/A3/charging", "/v1/motorways/A3/places"}

// TestACardCursorFollowsTheVersionsItsListWasReadAt: each card's cursor
// carries the versions of the list's own families as its read observed
// them. A refresh of those families between pages makes the next page
// cursor-stale; a refresh of any other family does not; a first page is
// never refused, even when a refresh lands while it is read, and its cursor
// then names the versions it was read at, which the next page no longer
// finds.
func TestACardCursorFollowsTheVersionsItsListWasReadAt(t *testing.T) {
	req.Covers(t, "ENV-020", "ENV-040")
	for _, path := range cardPaths {
		t.Run(path, func(t *testing.T) {
			v := &fakeVersions{vs: map[string]string{"src-alpha-transit": "t1", "src-other": "o1"}, register: "reg-1"}
			h, f := cardRig(t, 5, "t1", v)
			cursor := *cardGet(t, h, path+"?limit=2").Meta.Page.NextCursor

			// Another family refreshes, and the platform's versions read
			// states it: the list's cursor is still good.
			v.change(func(v *fakeVersions) { v.vs["src-other"], v.register = "o2", "reg-2" })
			if p := cardGet(t, h, path+"?limit=2&cursor="+cursor).Meta.Page; p.NextCursor == nil || !strings.HasPrefix(*p.NextCursor, "4.") {
				t.Fatalf("after another family's refresh: %+v", p)
			}

			// The list's own family refreshes between pages.
			f.version = "t2"
			assertProblem(t, do(t, h, http.MethodGet, path+"?limit=2&cursor="+cursor, bearer), 409, "cursor-stale")

			// A refresh lands while a first page is read: the page answers,
			// and its cursor names the versions it was read at.
			f.afterRead = func() { f.version = "t3" }
			during := cardGet(t, h, path+"?limit=2").Meta.Page
			if during.NextCursor == nil || *during.NextCursor == cursor {
				t.Fatalf("first page during a refresh: %+v", during)
			}
			assertProblem(t, do(t, h, http.MethodGet, path+"?limit=2&cursor="+*during.NextCursor, bearer), 409, "cursor-stale")

			// A first page after it pages on.
			fresh := *cardGet(t, h, path+"?limit=2").Meta.Page.NextCursor
			if p := cardGet(t, h, path+"?limit=2&cursor="+fresh).Meta.Page; p.NextCursor == nil || !strings.HasPrefix(*p.NextCursor, "4.") {
				t.Fatalf("after the refresh: %+v", p)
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
	h, f := cardRig(t, 5, "t1", nil)
	for _, path := range cardPaths {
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
	f.version = "t2"
	assertProblem(t, do(t, h, http.MethodGet, "/v1/motorways/A3/car-parks?limit=2&cursor="+next, bearer), 409, "cursor-stale")

	// Where no family of the list states a version, the cursor is the
	// offset alone and never stale.
	h3, _ := cardRig(t, 3, "", nil)
	if p := cardGet(t, h3, "/v1/motorways/A3/car-parks?limit=2").Meta.Page; p.NextCursor == nil || *p.NextCursor != "2" {
		t.Fatalf("no versions: %+v", p)
	}
	if p := cardGet(t, h3, "/v1/motorways/A3/car-parks?limit=2&cursor=2.00000000").Meta.Page; p.HasMore {
		t.Fatalf("no versions, tagged cursor: %+v", p)
	}
	// An empty list answers its first page, and refuses any later one.
	h4, _ := cardRig(t, 0, "t1", nil)
	if p := cardGet(t, h4, "/v1/motorways/A3/crossings").Meta.Page; p.Total != 0 || p.HasMore {
		t.Fatalf("empty: %+v", p)
	}
	assertProblem(t, do(t, h4, http.MethodGet, "/v1/motorways/A3/crossings?cursor=1", bearer), 400, "invalid-parameter")
}
