package places

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/germany"
)

var testRivers = []string{"Rhein", "Main", "Neckar", "Donau", "Elbe", "Weser", "Mosel", "Ruhr", "Saale", "Oder", "Isar", "Aisch"}

// riverTowns is a gazetteer of large towns, each with parts and stations whose
// names begin as every river does ("Kolnau Neckarpark", "Kolnau-Rheindorf"),
// and of smaller towns told from their namesakes by a river.
func riverTowns() (g gazetteerReads, large []string) {
	g = gazetteerReads{fakeReads: &fakeReads{loaded: map[string]bool{"gazetteer": true}}}
	add := func(kind, name, admin string, pop, n int) {
		r := row(fmt.Sprint(len(g.rows)), kind, name, 48+float64(n)*0.9, 8+float64(n)*0.6, pop, "bkg_gvisys", 0)
		if admin != "" {
			r = withAdmin(r, admin)
		}
		g.rows = append(g.rows, r)
	}
	large = []string{"Kolnau", "Stuttheim", "Bremsfeld", "Ulmingen"}
	for i, t := range large {
		add("city", t, fmt.Sprintf("0%d111000", i+5), 400000, i)
		for _, v := range testRivers {
			add("station", t+" "+v+"park", "", 0, i)
			add("city", t+"-"+v+"dorf", "", 900, i)
			add("stop", t+" "+v[:1]+"ahndorf", "", 0, i)
		}
	}
	add("city", "Neuhausen am Main", "06433010", 9000, 5)
	add("city", "Neuhausen an der Aisch", "09575153", 12000, 6)
	add("city", "Neuhausen/Donau", "09273152", 14000, 7)
	add("city", "Neuhausen (Saale)", "16074074", 8000, 8)
	return g, large
}

// A river beside a town's name, in full or by its letter, gives that town, a
// town that bears the river in its name, or none: never a part or a station of
// a town whose name only begins as the river does.
func TestARiverBesideATownNamesNoOtherPlace(t *testing.T) {
	g, large := riverTowns()
	forms := []string{"%s/%s", "%s (%s)", "%s a. %s", "%s a.d. %s", "%s am %s", "%s an der %s",
		"%s/%.1s.", "%s/%.1s", "%s a.%.1s.", "%s a. %.1s.", "%s a.d.%.1s.", "%s a. d. %.1s.", "%s %.1s."}
	const initials = 6 // the first form of a letter
	bears := map[string]string{"Main": "Neuhausen am Main", "Aisch": "Neuhausen an der Aisch", "Donau": "Neuhausen/Donau", "Saale": "Neuhausen (Saale)"}
	for _, town := range append(large, "Neuhausen") {
		for _, river := range testRivers {
			t.Run(town+" "+river, func(t *testing.T) {
				for i, form := range forms {
					q := fmt.Sprintf(form, town, river)
					got, err := Resolve(context.Background(), g, q, "de")
					if err != nil {
						t.Fatal(err)
					}
					right := town
					if town == "Neuhausen" {
						right = bears[river]
						for v, name := range bears {
							if right == "" && i >= initials && v[0] == river[0] {
								right = name
							}
						}
					}
					if got.Kind == ResolvedNone && (town != "Neuhausen" || right == "" || i > 1) {
						continue
					}
					if got.Kind != ResolvedPoint || got.PlaceKind != "city" || got.Label != right {
						t.Errorf("%q: %s %s %q %d options, want %q", q, got.Kind, got.PlaceKind, got.Label, len(got.Options), right)
					}
				}
			})
		}
	}
}

// Where some of the places found bear the name a text says, no other is
// listed beside them.
func TestAListHoldsOnlyBearersOfTheName(t *testing.T) {
	var rows []GazetteerRow
	for i, n := range []string{"Neuhausen am Main", "Neuhausen (Main)", "Neuhausen an der Aisch", "Neuhausen", "Neuhausen/Donau", "Neuhausen am Neckar"} {
		r := row(fmt.Sprint(i), "city", n, 48+float64(i), 8+float64(i), 9000, "bkg_gvisys", 0.8)
		rows = append(rows, withAdmin(r, fmt.Sprintf("0%d433010", i+1)))
	}
	j := judgeCandidates(rows, "Neuhausen/Main", "de", nil, nil)
	if j == nil || len(j.rows) != 2 {
		t.Fatalf("%+v", j)
	}
	for _, c := range j.rows {
		if !strings.Contains(c.Name, "Main") {
			t.Errorf("lists %q", c.Name)
		}
	}
}

// A town and a station that tells its town in brackets bear the same text: the
// town is meant, unless the text says a station or no such town is held.
func TestATownIsMeantBeforeItsStation(t *testing.T) {
	g := gazetteerReads{fakeReads: &fakeReads{loaded: map[string]bool{"gazetteer": true}}}
	town := func(id, name, admin string, lat, lon float64) {
		g.rows = append(g.rows, withAdmin(row(id, "city", name, lat, lon, 170000, "bkg_gvisys", 0), admin))
	}
	station := func(id, name string, lat, lon float64) {
		g.rows = append(g.rows, row(id, "station", name, lat, lon, 0, "db_stada", 0))
	}
	town("a", "Mollheim an der Ruhr", "05117000", 51.4, 6.9)
	station("as", "Mollheim (Ruhr) Hbf", 51.43, 6.88)
	town("b", "Mindau", "05770024", 52.3, 8.9)
	station("bs", "Mindau (Westf)", 52.29, 8.93)
	town("c", "Oldenau (Oldb)", "03403000", 53.1, 8.2)
	station("cs", "Oldenau (Oldb) Hbf", 53.14, 8.22)
	town("d", "Munstau", "05515000", 51.9, 7.6)
	station("ds", "Munstau (Westf) Hbf", 51.95, 7.63)
	town("f", "Furtau", "05774032", 51.7, 8.7)
	station("fs", "Furtau Bf (Westf)", 51.71, 8.74)
	station("es", "Einholz (Westf)", 50.2, 11.2)
	for want, texts := range map[string][]string{
		"city Mollheim an der Ruhr":   {"Mollheim a.d. Ruhr", "Mollheim/Ruhr", "Mollheim (Ruhr)"},
		"city Mindau":                 {"Mindau", "Mindau i.W.", "Mindau i. Westf.", "Mindau/Westf."},
		"city Oldenau (Oldb)":         {"Oldenau i.Oldb.", "Oldenau (Oldb)"},
		"city Munstau":                {"Munstau i.W.", "Munstau/Westf."},
		"city Furtau":                 {"Furtau/Westf.", "Furtau i.W."},
		"station Mollheim (Ruhr) Hbf": {"Mollheim (Ruhr) Hbf"},
		"station Munstau (Westf) Hbf": {"Munstau Hauptbahnhof"},
		"station Einholz (Westf)":     {"Einholz i.W.", "Einholz (Westf)"},
	} {
		for _, q := range texts {
			got, err := Resolve(context.Background(), g, q, "de")
			if err != nil || got.Kind != ResolvedPoint || got.PlaceKind+" "+got.Label != want {
				t.Errorf("%q: %s %s %q %v, want %s", q, got.Kind, got.PlaceKind, got.Label, err, want)
			}
		}
	}
}

// A town that cannot be read is an error, never the station in its stead.
func TestTheTownOfAStationIsRead(t *testing.T) {
	rv := newResolver(&fakeReads{fail: map[string]bool{"candidates:mindau": true}}, "de")
	station := Resolution{Kind: ResolvedPoint, PlaceKind: "station", row: located{GazetteerRow: row("s", "station", "Mindau (Westf)", 52.29, 8.93, 0, "db_stada", 1)}}
	if _, err := rv.townOfStation(station, "Mindau i.W."); err == nil {
		t.Fatal("no error")
	}
}

// Whatever a municipality is called, before its name or after it, is no part of
// the name; a title of one Land alone is true of none in another.
func TestATitleBesideANameIsNoPartOfIt(t *testing.T) {
	g := gazetteerReads{fakeReads: &fakeReads{loaded: map[string]bool{"gazetteer": true}}}
	names := map[string]string{"02": "Garmheim", "04": "Holzried", "05": "Seltau", "09": "Wundsee"}
	for land, name := range names {
		n := float64(land[1] - '0')
		g.rows = append(g.rows, withAdmin(row(land, "city", name, 47+n*0.7, 7+n*0.7, 90000, "bkg_gvisys", 0), land+"180117"))
	}
	for _, title := range germany.Titles {
		if title.Kind != "city" {
			continue
		}
		t.Run(title.Words, func(t *testing.T) {
			for land, name := range names {
				for _, q := range []string{title.Words + " " + name, strings.ToUpper(title.Words) + " " + name, name + ", " + title.Words} {
					got, err := Resolve(context.Background(), g, q, "de")
					if err != nil {
						t.Fatal(err)
					}
					elsewhere := title.Land != "" && title.Land != land
					if got.Kind == ResolvedNone && elsewhere || got.Kind == ResolvedPoint && got.Label == name && (!elsewhere || title.Behind) {
						continue
					}
					t.Errorf("%q: %s %q", q, got.Kind, got.Label)
				}
			}
		})
	}
}
