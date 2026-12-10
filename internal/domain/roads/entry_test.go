package roads

import (
	"math"
	"slices"
	"strconv"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
)

func strp(s string) *string { return &s }

// RegisterOf keeps the named junctions (type 1 with a name) in road order
// with their numbers and types, and chains every point, a point that is no
// named junction with no index.
func TestRegisterOfNamesTheJunctionsInRoadOrder(t *testing.T) {
	r := RegisterOf([]LCLPoint{
		{Code: 3, Type: 1, Subtype: 1, Name: " Mitte ", Next: 4, Lat: 50, Lon: 9.2},
		{Code: 1, Type: 1, Subtype: 3, Name: "Nord", Next: 2, Lat: 50, Lon: 9.0, No: strp("1")},
		{Code: 2, Type: 2, Subtype: 3, Name: "Rastplatz", Next: 3, Lat: 50, Lon: 9.1},
		{Code: 4, Type: 1, Subtype: 3, Name: " ", Next: 5, Lat: 50, Lon: 9.3},
		{Code: 5, Type: 1, Subtype: 2, Name: "Süd", Next: 6, Lat: 50, Lon: 9.4},
		{Code: 6, Type: 1, Subtype: 9, Name: "Ende", Lat: 50, Lon: 9.5},
	})
	var names, types []string
	for _, j := range r.Junctions {
		names, types = append(names, j.Name), append(types, j.Type)
	}
	if !slices.Equal(names, []string{"Nord", "Mitte", "Süd", "Ende"}) || !slices.Equal(types, []string{"AS", "AK", "AD", ""}) {
		t.Fatalf("junctions %v %v", names, types)
	}
	if r.Junctions[0].No == nil || *r.Junctions[0].No != "1" || r.Junctions[1].No != nil || r.Junctions[0].Code != 1 {
		t.Errorf("numbers: %+v", r.Junctions[:2])
	}
	if len(r.Line) != 1 || len(r.Line[0]) != 6 {
		t.Fatalf("line %+v", r.Line)
	}
	var js []int
	for _, p := range r.Line[0] {
		js = append(js, p.Junction)
	}
	if !slices.Equal(js, []int{0, -1, 1, -1, 2, 3}) || r.Line[0][1].Code != 2 || r.Line[0][1].Lon != 9.1 {
		t.Errorf("line junctions %v %+v", js, r.Line[0][1])
	}
}

// reg is a register laid west to east at latitude 50: Nord (AS, its town
// Alpha), a point that is no junction, Mitte (AK), Offenbach (AK), Süd (AD,
// its town Beta), a point repeated (a segment of no length), and a second
// chain of one point.
func reg() Register {
	alpha, beta := &Town{ID: "1", AGS: "01", Name: "Alpha"}, &Town{ID: "2", AGS: "02", Name: "Beta Stadt"}
	js := []RegisterJunction{
		{Code: 1, Name: "Nord", Type: "AS", Lat: 50, Lon: 9.0, Town: alpha},
		{Code: 3, Name: "Mitte", Type: "AK", Lat: 50, Lon: 9.2},
		{Code: 4, Name: "Offenbach", Type: "AK", Lat: 50, Lon: 9.3},
		{Code: 5, Name: "Süd", Type: "AD", Lat: 50, Lon: 9.4, Town: beta},
	}
	return Register{Junctions: js, Line: [][]RegisterPoint{
		{{1, 50, 9.0, 0, false}, {2, 50, 9.1, -1, false}, {3, 50, 9.2, 1, false}, {4, 50, 9.3, 2, false}, {5, 50, 9.4, 3, false}, {6, 50, 9.5, -1, false}, {6, 50, 9.5, -1, false}},
		{{9, 52, 12, -1, false}},
	}}
}

// A point is at a junction within 300 m (plus its distance off the line),
// else between the junctions behind and ahead of it; a point past a chain's
// end has none ahead; an empty line projects nothing.
func TestProjectOnTheRegistersLine(t *testing.T) {
	r := reg()
	for _, c := range []struct {
		name       string
		p          ll
		lo, hi, at int
	}{
		{"at Nord", ll{50.001, 9.002}, 0, 0, 0},
		{"at Mitte from the far segment", ll{50, 9.203}, 1, 1, 1},
		{"between Mitte and Offenbach", ll{50, 9.25}, 1, 2, -1},
		{"500 m past Mitte", ll{50, 9.207}, 1, 2, -1},
		{"past the unnamed point", ll{50, 9.12}, 0, 1, -1},
		{"past the end", ll{50.01, 9.6}, 3, -1, -1},
		{"on the lone chain", ll{52, 12.001}, -1, -1, -1},
	} {
		o, ok := r.project(c.p)
		if !ok || o.lo != c.lo || o.hi != c.hi || o.at != c.at {
			t.Errorf("%s: %+v %v", c.name, o, ok)
		}
	}
	// Before a chain that starts with no junction: none behind it.
	w := Register{Junctions: r.Junctions, Line: [][]RegisterPoint{{{2, 50, 9.1, -1, false}, {3, 50, 9.2, 1, false}}}}
	if o, _ := w.project(ll{50, 9.0}); o.lo != -1 || o.hi != 1 || o.at != -1 {
		t.Errorf("before the start: %+v", o)
	}
	if o, _ := r.project(ll{50.01, 9.5}); o.offM < 1000 || o.offM > 1200 {
		t.Errorf("off the line: %v m", o.offM)
	}
	if _, ok := (Register{Junctions: r.Junctions}).project(ll{50, 9}); ok {
		t.Error("an empty line projected")
	}
}

// A name stands for the one junction it folds to (type word and number
// dropped), or for the one junction of its class a "…er Kreuz" or "…er
// Dreieck" names; none when none or several do.
func TestJunctionByName(t *testing.T) {
	r := reg()
	r.Junctions = append(r.Junctions, RegisterJunction{Name: "Mitte", Type: "AS"}, RegisterJunction{Name: "Offenbach-Ost", Type: "AK"})
	for name, want := range map[string]int{
		"AS Nord (1)":         0,
		"Anschlussstelle Süd": 3,
		"Offenbacher Kreuz":   -1, // two AKs start with offenbach
		"Süder Dreieck":       3,
		"Nordkreuz":           -1,
		"Mitte":               -1, // two named Mitte
		"Unbekannt":           -1,
		"AS (12)":             -1,
		" ":                   -1,
	} {
		if got := r.junctionByName(name); got != want {
			t.Errorf("%q: %d, want %d", name, got, want)
		}
	}
	if got := reg().junctionByName("Offenbacher Kreuz"); got != 2 {
		t.Errorf("Offenbacher Kreuz: %d", got)
	}
	if got := reg().junctionByName("Offenbach Kreuz"); got != 2 {
		t.Errorf("Offenbach Kreuz: %d", got)
	}
	if got := reg().junctionByName("Nordener Kreuz"); got != -1 {
		t.Errorf("no AK Norden: %d", got)
	}
}

// A place name stands for the junctions named so, or whose town is so
// named, whole or as a first word.
func TestNamedJunctions(t *testing.T) {
	r := reg()
	for name, want := range map[string][]int{"Alpha": {0}, "Mitte": {1}, "Beta": {3}, "Bet": nil, "": nil, "Gamma": nil} {
		if got := r.namedJunctions(name); !slices.Equal(got, want) {
			t.Errorf("%q: %v, want %v", name, got, want)
		}
	}
}

// A stretch's town is its earlier junction's, else its later one's.
func TestPlaceTakesTheTownOfTheEarlierJunction(t *testing.T) {
	r := reg()
	if p := r.place(3, 0); p.From.Name != "Nord" || p.To.Name != "Süd" || p.Town.Name != "Alpha" || p.lo != 0 || p.hi != 3 {
		t.Errorf("Nord..Süd: %+v", p)
	}
	if p := r.place(2, 3); p.Town == nil || p.Town.Name != "Beta Stadt" {
		t.Errorf("Offenbach..Süd: %+v", p.Town)
	}
	if p := r.place(1, 2); p.Town != nil {
		t.Errorf("Mitte..Offenbach: %+v", p.Town)
	}
}

// A point within 2 km of the line places by the line; a point farther, or
// none, by the named ends; else nothing.
func TestPlaceOn(t *testing.T) {
	r := reg()
	between := r.placeOn([]ll{{50, 9.25}}, []string{"Nord", "Süd"})
	if between.From.Name != "Mitte" || between.To.Name != "Offenbach" {
		t.Errorf("between: %+v", between)
	}
	if at := r.placeOn([]ll{{50, 9.3}}, nil); at.From.Name != "Offenbach" || at.To.Name != "Offenbach" {
		t.Errorf("at: %+v", at)
	}
	if far := r.placeOn([]ll{{50.05, 9.25}}, []string{"Süd", "Nord"}); far.From.Name != "Nord" || far.To.Name != "Süd" {
		t.Errorf("far, by its ends: %+v", far)
	}
	if past := r.placeOn([]ll{{50, 9.51}}, nil); past.From.Name != "Süd" || past.To.Name != "Süd" {
		t.Errorf("past the end, by the junction behind: %+v", past)
	}
	for name, p := range map[string]Placement{
		"far, no ends":     r.placeOn([]ll{{50.05, 9.25}}, []string{"Unbekannt"}),
		"no point":         r.placeOn(nil, nil),
		"no junctions":     Register{}.placeOn([]ll{{50, 9}}, []string{"Nord"}),
		"the lone chain":   r.placeOn([]ll{{52, 12}}, nil),
		"an empty line":    Register{Junctions: r.Junctions}.placeOn([]ll{{50, 9}}, nil),
		"no junction near": Register{Junctions: r.Junctions, Line: [][]RegisterPoint{{{2, 50, 9.1, -1, false}, {6, 50, 9.5, -1, false}}}}.placeOn([]ll{{50, 9.2}}, nil),
	} {
		if p.Placed() {
			t.Errorf("%s: placed %+v", name, p)
		}
	}
}

func TestSectionEndsAndOperatorDirection(t *testing.T) {
	if sectionEnds(nil) != nil {
		t.Error("nil section")
	}
	if got := sectionEnds(strp(" Nord  -  Süd ")); !slices.Equal(got, []string{"Nord", "Süd"}) {
		t.Errorf("pair: %q", got)
	}
	if got := sectionEnds(strp(" Nord-Ost ")); !slices.Equal(got, []string{"Nord-Ost"}) {
		t.Errorf("one: %q", got)
	}
	long := "A -> " + string(make([]byte, 100))
	for in, want := range map[*string]string{nil: "", strp("Nord  ->   Süd "): "Nord → Süd", strp("Nord - Süd"): "", &long: ""} {
		if got := operatorDirection(in); got != want {
			t.Errorf("%v: %q", in, got)
		}
	}
}

// The sense of travel: the destination's side of the stretch, else the
// origin's opposite side, else the order of the two named ends.
func TestTravelSense(t *testing.T) {
	r := reg()
	p := r.place(1, 2)
	for _, c := range []struct {
		text string
		ends []string
		want int
	}{
		{"Mitte → Süd", nil, 1},
		{"Mitte → Nord", nil, -1},
		{"Mitte → Beta", nil, 1},
		{"Süd → Unbekannt", nil, -1},
		{"Nord → Unbekannt", nil, 1},
		{"Unfall Richtung Alpha, Stau", nil, -1},
		{"X → Offenbach", []string{"Mitte", "Offenbach"}, 1},
		{"X → Y", []string{"Offenbach", "Mitte"}, -1},
		{"X → Y", []string{"Mitte", "Mitte"}, 0},
		{"X → Y", []string{"Mitte", "Unbekannt"}, 0},
		{"X → Y", []string{"Mitte"}, 0},
		{"", nil, 0},
		{"X → Offenbach", nil, 0},
		{"X → Mitte", nil, 0},
	} {
		if got := r.travelSense(p, c.text, c.ends); got != c.want {
			t.Errorf("%q %v: %d, want %d", c.text, c.ends, got, c.want)
		}
	}
	// A name on both sides says nothing.
	r.Junctions[3].Name = "Nord"
	if got := r.travelSense(p, "X → Nord", nil); got != 0 {
		t.Errorf("both sides: %d", got)
	}
}

// The operator's items by their point, else their title's stretch, in the
// direction of travel its subtitle signs; any other family's by its point
// alone, in register order.
func TestPlaceSituation(t *testing.T) {
	r := reg()
	road := "A1"
	op := func(loc *geo.Point, title string, sub *string) Situation {
		return Situation{Family: MotorwayFamily, Road: &road, Headline: title, Location: loc, Subtitle: sub}
	}
	names := func(p Placement) [2]string {
		if !p.Placed() {
			return [2]string{}
		}
		return [2]string{p.From.Name, p.To.Name}
	}
	for _, c := range []struct {
		name string
		s    Situation
		want [2]string
	}{
		{"by the stretch, against the order", op(nil, "A1 | Offenbach - Mitte", strp("Süd -> Nord")), [2]string{"Offenbach", "Mitte"}},
		{"by the stretch, with the order", op(nil, "A1 | Offenbach - Mitte", strp("Nord -> Süd")), [2]string{"Mitte", "Offenbach"}},
		{"by the stretch, no direction", op(nil, "A1 | Offenbach - Mitte", nil), [2]string{"Mitte", "Offenbach"}},
		{"by the stretch, both ways", op(nil, "A1 | Offenbach - Mitte", strp("Nord -> beide Richtungen")), [2]string{"Mitte", "Offenbach"}},
		{"by the point, against the order", op(&geo.Point{Lat: 50, Lon: 9.25}, "A1 | X - Y", strp("Süd -> Nord")), [2]string{"Offenbach", "Mitte"}},
		{"at one junction", op(&geo.Point{Lat: 50, Lon: 9.3}, "A1 | X - Y", strp("Süd -> Nord")), [2]string{"Offenbach", "Offenbach"}},
		{"by no stretch", op(nil, "A1 | X - Y", strp("Süd -> Nord")), [2]string{}},
		{"a message by its point", Situation{Family: "r1", Road: &road, Location: &geo.Point{Lat: 50, Lon: 9.25}, Subtitle: strp("Süd -> Nord")}, [2]string{"Mitte", "Offenbach"}},
		{"a message by no point", Situation{Family: "r1", Road: &road, Headline: "A1 | Offenbach - Mitte"}, [2]string{}},
	} {
		if got := names(PlaceSituation(r, c.s, MotorwayFamily)); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

// A junction's kilometre is walked along the chains in road order: a gap
// between two chains adds nothing, a point of no junction is counted, a
// spur's junctions take the kilometre of the main point nearest its first
// point; one decimal.
func TestJunctionKmWalksTheChainsAndNotTheirGaps(t *testing.T) {
	pt := func(code, next int, lat, lon float64) LCLPoint {
		return LCLPoint{Code: code, Type: 1, Subtype: 3, Name: "J" + strconv.Itoa(code), Next: next, Lat: lat, Lon: lon}
	}
	unnamed := pt(2, 3, 50, 9.1)
	unnamed.Name = ""
	r := RegisterOf([]LCLPoint{
		pt(1, 2, 50, 9.0), unnamed, pt(3, 4, 50, 9.2), pt(4, 0, 50, 9.3),
		pt(10, 11, 50, 9.6), pt(11, 12, 50, 9.7), pt(12, 0, 50, 9.8),
		// a spur of two points branching off beside 3, the later its far end
		pt(20, 21, 50.001, 9.201), pt(21, 0, 50.02, 9.21),
	})
	step := metresBetween(LatLon{50, 9.0}, LatLon{50, 9.1}) / 1000
	round := func(v float64) float64 { return math.Round(v*10) / 10 }
	want := map[int]float64{1: 0, 3: round(2 * step), 4: round(3 * step), 10: round(3 * step), 11: round(4 * step), 12: round(5 * step), 20: round(2 * step), 21: round(2 * step)}
	if len(r.Junctions) != len(want) {
		t.Fatalf("junctions %+v", r.Junctions)
	}
	for _, j := range r.Junctions {
		if j.Km == nil || *j.Km != want[j.Code] {
			t.Errorf("%d: km %v, want %v", j.Code, j.Km, want[j.Code])
		}
	}
	if *r.Junctions[1].Km != 14.3 {
		t.Errorf("one decimal: %v", *r.Junctions[1].Km)
	}
	// only spurs: no main point to take a kilometre from; each chain is walked
	only := RegisterOf([]LCLPoint{pt(1, 2, 50, 9.0), pt(2, 0, 50, 9.1)})
	if *only.Junctions[1].Km != round(step) {
		t.Errorf("a short road: %v", *only.Junctions[1].Km)
	}
}

func TestRegisterOfKeepsTheNamedServiceAreas(t *testing.T) {
	r := RegisterOf([]LCLPoint{
		{Code: 1, Type: 1, Subtype: 3, Name: "Nord", Next: 2, Lat: 50, Lon: 9.0},
		{Code: 2, Type: 3, Subtype: 3, Name: "Rasthof Nord", Next: 3, Lat: 50, Lon: 9.1},
		{Code: 3, Type: 3, Subtype: 3, Name: "", Next: 4, Lat: 50, Lon: 9.2},
		{Code: 4, Type: 3, Subtype: 4, Name: "Rastplatz", Next: 5, Lat: 50, Lon: 9.3},
		{Code: 5, Type: 1, Subtype: 3, Name: "Süd", Lat: 50, Lon: 9.4},
	})
	if want := []ServicePoint{{Code: 2, Name: "Rasthof Nord", Lat: 50, Lon: 9.1}}; !slices.Equal(r.Services, want) {
		t.Errorf("services %+v", r.Services)
	}
}
