// Package spot answers "use my location" at an object: which object's page
// a precise position is at, or none, as the platform's object lookup
// decides it.
//
// Only objects with a page of their own are candidates: a railway station
// of the station register with a page slug, a fuel station, a charging site
// of the charging page list, and a motorway service or rest area of the
// location code list, whose page is its motorway's. Each kind has a base,
// the distance from its stored point within which a person still stands at
// the object, and a cap; the radius is min(cap, base + accuracy), and a fix
// vaguer than the kind's MaxAcc matches nothing of that kind. When several
// kinds qualify, a fixed order decides (fuel, station, charging, rest
// area), then the nearest, then the smaller key.
//
// The position is a value of one call and nothing else: it is never stored,
// cached, logged or part of an error.
package spot

import (
	"cmp"
	"math"
	"slices"
	"strings"

	"github.com/mavrovde/viafrei-api/internal/domain/energy"
)

// Kind is a kind of object with a page.
type Kind string

// The four kinds, in the order that breaks a tie between them.
const (
	Fuel     Kind = "fuel"
	Station  Kind = "station"
	Charging Kind = "charging"
	Rest     Kind = "motorway"
)

// Order is the tie-break between kinds: earlier wins.
var Order = []Kind{Fuel, Station, Charging, Rest}

// Rule is one kind's reach: base and cap in metres, and the vaguest
// accuracy in metres it still matches at.
type Rule struct {
	Base, Cap, MaxAcc float64
}

// The rules, from the shapes of the objects behind the points: a forecourt
// of about 30 by 40 m; the charge points of a site within about 20 m; a
// station's platforms by its register category (1 to 2 the hubs, 3 to 4,
// 5 to 7 and a station of no category); a service area of 300 to 500 m
// along the carriageway.
var (
	FuelRule        = Rule{Base: 40, Cap: 75, MaxAcc: 75}
	ChargingRule    = Rule{Base: 25, Cap: 50, MaxAcc: 50}
	StationHubRule  = Rule{Base: 250, Cap: 300, MaxAcc: 150}
	StationMidRule  = Rule{Base: 150, Cap: 200, MaxAcc: 150}
	StationHaltRule = Rule{Base: 80, Cap: 120, MaxAcc: 150}
	RestRule        = Rule{Base: 200, Cap: 300, MaxAcc: 150}
)

// RestSubtypes are the location code list's subtypes of type P3 that are a
// place to stop on a motorway: 3 Tank- und Rastanlage, 4 Rastplatz.
var RestSubtypes = []int{3, 4}

// PerKind is how many candidates of each kind the read returns, nearest
// first.
const PerKind = 3

// MaxAcc is the vaguest accuracy any kind matches at: a vaguer fix asks
// nothing.
const MaxAcc = 150

// ReadM is how far the read looks for each kind: its largest cap.
func ReadM(k Kind) float64 {
	switch k {
	case Fuel:
		return FuelRule.Cap
	case Charging:
		return ChargingRule.Cap
	case Station:
		return StationHubRule.Cap
	default:
		return RestRule.Cap
	}
}

// Box is Germany's bounding box with a margin: a position outside it asks
// nothing.
var Box = struct{ South, North, West, East float64 }{South: 47.2, North: 55.1, West: 5.8, East: 15.1}

// Ask is one well-formed lookup.
type Ask struct {
	Lat, Lon, Acc float64
}

// InGermany tells whether the position is one the lookup takes: finite
// numbers inside the box, a finite accuracy of at least 0.
func (a Ask) InGermany() bool {
	for _, x := range []float64{a.Lat, a.Lon, a.Acc} {
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return false
		}
	}
	return a.Lat >= Box.South && a.Lat <= Box.North && a.Lon >= Box.West && a.Lon <= Box.East && a.Acc >= 0
}

// Valid tells whether the lookup can match anything: a position in
// Germany of an accuracy at most MaxAcc.
func (a Ask) Valid() bool {
	return a.InGermany() && a.Acc <= MaxAcc
}

// StationRule is a station's rule by its register category (1 to 7); a
// station of no category is a halt.
func StationRule(category *int) Rule {
	switch {
	case category != nil && *category <= 2:
		return StationHubRule
	case category != nil && *category <= 4:
		return StationMidRule
	default:
		return StationHaltRule
	}
}

// Radius is the rule's radius at an accuracy; false when the fix is too
// vague for it.
func Radius(r Rule, acc float64) (float64, bool) {
	if math.IsNaN(acc) || math.IsInf(acc, 0) || acc < 0 || acc > r.MaxAcc {
		return 0, false
	}
	return math.Min(r.Cap, r.Base+acc), true
}

// Candidate is one object the read found around the position.
type Candidate struct {
	Kind   Kind
	Key    string
	Metres float64
	// Category is a station's register category; nil otherwise.
	Category *int
	// Who is the brand of a fuel station, the operator of a charging site.
	Who, Name, Street, City *string
	// Feed and Site are a charging site's feed and id.
	Feed, Site *string
	// Slug is the stored page slug: a station's, a fuel station's or a
	// charging site's; nil when none is stored yet.
	Slug *string
	// Road is a rest area's motorway.
	Road *string
	// Family is the source family the row is read from.
	Family string
}

func ruleOf(c Candidate) Rule {
	switch c.Kind {
	case Station:
		return StationRule(c.Category)
	case Fuel:
		return FuelRule
	case Charging:
		return ChargingRule
	default:
		return RestRule
	}
}

// Choose is the object a position of accuracy acc (metres) is at, or false.
func Choose(cands []Candidate, acc float64) (Candidate, bool) {
	var inside []Candidate
	for _, c := range cands {
		if r, ok := Radius(ruleOf(c), acc); ok && !math.IsNaN(c.Metres) && !math.IsInf(c.Metres, 0) && c.Metres <= r {
			inside = append(inside, c)
		}
	}
	if len(inside) == 0 {
		return Candidate{}, false
	}
	slices.SortStableFunc(inside, func(a, b Candidate) int {
		return cmp.Or(cmp.Compare(slices.Index(Order, a.Kind), slices.Index(Order, b.Kind)), cmp.Compare(a.Metres, b.Metres), cmp.Compare(a.Key, b.Key))
	})
	return inside[0], true
}

// Hit is the page a position is at: its kind, its slug (a station's, a
// fuel station's, a charging site's, or a rest area's motorway's), the
// motorway of a rest area, and a label for the place bar.
type Hit struct {
	Kind  Kind
	Slug  string
	Road  *string
	Label string
}

func clean(s *string) string {
	if s == nil {
		return ""
	}
	return strings.TrimSpace(*s)
}

// join is the non-empty parts, trimmed, joined by a comma.
func join(parts ...*string) string {
	var out []string
	for _, p := range parts {
		if c := clean(p); c != "" {
			out = append(out, c)
		}
	}
	return strings.Join(out, ", ")
}

func whoOr(who, name *string) *string {
	if clean(who) != "" {
		return who
	}
	return name
}

// HitOf is the page and label of a chosen candidate; false for one that
// cannot name its page (a station of no slug, a rest area of no road, a
// charging site of no feed or id).
func HitOf(c Candidate) (Hit, bool) {
	switch c.Kind {
	case Fuel:
		slug := energy.PageSlugOr(c.Slug, func() string { return energy.FuelKeyedSlug(c.Key, c.Who, c.Name, c.City, c.Street) })
		return Hit{Kind: Fuel, Slug: slug, Label: join(whoOr(c.Who, c.Name), c.Street)}, true
	case Charging:
		if c.Feed == nil || c.Site == nil {
			return Hit{}, false
		}
		slug := energy.PageSlugOr(c.Slug, func() string { return energy.ChargingKeyedSlug(*c.Feed, *c.Site, c.Who, c.Name, c.City, c.Street) })
		return Hit{Kind: Charging, Slug: slug, Label: join(whoOr(c.Who, c.Name), c.Street)}, true
	case Station:
		if clean(c.Slug) == "" {
			return Hit{}, false
		}
		return Hit{Kind: Station, Slug: *c.Slug, Label: clean(c.Name)}, true
	default:
		if c.Road == nil {
			return Hit{}, false
		}
		return Hit{Kind: Rest, Slug: strings.ToLower(*c.Road), Road: c.Road, Label: join(c.Name, c.Road)}, true
	}
}
