// Package germany holds what is fixed about Germany's names: the sixteen
// Länder, and what other languages call its towns. It is the one place either
// is written down; every other form of them is made from it.
package germany

import "strings"

// Land is one of the sixteen Länder: its two-digit official key, its ISO
// 3166-2 code without DE, its German and its English name, the slug its page
// is addressed by, and its names besides, as other languages have them.
type Land struct {
	Key, ISO, Name, NameEn, Slug string
	Others                       []string
}

// Laender are the sixteen, by key: 01 Schleswig-Holstein to 16 Thüringen.
var Laender = []Land{
	{"01", "sh", "Schleswig-Holstein", "Schleswig-Holstein", "schleswig-holstein", nil},
	{"02", "hh", "Hamburg", "Hamburg", "hamburg", []string{"Hambourg"}},
	{"03", "ni", "Niedersachsen", "Lower Saxony", "niedersachsen", []string{"Basse-Saxe"}},
	{"04", "hb", "Bremen", "Bremen", "bremen", []string{"Brême"}},
	{"05", "nw", "Nordrhein-Westfalen", "North Rhine-Westphalia", "nordrhein-westfalen", []string{"Rhénanie-du-Nord-Westphalie"}},
	{"06", "he", "Hessen", "Hesse", "hessen", nil},
	{"07", "rp", "Rheinland-Pfalz", "Rhineland-Palatinate", "rheinland-pfalz", []string{"Rhénanie-Palatinat"}},
	{"08", "bw", "Baden-Württemberg", "Baden-Württemberg", "baden-wuerttemberg", []string{"Bade-Wurtemberg"}},
	{"09", "by", "Bayern", "Bavaria", "bayern", []string{"Bavière"}},
	{"10", "sl", "Saarland", "Saarland", "saarland", []string{"Sarre"}},
	{"11", "be", "Berlin", "Berlin", "berlin", nil},
	{"12", "bb", "Brandenburg", "Brandenburg", "brandenburg", []string{"Brandebourg"}},
	{"13", "mv", "Mecklenburg-Vorpommern", "Mecklenburg-Western Pomerania", "mecklenburg-vorpommern", []string{"Mecklenburg-West Pomerania", "Mecklembourg-Poméranie-Occidentale"}},
	{"14", "sn", "Sachsen", "Saxony", "sachsen", []string{"Saxe"}},
	{"15", "st", "Sachsen-Anhalt", "Saxony-Anhalt", "sachsen-anhalt", []string{"Saxe-Anhalt"}},
	{"16", "th", "Thüringen", "Thuringia", "thueringen", []string{"Thuringe"}},
}

// LandOf is the Land that is says is meant; false for none.
func LandOf(is func(Land) bool) (Land, bool) {
	for _, l := range Laender {
		if is(l) {
			return l, true
		}
	}
	return Land{}, false
}

// Town is a town with its names in other languages.
type Town struct {
	Name   string
	Others []string
}

// Towns are the towns another language has a name of its own for. The
// gazetteer holds one English name a place, and neither the French nor the
// older ones here.
var Towns = []Town{
	{"Hamburg", []string{"Hambourg"}},
	{"München", []string{"Munich"}},
	{"Köln", []string{"Cologne"}},
	{"Frankfurt am Main", []string{"Frankfurt on the Main", "Francfort", "Francfort-sur-le-Main", "Frankfort"}},
	{"Bremen", []string{"Brême"}},
	{"Dresden", []string{"Dresde"}},
	{"Hannover", []string{"Hanover", "Hanovre"}},
	{"Nürnberg", []string{"Nuremberg"}},
	{"Augsburg", []string{"Augsbourg"}},
	{"Aachen", []string{"Aix-la-Chapelle"}},
	{"Braunschweig", []string{"Brunswick"}},
	{"Magdeburg", []string{"Magdebourg"}},
	{"Freiburg im Breisgau", []string{"Fribourg-en-Brisgau"}},
	{"Mainz", []string{"Mayence"}},
	{"Lübeck", []string{"Lubeck"}},
	{"Saarbrücken", []string{"Sarrebruck"}},
	{"Oldenburg (Oldb)", []string{"Oldenbourg"}},
	{"Regensburg", []string{"Ratisbon", "Ratisbonne"}},
	{"Würzburg", []string{"Wurtzbourg"}},
	{"Göttingen", []string{"Gœttingue"}},
	{"Koblenz", []string{"Coblenz", "Coblence"}},
	{"Jena", []string{"Iéna"}},
	{"Trier", []string{"Treves", "Trèves"}},
}

// wordInGerman are the names of Towns that are one word, in lower case, with
// the first word of the German one (Frankfurt of Frankfurt am Main), which is
// what a register writes beside "Hbf".
var wordInGerman = func() map[string]string {
	out := map[string]string{}
	for _, t := range Towns {
		first, _, _ := strings.Cut(strings.ToLower(t.Name), " ")
		for _, o := range t.Others {
			if !strings.ContainsAny(o, " -") {
				out[strings.ToLower(o)] = first
			}
		}
	}
	return out
}()

// InGerman is the German form of a word that is a town's name in another
// language, in lower case; the word itself for any other.
func InGerman(word string) string {
	if german, ok := wordInGerman[strings.ToLower(word)]; ok {
		return german
	}
	return word
}
