package transit_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
)

func TestStationDHIDAndStopKey(t *testing.T) {
	if transit.StationDHID("de:05315:11201:1:4") != "de:05315:11201" || transit.StationDHID("de:02000:10950_G") != "de:02000:10950" ||
		transit.StationDHID("x:1") != "" || transit.StopKey("de:05315:11202") != "de-05315-11202" {
		t.Fatal("level or key")
	}
}

// The nearest station that lists the stop names its page: a station whose
// own DHIDs hold the stop leaves it out, a family is matched by any of its
// stop ids or a merged twin's, and the key is the listed family's.
func TestListedStopIsTheNearestStationListingIt(t *testing.T) {
	at := geo.Point{Lat: 53.55, Lon: 9.99}
	fam := func(root, name string, m float64) transit.StopNear {
		return transit.StopNear{Root: root, Name: name, Modes: []string{"bus"}, Metres: m, At: at}
	}
	own := transit.StationAround{Slug: "jungfernstieg", Own: []string{"de:02000:11003"},
		Near:  []transit.StopNear{fam("de:02000:11003:2:110032", "Rathausmarkt", 118), fam("de:02000:11950:1:119004", "Jungfernstieg", 28)},
		Stops: map[string][]string{"de:02000:11003:2:110032": {"de:02000:11003:2:110032"}, "de:02000:11950:1:119004": {"de:02000:11950:1:119004"}}}
	if l := transit.ListedStop([]transit.StationAround{own}, "de:02000:11003:2:110032"); l != nil {
		t.Errorf("an own stop is listed: %+v", l)
	}
	ownByStop := own
	ownByStop.Own = []string{"de:09162:1:2"}
	ownByStop.Stops = map[string][]string{"de:02000:11003:2:110032": {"de:09162:1:1"}}
	if l := transit.ListedStop([]transit.StationAround{ownByStop}, "de:02000:11003:2:110032"); l != nil {
		t.Errorf("a family with an own stop id is listed: %+v", l)
	}
	far := make([]transit.StopNear, 0, 9)
	stops := map[string][]string{}
	for i, r := range []string{"a", "b", "c", "d", "e", "f", "g", "h", "i"} {
		far = append(far, fam("de:1:"+r, "S"+r, float64(10*i)))
		stops["de:1:"+r] = []string{"de:1:" + r + ":p"}
	}
	twin := fam("de:1:twin", "Sa", 5)
	stops["de:1:twin"] = []string{"de:1:twin:p"}
	next := transit.StationAround{Slug: "hbf", Near: append(far, twin), Stops: stops}
	for stop, want := range map[string]string{"de:1:b:p": "de-1-b", "de:1:a": "de-1-a", "de:1:twin:p": "de-1-a"} {
		if l := transit.ListedStop([]transit.StationAround{own, next}, stop); l == nil || *l != (transit.StopLink{Slug: "hbf", Key: want}) {
			t.Errorf("%s: %+v, want hbf %s", stop, l, want)
		}
	}
	if l := transit.ListedStop([]transit.StationAround{own, next}, "de:1:i:p"); l != nil {
		t.Errorf("the ninth stop is listed: %+v", l)
	}
	if l := transit.ListedStop(nil, "de:1:a"); l != nil {
		t.Errorf("no station: %+v", l)
	}
}

// TestStopPageKeyIsTheSitesShape: the key is the stop place's, also of a
// platform's id (with and without an area) and of an id with a blank after
// the stop place; a root of another shape (no Kreis key, a character the
// site's key refuses, longer than 60 after the Kreis key) folds but is no
// page.
func TestStopPageKeyIsTheSitesShape(t *testing.T) {
	x60 := strings.Repeat("x", 60)
	for root, want := range map[string]string{
		"de:05315:11211": "de-05315-11211", "de:05315:11211_G": "de-05315-11211_G", "de:05315:a.b-c": "de-05315-a.b-c",
		"de:05913:766:3:03": "de-05913-766", "de:11000:900040102::1": "de-11000-900040102", "de:05315:a b": "de-05315-a",
		"de:05315:" + x60: "de-05315-" + x60, "de:05315:" + x60 + ":1": "de-05315-" + x60,
	} {
		if k, ok := transit.StopPageKey(root); !ok || k != want {
			t.Errorf("%q: %q %v, want %q", root, k, ok, want)
		}
	}
	for _, root := range []string{"de:1:a", "000123", "de:05315:ä", "de:05315:", "de:05315:" + x60 + "x", "x de:05315:1"} {
		if k, ok := transit.StopPageKey(root); ok || k != transit.StopKey(root) {
			t.Errorf("%q: %q %v, want no page", root, k, ok)
		}
	}
}

// TestAPlatformsLinkIsItsStopsPage: a stop a timetable gives platform by
// platform is linked by its stop place, the only address with a page.
func TestAPlatformsLinkIsItsStopsPage(t *testing.T) {
	root := "de:05913:766:3:03"
	st := transit.StationAround{Slug: "hbf", Near: []transit.StopNear{{Root: root, Name: "S", Modes: []string{"bus"}, Metres: 10}}, Stops: map[string][]string{root: {root}}}
	if l := transit.ListedStop([]transit.StationAround{st}, root); l == nil || *l != (transit.StopLink{Slug: "hbf", Key: "de-05913-766"}) {
		t.Errorf("%+v", l)
	}
}

// TestStationStopsArePickedAsTheStationPageLists: the station's own
// families (by its DHIDs, at the station level, or by a stop id of the
// family) are left out, and at most StationStopsMax are kept, nearest first.
func TestStationStopsArePickedAsTheStationPageLists(t *testing.T) {
	var near []transit.StopNear
	stops := map[string][]string{}
	for i, r := range []string{"own", "a", "b", "c", "d", "e", "f", "g", "h", "i"} {
		near = append(near, transit.StopNear{Root: "de:05315:" + r, Name: "S" + r, Metres: float64(10 * i), Modes: []string{"bus"}})
		stops["de:05315:"+r] = []string{"de:05315:" + r + ":1"}
	}
	stops["de:05315:a"] = []string{"de:05315:own2:1"}
	got := transit.StationStops(transit.StationAround{Slug: "hbf", Own: []string{"de:05315:own:1:2", "de:05315:own2"}, Near: near, Stops: stops})
	var roots []string
	for _, f := range got {
		roots = append(roots, f.Root)
	}
	if want := []string{"de:05315:b", "de:05315:c", "de:05315:d", "de:05315:e", "de:05315:f", "de:05315:g", "de:05315:h", "de:05315:i"}; !slices.Equal(roots, want) {
		t.Errorf("%v, want %v", roots, want)
	}
	if got := transit.StationStops(transit.StationAround{Slug: "x"}); len(got) != 0 {
		t.Errorf("no family around: %v", got)
	}
}
