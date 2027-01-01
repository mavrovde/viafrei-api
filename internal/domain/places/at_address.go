package places

import (
	"cmp"
	"math"
	"slices"
	"strings"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
	"github.com/mavrovde/viafrei-api/internal/domain/placefacts"
)

// SameDoorM is how far apart two rows of one address may lie and still be
// one door mapped twice, as the platform's address search folds them: a
// building's outline is stored at its centre, rarely more than 100 m from
// its door node, and 150 m stays well below two buildings of one chain
// (mcp #193).
const SameDoorM = 150

// AtAddressM is how far from a point of an address an object with no house
// number of its own may lie and still be at the address, about a
// building's half-width: the bound the platform's place search uses for a
// place's nearest address the other way round.
const AtAddressM = 30

// AddressFetch is how many rows an address read takes for each address it
// answers, so the doors mapped more than once leave enough after the fold.
const AddressFetch = 3

// AddressPoint is one OpenStreetMap object an address was folded from.
type AddressPoint struct {
	// OSMType is node, way or relation; a way's or a relation's point is
	// its outline's centre.
	OSMType  string
	Location geo.Point
	// DistanceM is the distance from the point the address shows.
	DistanceM int
}

// AddressObject is one thing OpenStreetMap maps at an address, its rows of one
// name folded into one; each without a name is one of its own.
type AddressObject struct {
	Name *string
	// Operator and Brand are those its rows state alike.
	Operator, Brand *string
	// NearStreet, for one without a name and a street, is the street of the
	// address, its nearest.
	NearStreet *string
	// AlsoNamed are the other names the folded rows carry.
	AlsoNamed []string
	// Kinds are the kinds (key=value) the folded rows carry, in the order
	// met.
	Kinds []string
	// DistanceM is the distance from the nearest point of the address.
	DistanceM int
	// OwnAddress is whether the object's own tags carry the address; else
	// it has no house number and this address is its nearest.
	OwnAddress bool
	Location   geo.Point
	Family     string
	// Keys are the keys of the folded rows.
	Keys []int64
	// Rule is who may park there where one of the folded rows is a car park:
	// nil when none is, and when two differ, which HasSeveralRules says.
	Rule            *parking.Rule
	HasSeveralRules bool
	// Facts are what the folded rows state alike (Tell).
	Facts placefacts.Facts
}

// Tell gives the object what its folded rows state, by their keys: the rule
// all its car parks have, and the facts no two of its rows contradict. Where a
// place shares its name with its car park, the facts are the place's.
func (o *AddressObject) Tell(stated map[int64]parking.OfPlace) {
	var place, carPark []placefacts.Facts
	for _, k := range o.Keys {
		s := stated[k]
		if s.Rule == nil {
			place = append(place, s.Facts)
			continue
		}
		carPark = append(carPark, s.Facts)
		switch {
		case o.HasSeveralRules:
		case o.Rule == nil:
			o.Rule = s.Rule
		case !o.Rule.Same(*s.Rule):
			o.Rule, o.HasSeveralRules = nil, true
		}
	}
	if len(place) == 0 {
		place = carPark
	}
	o.Facts = placefacts.Common(place)
}

// AddressCandidate is a place of interest near a point of an
// address, as read: its own address tags, if any, and its distance from
// the nearest point of the address.
type AddressCandidate struct {
	ID, Kind            string
	Name                *string
	Operator, Brand     *string
	Key                 int64
	Street, HouseNumber *string
	Postcode, Place     *string
	Location            geo.Point
	DistanceM           float64
	Family              string
	// NearestHere is whether this address is the candidate's nearest
	// address within AtAddressM (read for a candidate with no house number
	// only).
	NearestHere bool
}

// heldText is whether s holds more than space.
func heldText(s *string) bool { return s != nil && strings.TrimSpace(*s) != "" }

// agree is whether two values do not contradict: both present and
// different contradict, an absent one contradicts nothing.
func agree(a, b *string) bool {
	return !heldText(a) || !heldText(b) || strings.ReplaceAll(NameFold(*a), " ", "") == strings.ReplaceAll(NameFold(*b), " ", "")
}

// sameDoor is whether two rows are one door mapped twice: street and house
// number alike, postcode and town not contradicting, within SameDoorM.
func sameDoor(a, b Address) bool {
	return heldText(a.Street) && heldText(b.Street) && heldText(a.HouseNumber) && heldText(b.HouseNumber) &&
		StreetFold(*a.Street) == StreetFold(*b.Street) && HouseNumberFold(*a.HouseNumber) == HouseNumberFold(*b.HouseNumber) &&
		agree(a.Postcode, b.Postcode) && agree(a.Place, b.Place) &&
		geo.MetresBetween(a.Location, b.Location) <= SameDoorM
}

// FoldAddresses folds the rows of one door mapped more than once into one
// address, in the order of the row that led each, at most limit: the
// address kept is the member carrying the most of postcode and town (the
// first on a tie), and Points lists every member with its distance from
// the kept one. Two different house numbers never fold, nor does a row
// missing its street or number fold with another.
func FoldAddresses(rows []Address, limit int) []Address {
	var groups [][]Address
	for _, r := range rows {
		i := slices.IndexFunc(groups, func(g []Address) bool {
			return slices.ContainsFunc(g, func(m Address) bool { return sameDoor(m, r) })
		})
		if i < 0 {
			groups = append(groups, []Address{r})
			continue
		}
		groups[i] = append(groups[i], r)
	}
	out := make([]Address, 0, min(len(groups), limit))
	for _, g := range groups[:min(len(groups), limit)] {
		rich := func(a Address) int { return boolInt(heldText(a.Postcode)) + boolInt(heldText(a.Place)) }
		kept := g[0]
		for _, m := range g[1:] {
			if rich(m) > rich(kept) {
				kept = m
			}
		}
		kept.Points = make([]AddressPoint, len(g))
		for i, m := range g {
			kept.Points[i] = AddressPoint{OSMType: m.OSMType, Location: m.Location,
				DistanceM: int(math.Round(geo.MetresBetween(kept.Location, m.Location)))}
			kept.SpreadM = max(kept.SpreadM, kept.Points[i].DistanceM)
		}
		if len(out) > 0 {
			d := int(math.Round(geo.MetresBetween(out[0].Location, kept.Location)))
			kept.FromFirstM = &d
		}
		out = append(out, kept)
	}
	return out
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// Loose is whether the candidate has no house number of its own, so it is
// at the address only when it lies within AtAddressM and this address is
// its nearest.
func (c AddressCandidate) Loose() bool { return !heldText(c.HouseNumber) }

// ObjectsAt are the objects at the address a (its street and number
// present), from the candidates read around its points: those whose own
// tags carry its street and number (postcode and town not contradicting),
// then those with no number of their own within AtAddressM, on no other
// street, whose nearest address it is; nearest first within each. Rows of
// one folded name are one object listing every kind and name, one without a
// name is never folded, and the
// object that is the building is listed first among those carrying the
// address. Never nil: none is an empty list.
func ObjectsAt(a Address, candidates []AddressCandidate) []AddressObject {
	type kept struct {
		c   AddressCandidate
		own bool
	}
	var ks []kept
	street, number := StreetFold(textOf(a.Street)), HouseNumberFold(textOf(a.HouseNumber))
	for _, c := range candidates {
		switch {
		case !c.Loose():
			if heldText(c.Street) && StreetFold(*c.Street) == street && HouseNumberFold(*c.HouseNumber) == number &&
				agree(c.Postcode, a.Postcode) && agree(c.Place, a.Place) && c.DistanceM <= SameDoorM {
				ks = append(ks, kept{c, true})
			}
		case c.DistanceM <= AtAddressM && c.NearestHere && (!heldText(c.Street) || StreetFold(*c.Street) == street):
			ks = append(ks, kept{c, false})
		}
	}
	slices.SortStableFunc(ks, func(x, y kept) int {
		return cmp.Or(cmp.Compare(boolInt(!x.own), boolInt(!y.own)), cmp.Compare(x.c.DistanceM, y.c.DistanceM), strings.Compare(x.c.ID, y.c.ID))
	})
	out := []AddressObject{}
	index := map[string]int{}
	for _, k := range ks {
		name := NameFold(textOf(k.c.Name))
		i, ok := index[name]
		if !ok || k.c.Name == nil {
			if k.c.Name != nil {
				index[name] = len(out)
			}
			o := AddressObject{Name: k.c.Name, Operator: k.c.Operator, Brand: k.c.Brand, AlsoNamed: []string{}, Kinds: []string{k.c.Kind},
				DistanceM: int(math.Round(k.c.DistanceM)), OwnAddress: k.own, Location: k.c.Location, Family: k.c.Family,
				Keys: []int64{k.c.Key}}
			if k.c.Name == nil && !heldText(k.c.Street) {
				o.NearStreet = a.Street
			}
			out = append(out, o)
			continue
		}
		o := &out[i]
		o.Operator, o.Brand = alike(o.Operator, k.c.Operator), alike(o.Brand, k.c.Brand)
		o.Keys = append(o.Keys, k.c.Key)
		if !slices.Contains(o.Kinds, k.c.Kind) {
			o.Kinds = append(o.Kinds, k.c.Kind)
		}
		if *k.c.Name != *o.Name && !slices.Contains(o.AlsoNamed, *k.c.Name) {
			o.AlsoNamed = append(o.AlsoNamed, *k.c.Name)
		}
		o.OwnAddress = o.OwnAddress || k.own
	}
	// The object that is the address (holdsTheAddress) before its tenants,
	// among those carrying it; otherwise the order above.
	rank := func(o AddressObject) int {
		r := 2
		if o.OwnAddress {
			r = 0
		}
		if !slices.ContainsFunc(o.Kinds, holdsTheAddress) {
			r++
		}
		return r
	}
	slices.SortStableFunc(out, func(x, y AddressObject) int { return rank(x) - rank(y) })
	return out
}

// holdsTheAddress is whether a kind (key=value) is the thing that is an
// address rather than a tenant of it, as the platform's objects at an
// address rank it: the building, or a landmark (any historic or natural
// object, a tourist attraction, museum or viewpoint, a town hall or a place
// of worship).
func holdsTheAddress(kind string) bool {
	key, value, _ := strings.Cut(kind, "=")
	switch key {
	case "building", "historic", "natural":
		return true
	case "tourism":
		return value == "attraction" || value == "museum" || value == "viewpoint"
	case "amenity":
		return value == "townhall" || value == "place_of_worship"
	}
	return false
}

// alike is the text both state; nil where they differ or one states none.
func alike(a, b *string) *string {
	if a == nil || b == nil || *a != *b {
		return nil
	}
	return a
}

func textOf(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
