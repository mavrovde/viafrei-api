package transit_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/transit"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

func TestTownNamesAreTheNamesATextMayBe(t *testing.T) {
	for text, want := range map[string][2]string{
		"Halle":          {"halle", "halle"},
		"  S  Bremen ":   {"bremen", "bremen"},
		"Muenchen":       {"muenchen,munchen", "muenchen,munchen"},
		"Munich":         {"munich,munchen", "munich,munchen"},
		"Landkreis Hof":  {"hof", ""},
		"Ulm":            {"ulm", ""},
		"Markt":          {"markt", ""},
		"Bad Oberaue":    {"bad oberaue,bad oberau", "bad oberaue,bad oberau"},
		"!":              {"", ""},
		"Großaue/Plant.": {"grossaue plant,grossau plant", "grossaue plant,grossau plant"},
	} {
		names, beginnings := transit.TownNames(text)
		if names == nil || beginnings == nil {
			t.Errorf("%q: a statement takes no null list", text)
		}
		if got := [2]string{strings.Join(names, ","), strings.Join(beginnings, ",")}; got != want {
			t.Errorf("%q: %q, want %q", text, got, want)
		}
	}
}

// held are stations written "town/people/station/rank"; a town is its name.
func held(rows ...string) []transit.TownStation {
	var out []transit.TownStation
	for _, r := range rows {
		f := strings.Split(r, "/")
		n := func(s string) (v int) {
			for _, d := range s {
				v = v*10 + int(d-'0')
			}
			return v
		}
		out = append(out, transit.TownStation{Town: f[0], TownKey: f[0], Population: n(f[1]), Name: f[2], Rank: n(f[3]), Stop: f[2]})
	}
	return out
}

func TestTheStationsATownsBareNameMeans(t *testing.T) {
	req.Covers(t, "FR-TRANSIT-001")
	for _, c := range []struct {
		name, text string
		held       []transit.TownStation
		want       string
		first      bool
	}{
		{"its Hauptbahnhof before a station of a higher rank", "Aue", held("Aue/9/Aue/1", "Aue/9/Aue Ost/1", "Aue/9/Aue Hbf/3"), "Aue Hbf", true},
		{"the station called after it before another Hauptbahnhof", "Herau", held("Herau/9/Herau/3", "Herau/9/Herau-Wanne Hbf/2"), "Herau", true},
		{"the highest rank of two called after it", "Aue-Bach", held("Aue-Bach/9/Bach/5", "Aue-Bach/9/Aue/4"), "Aue", true},
		{"the part asked of a town of two", "Bach", held("Bach-Aue/9/Bach/5", "Bach-Aue/9/Aue/4"), "Bach", false},
		{"its only Hauptbahnhof, called otherwise", "Wittau", held("Wittau/9/Lutherstadt Wittau Hbf/3", "Wittau/9/Pratau/1"), "Lutherstadt Wittau Hbf", true},
		{"a name the register shortens", "Neuau am Berge", held("Neuau am Berge/9/Neuau a Berge/4", "Neuau am Berge/9/Neuau West/1"), "Neuau a Berge", true},
		{"a town of two letters", "Au", held("Au/9/Au/4", "Au/9/Au West/1"), "Au", true},
		{"two alike are both given, by name", "Aue", held("Aue/9/Aue (Süd)/3", "Aue/9/Aue (Nord)/3", "Aue/9/Aue (West)/4"), "Aue (Nord),Aue (Süd)", true},
		{"none called after it: all, the highest rank first, none stated last", "Aue", held("Aue/9/Zell/0", "Aue/9/Nord/4", "Aue/9/Berg/3", "Aue/9/Amsel/4"), "Berg,Amsel,Nord,Zell", true},
		{"a town that outweighs the others tenfold", "Aue", held("Aue (Dorf)/10/Aue (Dorf)/6", "Aue am Main/100/Aue (Main)/1"), "Aue (Main)", false},
		{"and one that does not", "Aue", held("Aue (Dorf)/11/Aue (Dorf)/6", "Aue am Main/100/Aue (Main)/1"), "Aue (Main),Aue (Dorf)", false},
		{"the whole name of the largest", "Aue", held("Aue (Dorf)/90/Aue (Dorf)/6", "Aue/100/Aue/1"), "Aue", true},
		{"the whole name of a small one, and a large one's beginning", "Aue", held("Aue/1/Aue/6", "Aue am Main/100/Aue (Main)/1"), "Aue (Main),Aue", false},
		{"a name without its umlaut", "Munau", held("Münau/300/Münau Hbf/2", "Munau/10/Munau/6"), "Münau Hbf,Munau", true},
		{"and the name with it", "Münau", held("Münau/300/Münau Hbf/2", "Munau/200/Munau/6"), "Münau Hbf", true},
		{"the umlaut written out", "Muenau", held("Münau/300/Münau Hbf/2", "Munau/200/Munau/6"), "Münau Hbf", true},
		{"another language's name", "Munich", held("München/300/München Hbf/1"), "München Hbf", true},
		{"a city by its beginning stands first", "Aue", held("Aue am Main/100000/Aue (Main) Hbf/1"), "Aue (Main) Hbf", true},
		{"a town just under it does not", "Aue", held("Aue am Main/99999/Aue (Main) Hbf/1"), "Aue (Main) Hbf", false},
		{"behind a stroke, a comma, a bracket, a hyphen", "Aue", held("Aue/Saale/9/0"), "", false},
		{"a beginning that is no name", "Bad", held("Bad Oberaue/9/Bad Oberaue/3", "Bad 1/9/Bad/3"), "", false},
		{"part of a word", "Aue", held("Auerbach/9/Auerbach/3"), "", false},
		{"no town", "Hbf", held("Aue/9/Aue Hbf/3"), "", false},
	} {
		if strings.HasPrefix(c.name, "behind") {
			for _, town := range []string{"Aue/Saale", "Aue, Stadt", "Aue (Saale)", "Aue-Bach", "Aue a.d.Saale"} {
				l := transit.StationsMeant(c.text, []transit.TownStation{{Town: town, TownKey: "1", Population: 9, Name: "Aue"}})
				if len(l.Stations) != 1 || l.First {
					t.Errorf("%q names %s: %+v", c.text, town, l)
				}
			}
			continue
		}
		l := transit.StationsMeant(c.text, c.held)
		var got []string
		for _, s := range l.Stations {
			got = append(got, s.Name)
		}
		if strings.Join(got, ",") != c.want || l.First != c.first {
			t.Errorf("%s: %q first %t, want %q %t", c.name, got, l.First, c.want, c.first)
		}
	}
}

func TestTheTownsStationsLeadWhatTheNameFound(t *testing.T) {
	station := func(id, name, register string) transit.Station {
		s := transit.Station{ID: id, Name: name}
		if register != "" {
			s.RegisterName = &register
		}
		return s
	}
	found := []transit.Station{station("1", "S Seeau", ""), station("2", "Seeau Bf", "Seeau"), station("3", "Seeau Markt", "Seeau Nord"), station("4", "Seeau (See)", "")}
	lead := []transit.Station{station("4", "Seeau (See)", "")}
	if got := transit.StopsNamed("U Seeau", lead, found); !slices.Equal(got, []string{"1", "2"}) {
		t.Errorf("the stops of the name: %q", got)
	}
	for _, own := range []transit.Station{station("9", "Seeau", ""), station("9", "Seeau v.d.H.", "Seeau")} {
		if got := transit.StopsNamed("Seeau", []transit.Station{own}, found); got != nil {
			t.Errorf("the town's station bears the name itself: %q", got)
		}
	}
	for ahead, want := range map[string]string{"": "4123", "2": "2413", "12": "1243"} {
		var got string
		for _, s := range transit.Lead(lead, found, strings.Split(ahead, "")) {
			got += s.ID
		}
		if got != want {
			t.Errorf("ahead %q: %s, want %s", ahead, got, want)
		}
	}
}

// A stop whose own name says only that it is a station is named by the
// register; every other keeps its name.
func TestAStationNamedOnlyAsOneTakesItsRegistersName(t *testing.T) {
	for _, c := range []struct{ stop, register, want string }{
		{"Hauptbahnhof", "Plantstadt Hbf", "Plantstadt Hbf"}, {"Bf", "Plantdorf", "Plantdorf"}, {"Hbf / Bahnhof", "Plantstadt Hbf", "Plantstadt Hbf"},
		{"Hauptbahnhof", "", "Hauptbahnhof"}, {"Plantstadt Hauptbahnhof", "Plantstadt Hbf", "Plantstadt Hauptbahnhof"}, {"Rathaus", "Plantstadt", "Rathaus"}, {"", "Plantstadt", ""},
	} {
		if got := (transit.StationSlug{Name: c.register}).NameOf(c.stop); got != c.want {
			t.Errorf("%q of %q: %q, want %q", c.stop, c.register, got, c.want)
		}
	}
}
