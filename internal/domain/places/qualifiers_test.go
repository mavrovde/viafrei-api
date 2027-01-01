package places

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/germany"
)

// madeQualified is the made gazetteer with the Länder themselves, islands
// beside a town of the same name and alone, and a postcode for every town.
func madeQualified(t *testing.T) gazetteerReads {
	t.Helper()
	g := madeGazetteer(t)
	g.postcodes = map[string]*Postcode{}
	for i, r := range g.rows {
		g.postcodes[fmt.Sprintf("%05d", 20000+i)] = &Postcode{Code: fmt.Sprintf("%05d", 20000+i), Town: sp(r.Name), Family: "codes", TownFamily: "towns",
			Location: geo.Point{Lat: *r.Lat, Lon: *r.Lon}}
	}
	for i, l := range germany.Laender {
		g.rows = append(g.rows, withEn(withAdmin(row("l"+l.Key, "admin", l.Name, 48+float64(i)*0.4, 15, 1_000_000, "bkg_gvisys", 0), l.Key), l.NameEn))
	}
	g.rows = append(g.rows,
		withAdmin(row("t1", "city", "Sandholm", 54.1, 7.1, 900, "bkg_gvisys", 0), "01054001"),
		row("i1", "island", "Sandholm", 54.12, 7.12, 0, "geonames", 0),
		row("i2", "island", "Grauholm", 54.5, 8.4, 0, "geonames", 0),
		withAdmin(row("t2", "city", "Hinterhusum", 54.6, 8.9, 900, "bkg_gvisys", 0), "01054002"))
	return g
}

func towns(g gazetteerReads) []GazetteerRow {
	return slices.DeleteFunc(slices.Clone(g.rows), func(r GazetteerRow) bool { return r.Kind != "city" || strings.HasPrefix(r.ID, "t") })
}

// What a text says of a town besides its name does not lose the town where it
// is true, and is never passed over where it is not.
func TestATownIsAnsweredWithWhatIsTrueOfIt(t *testing.T) {
	g := madeQualified(t)
	for i, r := range towns(g) {
		if i%12 != 0 && !strings.Contains(r.Name, " ") {
			continue // every twelfth, and the names of several words
		}
		t.Run(r.Name, func(t *testing.T) {
			land, _ := germany.LandOf(func(l germany.Land) bool { return strings.HasPrefix(*r.AdminCode, l.Key) })
			other := germany.Laender[(slices.IndexFunc(germany.Laender, func(l germany.Land) bool { return l.Key == land.Key })+5)%16]
			iso, otherISO := strings.ToUpper(land.ISO), strings.ToUpper(other.ISO)
			code, otherCode := fmt.Sprintf("%05d", 20000+i), fmt.Sprintf("%05d", 20000+(i+7)%len(towns(g)))
			for _, q := range []string{
				r.Name + ", " + land.Name, r.Name + " (" + land.Name + ")", r.Name + " " + land.NameEn, r.Name + " " + iso, r.Name + ", " + iso, r.Name + " (" + iso + ")",
				code + " " + r.Name, "D-" + code + " " + r.Name, r.Name + " " + code, r.Name + ", DE", r.Name + " DE", "Stadt " + r.Name, "Gemeinde " + r.Name, code + " " + r.Name + ", " + land.Name,
			} {
				if strings.Contains(r.Name, " ") && strings.HasSuffix(q, " "+land.NameEn) {
					continue // where the name ends and the Land begins is not marked
				}
				got, err := Resolve(context.Background(), g, q, "de")
				if err != nil || got.Kind != ResolvedPoint || got.AGS != *r.AdminCode {
					t.Errorf("%q: %+v %v, want %s", q, got, err, r.Name)
				}
				if strings.Contains(q, code) && !slices.Contains(got.SourceIDs, "codes") {
					t.Errorf("%q: credits %v", q, got.SourceIDs)
				}
			}
			for _, q := range []string{r.Name + ", " + other.Name, r.Name + " " + otherISO, r.Name + " (" + otherISO + ")", otherCode + " " + r.Name, "99999 " + r.Name, "Insel " + r.Name} {
				if got, err := Resolve(context.Background(), g, q, "de"); err != nil || got.Kind != ResolvedNone || got.Reason != "not_found" {
					t.Errorf("%q: %+v %v", q, got, err)
				}
			}
		})
	}
}

// The word for what a place is chooses among its bearers; no place of another
// name is given for it.
func TestTheKindAskedForIsTheKindAnswered(t *testing.T) {
	g := madeQualified(t)
	for q, want := range map[string]string{"Insel Sandholm": "island", "Sandholm Insel": "island", "Sandholm island": "island", "Insel Grauholm": "island", "Grauholm": "island",
		"Stadt Sandholm": "city", "Land Bayern": "admin", "Bundesland Bayern": "admin"} {
		if got, err := Resolve(context.Background(), g, q, "de"); err != nil || got.Kind != ResolvedPoint || got.PlaceKind != want {
			t.Errorf("%q: %+v %v, want %s", q, got, err, want)
		}
	}
	for _, q := range []string{"Insel Husum", "Insel Hinterhusum", "Insel Holm", "Stadt Grauholm", "Landkreis Sandholm"} {
		if got, err := Resolve(context.Background(), g, q, "de"); err != nil || got.Kind != ResolvedNone {
			t.Errorf("%q: %+v %v", q, got, err)
		}
	}
}

// A usual abbreviation of a name's words names the place, and a letter of
// another word does not.
func TestANameMayBeAbbreviated(t *testing.T) {
	g := gazetteerReads{fakeReads: &fakeReads{loaded: map[string]bool{"gazetteer": true}}}
	names := []string{"Frankweil am Main", "Frankweil (Oder)", "Halldorf (Westfalen)", "Schwäbisch Gmünden", "Rothweil ob der Tauber", "Bad Homsen vor der Höhe", "Neumarkt/Oberpfalz"}
	for i, n := range names {
		g.rows = append(g.rows, withAdmin(row(fmt.Sprint(i), "city", n, 48+float64(i)*0.7, 8+float64(i)*0.5, 9000, "bkg_gvisys", 0), fmt.Sprintf("0%d123%03d", 1+i, i)))
	}
	for q, want := range map[string]string{
		"Frankweil a.M.": names[0], "Frankweil a. M.": names[0], "Frankweil a. Main": names[0], "Frankweil/Main": names[0], "Frankweil/M.": names[0], "Frankweil/Oder": names[1], "Frankweil a.d.O.": names[1],
		"Halldorf Westfalen": names[2], "Halldorf/Westf.": names[2], "Halldorf i. Westf.": names[2], "Schwäb. Gmünden": names[3], "Rothweil o.d.T.": names[4], "Rothweil o.d. Tauber": names[4],
		"Bad Homsen v.d.H.": names[5], "Neumarkt i.d.OPf.": names[6], "Frankweil a.d. Isar": "", "Rothweil a.M.": "", "Halldorf/Saale": "",
	} {
		got, err := Resolve(context.Background(), g, q, "de")
		if err != nil || got.Label != want || (want == "") != (got.Kind == ResolvedNone) {
			t.Errorf("%q: %+v %v, want %q", q, got, err, want)
		}
	}
}

// Beside a comma both sides are judged: the part by its own name in the place
// behind it, and the place by its own, never by one that says it twice or only
// holds it.
func TestAPartIsAnsweredOnlyInThePlaceNamed(t *testing.T) {
	g := gazetteerReads{fakeReads: &fakeReads{loaded: map[string]bool{"gazetteer": true}}}
	g.rows = []GazetteerRow{
		withAdmin(row("b", "city", "Badweil-Badweil", 48.7, 8.2, 55000, "bkg_gvisys", 0), "08211000"),
		withAdmin(row("r", "city", "Rasthof", 48.86, 8.2, 49000, "bkg_gvisys", 0), "08216043"),
		withAdmin(row("k", "city", "Kolnau", 50.94, 6.96, 1000000, "bkg_gvisys", 0), "05315000"),
		row("p", "city", "Porzig am Rhein", 50.88, 7.05, 1000, "geonames", 0),
		row("d", "city", "Dellbruch", 50.97, 7.06, 1000, "geonames", 0),
	}
	g.lands = map[int]string{1: "05"}
	for q, want := range map[string]string{"Dellbruch, Kolnau": "Dellbruch, Kolnau", "Kolnau Dellbruch": "Dellbruch, Kolnau", "Rasthof": "Rasthof", "Badweil Badweil": "Badweil-Badweil",
		"Rasthof, Badweil": "", "Badweil, Rasthof": "", "Badweil": "", "Kolnau am Rhein": "", "Kolnau, Rhein": "", "Rasthof, Kolnau": ""} {
		got, err := Resolve(context.Background(), g, q, "de")
		if err != nil || got.Label != want || (want == "") != (got.Kind == ResolvedNone) {
			t.Errorf("%q: %+v %v, want %q", q, got, err, want)
		}
	}
}

// Every Land is read in its name, its code and the forms it is shortened to;
// no word is one, and a code of another country is none.
func TestALandIsReadInItsShortForms(t *testing.T) {
	for _, l := range germany.Laender {
		for _, text := range append([]string{l.Name, l.NameEn, strings.ToUpper(l.Name), strings.ToUpper(l.ISO)}, l.Others...) {
			if got, _ := landsNamed(text, true); !slices.Equal(got, []string{l.Key}) {
				t.Errorf("%q: %v, want %s", text, got, l.Key)
			}
		}
	}
	for text, want := range map[string]string{"NRW": "05", "BaWü": "08", "Nds.": "03", "Meck-Pomm.": "", "RLP": "07", "S-H": "01", "MeckPom": ""} {
		got, _ := landsNamed(text, true)
		if want != "" && !slices.Contains(got, want) {
			t.Errorf("%q: %v, want %s", text, got, want)
		}
	}
	for _, text := range []string{"am", "Dom", "Nord", "Mitte", "XX", "Ost", "bayer", "", "USA"} {
		if got, _ := landsNamed(text, false); got != nil {
			t.Errorf("%q: %v", text, got)
		}
	}
}

// The search asks by the name alone and in the Land a text states apart.
func TestASearchAsksByTheNameInTheLand(t *testing.T) {
	for q, want := range map[string][2]string{
		"München, Bayern": {"München", "09"}, "Köln NRW": {"Köln", "05"}, "Halle (Sachsen-Anhalt)": {"Halle", "15"}, "Köln, Deutschland": {"Köln", ""}, "Köln": {"Köln", ""},
		"Stadt Köln": {"Stadt Köln", ""}, "10115 Berlin": {"10115 Berlin", ""}, "Baden-Württemberg": {"Baden-Württemberg", ""}, "Neustadt Hessen": {"Neustadt Hessen", ""},
	} {
		if name, land := SearchText(q); name != want[0] || land != want[1] {
			t.Errorf("%q: %q %q, want %q", q, name, land, want)
		}
	}
	en := "Bavaria"
	key := func(k string) *string { return &k }
	for _, c := range []struct {
		p     Place
		asked string
		want  bool
	}{
		{Place{Name: "München", Kind: "municipality", RegionCode: key("09"), OfficialKey: key("09162000")}, "München, Bayern", true},
		{Place{Name: "München", Kind: "municipality", RegionCode: key("09")}, "München NRW", false},
		{Place{Name: "Wien", Kind: "locality"}, "Wien, Bayern", false},
		{Place{Name: "Sylt", Kind: "locality"}, "Insel Sylt", true},
		{Place{Name: "Sylt", Kind: "station_area"}, "Insel Sylt", false},
		{Place{Name: "Köln", Kind: "municipality"}, "50667 Köln", false},
		{Place{Name: "Bayern", NameEn: &en, Kind: "state"}, "Land Bayern", true},
	} {
		if got := c.p.NamedBy(Query{Text: "x", Asked: c.asked}); got != c.want {
			t.Errorf("%s for %q: %t", c.p.Name, c.asked, got)
		}
	}
}

// What stands behind a comma as a code says its country, unless it is a
// Land's code or a word.
func TestACountrysCodeBehindACommaSaysTheCountry(t *testing.T) {
	g := madeQualified(t)
	for q, abroad := range map[string]bool{
		"Wien, AT": true, "Wienhausen, AT": true, "London, UK": true, "London, U.K.": true, "London, GB": true, "New York, USA": true, "new york, usa": true, "Paris (FR)": true, "Istanbul, TR": true,
		"Wienhausen, BE": false, "Wienhausen, DE": false, "Wienhausen, DEU": false, "Wienhausen, Dom": false, "Wienhausen, DOM": false, "Wienhausen, am": false, "Wienhausen, XX": false, "Wienhausen, Usa": false, "Wienhausen AT": false,
	} {
		got, err := Resolve(context.Background(), g, q, "de")
		if err != nil || (got.Reason == "outside_germany") != abroad {
			t.Errorf("%q: %+v %v", q, got, err)
		}
	}
	// A country's name is a word of a thing's, or of a landscape's.
	for _, q := range []string{"Hotel Schweiz", "Apotheke Luxemburg", "Holsteinische Schweiz", "Märkische Schweiz"} {
		if got, err := Resolve(context.Background(), g, q, "de"); err != nil || got.Reason != "not_found" {
			t.Errorf("%q: %+v %v", q, got, err)
		}
	}
}

func said(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// A town whose row tells no Land gets the one it lies in, and the Kreis only
// where a Gemeinde it is part of tells it; none where neither is known.
func TestATownWithoutAKeyLiesInItsLand(t *testing.T) {
	for within, want := range map[string][2]string{"01": {"Schleswig-Holstein", ""}, "01060044": {"Schleswig-Holstein", "Kreis Segeberg"}, "": {}} {
		f := &fakeReads{cands: map[string][]GazetteerRow{"luxdorf": {row("x", "city", "Luxdorf", 54.05, 10.01, 100, "geonames", 1)}}, kreise: map[string]string{"01060": "Segeberg"}}
		if within != "" {
			f.lands = map[int]string{1: within}
		}
		r, err := resolveWith(f, "Luxdorf", "de")
		if err != nil || r.Kind != ResolvedPoint || said(r.LandName) != want[0] || said(r.Kreis) != want[1] {
			t.Errorf("in %q: %+v %v, want %v", within, r, err, want)
		}
		if n := countOf(f.asked, "lands"); n != 1 {
			t.Errorf("in %q: the Land is read %d times", within, n)
		}
	}
	f := &fakeReads{cands: map[string][]GazetteerRow{"luxdorf": {row("x", "city", "Luxdorf", 54.05, 10.01, 100, "geonames", 1)}}, fail: map[string]bool{"lands": true}}
	if _, err := resolveWith(f, "Luxdorf", "de"); err == nil {
		t.Error("a failed read of the Land is no answer")
	}
}

// A label of ours for a place of interest is answered with the one it was
// given to, in either language; the read of it, failing, fails the answer.
func TestALabelOfAPlaceOfInterestIsUnderstood(t *testing.T) {
	hits := []PoiHit{
		{ID: "a", Name: new("Kaltenstein"), Category: "castle", Lat: 48.1, Lon: 8.1},
		{ID: "b", Name: new("Kaltenstein"), Category: "shop", CategoryValue: "supermarket", Lat: 52.1, Lon: 9.1},
	}
	for _, lang := range []string{"de", "en"} {
		for i, label := range poiOptionLabels(hits, lang) {
			f := &fakeReads{pois: map[string][]PoiHit{PoiAnywhere: hits}}
			r, err := resolveWith(f, label, lang)
			if err != nil || r.Kind != ResolvedPoint || r.Label != label || r.Lat != hits[i].Lat {
				t.Errorf("%q: %+v %v", label, r, err)
			}
			f.fail = map[string]bool{"poi:" + PoiAnywhere + ":kaltenstein": true}
			if _, err := resolveWith(f, label, lang); err == nil {
				t.Errorf("%q: a failed read is no answer", label)
			}
		}
	}
}

// What no place of a town bears the name of is looked for by its kind, in the
// town and around it; one of that kind is what was asked for.
func TestAKindIsLookedForInTheTownAndAroundIt(t *testing.T) {
	chemist := poi("c", "Löwen", "amenity", "pharmacy", 47.51, 9.71, 1, categoryTier)
	town := map[string][]GazetteerRow{"lindau": cityRows("Lindau", 47.5, 9.7, 25_000, "09776116")}
	for q, stmt := range map[string]string{"Apotheke, Lindau": PoiCategoryNearest, "Löwen Apotheke, Lindau": PoiCategoryNear, "Löwenapotheke, Lindau": PoiCategoryNear} {
		f := &fakeReads{cands: town, pois: map[string][]PoiHit{stmt: {chemist}}, words: []string{"lindau"}, loaded: map[string]bool{LoadedGazetteer: true}}
		r, err := resolveWith(f, q, "de")
		if err != nil || r.Kind != ResolvedPoint || r.Label != "Löwen, Lindau" {
			t.Errorf("%q: %+v %v (asked %v)", q, r, err, f.asked)
		}
		for i, read := range f.asked {
			if !strings.HasPrefix(read, "poi:") {
				continue
			}
			g := &fakeReads{cands: town, pois: f.pois, words: f.words, loaded: f.loaded, failOn: map[string]int{read: countOf(f.asked[:i+1], read)}}
			if _, err := resolveWith(g, q, "de"); err == nil {
				t.Errorf("%q: read %d (%s) failing is no answer", q, i, read)
			}
		}
	}
}

// Where the town's name is a word of another place's, what the town holds
// still goes before that place, and a failed read of it fails the answer.
func TestAThingInATownBeforeAPlaceThatResemblesTheText(t *testing.T) {
	cands := map[string][]GazetteerRow{"lindau": cityRows("Lindau", 47.5, 9.7, 25_000, "09776116"),
		"tor lindau": {row("s", "stop", "Hafen Tor Lindau Nord", 53.5, 12.7, 0, "delfi_zhv", 0.8)}}
	f := &fakeReads{cands: cands, streets: map[string][]StreetHit{StreetByPlace: {{Street: "Tor", Place: sp("Lindau"), Addresses: 3, Lat: 47.51, Lon: 9.71}}}}
	r, err := resolveWith(f, "Tor Lindau", "de")
	if err != nil || r.Kind != ResolvedPoint || r.Lat != 47.51 {
		t.Errorf("%+v %v (asked %v)", r, err, f.asked)
	}
	// What only resembles the part is asked back: the town's own first, else
	// the far place that carries the town's name.
	f = &fakeReads{cands: cands, pois: map[string][]PoiHit{PoiNear + ":tor": {poi("p", "Torschenke am Tor", "amenity", "pub", 47.51, 9.71, 0.6, 2)}}}
	if r, err = resolveWith(f, "Tor Lindau", "de"); err != nil || r.Kind != ResolvedNone || len(r.Suggestions) != 1 || r.Suggestions[0].Kind != "poi" {
		t.Errorf("%+v %v (asked %v)", r, err, f.asked)
	}
	if r, err = resolveWith(&fakeReads{cands: cands}, "Tor Lindau", "de"); err != nil || r.Kind != ResolvedNone || len(r.Suggestions) != 1 || r.Suggestions[0].Kind != "stop" {
		t.Errorf("%+v %v", r, err)
	}
}

// A main station is named by its town alone where a bracket tells the town;
// any other word a name has must be said.
func TestAStationIsNamedByItsTown(t *testing.T) {
	n := namingOfNames(false, "Münster (Westf) Hbf")
	if !n.is("Münster Westf") || !n.is("Münster (Westfalen)") || n.is("Münster Nord") || namingOfNames(false, "Münster (Westf) Hafen").is("Münster Westf") {
		t.Error("a main station")
	}
}

// Nothing that resembles only what stands behind the comma is asked back,
// unless it is a town the thing could lie in.
func TestOnlyWhatResemblesThePartIsAskedBack(t *testing.T) {
	hamlet := row("e", "city", "England", 54.49, 8.88, 0, "geonames", 1)
	f := &fakeReads{cands: map[string][]GazetteerRow{"england": {hamlet}, "london england": {hamlet}}}
	r, err := resolveWith(f, "London, England", "de")
	if err != nil || r.Reason != "not_found" || len(r.Suggestions) != 0 {
		t.Errorf("%+v %v", r, err)
	}
}

// Every word a list tells a place of interest's kind by is known as one.
func TestEveryKindWordOfALabelIsKnown(t *testing.T) {
	for category, values := range poiValueWord {
		for value := range values {
			for _, lang := range []string{"de", "en"} {
				if w := poiCategoryWord(category, value, lang); !isPoiWord(w) {
					t.Errorf("%s=%s: %q", category, value, w)
				}
			}
		}
	}
	for _, w := range []string{"Ort", "place", "Geschäft", "shop"} {
		if !isPoiWord(w) {
			t.Error(w)
		}
	}
	if isPoiWord("Bayern") || isPoiWord("") {
		t.Error("a Land is no kind")
	}
}

// A word that only ends as a kind's does is none of the kind.
func TestAWordThatOnlyEndsLikeAKindIsNone(t *testing.T) {
	clinic := kindOf([]string{"augenklinik"})
	if clinic == nil || !slices.Contains(clinic.tags, tag{"amenity", "hospital"}) {
		t.Fatalf("%+v", clinic)
	}
	for _, w := range []string{"puppenklinik", "tierklinik", "handyklinik"} {
		if k := kindOf([]string{w}); k != nil && slices.Contains(k.tags, tag{"amenity", "hospital"}) {
			t.Errorf("%s: %+v", w, k)
		}
	}
}
