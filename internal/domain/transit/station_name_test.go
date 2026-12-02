package transit_test

import (
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/transit"
)

// TestAStopNamesItsStationAsTheSiteReadsIt: the site's own cases of its
// second slug rule's name half.
func TestAStopNamesItsStationAsTheSiteReadsIt(t *testing.T) {
	for _, c := range []struct {
		stop, station string
		want          bool
	}{
		{"Köln Dom/Hbf", "Köln Hbf", true},
		{"Hannover Hauptbahnhof/Rosenstraße", "Hannover Hbf", true},
		{"Hauptbahnhof", "Karlsruhe Hbf", true},
		{"HBF Süd/Arcaden", "Regensburg Hbf", true},
		{"Münster Bremer Platz", "Münster (Westf) Hbf", false},
		{"Busbahnhof", "Münster (Westf) Hbf", false},
		{"Bonn-Beuel", "Bonn-Beuel", true},
		{"Beuel Bf", "Bonn-Beuel", true},
		{"Bahnhof", "Bonn-Beuel", true},
		{"Beuel", "Bonn-Beuel", false},
		{"Bonn-Beuel Rathaus", "Bonn-Beuel", false},
		{"Hauptbahnhof", "Bonn-Beuel", false},
		{"Alsdorf Annapark", "Alsdorf, Annapark Bf", true},
		{"Apotheke im Hauptbahnhof", "Karlsruhe Hbf", true},
		{"Straße", "Strasse", true},
		{"/", "Bonn-Beuel", false},
	} {
		if got := transit.NamesSameStation(c.stop, c.station); got != c.want {
			t.Errorf("%q names %q: %v, want %v", c.stop, c.station, got, c.want)
		}
	}
}

// TestTheNearestNamedStationWithinTheRadiusIsLinked: the nearest station
// the stop's name names, within 400 m; a nearer station named otherwise is
// passed over, one farther than 400 m and a blank name link none.
func TestTheNearestNamedStationWithinTheRadiusIsLinked(t *testing.T) {
	near := []transit.StationNear{
		{Name: "Köln Messe/Deutz", Slug: "koeln-messe-deutz", Family: "db_stada", DistanceM: 90},
		{Name: "Köln Hbf", Slug: "koeln-hbf", Family: "db_stada", DistanceM: 157},
		{Name: "Köln Hbf Süd", Slug: "koeln-hbf-sued", Family: "delfi_static", DistanceM: 250},
	}
	if n, ok := transit.NearestNamed("Köln Dom/Hbf", near); !ok || n.Slug != "koeln-hbf" {
		t.Errorf("linked %+v %v", n, ok)
	}
	far := []transit.StationNear{{Name: "Köln Hbf", Slug: "koeln-hbf", DistanceM: transit.StationLinkRadiusM + 1}}
	if _, ok := transit.NearestNamed("Köln Dom/Hbf", far); ok {
		t.Error("beyond the radius")
	}
	if _, ok := transit.NearestNamed("  ", near); ok {
		t.Error("a blank name")
	}
	if _, ok := transit.NearestNamed("Münster Bremer Platz", []transit.StationNear{{Name: "Münster (Westf) Hbf", Slug: "muenster-westf-hbf", DistanceM: 283}}); ok {
		t.Error("a near stop named otherwise")
	}
}
