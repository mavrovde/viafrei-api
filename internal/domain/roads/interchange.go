package roads

import (
	"cmp"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// InterchangePoint is one motorway's point of an interchange: the
// motorway, the point's location code, its junction number and its name
// in the location code list ("" when the list names it not).
type InterchangePoint struct {
	Road string
	Code int
	No   *string
	Name string
}

// Interchange is the interchange (Autobahnkreuz, AK) or triangle
// (Autobahndreieck, AD) an exit is, as the platform's exit page names it
// (placedInterchange): its kind, the name at its canonical point, and every
// motorway's named point of it in the register's order of the motorways
// (CompareMotorways), then by location code; the first is the canonical
// point, the one address the platform lists the interchange under.
type Interchange struct {
	Kind   string
	Name   string
	Points []InterchangePoint
}

// registerMotorway is a motorway's register name (the platform's
// MOTORWAY_NUMBER).
var registerMotorway = regexp.MustCompile(`^A[1-9][0-9]{0,2}$`)

// CompareMotorways orders motorways as the platform's register does
// (compareMotorways): by their number, anything that is no motorway's
// name after them, then by the text.
func CompareMotorways(a, b string) int {
	n := func(r string) int {
		if !registerMotorway.MatchString(r) {
			return math.MaxInt
		}
		v, _ := strconv.Atoi(r[1:])
		return v
	}
	return cmp.Or(cmp.Compare(n(a), n(b)), strings.Compare(a, b))
}

// InterchangeOf is the interchange the junction j of road is, from the
// points of its interchange the national read joins it with (the
// connected points: pairs of AK or AD points of two motorways with the same
// name within InterchangeNameM, or within InterchangeSameM whatever their
// names), as the platform's page places it (interchangesOfRows, then
// placedInterchange): nil for a junction that is no AK or AD or has no
// name, and for one whose named points lie on one motorway only. The
// junction's own point carries its register number and name; a point
// without a name is left out.
func InterchangeOf(road string, j RegisterJunction, points []InterchangePoint) *Interchange {
	if !IsInterchange(j) {
		return nil
	}
	var named []InterchangePoint
	self := false
	for _, p := range points {
		if p.Road == road && p.Code == j.Code {
			p.No, p.Name, self = j.No, j.Name, true
		}
		if jsTrim(p.Name) != "" && !slices.ContainsFunc(named, func(q InterchangePoint) bool { return q.Road == p.Road && q.Code == p.Code }) {
			named = append(named, p)
		}
	}
	if !self {
		return nil
	}
	slices.SortStableFunc(named, func(a, b InterchangePoint) int {
		return cmp.Or(CompareMotorways(a.Road, b.Road), cmp.Compare(a.Code, b.Code))
	})
	roadsMet := map[string]bool{}
	for _, p := range named {
		roadsMet[p.Road] = true
	}
	if len(roadsMet) < 2 {
		return nil
	}
	return &Interchange{Kind: j.Type, Name: jsTrim(named[0].Name), Points: named}
}

// IsInterchange reports whether the junction j can be an interchange page:
// an AK or AD with a name.
func IsInterchange(j RegisterJunction) bool {
	return (j.Type == "AK" || j.Type == "AD") && jsTrim(j.Name) != ""
}
