package places

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"golang.org/x/text/language"
	"golang.org/x/text/language/display"
)

// gazetteerReads answer the candidate read over every row they hold, scored
// by shared letter triples as the database scores a name: whatever resembles
// the text is found, which is how a text that names nothing here once was
// answered with a place it resembles.
type gazetteerReads struct {
	*fakeReads
	rows []GazetteerRow
}

// triplesOf keeps the letter triples of a name: a test asks the same rows
// thousands of times.
var triplesOf sync.Map

func triples(s string) map[string]bool {
	if held, ok := triplesOf.Load(s); ok {
		return held.(map[string]bool)
	}
	out := map[string]bool{}
	for _, w := range strings.Fields(s) {
		r := []rune("  " + w + " ")
		for i := 0; i+3 <= len(r); i++ {
			out[string(r[i:i+3])] = true
		}
	}
	triplesOf.Store(s, out)
	return out
}

func likeness(a, b string) float64 {
	x, y := triples(a), triples(b)
	both := 0
	for t := range x {
		if y[t] {
			both++
		}
	}
	return float64(both) / float64(max(len(x)+len(y)-both, 1))
}

func (g gazetteerReads) CandidateRows(_ context.Context, c CandidateRead) ([]GazetteerRow, error) {
	var out []GazetteerRow
	for _, r := range g.rows {
		if c.OnlyKind != nil && *c.OnlyKind != r.Kind || c.OnlySource != nil && *c.OnlySource != r.SourceID {
			continue
		}
		r.Score = max(likeness(c.Folded, r.NameNorm), likeness(c.Expanded, r.NameNorm)-c.Penalty)
		if r.NameEn != nil {
			r.Score = max(r.Score, likeness(c.Folded, normalizeName(*r.NameEn)))
		}
		if r.Score > 0.3 {
			out = append(out, r)
		}
	}
	slices.SortStableFunc(out, func(a, b GazetteerRow) int { return cmp.Compare(b.Score, a.Score) })
	return out[:min(len(out), c.Limit)], nil
}

// syllables make town names by the hundred, in no register anywhere.
func madeNames(heads, tails []string) []string {
	var out []string
	for _, h := range heads {
		for _, t := range tails {
			out = append(out, h+t)
		}
	}
	return out
}

func madeGazetteer(t *testing.T) gazetteerReads {
	t.Helper()
	g := gazetteerReads{fakeReads: &fakeReads{loaded: map[string]bool{"gazetteer": true}}}
	add := func(name string, en string) {
		i := len(g.rows)
		r := withAdmin(row(fmt.Sprint("m", i), "city", name, 47.5+float64(i%60)*0.11, 6+float64(i/60)*0.31, 500+i, "bkg_gvisys", 0), fmt.Sprintf("%02d%06d", 1+i%16, 100001+i))
		if en != "" {
			r = withEn(r, en)
		}
		g.rows = append(g.rows, r)
	}
	for _, n := range madeNames([]string{"Wien", "Paris", "Mül", "Groß", "Ober", "Lond", "Zür", "Prag", "Rom", "Brüs", "Köls", "Öd"},
		[]string{"hausen", "dorf", "bach", "feld", "ingen", "ow", "stedt", "au"}) {
		add(n, "")
	}
	add("Rom", "")
	add("Bad Homsen", "")
	add("Frankweil am Main", "")
	add("Mönchlingen", "Monkton")
	return g
}

// Every name the gazetteer holds is answered with a bearer of that name, in
// each spelling its fold takes.
func TestEveryNameOfTheGazetteerIsAnsweredWithItsBearer(t *testing.T) {
	g := madeGazetteer(t)
	spelled := strings.NewReplacer("ü", "ue", "ö", "oe", "ä", "ae", "ß", "ss")
	for _, r := range g.rows {
		texts := []string{r.Name, strings.ToUpper(r.Name), spelled.Replace(r.Name), r.Name + ", Deutschland", r.Name + " Germany"}
		if r.NameEn != nil {
			texts = append(texts, *r.NameEn)
		}
		for _, q := range texts {
			got, err := Resolve(context.Background(), g, q, "de")
			if err != nil || got.Kind != ResolvedPoint || got.Label != r.Name || len(got.Suggestions) != 0 {
				t.Errorf("%q: %+v %v, want %s", q, got, err, r.Name)
				continue
			}
			land, _ := LandOf(*r.AdminCode)
			if got.LandName == nil || *got.LandName != land.Name {
				t.Errorf("%q: Land %v, want %s", q, got.LandName, land.Name)
			}
		}
	}
	for q, want := range map[string]string{"Homsen": "Bad Homsen", "Frankweil": "Frankweil am Main", "Frankweil Main": "Frankweil am Main"} {
		if got, err := Resolve(context.Background(), g, q, "de"); err != nil || got.Label != want {
			t.Errorf("%q: %+v %v, want %s", q, got, err, want)
		}
	}
}

// A text that is no name of a place here is never answered with a place,
// however near a name comes: the near ones are suggestions.
func TestATextThatNamesNothingHereIsNoPlace(t *testing.T) {
	g := madeGazetteer(t)
	texts := madeNames([]string{"Wiens", "Parisi", "Müll", "Grob", "Obers", "London", "Zürch", "Prags", "Romm", "Quast"},
		[]string{"", "haus", "dorfer", "bacher", "ingens", "statt", "berg", "um"})
	for i, r := range g.rows {
		if cut := []rune(r.Name); len(cut) > 6 && i%3 == 0 {
			texts = append(texts, string(cut[:len(cut)-2]), string(cut[1:]))
		}
	}
	names := make([]rowNaming, len(g.rows))
	for i, r := range g.rows {
		names[i] = namingOf(r)
	}
	suggested, asked := 0, 0
	for _, q := range texts {
		if slices.ContainsFunc(names, func(n rowNaming) bool { return n.is(q) }) {
			continue
		}
		asked++
		got, err := Resolve(context.Background(), g, q, "de")
		if err != nil || got.Kind != ResolvedNone || got.Reason != "not_found" || got.Query != q || got.Label != "" {
			t.Errorf("%q: %+v %v", q, got, err)
		}
		if len(got.Suggestions) > 0 {
			suggested++
			if !slices.Equal(got.SourceIDs, []string{"bkg_gvisys"}) {
				t.Errorf("%q: suggestions credited to %v", q, got.SourceIDs)
			}
		}
	}
	if asked < 120 || suggested < 50 {
		t.Errorf("%d texts asked, %d with suggestions", asked, suggested)
	}
}

// countriesIn are the names of every country in a language, by its region.
func countriesIn(l language.Tag) map[language.Region]string {
	out := map[language.Region]string{}
	for a := 'A'; a <= 'Z'; a++ {
		for b := 'A'; b <= 'Z'; b++ {
			r, err := language.ParseRegion(string([]rune{a, b}))
			if err == nil && r.IsCountry() && r.Canonicalize() == r {
				if n := display.Regions(l).Name(r); n != "" {
					out[r] = n
				}
			}
		}
	}
	return out
}

// Anything beside the name of another country, in any language of the
// interface, is outside Germany and asks nothing of storage; beside
// Germany's name it is the German place.
func TestAPlaceBesideACountryIsInThatCountry(t *testing.T) {
	g := madeGazetteer(t)
	kindOfPlace := []string{"island", "insel"}
	for _, l := range nameLanguages {
		names := countriesIn(l)
		if len(names) < 200 {
			t.Fatalf("%v: %d countries", l, len(names))
		}
		for r, country := range names {
			if slices.Contains(kindOfPlace, normalizeName(country)) {
				continue
			}
			for _, q := range []string{"Rom, " + country, "Rom (" + country + ")", "Irgendwo Dort, " + strings.ToUpper(country) + "."} {
				if strings.Contains(country, "(") && strings.HasPrefix(q, "Rom (") {
					continue
				}
				g.asked = nil
				got, err := Resolve(context.Background(), g, q, "de")
				if err != nil {
					t.Fatal(err)
				}
				if r != language.MustParseRegion("DE") {
					if got.Kind != ResolvedNone || got.Reason != "outside_germany" || len(got.Suggestions) != 0 || len(g.asked) != 0 {
						t.Errorf("%v %q: %+v (asked %v)", l, q, got, g.asked)
					}
				} else if strings.HasPrefix(q, "Rom") && (got.Label != "Rom" || got.Kind != ResolvedPoint) {
					t.Errorf("%v %q: %+v", l, q, got)
				}
			}
		}
	}
}

// With no mark between them the text is read as a German name first: a name
// that ends in a country's stays a place, and only what names nothing here
// is abroad.
func TestACountryBehindASpaceOrAloneIsAskedLast(t *testing.T) {
	g := madeGazetteer(t)
	g.rows = append(g.rows, withAdmin(row("n", "city", "Neu Norwegen", 54, 10, 300, "bkg_gvisys", 0), "01055099"))
	for q, want := range map[string]string{
		"Wien Österreich": "outside_germany", "Paris France": "outside_germany", "Österreich": "outside_germany", "the Netherlands": "outside_germany",
		"Wien": "not_found", "Paris": "not_found", "Deutschland": "not_found",
	} {
		got, err := Resolve(context.Background(), g, q, "de")
		if err != nil || got.Kind != ResolvedNone || got.Reason != want {
			t.Errorf("%q: %+v %v, want %s", q, got, err, want)
		}
	}
	if got, err := Resolve(context.Background(), g, "Neu Norwegen", "de"); err != nil || got.Label != "Neu Norwegen" {
		t.Errorf("a German name: %+v %v", got, err)
	}
	if got, err := Resolve(context.Background(), g, "Rom BRD", "de"); err != nil || got.Label != "Rom" {
		t.Errorf("the short form: %+v %v", got, err)
	}
}

// A town says where it lies, so one named like a better-known place is told
// from it.
func TestATownSaysItsLandAndKreis(t *testing.T) {
	rom := func(code string) *fakeReads {
		return &fakeReads{cands: map[string][]GazetteerRow{"rom": {withAdmin(row("r", "city", "Rom", 53.4, 12, 792, "bkg_gvisys", 1), code)}},
			kreise: map[string]string{"13076": "Ludwigslust-Parchim"}}
	}
	for _, c := range []struct{ code, lang, land, kreis, family string }{
		{"13076120", "de", "Mecklenburg-Vorpommern", "Kreis Ludwigslust-Parchim", KreisFamily},
		{"13076120", "en", "Mecklenburg-Western Pomerania", "Kreis Ludwigslust-Parchim", KreisFamily},
		{"13099120", "de", "Mecklenburg-Vorpommern", "", ""},
		{"13003000", "de", "Mecklenburg-Vorpommern", "kreisfreie Stadt", ""},
	} {
		r, err := resolveWith(rom(c.code), "Rom", c.lang)
		if err != nil || r.LandName == nil || *r.LandName != c.land || r.KreisFamily != c.family {
			t.Fatalf("%+v: %+v %v", c, r, err)
		}
		if got := r.Kreis; c.kreis == "" && got != nil || c.kreis != "" && (got == nil || *got != c.kreis) {
			t.Errorf("%+v: Kreis %v", c, got)
		}
	}
	f := rom("13076120")
	f.fail = map[string]bool{"kreise": true}
	if _, err := resolveWith(f, "Rom", "de"); err == nil {
		t.Error("the Kreis read failing: no error")
	}
}

// Several places alike are listed beside the ambiguity, with their credits.
func TestAnAmbiguousTextListsItsBearers(t *testing.T) {
	f := &fakeReads{cands: map[string][]GazetteerRow{"neudorf": {
		withAdmin(row("a", "city", "Neudorf", 48, 9, 900, "bkg_gvisys", 1), "08111001"),
		withAdmin(row("b", "city", "Neudorf", 53, 12, 800, "bkg_gvisys", 1), "13076001")}}}
	r, err := resolveWith(f, "Neudorf", "de")
	if err != nil || r.Kind != ResolvedCandidates || len(r.Suggestions) != 2 || !slices.Equal(r.SourceIDs, []string{"bkg_gvisys"}) {
		t.Fatalf("%+v %v", r, err)
	}
}

// The search marks a row by the rule the resolver answers by.
func TestASearchRowBearsTheNameOrIsOnlySimilar(t *testing.T) {
	town := func(name, key string) Place { return Place{Name: name, Kind: "municipality", OfficialKey: &key} }
	stop := func(name string) Place { return Place{Name: name, Kind: "station_area"} }
	junction := func(name string) Place { return Place{Name: name, Kind: KindJunction} }
	en, code := "Munich", "10115"
	for _, c := range []struct {
		p    Place
		q    string
		want bool
	}{
		{town("Wienhausen", "03351024"), "Wien", false},
		{town("Köln", "05315000"), "koeln", true},
		{Place{Name: "München", NameEn: &en, Kind: "municipality"}, "munich", true},
		{town("Frankfurt am Main", "06412000"), "Frankfurt", true},
		{town("Bad Homburg v.d. Höhe", "06434001"), "Homburg", true},
		{town("Bad Homburg v.d. Höhe", "0643"), "Homburg", false},
		{stop("Frankfurt am Main"), "Frankfurt", false},
		{stop("Berlin Hauptbahnhof"), "Berlin Hbf", true},
		{stop("Berlin Hbf (tief)"), "Berlin Hbf", true},
		{stop("Berlin Hbf Nord"), "Berlin Hbf", false},
		{junction("AK Hilden (A3)"), "Kreuz Hilden", true},
		{junction("AK Hilden (A3)"), "Hilden A3", true},
		{junction("AK Hilden (A3)"), "Kreuz Hilden (A46)", false},
		{junction("AK Hilden-Ost (A3)"), "AK Hilden", false},
		{junction("--"), "??", false},
		{Place{Name: "A7", Kind: KindMotorway}, "Autobahn 7", true},
		{Place{Name: "Berlin", Kind: KindPostcode, Postcode: &code}, "10115 Berlin", true},
	} {
		if got := c.p.NamedBy(Query{Text: c.q}); got != c.want {
			t.Errorf("%q for %q: %t", c.p.Name, c.q, got)
		}
	}
	if !town("Mitte", "11000000").NamedBy(Query{GeonameID: 1}) {
		t.Error("a district asked by its id")
	}
}

// Every name of the synthetic world's gazetteer rows bears itself.
func TestEveryNameOfTheWorldBearsItself(t *testing.T) {
	w, n, seen, read := loadWorld(t), 0, map[string]bool{}, map[string]bool{}
	for key, raw := range w.Reads {
		if !strings.HasPrefix(key, "CandidateRows|") || read[string(raw)] {
			continue
		}
		read[string(raw)] = true // many texts are answered with the same rows
		var rows []GazetteerRow
		if err := json.Unmarshal(raw, &rows); err != nil {
			t.Fatal(err)
		}
		for _, r := range rows {
			if seen[r.ID] {
				continue
			}
			seen[r.ID] = true
			n++
			if named := namingOf(r); !named.is(r.Name) || r.NameEn != nil && *r.NameEn != "" && !named.is(*r.NameEn) || named.is("Xqu"+r.Name) {
				t.Fatalf("%+v", r)
			}
		}
	}
	if n < 100 {
		t.Fatalf("%d rows", n)
	}
}

// What a text asks of a town is judged by the kind asked for, by the part of
// the text that is not the town, or by all of it; found by a name alone, by
// that name.
func TestAThingIsWhatWasAskedByItsNameOrItsKind(t *testing.T) {
	hit := PoiHit{Name: new("Löwen Drogerie"), Tier: categoryTier}
	r := poiAnswer(hit, "Löwen Drogerie")
	if r.ofPoiPart("Apotheke", "Apotheke, Rostock", hit).similar {
		t.Error("one of the kind asked for")
	}
	hit.Tier--
	if !r.ofPoiPart("Apotheke", "Apotheke, Rostock", hit).similar || !r.ofPoiPart("Drogerie", "Drogerie, Rostock", hit).similar || r.ofPoiPart("X", "Löwen Drogerie", hit).similar {
		t.Error("by its name")
	}
	if !r.ofPoiName("Drogerie").similar || r.ofPoiName("löwen drogerie").similar {
		t.Error("found by a name")
	}
	castle := poiAnswer(PoiHit{Name: new("Burg Eltz")}, "Burg Eltz")
	if castle.ofPoiName("Schloss Eltz").similar || r.isPartOf("--") {
		t.Error("a castle is a Schloss or a Burg; no word is no part")
	}
	if s := r.suggested("de"); len(s) != 1 || s[0].Kind != "poi" {
		t.Errorf("%+v", s)
	}
	brand := "Aral;Bistro"
	if n := poiNaming(PoiHit{Name: new("Tankstelle Nord"), Brand: &brand}); !n.is("Aral") || n.is("Shell") {
		t.Error("a brand is a name")
	}
}

// An answer names the places of interest it gives by their keys: the point and
// the suggestions; a town, and an id that is no key, have none.
func TestPoiKeysOfAnAnswer(t *testing.T) {
	r := poiAnswer(PoiHit{ID: "7", Name: new("Mitte")}, "Mitte")
	r.Suggestions = append(r.suggested("de"), Option{Label: "Lindau"}, Option{Label: "Nord", PoiKey: 9})
	if got := r.PoiKeys(); !slices.Equal(got, []int64{7, 7, 9}) {
		t.Errorf("keys %v", got)
	}
	r.Kind = ResolvedNone
	if got := r.PoiKeys(); !slices.Equal(got, []int64{7, 9}) {
		t.Errorf("keys of suggestions %v", got)
	}
	if k := (PoiHit{ID: "node/1"}).Key(); k != 0 {
		t.Errorf("no key: %d", k)
	}
}
