package roads

import (
	"slices"
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

const madeUpNames = "# a remark\n\ncity\tclient\tpublic\tStadt Musterstadt\ncity\tcontractor\tcompany\tMuster Bau GmbH\nland\trequester\tcompany\tMusterwerke\nport\tresponsible\tpublic\tMusteramt\n"

// Only a whole name on the list, of its own source and in its own role, is
// answered; every other is counted, and an empty one is no name.
func TestOnlyAListedNameIsAnswered(t *testing.T) {
	req.Covers(t, "FR-ROAD-006", "SEC-030")
	list, err := readWorksNames(madeUpNames)
	if err != nil || len(list) != 4 {
		t.Fatalf("%d names, %v", len(list), err)
	}
	s := func(v string) *string { return &v }
	client := WorksParty{WorksClient, "Stadt Musterstadt", WorksPublic}
	firm := WorksParty{WorksContractor, "Muster Bau GmbH", WorksCompany}
	for name, c := range map[string]struct {
		family   string
		names    map[string]*string
		want     []WorksParty
		unlisted int
	}{
		"both, in the order of the roles": {"city", map[string]*string{"contractor": s("Muster Bau GmbH"), "client": s("Stadt Musterstadt")}, []WorksParty{client, firm}, 0},
		"runs of spaces":                  {"city", map[string]*string{"client": s("  Stadt   Musterstadt ")}, []WorksParty{client}, 0},
		"requester":                       {"land", map[string]*string{"requester": s("Musterwerke")}, []WorksParty{{WorksRequester, "Musterwerke", WorksCompany}}, 0},
		"responsible":                     {"port", map[string]*string{"responsible": s("Musteramt")}, []WorksParty{{WorksResponsible, "Musteramt", WorksPublic}}, 0},
		"one listed, one not":             {"city", map[string]*string{"client": s("Erika Mustermann"), "contractor": s("Muster Bau GmbH")}, []WorksParty{firm}, 1},
		"a listed name with more":         {"city", map[string]*string{"contractor": s("Muster Bau GmbH Frau Mustermann")}, nil, 1},
		"part of a listed name":           {"city", map[string]*string{"client": s("Musterstadt")}, nil, 1},
		"another case":                    {"city", map[string]*string{"client": s("STADT MUSTERSTADT")}, nil, 1},
		"another source":                  {"land", map[string]*string{"client": s("Stadt Musterstadt")}, nil, 1},
		"another role":                    {"city", map[string]*string{"contractor": s("Stadt Musterstadt")}, nil, 1},
		"none given":                      {"city", map[string]*string{"client": nil, "contractor": s(" ")}, nil, 0},
		"a role that is none":             {"city", map[string]*string{"owner": s("Stadt Musterstadt")}, nil, 0},
		"no names":                        {"city", nil, nil, 0},
	} {
		if got, n := worksPartiesOf(list, c.family, c.names); !slices.Equal(got, c.want) || n != c.unlisted {
			t.Errorf("%s: %v, %d not listed; want %v, %d", name, got, n, c.want, c.unlisted)
		}
	}
}

// The reviewed list itself: it reads, stands in order, and holds no word by
// which a name would be a person's or a mere category.
func TestTheReviewedNamesHoldNoPerson(t *testing.T) {
	var lines []string
	for l := range strings.SplitSeq(worksNamesFile, "\n") {
		if l != "" && !strings.HasPrefix(l, "#") {
			lines = append(lines, l)
		}
	}
	if len(lines) == 0 || !slices.IsSorted(lines) {
		t.Errorf("%d names, in order: %v", len(lines), slices.IsSorted(lines))
	}
	persons := []string{"herr", "herrn", "frau", "familie", "eigentümer", "e.k.", "e.k", "ek", "gbr", "egbr", "inh.", "inhaber"}
	for k := range worksNames {
		words := strings.FieldsFunc(strings.ToLower(k.name), func(r rune) bool { return strings.ContainsRune(" ,;/()", r) })
		for _, w := range words {
			if strings.HasPrefix(w, "privat") || slices.Contains(persons, w) {
				t.Errorf("a name of %s, %s holds the word %q", k.family, k.role, w)
			}
		}
	}
	listed, other := "Stadt Dortmund", "Erika Mustermann"
	if got, n := WorksParties("dortmund_baustellen", map[string]*string{"client": &listed, "contractor": &other}); len(got) != 1 || got[0].Kind != WorksPublic || n != 1 {
		t.Errorf("a listed name: %v, %d", got, n)
	}
}

// A line that is no name fails by its number, and never repeats its text.
func TestABrokenLineOfTheNamesFailsByItsNumber(t *testing.T) {
	const ok = "city\tclient\tpublic\tStadt Musterstadt"
	for name, line := range map[string]string{
		"three parts": "city\tclient\tStadt X", "no source": "\tclient\tpublic\tStadt X", "no name": "city\tclient\tpublic\t",
		"two spaces": "city\tclient\tpublic\tStadt  X", "an unknown role": "city\towner\tpublic\tStadt X",
		"an unknown kind": "city\tclient\tperson\tStadt X", "twice": ok,
	} {
		_, err := readWorksNames(ok + "\n" + line)
		if err == nil || !strings.Contains(err.Error(), "line 2 ") || strings.Contains(err.Error(), "Stadt") {
			t.Errorf("%s: %v", name, err)
		}
	}
	defer func() {
		if recover() == nil {
			t.Error("a broken list starts the service")
		}
	}()
	mustWorksNames("x")
}

// The place is the publisher's, the house number with it, up to a party's name
// or a contact.
func TestThePlaceEndsBeforeAPartysName(t *testing.T) {
	req.Covers(t, "FR-ROAD-006")
	for _, c := range []struct {
		place, want string
	}{
		{"Musterstraße 12-14", "Musterstraße 12-14"},
		{" Musterweg  zwischen A und B ", "Musterweg zwischen A und B"},
		{"Musterweg. Auftraggeber: Erika Mustermann", "Musterweg."},
		{"Auftraggeber: Erika Mustermann", ""},
		{"Musterweg 3, Bauherr Erika Mustermann", "Musterweg 3"},
		{"Musterweg (Firma Muster)", "Musterweg"},
		{"Musterweg - Fa. Muster", "Musterweg"},
		{"Musterweg; Verursacher: Mustermann", "Musterweg"},
		{"Musterweg verantwortlich: Mustermann", "Musterweg"},
		{"Musterweg, Ansprechpartnerin Mustermann", "Musterweg"},
		{"Musterweg Auftraggeberin Mustermann", "Musterweg"},
		{"Musterweg Tel. 000 111", "Musterweg"},
		{"Musterweg, Tel 000 111", "Musterweg"},
		{"Musterweg, Telefon: 000 111", "Musterweg"},
		{"Musterweg, 030/23125 000", "Musterweg"},
		{"Musterweg, (030) 23 12 50 00", "Musterweg"},
		{"Musterweg, +49 (30) 23125-000", "Musterweg"},
		{"Musterweg, 0049 30 23125000", "Musterweg"},
		{"Musterweg, 01067 100-104, 030 23125000", "Musterweg, 01067 100-104"},
		{"01067 Musterstadt 100 - 104", "01067 Musterstadt 100 - 104"},
		{"01067 100 - 104", "01067 100 - 104"},
		{"Musterweg 1000-1200, Bauabschnitt 0100 bis 0200", "Musterweg 1000-1200, Bauabschnitt 0100 bis 0200"},
		{"Musterweg, Fa.Muster", "Musterweg"},
		{"Alfa. Musterweg", "Alfa. Musterweg"},
		{"Musterweg, muster@example.org", "Musterweg"},
		{"Musterweg, www.example.org", "Musterweg"},
		{"Telgter Straße, Firmastraße, Bauherrenweg", "Telgter Straße, Firmastraße, Bauherrenweg"},
		{"00000 Musterstadt, Musterweg 100-104", "00000 Musterstadt, Musterweg 100-104"},
		{"Musterweg Auftragnehmer Mustermann", "Musterweg"},
		{"Musterweg, Auftragnehmerin: Mustermann", "Musterweg"},
		{"Musterweg, Unternehmer Mustermann", "Musterweg"},
		{"Musterweg, Bauleitung Mustermann", "Musterweg"},
		{"Musterweg, Bauleiterin Mustermann", "Musterweg"},
		{"Musterweg, ausführender: Mustermann", "Musterweg"},
		{"Musterweg, Ausführende Mustermann", "Musterweg"},
		{"Musterweg, Inhaberin Mustermann", "Musterweg"},
		{"Musterweg, Inhaber Mustermann", "Musterweg"},
		{"Musterweg, Kontakt Mustermann", "Musterweg"},
		{"Musterweg, Kontakte: Mustermann", "Musterweg"},
		{"Musterweg, 030.23125000", "Musterweg"},
		{"Musterweg, 0151.23.12.50.00", "Musterweg"},
		{"Musterweg, +49.30.23125000", "Musterweg"},
		{"Musterweg, +49 (0)30 23125000", "Musterweg"},
		{"Musterweg, +49(0)151 23125000", "Musterweg"},
		{"Musterweg, +49 (0) 30.23125000", "Musterweg"},
		{"Musterweg, 0049 (0)30 23125000", "Musterweg"},
		{"Musterweg, Kontaktperson Mustermann", "Musterweg"},
		{"Musterweg, Ansprechperson: Mustermann", "Musterweg"},
		{"Musterweg, Ansprechpersonen Mustermann", "Musterweg"},
		{"Musterweg, Eigentümer Mustermann", "Musterweg"},
		{"Musterweg, Eigentümerin Mustermann", "Musterweg"},
		{"Musterweg, Grundstückseigentümer Mustermann", "Musterweg"},
		{"Musterweg, Grundstücks-Eigentümerin Mustermann", "Musterweg"},
		{"Musterweg, Eigentu\u0308mer Mustermann", "Musterweg"},
		{"Musterweg, Antragsteller Mustermann", "Musterweg"},
		{"Musterweg, Antragstellerin: Mustermann", "Musterweg"},
		{"Musterweg, Bauherrschaft Mustermann", "Musterweg"},
		{"Musterweg, Baufirma Mustermann", "Musterweg"},
		{"Musterweg, Baufirmen Mustermann", "Musterweg"},
		{"Musterweg, Fa Mustermann", "Musterweg"},
		{"Musterweg, Herr Mustermann", "Musterweg"},
		{"Musterweg, Herrn Mustermann", "Musterweg"},
		{"Musterweg, Frau Mustermann", "Musterweg"},
		{"Musterweg, Familie Mustermann", "Musterweg"},
		{"Musterweg, c/o Mustermann", "Musterweg"},
		{"Musterweg, Bauherr-Mustermann", "Musterweg"},
		{"Musterweg, Bauleiter-in Mustermann", "Musterweg"},
		{"Musterweg, 01067 01.12.26-05.12.26", "Musterweg, 01067 01.12.26-05.12.26"},
		{"Musterweg, 01067 01.12.26, Tor 2", "Musterweg, 01067 01.12.26, Tor 2"},
		{"Musterweg, 01067 23.12.25.00", "Musterweg"},
		{"Kontaktschleife Bauherrenweg, Eigentümerweg, Frauenplan, Herrenstraße, Familienbad, Fabrikweg, Frau-Muster-Weg, Telefon-Leitung", "Kontaktschleife Bauherrenweg, Eigentümerweg, Frauenplan, Herrenstraße, Familienbad, Fabrikweg, Frau-Muster-Weg, Telefon-Leitung"},
		{"Musterweg, Inh. Mustermann", "Musterweg"},
		{"Musterweg, Fam. Mustermann", "Musterweg"},
		{"Musterweg, Hr. Mustermann", "Musterweg"},
		{"Musterweg, Hrn. Mustermann", "Musterweg"},
		{"Musterweg, Fr. Mustermann", "Musterweg"},
		{"Musterweg, Fr.Mustermann", "Musterweg"},
		{"Musterweg, Fr. von Mustermann", "Musterweg"},
		{"Musterweg, Ansprechp. Mustermann", "Musterweg"},
		{"Musterweg, Bauherr\u00a0Mustermann", "Musterweg"},
		{"Musterweg, Fa.\u00a0Mustermann", "Musterweg"},
		{"Musterweg, Fr.\u202fMustermann", "Musterweg"},
		{"Musterweg, 030\u202f23\u00a012\u202f50\u00a000", "Musterweg"},
		{"Musterweg, Bauherr\u2011Mustermann", "Musterweg"},
		{"Musterweg, Bauleiter\u2010in Mustermann", "Musterweg"},
		{"Musterweg, Baustellen\u2011Hotline 1", "Musterweg"},
		{"Musterweg, Mo.-Fr. 7-17 Uhr", "Musterweg, Mo.-Fr. 7-17 Uhr"},
		{"Musterweg, Mo.-Fr. von 7 bis 17 Uhr", "Musterweg, Mo.-Fr. von 7 bis 17 Uhr"},
		{"Musterweg, Mo.\u2011Fr. Vollsperrung", "Musterweg, Mo.\u2011Fr. Vollsperrung"},
		{"Muster\u2011Platz, S\u2011Bahn\u00a0Halt, Bauherr Mustermann", "Muster\u2011Platz, S\u2011Bahn Halt"},
		{"Musterweg ab 01.12.2026", "Musterweg ab 01.12.2026"},
		{"Musterweg, 01067 01.12.2026", "Musterweg, 01067 01.12.2026"},
		{"Musterweg, 01067 01.12.2026-05.12.2026", "Musterweg, 01067 01.12.2026-05.12.2026"},
		{"Musterweg, 01067 01.12. - 05.12.2026", "Musterweg, 01067 01.12. - 05.12.2026"},
		{"Musterweg, 01067 01.12.2026, 030.23125000", "Musterweg, 01067 01.12.2026"},
		{" ", ""},
	} {
		got := WorksPlace(&c.place)
		if (got == nil) != (c.want == "") || got != nil && *got != c.want {
			t.Errorf("%q: %v, want %q", c.place, got, c.want)
		}
	}
	if got := WorksPlace(nil); got != nil {
		t.Errorf("no place: %q", *got)
	}
}

// A city roadwork is answered without a word that may name a person,
// whichever of its texts and whichever store holds it; the place of a work of
// the newer store leads its description; a text that names nobody stays byte
// for byte.
func TestAWorksTextsEndBeforeAPartysName(t *testing.T) {
	req.Covers(t, "FR-ROAD-006", "SEC-030")
	s := func(v string) *string { return &v }
	work := func(headline string, description *string) Situation {
		return Situation{ID: "roadworks:bochum-baustellen:1", Headline: headline, Description: description, Note: SituationNote{At: &geo.Point{}}}
	}
	for name, c := range map[string]struct {
		headline           string
		description, place *string
		wantHeadline       string
		wantDescription    *string
		wantPlace          *string
	}{
		"in the title":        {"Kanalbau, Bauherr Mustermann", s("Vollsperrung"), s("Musterweg 3"), "Kanalbau", s("Musterweg 3 · Vollsperrung"), s("Musterweg 3")},
		"in the description":  {"Kanalbau", s("Vollsperrung.\nBauleitung: Mustermann, 030.23125000"), s("Musterweg 3"), "Kanalbau", s("Musterweg 3 · Vollsperrung."), s("Musterweg 3")},
		"in the place":        {"Kanalbau", s("Vollsperrung"), s("Musterweg 3, Inhaber Mustermann"), "Kanalbau", s("Musterweg 3 · Vollsperrung"), s("Musterweg 3")},
		"nothing else in any": {"Firma Mustermann", s("Kontakt Mustermann"), s("Bauherr Mustermann"), "", nil, nil},
		"a web address stays": {"Kanalbau, www.example.org/kontakt", s("Mehr unter https://example.org/firma/030-23125000 zum Bau.\nweitere Sperrungen"), nil,
			"Kanalbau, www.example.org/kontakt", s("Mehr unter https://example.org/firma/030-23125000 zum Bau.\nweitere Sperrungen"), nil},
		"a party after a web address": {"Kanalbau", s("Mehr unter www.example.org, Bauherr Mustermann"), nil, "Kanalbau", s("Mehr unter www.example.org"), nil},
		"an e-mail address goes":      {"Kanalbau muster@example.org", s("Fragen an muster@example.org bis Mai"), nil, "Kanalbau", s("Fragen an bis Mai"), nil},
		"no description":              {"Kanalbau", nil, s("Musterweg 3"), "Kanalbau", s("Musterweg 3"), s("Musterweg 3")},
		"no place":                    {"Kanalbau", s("Vollsperrung"), nil, "Kanalbau", s("Vollsperrung"), nil},
		"names nobody, decomposed":    {"Gru\u0308nschnitt", s("Vollsperrung fu\u0308r Busse"), nil, "Gru\u0308nschnitt", s("Vollsperrung fu\u0308r Busse"), nil},
		"names nobody":                {"Kanalbau -Tagesbaustelle-", s("Vollsperrung\nab 01.12.2026 - "), s("Musterweg"), "Kanalbau -Tagesbaustelle-", s("Musterweg · Vollsperrung\nab 01.12.2026 - "), s("Musterweg")},
		"words that begin as a label": {"Baustelle Einfamilienhaus: Telefonnetz, Mobilfunkantenne", s("Stellplätze, Kontaktschleife, Unternehmerstraße, Bauleitplanung"), nil,
			"Baustelle Einfamilienhaus: Telefonnetz, Mobilfunkantenne", s("Stellplätze, Kontaktschleife, Unternehmerstraße, Bauleitplanung"), nil},
	} {
		v := work(c.headline, c.description)
		v.CleanCityWork(c.place)
		if v.Headline != c.wantHeadline || !samePtr(v.Description, c.wantDescription) || !samePtr(v.PlaceText, c.wantPlace) || !samePtr(v.Note.PlaceWords, c.wantPlace) {
			t.Errorf("%s: headline %q, description %v, place %v, place words %v", name, v.Headline, v.Description, v.PlaceText, v.Note.PlaceWords)
		}
	}
	// A work of the older stores has no point its note is read at: it is
	// cleaned too, its place in place alone. A traffic message stays as it is.
	old := Situation{ID: "roadworks:kiel_baustellen:1", Headline: "Kanalbau, Bauherr Mustermann", Description: s("Vollsperrung,\u00a0Kontakt\u202fMustermann")}
	old.CleanCityWork(s("Musterweg 3, Bauherr Mustermann"))
	if old.Headline != "Kanalbau" || *old.Description != "Vollsperrung" || *old.PlaceText != "Musterweg 3" || old.Note.PlaceWords != nil {
		t.Errorf("an older store's work: %+v", old)
	}
	message := Situation{ID: "message:1", Headline: "Firma", Description: s("Unfall, Kontakt"), Note: SituationNote{At: &geo.Point{}, PlaceWords: s("Musterkreuz")}}
	message.CleanCityWork(nil)
	if message.Headline != "Firma" || *message.Description != "Unfall, Kontakt" || *message.Note.PlaceWords != "Musterkreuz" || message.PlaceText != nil {
		t.Errorf("a traffic message: %+v", message)
	}
}

func samePtr(a, b *string) bool { return a == nil && b == nil || a != nil && b != nil && *a == *b }
