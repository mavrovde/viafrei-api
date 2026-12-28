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

// The nearest station that lists the stop names its page: the station whose
// own DHID is the stop's leaves it out, a stop is matched by any of its
// platforms' ids or a merged twin's, and the key is the listed stop's; a stop
// whose id names no stop place is listed and has no page.
func TestListedStopIsTheNearestStationListingIt(t *testing.T) {
	at := geo.Point{Lat: 53.55, Lon: 9.99}
	fam := func(root, name string, m float64, ids ...string) transit.StopNear {
		return transit.StopNear{Root: root, Name: name, Modes: []string{"bus"}, Metres: m, At: at, StopIDs: ids}
	}
	quay := "de:02000:11003:2:110032"
	own := transit.StationAround{Slug: "jungfernstieg", Name: "Jungfernstieg", At: at, Own: []string{"de:02000:11003"},
		Near: []transit.StopNear{fam(quay, "Rathausmarkt", 118, quay)}}
	if l := transit.ListedStop([]transit.StationAround{own}, quay); l != nil {
		t.Errorf("an own stop is listed: %+v", l)
	}
	next := transit.StationAround{Slug: "hbf", Name: "Hamburg Hbf", At: at, Near: []transit.StopNear{fam("de:02000:101:9:9", "S1", 5, "de:02000:101:9:9"), fam("000123", "Ohne", 6, "000123:1"),
		fam("de:02000:900", "S1", 7, "de:02000:900::1")}}
	for i := 1; i < 12; i++ {
		root := fmt.Sprintf("de:02000:1%02d", i)
		next.Near = append(next.Near, fam(root, fmt.Sprintf("S%d", i), float64(10*i), root+":1:1"))
	}
	for stop, want := range map[string]string{"de:02000:102:1:1": "de-02000-102", "de:02000:101": "de-02000-101", "de:02000:900::1": "de-02000-101",
		"de:02000:111:1:1": "de-02000-111"} { // past the page's list, its page answers
		if l := transit.ListedStop([]transit.StationAround{own, next}, stop); l == nil || *l != (transit.StopLink{Slug: "hbf", Key: want}) {
			t.Errorf("%s: %+v, want hbf %s", stop, l, want)
		}
	}
	for _, stop := range []string{"000123", "000123:1"} {
		if l := transit.ListedStop([]transit.StationAround{own, next}, stop); l != nil {
			t.Errorf("a stop without a stop place has a page: %+v", l)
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

// TestStationStopsAreEveryOtherStopWithAPage: every stop within the walk but
// the station's own: the stop of its DHID (at the station level), and the one
// whose name names the station, unless the stop is another station's by its
// DHID or a nearer station bears the name too.
func TestStationStopsAreEveryOtherStopWithAPage(t *testing.T) {
	at := func(m float64) geo.Point { return geo.Point{Lat: 51.5 + m/111_195, Lon: 7.5} }
	stop := func(id, name string, m float64) transit.StopNear {
		return transit.StopNear{Root: "de:05913:" + id, Name: name, Metres: m, At: at(m), Modes: []string{"bus"}}
	}
	st := transit.StationAround{Slug: "aplerbeck", Name: "Dortmund-Aplerbeck", At: at(0), Own: []string{"de:05913:1"}, Near: []transit.StopNear{
		stop("1_G", "Markt", 5), stop("2:1:1", "Aplerbeck Bf", 100), stop("3", "Schule", 200), stop("4", "Weit", 401)}}
	for i := range 9 {
		st.Near = append(st.Near, stop(fmt.Sprintf("5%d", i), fmt.Sprintf("H%d", i), float64(210+i)))
	}
	rest := []string{"3", "50", "51", "52", "53", "54", "55", "56", "57", "58"}
	for name, c := range map[string]struct {
		beside []transit.StationAround
		want   []string
	}{
		"alone":                       {nil, rest},
		"beside a farther namesake":   {[]transit.StationAround{st, {Slug: "bf", Name: "Aplerbeck", At: at(300)}}, rest},
		"beside a nearer namesake":    {[]transit.StationAround{{Slug: "bf", Name: "Aplerbeck", At: at(120)}, st}, append([]string{"2:1:1"}, rest...)},
		"beside the station it is of": {[]transit.StationAround{st, {Slug: "u", Name: "U", At: at(350), Own: []string{"de:05913:2"}}}, append([]string{"2:1:1"}, rest...)},
	} {
		var got []string
		for _, f := range transit.StationStops(st, c.beside) {
			got = append(got, strings.TrimPrefix(f.Root, "de:05913:"))
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
	if got := transit.StationStops(transit.StationAround{Slug: "x"}, nil); len(got) != 0 {
		t.Errorf("no family around: %v", got)
	}
}
