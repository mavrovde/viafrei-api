package places

import (
	"fmt"
	"math"
	"regexp"
	"strings"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
)

// KindPostcode is a German postcode area as a place: the postcode, the town
// its addresses name and their centre, as the platform's place search
// offers a typed postcode ("10115" gives "10115 Berlin").
const KindPostcode Kind = "postcode"

// PostcodeFamily is the family a postcode is read from: the open address
// register's addresses, which carry it, as the platform reads a postcode
// from the addresses that carry it.
const PostcodeFamily = "osm"

// PostcodeTownReachM is how far from a postcode's centre the nearest
// Gemeinde may name its town when none of its addresses names one, as the
// platform names it.
const PostcodeTownReachM = 15_000

// PostcodeQuery asks for the postcodes a typed text names: those that start
// with Prefix (three to five digits), in postcode order, at most Limit. Town,
// when not empty, is a town typed with a whole postcode ("34121 Kassel"),
// which must be the postcode's own (TownAnswers).
type PostcodeQuery struct {
	Prefix string
	Town   string
	Limit  int
}

var (
	postcodeAlone = regexp.MustCompile(`^([0-9]{3,5})$`)
	postcodeFirst = regexp.MustCompile(`^([0-9]{5})[ ,]+([^0-9,][^0-9]*)$`)
	postcodeLast  = regexp.MustCompile(`^([^0-9]+?)[ ,]+([0-9]{5})$`)
)

// ParsePostcode reads the postcode a text names, as the platform's search
// reads one: three to five digits alone (a postcode or its start), or a
// whole postcode with a town before or after it that holds no digit
// ("34121 Kassel", "Kassel 34121"). Anything else names no postcode.
func ParsePostcode(text string, limit int) (PostcodeQuery, bool) {
	s := strings.Join(strings.Fields(text), " ")
	if m := postcodeAlone.FindStringSubmatch(s); m != nil {
		return PostcodeQuery{Prefix: m[1], Limit: limit}, true
	}
	if m := postcodeFirst.FindStringSubmatch(s); m != nil {
		return PostcodeQuery{Prefix: m[1], Town: strings.TrimSpace(m[2]), Limit: limit}, true
	}
	if m := postcodeLast.FindStringSubmatch(s); m != nil {
		return PostcodeQuery{Prefix: m[2], Town: strings.TrimSpace(m[1]), Limit: limit}, true
	}
	return PostcodeQuery{}, false
}

// Bounds are the least and the greatest five-digit postcode that start with
// the prefix.
func (q PostcodeQuery) Bounds() (lo, hi string) {
	pad := 5 - len(q.Prefix)
	return q.Prefix + strings.Repeat("0", pad), q.Prefix + strings.Repeat("9", pad)
}

// Postcode is one postcode area: its code, the centre of the addresses that
// carry it, and its town.
type Postcode struct {
	Code     string
	Location geo.Point
	// Town is the town most of its addresses name, else the nearest
	// Gemeinde within PostcodeTownReachM of its centre; nil when neither
	// names one. TownFamily is the family of that Gemeinde, empty when the
	// addresses named the town.
	Town       *string
	TownFamily string
	Family     string
}

// TownAnswers tells whether p answers a town typed with its postcode: none
// typed, or p has no town, or one of the two (folded) starts with the
// other, as the platform keeps a typed town that is the postcode's own.
func (q PostcodeQuery) TownAnswers(p Postcode) bool {
	if q.Town == "" || p.Town == nil {
		return true
	}
	typed, own := NameFold(q.Town), NameFold(*p.Town)
	return strings.HasPrefix(own, typed) || strings.HasPrefix(typed, own)
}

// Place is p as a place of the place search, kind postcode: named by its
// town (by its code when it has none), its id "postcode:" and the code, and
// its distance from at when given.
func (p Postcode) Place(at *geo.Point) Place {
	name := p.Code
	if p.Town != nil {
		name = *p.Town
	}
	code := p.Code
	v := Place{ID: fmt.Sprintf("postcode:%s", p.Code), Name: name, Kind: KindPostcode, Location: p.Location, Family: p.Family, Postcode: &code}
	if at != nil {
		d := int(math.Round(geo.MetresBetween(*at, p.Location)))
		v.DistanceM = &d
	}
	return v
}
