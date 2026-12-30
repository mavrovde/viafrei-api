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
// PostgreSQL regular expression, matched without regard to case.
type OSMNameRule struct {
	Pattern      string
	Who, Vehicle string
}

// Opens is whether the word names a group a visitor belongs to, or a car:
// beside it, another word of the same sort keeps nobody out ("Besucher und
// Mitarbeiter", "Pkw und Busparkplatz").
func (r OSMNameRule) Opens() bool {
	return r.Who == WhoVisitors || r.Who == WhoCustomers || r.Vehicle == "car"
}

// OSMNameRules are the words read, as the statements number them (from 1).
var OSMNameRules = []OSMNameRule{
	{Pattern: `besucher|gäste`, Who: WhoVisitors},
	{Pattern: `kunden|patienten`, Who: WhoCustomers},
	{Pattern: `bewohner|anwohner`, Who: WhoResidents},
	{Pattern: `mitarbeiter|personal|angestellte|betriebsangehörige|lehrer(?!(str|weg|gasse))`, Who: WhoEmployees},
	{Pattern: `behinderten`, Who: WhoDisabled},
	{Pattern: `(feuerwehr|polizei)(?!(str|weg|gasse|platz|museum|übung))`, Who: WhoEmergency},
	{Pattern: `reserviert|nur für`, Who: WhoOtherGroup},
	{Pattern: `privat(?!(str|weg))`, Who: WhoPrivate},
	{Pattern: `\mpkw`, Vehicle: "car"},
	{Pattern: `jelbi|sharing`, Vehicle: "shared_car"},
	{Pattern: `(?<!eltern)taxi`, Vehicle: "taxi"},
	{Pattern: `dienstwagen|dienstfahrzeug`, Vehicle: "service_vehicle"},
	{Pattern: `\mlkw`, Vehicle: "lorry"},
	{Pattern: `reisebus|\mbus ?parkplatz`, Vehicle: "coach"},
	{Pattern: `wohnmobil`, Vehicle: "motorhome"},
	{Pattern: `\m(fahr)?rad(park|station|garage|abstell|ständer|stell)|\mbike ?(parking|\+|&|and)|\mvelo\M`, Vehicle: "bicycle"},
}

// RuleOf reads a car park's rule from its access tag (nil: none), the
// numbers of the OSMNameRules its name matches, and whether the two keep a
// visitor's car out, as the statement that read it ordered it.
//
// A name for one group is believed over a tag that lets everybody in; the
// word "privat" says who owns the ground, so it counts only where the tag
// names nobody.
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
	if access != nil {
		for v := range strings.SplitSeq(*access, ";") {
			a := OSMAccessValues[strings.ToLower(strings.TrimSpace(v))]
			note(a.Who, a.Vehicle, "access")
		}
	}
	tagged := access != nil && strings.Trim(*access, "; ") != ""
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
