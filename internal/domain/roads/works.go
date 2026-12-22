package roads

import (
	_ "embed" // the reviewed names
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// WorksRole is what a city roadwork's publisher names a party as.
type WorksRole string

// The roles: who commissions the works, who carries them out, who answers
// for them, and at whose request they are done.
const (
	WorksClient      WorksRole = "client"
	WorksContractor  WorksRole = "contractor"
	WorksResponsible WorksRole = "responsible"
	WorksRequester   WorksRole = "requester"
)

// WorksRoles lists every role, in the order an answer states them.
var WorksRoles = []WorksRole{WorksClient, WorksContractor, WorksResponsible, WorksRequester}

// WorksKind is what a named party is.
type WorksKind string

// The kinds: an authority or another public body, and a company.
const (
	WorksPublic  WorksKind = "public"
	WorksCompany WorksKind = "company"
)

// WorksParty is a public body or a company a city roadwork names.
type WorksParty struct {
	Role WorksRole
	Name string
	Kind WorksKind
}

// worksParty is a name one source publishes in one role.
type worksParty struct {
	family string
	role   WorksRole
	name   string
}

// worksNamesFile are the names that may be answered. Its head states the
// rule and how to add one.
//
//go:embed works_names.tsv
var worksNamesFile string

var worksNames = mustWorksNames(worksNamesFile)

func mustWorksNames(file string) map[worksParty]WorksKind {
	names, err := readWorksNames(file)
	if err != nil {
		panic(err)
	}
	return names
}

// readWorksNames reads the reviewed names: a line each of the source family,
// the role, the kind and the whole name, between tabs; an empty line and one
// that starts with # say nothing. An error names the line, never its text.
func readWorksNames(file string) (map[worksParty]WorksKind, error) {
	names := map[worksParty]WorksKind{}
	for i, l := range strings.Split(file, "\n") {
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		f := strings.Split(l, "\t")
		if len(f) != 4 || f[0] == "" || f[3] == "" || f[3] != oneSpaced(f[3]) ||
			!slices.Contains(WorksRoles, WorksRole(f[1])) || (f[2] != string(WorksPublic) && f[2] != string(WorksCompany)) {
			return nil, fmt.Errorf("roads: line %d of the works names is not a family, a role, a kind and a name", i+1)
		}
		k := worksParty{f[0], WorksRole(f[1]), f[3]}
		if _, ok := names[k]; ok {
			return nil, fmt.Errorf("roads: line %d of the works names is there twice", i+1)
		}
		names[k] = WorksKind(f[2])
	}
	return names, nil
}

// oneSpaced is s with every run of white space one space and none at its ends.
func oneSpaced(s string) string { return strings.Join(strings.Fields(s), " ") }

// WorksParties are the parties of a city roadwork of family that may be
// answered, of the names it gives by role, in the order of WorksRoles: those
// whose whole name is on the reviewed list. The others may name a private
// person; unlisted is how many there are, all that is said of them.
func WorksParties(family string, names map[string]*string) (parties []WorksParty, unlisted int) {
	return worksPartiesOf(worksNames, family, names)
}

func worksPartiesOf(list map[worksParty]WorksKind, family string, names map[string]*string) (parties []WorksParty, unlisted int) {
	for _, role := range WorksRoles {
		v := names[string(role)]
		if v == nil || oneSpaced(*v) == "" {
			continue
		}
		name := oneSpaced(*v)
		kind, ok := list[worksParty{family, role, name}]
		if !ok {
			unlisted++
			continue
		}
		parties = append(parties, WorksParty{Role: role, Name: name, Kind: kind})
	}
	return parties, unlisted
}

var (
	// partyLabel is a word that names a client, a firm or a contact, whole and
	// with or without a colon: from it on, a text may name a private person. It
	// is wider than contactClauseCore, the platform's rule for a message's text,
	// which these words must not change.
	partyLabel = regexp.MustCompile(`(?i)(^|[^\pL\pN])(((Bauherr|Verursacher|Ansprechpartner|Auftraggeber|Auftragnehmer|Unternehmer|Bauleiter|Inhaber)(in|innen|n|en|s)?|` +
		`Bauleitung(en)?|Ausführend(e|er|en|es|em)?|Kontakt(e|en|s)?|Firma|Firmen|Verantwortlich(e|er|en)?|Tel|Telefon|Telefonnummer|Mobil|Handy)([^\pL\pN-]|$)|Fa\.\s*\pL)`)
	// telephone is a telephone number: a dialling prefix, then at least six
	// digits with or without separators between them. postcodeRange is what
	// looks like one and is a postcode before a range of house numbers; the
	// digits of a dotted date (dottedDate, its year of four digits or not
	// stated) are none of a number's.
	telephone     = regexp.MustCompile(`(^|[^\pL\pN])((\+|00)49[\s()/.–-]*[0-9]{2,5}|\(?0[1-9][0-9]{1,4}\)?)([\s/().–-]*[0-9]){6,}`)
	postcodeRange = regexp.MustCompile(`^[^0-9]?[0-9]{5}\s+[0-9]{1,3}\s*[–-]\s*[0-9]{1,3}$`)
	dottedDate    = regexp.MustCompile(`(^|[^0-9.])(0?[1-9]|[12][0-9]|3[01])\.(0?[1-9]|1[0-2])\.(20[0-9]{2}\b|\B)`)
	digit         = regexp.MustCompile(`[0-9]`)
)

// WorksPlace is a city roadwork's place as answered: its publisher's words,
// the house number with them, up to one that names a client, a firm or a
// contact (partyLabel, WithoutContactClauses), without an e-mail or web
// address; nil when none is left.
func WorksPlace(place *string) *string {
	if place == nil {
		return nil
	}
	p := oneSpaced(withoutParty(*place))
	if p == "" {
		return nil
	}
	return &p
}

// CleanCityWork words a listed situation's place from its publisher's
// (WorksPlace), and, for a work of the platform's newer store (one whose note
// is read, NoteTranslated), its headline and its description by the same rule:
// no word that may name a private person is answered or sent to be translated.
// The street such a work's title does not name leads its description, and is a
// name in its note, never translated.
func (s *Situation) CleanCityWork(place *string) {
	s.PlaceText = WorksPlace(place)
	if !strings.HasPrefix(s.ID, cityWorksEvent) || s.Note.At == nil {
		return
	}
	s.Note.PlaceWords = s.PlaceText
	s.Headline = unnamed(s.Headline)
	var words []string
	if s.PlaceText != nil {
		words = append(words, *s.PlaceText)
	}
	if s.Description != nil {
		if d := unnamed(*s.Description); d != "" {
			words = append(words, d)
		}
	}
	s.Description = nil
	if len(words) > 0 {
		d := strings.Join(words, " · ")
		s.Description = &d
	}
}

// unnamed is withoutParty of a text of several sentences: one that names
// nobody stays as published, its line breaks and its last dash with it.
func unnamed(text string) string {
	cut := withoutParty(text)
	if cut == jsTrim(contactTrailing.ReplaceAllString(collapse(text), "")) {
		return text
	}
	return cut
}

// withoutParty is text up to the first word that names a client, a firm or a
// contact, or a telephone number, without an e-mail or web address.
func withoutParty(text string) string {
	if at := partyLabel.FindStringIndex(text); at != nil {
		text = text[:at[0]]
	}
	undated := dottedDate.ReplaceAllStringFunc(text, func(d string) string { return digit.ReplaceAllString(d, "x") })
	for _, at := range telephone.FindAllStringIndex(undated, -1) {
		if !postcodeRange.MatchString(text[at[0]:at[1]]) {
			text = text[:at[0]]
			break
		}
	}
	return WithoutContactClauses(text)
}
