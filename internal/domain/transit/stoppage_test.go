package transit_test

import (
	"fmt"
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
// own DHIDs hold the stop leaves it out, a stop is matched by any of its
// platforms' ids or a merged twin's, and the key is the listed stop's; a stop
// whose id names no stop place is listed and has no page.
func TestListedStopIsTheNearestStationListingIt(t *testing.T) {
	at := geo.Point{Lat: 53.55, Lon: 9.99}
	fam := func(root, name string, m float64, ids ...string) transit.StopNear {
		return transit.StopNear{Root: root, Name: name, Modes: []string{"bus"}, Metres: m, At: at, StopIDs: ids}
	}
	quay := "de:02000:11003:2:110032"
	own := transit.StationAround{Slug: "jungfernstieg", Name: "Jungfernstieg", Own: []string{"de:02000:11003"},
		Near: []transit.StopNear{fam(quay, "Rathausmarkt", 118, quay)}}
	if l := transit.ListedStop([]transit.StationAround{own}, quay); l != nil {
		t.Errorf("an own stop is listed: %+v", l)
	}
	ownByStop := own
	ownByStop.Own = []string{"de:09162:1:2"}
	ownByStop.Near = []transit.StopNear{fam(quay, "Rathausmarkt", 118, "de:09162:1:1")}
	if l := transit.ListedStop([]transit.StationAround{ownByStop}, quay); l != nil {
		t.Errorf("a stop with an own stop id is listed: %+v", l)
	}
	next := transit.StationAround{Slug: "hbf", Name: "Hamburg Hbf", Near: []transit.StopNear{fam("de:02000:101:9:9", "S1", 5, "de:02000:101:9:9"), fam("000123", "Ohne", 6, "000123:1"),
		fam("de:02000:900", "S1", 7, "de:02000:900::1")}}
	for i := 1; i < 9; i++ {
		root := fmt.Sprintf("de:02000:10%d", i)
		next.Near = append(next.Near, fam(root, fmt.Sprintf("S%d", i), float64(10*i), root+":1:1"))
	}
	for stop, want := range map[string]string{"de:02000:102:1:1": "de-02000-102", "de:02000:101": "de-02000-101", "de:02000:900::1": "de-02000-101"} {
		if l := transit.ListedStop([]transit.StationAround{own, next}, stop); l == nil || *l != (transit.StopLink{Slug: "hbf", Key: want}) {
			t.Errorf("%s: %+v, want hbf %s", stop, l, want)
		}
	}
	for stop, why := range map[string]string{"000123": "an id without a stop place", "000123:1": "a stop of an id without a stop place", "de:02000:108:1:1": "the ninth stop"} {
		if l := transit.ListedStop([]transit.StationAround{own, next}, stop); l != nil {
			t.Errorf("%s has a page: %+v", why, l)
		}
	}
	if l := transit.ListedStop(nil, "de:02000:101"); l != nil {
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
		"de:05913:766:3:03": "de-05913-766", "de:11000:900040102::1": "de-11000-900040102", "1:de:05913:766:3:03": "de-05913-766", "de:05315:a b": "de-05315-a",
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
	st := transit.StationAround{Slug: "hbf", Near: []transit.StopNear{{Root: root, Name: "S", Modes: []string{"bus"}, Metres: 10}}}
	if l := transit.ListedStop([]transit.StationAround{st}, root); l == nil || *l != (transit.StopLink{Slug: "hbf", Key: "de-05913-766"}) {
		t.Errorf("%+v", l)
	}
}

// TestStationStopsArePickedAsTheStationPageLists: nine stops are picked as
// the page asks them, then the station's own (by its DHIDs, at the station
// level, by a stop id, or by a name that names the station) are left out,
// and at most StationStopsMax kept, nearest first.
func TestStationStopsArePickedAsTheStationPageLists(t *testing.T) {
	var near []transit.StopNear
	for i, r := range []string{"own", "a", "b", "c", "d", "e", "f", "g", "h", "i"} {
		near = append(near, transit.StopNear{Root: "de:05315:" + r, Name: "S" + r, Metres: float64(10 * i), Modes: []string{"bus"}, StopIDs: []string{"de:05315:" + r + ":1"}})
	}
	near[1].StopIDs = []string{"de:05315:own2:1"}
	near[2].Name = "Aplerbeck Bf"
	near[9].Modes = []string{"tram"}
	roots := func(st transit.StationAround) (out []string) {
		for _, f := range transit.StationStops(st) {
			out = append(out, f.Root)
		}
		return out
	}
	st := transit.StationAround{Slug: "x", Name: "Dortmund-Aplerbeck", Own: []string{"de:05315:own:1:2", "de:05315:own2"}, Near: near}
	// the eight nearest bus stops and the tram stop, less three own
	if got, want := roots(st), []string{"de:05315:c", "de:05315:d", "de:05315:e", "de:05315:f", "de:05315:g", "de:05315:i"}; !slices.Equal(got, want) {
		t.Errorf("%v, want %v", got, want)
	}
	st = transit.StationAround{Slug: "x", Name: "Anders", Near: near}
	if got := roots(st); len(got) != transit.StationStopsMax || got[0] != "de:05315:own" {
		t.Errorf("none own: %v", got)
	}
	if got := roots(transit.StationAround{Slug: "x"}); len(got) != 0 {
		t.Errorf("no family around: %v", got)
	}
}
