package parking

import (
	"slices"
	"strings"
)

// Who may park on an OpenStreetMap car park, and with what: the one reading
// of its access tag and of the words of its name, for every list of car
// parks. No car park is left out for it; those a visitor's car may use come
// first (Rule.Closed).

// The groups a car park is for.
const (
	WhoPublic     = "public"
	WhoVisitors   = "visitors"
	WhoCustomers  = "customers"
	WhoPermit     = "permit"
	WhoResidents  = "residents"
	WhoEmployees  = "employees"
	WhoDisabled   = "disabled"
	WhoDelivery   = "delivery"
	WhoEmergency  = "emergency_services"
	WhoPrivate    = "private"
	WhoNotPublic  = "not_public"
	WhoOtherGroup = "other"
)

// WhoMayPark is the closed list of the groups, in the order an answer names
// them.
var WhoMayPark = []string{WhoPublic, WhoVisitors, WhoCustomers, WhoPermit, WhoResidents, WhoEmployees, WhoDisabled, WhoDelivery,
	WhoEmergency, WhoPrivate, WhoNotPublic, WhoOtherGroup}

// ForVehicles is the closed list of the vehicles a car park is for, in the
// order an answer names them.
var ForVehicles = []string{"car", "electric_car", "shared_car", "taxi", "service_vehicle", "lorry", "coach", "motorhome", "bicycle"}

// RuleStatedBy is the closed list of what states a car park's rule: its
// access tag, or words of its name.
var RuleStatedBy = []string{"access", "name"}

// Rule is who may park on a car park and with what: nil where neither its
// access tag nor its name says so, which is not that everybody may.
type Rule struct {
	Who, Vehicles, StatedBy []string
	// Closed is whether the rule keeps a visitor's car out.
	Closed bool
}

// OSMAccess is what one value of an OpenStreetMap access tag says.
type OSMAccess struct {
	Who, Vehicle string
	// Closed is whether the value alone keeps a visitor's car out.
	Closed bool
}

// OSMAccessValues are the access values read. Any other value states nothing
// (designated and unknown name nobody).
var OSMAccessValues = map[string]OSMAccess{
	"yes": {Who: WhoPublic}, "permissive": {Who: WhoPublic}, "public": {Who: WhoPublic},
	"destination": {Who: WhoVisitors}, "visitors": {Who: WhoVisitors},
	"customers": {Who: WhoCustomers}, "guests": {Who: WhoCustomers},
	"permit": {Who: WhoPermit, Closed: true}, "licence": {Who: WhoPermit, Closed: true}, "residents": {Who: WhoResidents, Closed: true},
	"employees": {Who: WhoEmployees, Closed: true}, "staff": {Who: WhoEmployees, Closed: true},
	"disabled": {Who: WhoDisabled, Closed: true}, "delivery": {Who: WhoDelivery, Closed: true}, "emergency": {Who: WhoEmergency, Closed: true},
	"private": {Who: WhoPrivate, Closed: true}, "no": {Who: WhoNotPublic, Closed: true},
	"agricultural": {Who: WhoOtherGroup, Closed: true}, "forestry": {Who: WhoOtherGroup, Closed: true}, "military": {Who: WhoOtherGroup, Closed: true},
	"restricted": {Who: WhoOtherGroup, Closed: true}, "limited": {Who: WhoOtherGroup, Closed: true}, "service": {Who: WhoOtherGroup, Closed: true},
	"motorcar": {Vehicle: "car"}, "electric_vehicle": {Vehicle: "electric_car", Closed: true}, "charging": {Vehicle: "electric_car", Closed: true},
	"taxi": {Vehicle: "taxi", Closed: true}, "hgv": {Vehicle: "lorry", Closed: true}, "bus": {Vehicle: "coach", Closed: true},
	"tourist_bus": {Vehicle: "coach", Closed: true}, "psv": {Vehicle: "coach", Closed: true}, "motorhome": {Vehicle: "motorhome", Closed: true},
	"bicycle": {Vehicle: "bicycle", Closed: true},
}

// OSMNameRule is what a word in a car park's name says. Pattern is a
// PostgreSQL regular expression, matched without regard to case; Stem is a
// plain one that every name it matches matches too, so that a statement asks
// the few names with a stem alone (OSMNameStems).
type OSMNameRule struct {
	Stem         string
	Pattern      string
	Who, Vehicle string
}

// Opens is whether the word names a group a visitor belongs to, or a car:
// beside it, another word of the same sort keeps nobody out ("Besucher und
// Mitarbeiter", "Pkw und Busparkplatz").
func (r OSMNameRule) Opens() bool {
	return r.Who == WhoVisitors || r.Who == WhoCustomers || r.Vehicle == "car"
}

// A name tells whom a car park is for by its grammar, not by the word alone:
// German puts what a thing is at the end of a word. "Feuerwehrparkplatz" is a
// car park and "Feuerwehrhaus" a house, so the word before counts only where it
// stands alone or before a word for parking (parked), and a car park beside
// something ("an der Feuerwehr") is named after it, not for it.
const (
	// parked is what a word for parking begins with, its usual misspellings
	// too ("Mitarbeiterparplatz"), after a space or hyphen or none.
	parked = `[- ]{0,3}(p[ar]{1,2}[krp]|stell|(tief|hoch)?garage|pp\M|p\M)`
	// alone ends a word that no other one is hyphened to.
	alone = `\M(?!-\w)`
	// notFor goes before the words that turn "for" around: a workshop for
	// somebody is named so, and "nicht für" keeps them out.
	notFor = `(?<!(werkstatt|schule|verein|praxis|nicht) für )`
	// notBeside goes before a word that is no landmark here.
	notBeside = `(?<!\m(am|an|an der|an den|bei|bei der|beim|hinter|hinter der|neben|neben der|vor der|gegenüber|gegenüber der|alten?|ehemaligen?|ehem\.) )`
)

// people is the pattern of nouns for people: whom the car park is for.
func people(nouns string) string {
	return notFor + `\m\w*(` + nouns + `)(` + alone + `|_?innen\M|(_?innen)?` + parked + `)`
}

// service is the pattern of a service with a house of its own: the car park is
// for it where it is the only thing named, where a word for parking follows, or
// where the name says "für".
func service(nouns string) string {
	return notBeside + `(?<![/&+] ?|\mund )\m\w*(` + nouns + `)(\M(?!-\w|-? ?([/&+]|und\M))|` + parked + `)|\mfür (die )?\w*(` + nouns + `)` +
		`|\m(` + nouns + `|rettungs)?(einsatz|rettungs)kräfte|(` + nouns + `)angehörige|\m(alarm|einsatz)` + parked
}

// vehicle is the pattern of a vehicle's car park, by what follows the word;
// extra are further places it is put in.
func vehicle(nouns, extra string) string {
	return notBeside + `\m(` + nouns + `)(` + parked + `|[- ]?(` + extra + `))`
}

// OSMNameRules are the words read, as the statements number them (from 1).
var OSMNameRules = []OSMNameRule{
	{Stem: `besucher|gäste`, Pattern: people(`besuchern?|gästen?`), Who: WhoVisitors},
	{Stem: `kunde|patienten`, Pattern: people(`(?<!ver|ur|se)kunden?|patienten`), Who: WhoCustomers},
	{Stem: `wohner|mieter`, Pattern: people(`(be|an)wohnern?|(?<!ver)mietern?`), Who: WhoResidents},
	{Stem: `mitarbeit|beschäftigt|angestellt|bedienstet|personal|betriebsang|lehrer|lehrkr`, Pattern: people(`mitarbeitern?|mitarbeitenden?|beschäftigten?|angestellten?|bediensteten?|personal|betriebsangehörigen?|lehrern?|lehrkräften?`), Who: WhoEmployees},
	{Stem: `behindert|rollstuhl`, Pattern: people(`behinderten?|rollstuhl(fahrern?)?`), Who: WhoDisabled},
	{Stem: `feuerwehr|polizei|kräfte|alarm|einsatz`, Pattern: service(`feuerwehr|polizei`), Who: WhoEmergency},
	{Stem: `reserviert|für|schüler|stud|mitglied|dauerpark|motorr|zweir`, Pattern: `reserviert|\mnur für|\mnicht für (kunden|besucher|gäste)|` + people(`schülern?|studenten|studierenden?|mitgliedern?|dauerparkern?`) + `|` + vehicle(`motorr[aä]d(er)?|zweir[aä]d(er)?`, `box`), Who: WhoOtherGroup},
	{Stem: `privat`, Pattern: `\mprivat(` + alone + `|(grund|gelände|zufahrt|` + parked + `))|\mprivate[rsnm]?(\W*$|[- ]+\w*` + parked + `)`, Who: WhoPrivate},
	{Stem: `pkw`, Pattern: `\mpkw`, Vehicle: "car"},
	{Stem: `jelbi|sharing`, Pattern: `jelbi|sharing`, Vehicle: "shared_car"},
	{Stem: `taxi`, Pattern: `(?<!eltern)taxi`, Vehicle: "taxi"},
	{Stem: `dienst`, Pattern: `dienstwagen|dienstfahrzeug`, Vehicle: "service_vehicle"},
	{Stem: `lkw`, Pattern: `\mlkw`, Vehicle: "lorry"},
	{Stem: `bus`, Pattern: `\m(reise|omni|linien|fern)?bus(se)?` + alone + `|` + vehicle(`(reise|omni|linien|fern|post)?bus(se)?`, `(halte)?platz`), Vehicle: "coach"},
	{Stem: `wohnmobil`, Pattern: `\mwohnmobil(en?)?` + alone + `|` + vehicle(`wohnmobile?n?`, `hafen|platz`), Vehicle: "motorhome"},
	{Stem: `r[aä]d|velo|bike`, Pattern: `\mfahrräder\M|\mvelo\M|\mbike ?(\+|&|and|und|n) ?ride\M|\mbikes?[- ]?(parking|parkplatz|parkhaus|stell|station|garage|box)|` + vehicle(`(fahr)?r[aä]d(er)?`, `station|abstell|ständer|bügel|box|käfig`), Vehicle: "bicycle"},
}

// OSMNameStems is the pattern of the names that any of OSMNameRules can match.
func OSMNameStems() string {
	stems := make([]string, len(OSMNameRules))
	for i, r := range OSMNameRules {
		stems[i] = r.Stem
	}
	return strings.Join(stems, "|")
}

// RuleOf reads a car park's rule from its access tag (nil: none), the
// numbers of the OSMNameRules its name matches, and whether the two keep a
// visitor's car out, as the statement that read it ordered it.
//
// A name for one group is believed over a tag that lets everybody in; the
// word "privat" says who owns the ground, so it counts only where the tag
// states nothing (OSMAccessValues), an unread value among it.
func RuleOf(access *string, names []int, closed bool) Rule {
	who, vehicles, by := map[string]bool{}, map[string]bool{}, map[string]bool{}
	note := func(group, vehicle, stated string) {
		if group != "" {
			who[group], by[stated] = true, true
		}
		if vehicle != "" {
			vehicles[vehicle], by[stated] = true, true
		}
	}
	tagged := false
	if access != nil {
		for v := range strings.SplitSeq(*access, ";") {
			a, read := OSMAccessValues[strings.ToLower(strings.TrimSpace(v))]
			tagged = tagged || read
			note(a.Who, a.Vehicle, "access")
		}
	}
	for _, n := range names {
		r := OSMNameRules[n-1]
		if r.Who == WhoPrivate && tagged {
			continue
		}
		if r.Who != "" && !r.Opens() {
			delete(who, WhoPublic)
		}
		note(r.Who, r.Vehicle, "name")
	}
	return Rule{Who: inOrder(WhoMayPark, who), Vehicles: inOrder(ForVehicles, vehicles), StatedBy: inOrder(RuleStatedBy, by), Closed: closed}
}

// inOrder are the words of list that set holds; nil when none.
func inOrder(list []string, set map[string]bool) (out []string) {
	for _, w := range list {
		if set[w] {
			out = append(out, w)
		}
	}
	return out
}

// Same is whether two car parks have one rule: only then may they be one
// entry of a list.
func (r Rule) Same(o Rule) bool {
	return slices.Equal(r.Who, o.Who) && slices.Equal(r.Vehicles, o.Vehicles)
}

// forAll is whether the rule names nobody, or everybody.
func (r Rule) forAll() bool {
	return len(r.Vehicles) == 0 && (len(r.Who) == 0 || slices.Contains(r.Who, WhoPublic))
}
