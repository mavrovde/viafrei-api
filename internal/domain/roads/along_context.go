package roads

import (
	"slices"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
)

// The road context along a motorway: Brandenburg's register of the road
// border crossings and Hamburg's signed motorway detours (signs 460/455),
// each a family and a kind of the platform's road context.
const (
	BorderFamily         = "bb_grenzuebergaenge"
	BorderKind           = "border_crossing"
	MotorwayDetourFamily = "hh_bedarfsumleitungen"
	MotorwayDetourKind   = "motorway_detour"
)

// ContextRule is how far from a motorway's line a context feature of one
// kind is still the motorway's and how many are named: one per name (each
// route named once), and only on the motorway itself (its road reference
// is the motorway's number).
type ContextRule struct {
	Kind       string
	RadiusM    float64
	Limit      int
	OnePerName bool
	SameRoad   bool
}

// ContextRules are the platform's motorway context rules: a border
// crossing on the motorway itself within 3 km of the line, ten at most; a
// signed motorway detour within 1 km of it, each route named once, twenty
// at most.
var ContextRules = []ContextRule{
	{Kind: BorderKind, RadiusM: 3000, Limit: 10, SameRoad: true},
	{Kind: MotorwayDetourKind, RadiusM: 1000, Limit: 20, OnePerName: true},
}

// ContextFamilies are the families the road context along a motorway reads.
var ContextFamilies = []string{BorderFamily, MotorwayDetourFamily}

// BorderLands are the Länder with a national border: where a motorway runs
// through one, the page says its border coverage line.
var BorderLands = []string{"01", "03", "05", "07", "08", "09", "10", "12", "13", "14"}

// ContextRow is one road context row along the line: its kind and family,
// the publisher's words and facts, the point of it nearest the line and
// how far.
type ContextRow struct {
	Kind       string
	Family     string
	ID         string
	Variant    *string
	Name       *string
	Ref        *string
	Detail     *string
	Facts      map[string]any
	At         geo.Point
	DistanceM  float64
	LastSeenAt time.Time
}

// ContextRead is what the road context along a motorway reads: its rows in
// the statement's order (by kind, then nearest), the Länder of the road's
// junctions in its order, and its junctions (read only with rows).
type ContextRead struct {
	Rows  []ContextRow
	Lands []string
	Exits []Junction
}

// ContextItem is one road context row as the answer names it, at its
// nearest junction.
type ContextItem struct {
	ContextRow
	Junction *Junction
}

// Borders is the borders part: the motorway's own border crossings, and
// whether it runs through a Land with a national border.
type Borders struct {
	Outcome    string
	Items      []ContextItem
	BorderLand bool
	Credits    []string
}

// SignedDetours is the detours part: the signed motorway detours along the
// motorway.
type SignedDetours struct {
	Outcome string
	Items   []ContextItem
	Credits []string
}

// ContextAlong is the borders and the detours parts of r: each kind's rows
// in the statement's order at their nearest junction, credited under their
// families; ok when it lists any, else empty.
func ContextAlong(r ContextRead) (Borders, SignedDetours) {
	b := Borders{Items: []ContextItem{}, Credits: []string{}, BorderLand: slices.ContainsFunc(r.Lands, func(l string) bool { return slices.Contains(BorderLands, l) })}
	d := SignedDetours{Items: []ContextItem{}, Credits: []string{}}
	for _, row := range r.Rows {
		item := ContextItem{ContextRow: row}
		if i := NearestJunction(r.Exits, row.At); i >= 0 {
			j := r.Exits[i]
			item.Junction = &j
		}
		switch row.Kind {
		case BorderKind:
			b.Items, b.Credits = append(b.Items, item), appendOnce(b.Credits, row.Family)
		case MotorwayDetourKind:
			d.Items, d.Credits = append(d.Items, item), appendOnce(d.Credits, row.Family)
		}
	}
	b.Outcome, d.Outcome = listed(len(b.Items)), listed(len(d.Items))
	return b, d
}

// appendOnce is fs with f, once.
func appendOnce(fs []string, f string) []string {
	if slices.Contains(fs, f) {
		return fs
	}
	return append(fs, f)
}

// listed is ok for a part that lists rows, else empty.
func listed(n int) string {
	if n > 0 {
		return OutcomeOK
	}
	return OutcomeEmpty
}
