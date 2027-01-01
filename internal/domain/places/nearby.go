package places

import (
	"cmp"
	"regexp"
	"slices"
	"strings"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/placefacts"
)

// Needs are the everyday needs of the platform's place cards, each answered
// by the places of interest of its kinds (category=value).
var Needs = []string{"groceries", "health", "money", "food", "lodging", "garage", "police", "toilets", "pharmacy", "cash_machine"}

// NeedKinds are the kinds that answer each need, as the platform's.
var NeedKinds = map[string][]string{
	"groceries": {"shop=supermarket", "building=supermarket", "shop=convenience", "shop=bakery", "shop=butcher", "shop=kiosk", "shop=chemist"},
	"health": {"amenity=pharmacy", "healthcare=pharmacy", "amenity=doctors", "healthcare=doctor", "amenity=dentist", "healthcare=dentist",
		"amenity=hospital", "healthcare=hospital", "building=hospital", "amenity=clinic", "healthcare=clinic"},
	"money":   {"amenity=atm", "amenity=bank", "amenity=post_office"},
	"food":    {"amenity=restaurant", "amenity=cafe", "amenity=fast_food"},
	"lodging": {"tourism=hotel", "tourism=guest_house", "tourism=motel", "tourism=hostel"},
	"garage":  {"shop=car_repair", "shop=tyres", "amenity=car_wash"},
	"police":  {"amenity=police"},
	"toilets": {"amenity=toilets"},
	// The narrow needs (mcp #294 B3) are a part of a need's kinds: the
	// pharmacies of health, the cash machines of money (NeedWithin).
	"pharmacy":     {"amenity=pharmacy", "healthcare=pharmacy"},
	"cash_machine": {"amenity=atm"},
}

// NeedWithin names, for a narrow need, the need whose kinds hold all of
// its own: its places are read among that need's, over that need's index.
var NeedWithin = map[string]string{"pharmacy": "health", "cash_machine": "money"}

// needBaseM is each need's first radius; NeedMaxM the widest; a need is
// widened until NeedEnough places are inside, NeedRows at most are shown.
var needBaseM = map[string]int{"groceries": 1000, "health": 2000, "money": 1000, "food": 1000, "lodging": 2000, "garage": 2000, "police": 2000, "toilets": 2000, "pharmacy": 2000, "cash_machine": 1000}

// The widening of a need, as the platform's.
const (
	NeedMaxM   = 5000
	NeedEnough = 3
	NeedRows   = 5
)

// NeedPlace is a place of interest answering a need.
type NeedPlace struct {
	ID          string
	Name        *string
	Kind        string
	Street      *string
	HouseNumber *string
	Location    geo.Point
	DistanceM   int
	Family      string
	// Facts are what the place states of itself.
	Facts placefacts.Facts
	// Brand and Operator are the place's own.
	Brand, Operator *string
	// NearStreet, for a place without a name and a street, is the street
	// nearest it; nil when none is known.
	NearStreet *string
}

// NeedFound is what a need's read found: its nearest places within
// NeedMaxM, and how many places of its kinds lie within the radius it
// counted in (CountedM, the radius PickNeed picks from those places), every
// one counted, not only those read.
type NeedFound struct {
	Places   []NeedPlace
	CountedM int
	Total    int
	// Counted are the families of the places counted.
	Counted []string
}

// NeedBaseM is a need's first radius; 0 for a need the platform does not
// know.
func NeedBaseM(need string) int { return needBaseM[need] }

// NeedPick is a need's answer: the radius it was read in, whether that is
// wider than its first one, the places inside, nearest first, and how
// many are inside in all (Total), of which Places lists at most NeedRows.
type NeedPick struct {
	Need    string
	RadiusM int
	Widened bool
	Places  []NeedPlace
	Total   int
}

// compareNames orders by name, a place without one after the others.
func compareNames(a, b *string) int {
	if a == nil || b == nil {
		return cmp.Compare(boolInt(a == nil), boolInt(b == nil))
	}
	return strings.Compare(*a, *b)
}

// PickNeed picks a need's places from those read within NeedMaxM, as the
// platform's place cards: the first radius when NeedEnough are inside it,
// else the next whole kilometre that holds the NeedEnough-th, at most
// NeedMaxM; nearest first, then by name, at most NeedRows.
//
// Total is the count within the radius picked, as the read counted it in
// that radius; never fewer than the places listed. A read that counted in
// another radius (none: the read works the radius out as this does) gives
// the places inside alone.
func PickNeed(need string, read NeedFound) NeedPick {
	found := slices.Clone(read.Places)
	slices.SortStableFunc(found, func(a, b NeedPlace) int {
		return cmp.Or(cmp.Compare(a.DistanceM, b.DistanceM), compareNames(a.Name, b.Name))
	})
	base, radius := needBaseM[need], NeedMaxM
	inBase := 0
	for _, p := range found {
		if p.DistanceM <= base {
			inBase++
		}
	}
	switch {
	case inBase >= NeedEnough:
		radius = base
	case len(found) >= NeedEnough:
		radius = min(NeedMaxM, max(base, (found[NeedEnough-1].DistanceM+999)/1000*1000))
	}
	pick := NeedPick{Need: need, RadiusM: radius, Widened: radius > base, Places: []NeedPlace{}}
	inside := 0
	for _, p := range found {
		if p.DistanceM <= radius {
			inside++
			if len(pick.Places) < NeedRows {
				pick.Places = append(pick.Places, p)
			}
		}
	}
	pick.Total = inside
	if read.CountedM == radius {
		pick.Total = max(inside, read.Total)
	}
	return pick
}

// restArea is the platform's rest-area name rule, on a name folded by
// NameFold: a services area or a car park is no junction.
var restArea = regexp.MustCompile(`^(tank und )?(rastplatz|rastplatze|rastanlage|raststatte|rasthof|rasthaus|parkplatz|pwc|autohof|tankstelle|servicebereich|serviceplatz)( |$)`)

// IsRestAreaName reports whether a name names a services area or a car park
// rather than a junction.
func IsRestAreaName(name string) bool { return restArea.MatchString(NameFold(name)) }

// Junction is a motorway junction near a position.
type Junction struct {
	ID     string
	Road   *string
	Number *string
	// Name is nil for a node without one: its road and number tell it.
	Name      *string
	Location  geo.Point
	DistanceM int
	Family    string
	// RoadBy is the family the road (and the number, JunctionNumber) was
	// read from when it is not the row's own (the LCL's, for an
	// OpenStreetMap node); "" else.
	RoadBy string
}

// NearbyQuery asks what is within RadiusM of At: the junctions, at most
// Limit, and the places of the needs Needs.
type NearbyQuery struct {
	At      geo.Point
	RadiusM int
	Needs   []string
	Limit   int
}
