package roads

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/answers"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
)

// The road context along a motorway: road border crossings and signed motorway
// detours (signs 460/455), each a kind of the platform's road context.
const (
	BorderKind         = "border_crossing"
	MotorwayDetourKind = "motorway_detour"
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

// BorderFamilies are the sources of border crossings and DetourFamilies those
// of signed and of standing detours, as they were last read; a source with
// rows of the kind is read beside them (access.WithRows).
func BorderFamilies() []string { return answers.Current().Reading(answers.ReadBorderCrossings) }

// DetourFamilies are BorderFamilies' counterpart for the detours part.
func DetourFamilies() []string { return answers.Current().Reading(answers.ReadDetours) }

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
	// ProviderUpdatedAt is the publisher's own date; nil when it states none.
	ProviderUpdatedAt *time.Time
	// ReadAt is when the source was last read with the entry in its list, also
	// when it answered that nothing had changed.
	ReadAt time.Time
}

// StandingRow is one standing signed detour of the register of the
// motorway's Land, as published: its number (U 86), the destination and
// note of its direction, its two ends by the junction numbers and names
// the register gives, its route in the publisher's words and the date of
// the register's version.
type StandingRow struct {
	UNumber                string
	Direction, Extra       *string
	FromNo, From, ToNo, To *string
	Route                  *string
	VersionDate            string
	Family                 string
}

// ContextRead is what the road context along a motorway reads: its rows in
// the statement's order (by kind, then nearest), the standing detours on
// it in the register's order, the Länder of the road's junctions in its
// order, its register's junctions, and its junctions (read only with rows
// or standing detours).
type ContextRead struct {
	Rows     []ContextRow
	Standing []StandingRow
	Lands    []string
	Register []RegisterJunction
	Exits    []Junction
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

// StandingDetour is one standing detour with its ends found on the
// motorway's junctions (nil when not found there) and the junction it is
// placed at: its first end found, else its second.
type StandingDetour struct {
	StandingRow
	FromEnd, ToEnd, Junction *Junction
}

// SignedDetours is the detours part: the signed motorway detours along the
// motorway, and the standing detours on it.
type SignedDetours struct {
	Outcome  string
	Items    []ContextItem
	Standing []StandingDetour
	Credits  []string
}

// ContextAlong is the borders and the detours parts of r: each kind's rows
// in the statement's order at their nearest junction, credited under their
// families; ok when it lists any, else empty.
func ContextAlong(r ContextRead) (Borders, SignedDetours) {
	b := Borders{Items: []ContextItem{}, Credits: []string{}, BorderLand: slices.ContainsFunc(r.Lands, func(l string) bool { return slices.Contains(BorderLands, l) })}
	d := SignedDetours{Items: []ContextItem{}, Standing: []StandingDetour{}, Credits: []string{}}
	for _, row := range r.Standing {
		x := StandingDetour{StandingRow: row, FromEnd: exitByCode(r.Exits, detourEnd(r.Register, row.FromNo, row.From)), ToEnd: exitByCode(r.Exits, detourEnd(r.Register, row.ToNo, row.To))}
		x.Junction = x.FromEnd
		if x.Junction == nil {
			x.Junction = x.ToEnd
		}
		d.Standing, d.Credits = append(d.Standing, x), appendOnce(d.Credits, row.Family)
	}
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
	b.Outcome, d.Outcome = listed(len(b.Items)), listed(len(d.Items)+len(d.Standing))
	return b, d
}

// detourEnd is the register junction numbered no, told apart by name when
// two or more share the number (the one whose folded name is the
// register's, FoldJunction); nil when none is, or it cannot tell.
func detourEnd(reg []RegisterJunction, no, name *string) *RegisterJunction {
	if no == nil || strings.TrimSpace(*no) == "" {
		return nil
	}
	want := strings.TrimSpace(*no)
	var hits []RegisterJunction
	for _, j := range reg {
		if j.No != nil && strings.TrimSpace(*j.No) == want {
			hits = append(hits, j)
		}
	}
	if len(hits) == 1 {
		return &hits[0]
	}
	if len(hits) < 2 || name == nil {
		return nil
	}
	var named []RegisterJunction
	for _, j := range hits {
		if FoldJunction(j.Name) == FoldJunction(*name) {
			named = append(named, j)
		}
	}
	if len(named) != 1 {
		return nil
	}
	return &named[0]
}

// exitByCode is the motorway's junction of the register junction e (by its
// location code), nil when e is nil or the road lists no such junction.
func exitByCode(exits []Junction, e *RegisterJunction) *Junction {
	if e == nil {
		return nil
	}
	code := ":" + strconv.Itoa(e.Code)
	for _, j := range exits {
		if strings.HasSuffix(j.ID, code) {
			return &j
		}
	}
	return nil
}

var (
	junctionRefs  = regexp.MustCompile(`\([^)]*\)`)
	junctionMarks = regexp.MustCompile(`[-–—/|,.;:>»"„“()]`)
	junctionKinds = regexp.MustCompile(js(`\s(?:as|ak|ad|anschlussstelle|autobahnkreuz|autobahndreieck|kreuz|dreieck|kr|dr)\s`))
	junctionSpace = regexp.MustCompile(js(`\s+`))
)

// FoldJunction is a junction name folded for comparison as the platform
// folds it: lower case, a parenthesised motorway reference dropped, every
// hyphen, slash or punctuation mark a space, the junction kind dropped
// (AS, AK, AD, Anschlussstelle, Kreuz, Dreieck), the spaces collapsed:
// "AS Rheinfelden Süd" and "Rheinfelden-Süd" are one name.
func FoldJunction(name string) string {
	s := junctionRefs.ReplaceAllString(" "+strings.ToLower(name)+" ", " ")
	s = junctionMarks.ReplaceAllString(s, " ")
	s = junctionKinds.ReplaceAllString(s, " ")
	return strings.Trim(junctionSpace.ReplaceAllString(s, " "), " ")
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
