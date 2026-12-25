package httpapi_test

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

func (f *fakeFeatures) SpeedCameras(_ context.Context, key access.Record, q roads.SpeedQuery) (features.SpeedAnswer, error) {
	f.record(func() { f.gotKey, f.gotSpeed = key, q })
	return f.speed, f.err
}

func TestSpeedCamerasAnswer(t *testing.T) {
	req.Covers(t, "ENV-040")
	f := everyAnswer()
	from := time.Date(2026, 3, 30, 0, 0, 0, 0, time.UTC)
	f.speed = features.SpeedAnswer{
		SpeedCameras: roads.SpeedCameras{
			Official: []roads.SpeedCamera{{ID: "se:1", Kind: "mobile_announced", Street: sp("Hauptstraße"), ValidFrom: &from,
				Location: &geo.Point{Lat: 50.9, Lon: 6.9}, Family: "src-alpha-roads",
				SpeedFacts: roads.SpeedFacts{Reason: sp("Schulweg"), Link: sp("https://example.org/messen"), OfficeEmail: sp("amt@example.org"),
					Counts: &roads.SpeedCounts{Cases: ip(13071), From: "2024-01-01", To: "2024-12-31"}}}},
			OfficialTotal: 2, OfficialWithoutPoint: 1,
			OSM: []roads.SpeedCamera{{ID: "osm:node1", Kind: "fixed", Family: "src-alpha-roads"}}, OSMTotal: 1,
		},
		Meta: features.Answer[struct{}]{Families: []provenance.Family{transitFamily}, At: fixedNow},
	}
	h := featureHandler(t, config.Defaults(), f, nil)
	w := do(t, h, http.MethodGet, "/v1/speed-cameras?at=50.94,6.96&limit=1", bearer)
	body := w.Body.String()
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, body)
	}
	if f.gotSpeed.RadiusM != 5000 || f.gotSpeed.Limit != 1 {
		t.Errorf("asked %+v", f.gotSpeed)
	}
	for _, want := range []string{`"firstDay":"2026-03-30"`, `"officialTotal":2`, `"officialWithoutPoint":1`, `"id":"osm:node1"`, `"location":null`, `"hasMore":true`,
		`"reason":"Schulweg"`, `"publisherUrl":"https://example.org/messen"`, `"office":{"phone":null,"email":"amt@example.org"}`,
		`"counts":{"from":"2024-01-01","to":"2024-12-31","cases":13071,"checks":null,"vehicles":null,"violations":null}`,
		`"reason":null,"counts":null,"office":null,"publisherUrl":null`} {
		if !strings.Contains(body, want) {
			t.Errorf("answer lacks %s: %s", want, body)
		}
	}
	w = do(t, h, http.MethodGet, "/v1/speed-cameras?at=50.94,6.96&radius_m=25000", bearer)
	if w.Code != http.StatusOK || f.gotSpeed.Limit != 20 || f.gotSpeed.RadiusM != 25000 {
		t.Errorf("defaults: %d %+v", w.Code, f.gotSpeed)
	}
	assertProblem(t, do(t, h, http.MethodGet, "/v1/speed-cameras?at=50.94,6.96&radius_m=26000", bearer), 400, "invalid-parameter")
	// the place page's read: 200 rows and its Gemeinde's key
	w = do(t, h, http.MethodGet, "/v1/speed-cameras?at=50.94,6.96&limit=200&ags=05315000", bearer)
	if w.Code != http.StatusOK || f.gotSpeed.Limit != 200 || f.gotSpeed.AGS != "05315000" {
		t.Errorf("place read: %d %+v", w.Code, f.gotSpeed)
	}
	assertProblem(t, do(t, h, http.MethodGet, "/v1/speed-cameras?at=50.94,6.96&limit=201", bearer), 400, "invalid-parameter")
	assertProblem(t, do(t, h, http.MethodGet, "/v1/speed-cameras?at=50.94,6.96&ags=0531500", bearer), 400, "invalid-parameter")
	assertProblem(t, do(t, featureHandler(t, config.Defaults(), nil, nil), http.MethodGet, "/v1/speed-cameras?at=50.94,6.96", bearer), 404, "feature-disabled")
	f.err = access.ErrNonePermitted
	assertProblem(t, do(t, h, http.MethodGet, "/v1/speed-cameras?at=50.94,6.96", bearer), 403, "source-not-permitted")
}

// An answer that holds no camera (#301: a place with only a webcam in
// reach) lists none in either block, credits no family, and still carries
// the § 23 Abs. 1c StVO notice as its condition.
func TestSpeedCamerasNoneHeld(t *testing.T) {
	req.Covers(t, "ENV-040")
	f := everyAnswer()
	f.speed = features.SpeedAnswer{Meta: features.Answer[struct{}]{At: fixedNow}, Notice: roads.SpeedNotice("de")}
	w := do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/speed-cameras?at=53.55,10.0", bearer)
	body := w.Body.String()
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, body)
	}
	for _, want := range []string{`"official":[]`, `"officialTotal":0`, `"osm":[]`, `"osmTotal":0`, `"hasMore":false`, "§ 23 Abs. 1c StVO"} {
		if !strings.Contains(body, want) {
			t.Errorf("answer lacks %s: %s", want, body)
		}
	}
	if strings.Contains(body, "hh_verkehrskameras") {
		t.Errorf("a webcam family credited: %s", body)
	}
}

func (f *fakeFeatures) SpeedAlong(_ context.Context, key access.Record, q roads.SpeedAlongQuery) (features.SpeedAlongAnswer, error) {
	f.record(func() { f.gotKey, f.gotAlong = key, q })
	return f.speedAlong, f.err
}

func TestMotorwaySpeedCamerasPlaceEachAtItsJunction(t *testing.T) {
	f := everyAnswer()
	no := "12"
	j := roads.Junction{ID: "58:1:100", Name: "Köln-Ost", Kind: "junction", Number: &no, Lat: 50.95, Lon: 7.05}
	f.speedAlong = features.SpeedAlongAnswer{Road: "A3", OfficialTotal: 3, OSMTotal: 1, Notice: roads.SpeedNotice("de"),
		Official: []roads.PlacedCamera{{SpeedCamera: roads.SpeedCamera{ID: "se:1", Kind: "fixed", Location: &geo.Point{Lat: 50.9, Lon: 7.0}, Family: "src-alpha-roads"}, Junction: &j}},
		OSM:      []roads.PlacedCamera{{SpeedCamera: roads.SpeedCamera{ID: "osm:node1", Kind: "fixed", LocationText: sp("Blitzer"), Family: "src-alpha-roads"}}},
		Meta:     features.Answer[struct{}]{Families: []provenance.Family{transitFamily}, At: fixedNow}}
	h := featureHandler(t, config.Defaults(), f, nil)
	w := do(t, h, http.MethodGet, "/v1/motorways/a%203/speed-cameras", bearer)
	body := w.Body.String()
	if w.Code != http.StatusOK || f.gotAlong.Road != "A3" || f.gotAlong.Limit != 200 {
		t.Fatalf("status %d asked %+v: %s", w.Code, f.gotAlong, body)
	}
	for _, want := range []string{`"road":"A3"`, `"officialTotal":3`, `"osmTotal":1`, `"junction":{"id":"58:1:100"`, `"junction":null`, `"locationLabel":"Blitzer"`, `"hasMore":true`, "§ 23 Abs. 1c StVO"} {
		if !strings.Contains(body, want) {
			t.Errorf("answer lacks %s: %s", want, body)
		}
	}
	if w = do(t, h, http.MethodGet, "/v1/motorways/A3/speed-cameras?limit=5", bearer); w.Code != http.StatusOK || f.gotAlong.Limit != 5 {
		t.Errorf("limit: %d %+v", w.Code, f.gotAlong)
	}
	f.speedAlong = features.SpeedAlongAnswer{Road: "A3", Notice: roads.SpeedNotice("de")}
	body = do(t, h, http.MethodGet, "/v1/motorways/A3/speed-cameras", bearer).Body.String()
	for _, want := range []string{`"official":[]`, `"osm":[]`, `"hasMore":false`} {
		if !strings.Contains(body, want) {
			t.Errorf("none: lacks %s: %s", want, body)
		}
	}
	assertProblem(t, do(t, h, http.MethodGet, "/v1/motorways/A3/speed-cameras?limit=201", bearer), 400, "invalid-parameter")
	assertProblem(t, do(t, featureHandler(t, config.Defaults(), nil, nil), http.MethodGet, "/v1/motorways/A3/speed-cameras", bearer), 404, "feature-disabled")
	f.err = roads.ErrUnknownRoad
	assertProblem(t, do(t, h, http.MethodGet, "/v1/motorways/A999/speed-cameras", bearer), 404, "not-found")
	f.err = access.ErrNonePermitted
	assertProblem(t, do(t, h, http.MethodGet, "/v1/motorways/A3/speed-cameras", bearer), 403, "source-not-permitted")
}

// The official locations are paged by the cursor the answer gives; more of
// OpenStreetMap's alone gives none.
func TestSpeedCamerasByPages(t *testing.T) {
	req.Covers(t, "FR-ROAD-006")
	f := everyAnswer()
	page := func(official, total, osmTotal int, query string) (next any, more any) {
		t.Helper()
		f.speed = features.SpeedAnswer{SpeedCameras: roads.SpeedCameras{Official: make([]roads.SpeedCamera, official), OfficialTotal: total, OSMTotal: osmTotal},
			Meta: features.Answer[struct{}]{Families: []provenance.Family{transitFamily}, At: fixedNow}}
		for i := range f.speed.Official {
			f.speed.Official[i] = roads.SpeedCamera{ID: "se:" + strconv.Itoa(i), Kind: "measuring_site", Family: transitFamily.Source.Family}
		}
		w := do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/speed-cameras?at=50.94,6.96&limit=2"+query, bearer)
		meta, _ := decode(t, w)["meta"].(map[string]any)
		p, _ := meta["page"].(map[string]any)
		if w.Code != http.StatusOK {
			t.Fatalf("status %d: %s", w.Code, w.Body)
		}
		return p["nextCursor"], p["hasMore"]
	}
	for _, c := range []struct {
		official, total, osm int
		query                string
		offset               int
		next                 any
		more                 bool
	}{{2, 5, 0, "", 0, "2", true}, {2, 5, 0, "&cursor=2", 2, "4", true}, {1, 5, 0, "&cursor=4", 4, nil, false}, {0, 5, 0, "&cursor=9", 9, nil, false}, {1, 1, 9, "", 0, nil, true}} {
		if next, more := page(c.official, c.total, c.osm, c.query); next != c.next || more != c.more || f.gotSpeed.Offset != c.offset {
			t.Errorf("%+v: next %v, more %v, asked from %d", c, next, more, f.gotSpeed.Offset)
		}
	}
	assertProblem(t, do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/speed-cameras?at=50.94,6.96&cursor=x", bearer), 400, "invalid-parameter")
}
