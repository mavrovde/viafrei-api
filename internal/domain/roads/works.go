package roads

import (
	_ "embed" // the reviewed names
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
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

// worksParty is a name published in one role.
type worksParty struct {
	role WorksRole
	name string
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

// readWorksNames reads the reviewed names: a line each of the role, the kind and the whole name, between tabs; an empty line and one
// that starts with # say nothing. An error names the line, never its text.
func readWorksNames(file string) (map[worksParty]WorksKind, error) {
	names := map[worksParty]WorksKind{}
	for i, l := range strings.Split(file, "\n") {
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		f := strings.Split(l, "\t")
		if len(f) != 3 || f[2] == "" || f[2] != oneSpaced(f[2]) ||
			!slices.Contains(WorksRoles, WorksRole(f[0])) || (f[1] != string(WorksPublic) && f[1] != string(WorksCompany)) {
			return nil, fmt.Errorf("roads: line %d of the works names is not a role, a kind and a name", i+1)
		}
		k := worksParty{WorksRole(f[0]), f[2]}
		if _, ok := names[k]; ok {
			return nil, fmt.Errorf("roads: line %d of the works names is there twice", i+1)
		}
		names[k] = WorksKind(f[1])
	}
	return names, nil
}

// oneSpaced is s with every run of white space one space and none at its ends.
func oneSpaced(s string) string { return strings.Join(strings.Fields(s), " ") }

// WorksParties are the parties of a city roadwork that may be
// answered, of the names it gives by role, in the order of WorksRoles: those
// whose whole name is on the reviewed list. The others may name a private
// person; unlisted is how many there are, all that is said of them.
func WorksParties(names map[string]*string) (parties []WorksParty, unlisted int) {
	return worksPartiesOf(worksNames, names)
}

func worksPartiesOf(list map[worksParty]WorksKind, names map[string]*string) (parties []WorksParty, unlisted int) {
	for _, role := range WorksRoles {
		v := names[string(role)]
		if v == nil || oneSpaced(*v) == "" {
			continue
		}
		name := oneSpaced(*v)
		kind, ok := list[worksParty{role, name}]
		if !ok {
			unlisted++
			continue
		}
		parties = append(parties, WorksParty{Role: role, Name: name, Kind: kind})
	}
	return parties, unlisted
}

var (
	// partyLabel is a word that labels a client, a firm or a contact, whole and
	// with or without a colon: from it on, a text may name a private person. A
	// person's label ends at a hyphen too ("Bauherr-Mustermann"), any other
	// does not ("Telefon-Leitung"). A bare name without a label is not found.
	// It is wider than contactClauseCore, the platform's rule for a message's
	// text, which these words must not change. "Fr." is a label before a
	// capital or "von" alone, and never as a weekday (weekdays).
	// Not read, for a later list: Architekt, Hausverwaltung, Mieter, Polier, Vermieter.
	partyLabel = regexp.MustCompile(`(?i)(^|[^\pL\pN])(` +
		`((Bauherr|Verursacher|Ansprechpartner|Auftraggeber|Auftragnehmer|Unternehmer|Bauleiter|Inhaber|Antragsteller|(Grundstücks-?)?Eigentümer)(in|innen|n|en|s)?|` +
		`(Kontakt|Ansprech)person(en)?|Bauherrschaft(en)?|Bauleitung(en)?)([^\pL\pN]|$)|` +
		`(Ausführend(e|er|en|es|em)?|Verantwortlich(e|er|en)?|Kontakt(e|en|s)?|(Bau)?Firm(a|en)|Herrn?|Frau|Familie|Tel|Telefon|Telefonnummer|Mobil|Handy)([^\pL\pN-]|$)|` +
		`c/o([^\pL\pN]|$)|Fa(\.\s*|\s+)\pL|(Inh|Fam|Hrn?|Ansprechp)\.\s*\pL|(?-i:Fr\.\s*(von\s+)?\p{Lu}))`)
	// weekdays is a Friday after another weekday ("Mo.-Fr.").
	weekdays = regexp.MustCompile(`((?:^|[^\pL])(?:Mo|Di|Mi|Do)\.?\s*(?:[-–,/+&]|bis|und|u\.)\s*)Fr\.`)
	// telephone is a telephone number: a dialling prefix (after a country code
	// the trunk zero too, "+49 (0)30"), then at least six digits with or
	// without separators between them. What looks like one and is none: a
	// postcode before a range of house numbers (postcodeRange), and the digits
	// of a dotted date whose year has four digits or is not stated
	// (dottedDate), or two after a postcode, a range of such dates included
	// (postcodeDate).
	telephone     = regexp.MustCompile(`(^|[^\pL\pN])((\+|00)49[\s()/.–-]*(0[\s()/.–-]*)?[0-9]{2,5}|\(?0[1-9][0-9]{1,4}\)?)([\s/().–-]*[0-9]){6,}`)
	postcodeRange = regexp.MustCompile(`^[^0-9]?[0-9]{5}\s+[0-9]{1,3}\s*[–-]\s*[0-9]{1,3}$`)
	dottedDate    = regexp.MustCompile(`(^|[^0-9.])` + dayMonth + `(20[0-9]{2}\b|\B)`)
	postcodeDate  = regexp.MustCompile(`(^|[^0-9])[0-9]{5}\s+` + dayMonth + `2[0-9](\s*[–-]\s*` + dayMonth + `2[0-9])?([\s/().–-]*$|[\s/().–-]*[^0-9\s/().–-])`)
	webAddress    = regexp.MustCompile(`(?i)(https?://|www\.)[^\s,;()<>|]+`)
	eMail         = regexp.MustCompile(`[\pL\pN._%+-]+@[\pL\pN.-]+\.\pL{2,}`)
	digit         = regexp.MustCompile(`[0-9]`)
)

// dayMonth is the day and the month of a dotted date.
const dayMonth = `(0?[1-9]|[12][0-9]|3[01])\.(0?[1-9]|1[0-2])\.`

// undated is text with the digits of its dates (dottedDate, postcodeDate)
// written as x, byte for byte as long.
func undated(text string) string {
	for _, date := range []*regexp.Regexp{dottedDate, postcodeDate} {
		text = date.ReplaceAllStringFunc(text, func(d string) string { return digit.ReplaceAllString(d, "x") })
	}
	return text
}

// WorksPlace is a city roadwork's place as answered: its publisher's words,
// the house number with them, up to one that labels a client, a firm or a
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

// CleanCityWork words a city roadwork's place (WorksPlace), headline and
// description from its publisher's, whichever store holds it: no word that may
// name a private person is answered or sent to be translated. A work of the
// platform's newer store (one whose note is read, NoteTranslated) has its
// street, which its title does not name, before its description, and as a name
// in its note, never translated. Any other situation stays as it is.
func (s *Situation) CleanCityWork(place *string) {
	if !strings.HasPrefix(s.ID, cityWorksEvent) {
		return
	}
	s.PlaceText = WorksPlace(place)
	s.Headline = unnamed(s.Headline)
	var words []string
	if s.Note.At != nil && s.PlaceText != nil {
		s.Note.PlaceWords = s.PlaceText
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

// WorkWords is what a city roadwork says on the page of a road, cleaned as
// everywhere (CleanCityWork): its place, and its title before its description.
// Some publishers open the description with the title, whole or cut short; it
// is then not said twice.
func WorkWords(title string, description, place *string) (placeText, detail *string) {
	s := Situation{ID: cityWorksEvent, Headline: title, Description: description}
	s.CleanCityWork(place)
	words := s.Headline
	if s.Description != nil {
		if d := *s.Description; strings.HasPrefix(d, strings.TrimSpace(strings.TrimSuffix(words, "…"))) {
			words = d
		} else {
			words += " · " + d
		}
	}
	if words == "" {
		return s.PlaceText, nil
	}
	return s.PlaceText, &words
}

// unnamed is a title or a description up to the first word that labels a
// client, a firm or a contact, or a telephone number, without an e-mail
// address. A web address stays whole, whatever its words. A text that holds
// none of these stays as published, byte for byte.
func unnamed(text string) string {
	cut := eMail.ReplaceAllString(beforeParty(text, func(seen string) string {
		return webAddress.ReplaceAllStringFunc(seen, func(a string) string { return strings.Repeat("x", len(a)) })
	}), " ")
	if cut == norm.NFC.String(text) {
		return text
	}
	return jsTrim(contactTrailing.ReplaceAllString(collapse(cut), ""))
}

// withoutParty is a place up to the first word that labels a client, a firm or
// a contact, or a telephone number, without an e-mail or web address.
func withoutParty(text string) string {
	return WithoutContactClauses(beforeParty(text, func(seen string) string { return seen }))
}

// beforeParty is text up to the first word that labels a client, a firm or a
// contact, or a telephone number. They are looked for in the text as plain
// writes it, with what hide writes over, byte for byte as long; what is left is
// the text's own, its letters composed (NFC).
func beforeParty(text string, hide func(string) string) string {
	text = norm.NFC.String(text)
	seen := strings.Map(plain, text)
	read := hide(seen)
	end := len(seen)
	if at := partyLabel.FindStringIndex(weekdays.ReplaceAllString(read, "${1}xxx")); at != nil {
		end = at[0]
	}
	for _, at := range telephone.FindAllStringIndex(undated(read), -1) {
		if !postcodeRange.MatchString(read[at[0]:at[1]]) {
			end = min(end, at[0])
			break
		}
	}
	if at := contactClauseAt(read); at >= 0 {
		end = min(end, at)
	}
	return string([]rune(text)[:utf8.RuneCountInString(seen[:end])])
}

// plain is a character as the labels and numbers are looked for: every space
// one ASCII space, a hyphen that is not the ASCII one "-".
func plain(r rune) rune {
	switch {
	case unicode.IsSpace(r):
		return ' '
	case r == '\u2010' || r == '\u2011':
		return '-'
	}
	return r
}
