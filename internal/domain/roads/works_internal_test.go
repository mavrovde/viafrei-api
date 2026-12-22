package roads

import (
	"slices"
	"strings"
	"testing"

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
