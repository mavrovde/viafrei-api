package roads

import (
	"cmp"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/ampel"
	"github.com/mavrovde/viafrei-api/internal/domain/streets"
	"github.com/mavrovde/viafrei-api/internal/domain/vg250"
)

var aroundNow = time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

// platformAround are the platform's around bounds, the defaults of the
// roads.around_* settings, as the tests read them.
var platformAround = AroundSettings{OnRoadM: 2000, ReachM: 5000, IPAreaM: 5000, ListMax: 30, LineMarginKm: 15, VG250BelowKm: 25, TownsMax: 12000}

func aroundIn(pos LatLon, r float64, rows ...AroundRow) AroundInput {
	return AroundInput{Register: exitWorld(), At: pos, RadiusM: r, Rows: rows, Now: aroundNow, Set: platformAround}
}

func jamRow(id string, tail, head *LatLon, delay int, dirs ...string) AroundRow {
	df := float64(delay)
	sig := ampel.Signal{Kind: ampel.SignalJam, DelayS: &df}
	l := 900.0
	p := []LatLon{}
	if tail != nil {
		p = append(p, *tail)
	}
	return AroundRow{Kind: AroundJam, ID: ptr(id), Points: p, Directions: dirs, Signal: &sig, Jam: &AroundJamFacts{Tail: tail, Head: head, DelayS: &delay, LengthM: &l}}
}

func kinds(a Around) []string {
	out := []string{}
	for _, i := range a.Items {
		out = append(out, i.Row.Kind)
	}
	return out
}

func TestMotorwayAroundOfOnRoad(t *testing.T) {
	works := ampel.Signal{Kind: ampel.SignalRoadworks, Scope: ampel.ScopeCarriageway}
	rows := []AroundRow{
		{Kind: AroundRoadworks, ID: ptr("w1"), Points: []LatLon{at(12), at(3)}, Directions: []string{"Alpha → Echo"}, Signal: &works},
		{Kind: AroundParking, ID: ptr("p1"), Points: []LatLon{at(8)}},
		{Kind: AroundParking, ID: ptr("far"), Points: []LatLon{{50.1, 9.2}}},
		{Kind: AroundCharging, ID: ptr("out"), Points: []LatLon{at(20)}},
		jamRow("j-ahead", ptr(at(14)), ptr(at(16)), 600),
		jamRow("j-in", ptr(at(9)), ptr(at(11)), 2400),
		jamRow("j-behind", ptr(at(7)), ptr(at(8)), 60),
		jamRow("j-other", ptr(at(13)), ptr(at(12)), 60),
	}
	in := aroundIn(at(10), 6000, rows...)
	in.Dir = SensePos
	in.Warnings = AroundDWDRows([]AroundDWDWarning{
		{Event: "GLÄTTE", Level: 2, Points: []LatLon{at(13), at(14), at(15)}},
		{Event: "HITZE", Level: 1, Points: []LatLon{at(2)}},
	}, aroundNow)
	in.Slippery = []LatLon{at(9)}
	a, ok := MotorwayAroundOf(in)
	if !ok || !a.OnRoad || a.Entry != nil || a.Near != 2 || a.Next == nil || a.Next.J != 2 {
		t.Fatalf("placement %+v", a)
	}
	want := []string{AroundJam, AroundJam, AroundJam, AroundRoadworks, AroundParking, AroundJam, AroundDWD}
	if got := kinds(a); !slices.Equal(got, want) {
		t.Fatalf("kinds %v, want %v", got, want)
	}
	byID := map[string]AroundItem{}
	for _, i := range a.Items {
		if i.Row.ID != nil {
			byID[*i.Row.ID] = i
		}
	}
	if j := byID["j-in"].Jam; j.Where != "in" || j.Weather == nil || j.Weather.Source != "road" {
		t.Fatalf("j-in %+v", j)
	}
	if j := byID["j-ahead"].Jam; j.Where != "ahead" || *j.ToEndMin != 3 || j.LastExit != -1 || j.Weather == nil || j.Weather.Hazard != "ice" || j.Weather.Source != "dwd" {
		t.Fatalf("j-ahead %+v", j)
	}
	if j := byID["j-behind"].Jam; j.Where != "behind" {
		t.Fatalf("j-behind %+v", j)
	}
	if j := byID["j-other"].Jam; j.Where != "other" {
		t.Fatalf("j-other %+v", j)
	}
	if w := byID["w1"]; w.At != at(12) || w.Side != SensePos || math.Abs(w.Along-2224) > 2 {
		t.Fatalf("works %+v", w)
	}
	if a.Stretch == nil || *a.Stretch != (Span{1, 3}) || a.Piece != nil {
		t.Fatalf("stretch %+v piece %+v", a.Stretch, a.Piece)
	}
	if a.Trip == nil || a.Trip.End != 4 || a.Trip.Jams != 2 || a.Trip.DelayS != 3000 {
		t.Fatalf("trip %+v", a.Trip)
	}
	acc := AroundAccount(in.Register, a, SensePos, []ampel.SightEntry{{Group: ampel.GroupOperator, State: ampel.SightFresh}})
	if acc.Lamp != LampRed || acc.Reason == nil || *acc.Reason != ReasonLongJam || len(acc.Reasons) != 4 {
		t.Fatalf("account %+v", acc)
	}
	twice := Around{Items: []AroundItem{byID["w1"], byID["w1"]}}
	if acc := AroundAccount(in.Register, twice, "", nil); len(acc.Reasons) != 1 || acc.Reasons[0].Count != 2 {
		t.Fatalf("a reason twice %+v", acc)
	}
	if c := AroundCounts(a.Items); c[AroundJam] != 4 || c[AroundParking] != 1 {
		t.Fatalf("counts %v", c)
	}
	if green := AroundAccount(in.Register, Around{}, "", []ampel.SightEntry{{Group: ampel.GroupOperator, State: ampel.SightFresh}}); green.Lamp != LampGreen || green.Reason != nil {
		t.Fatalf("green %+v", green)
	}
}

func TestMotorwayAroundOfOffRoad(t *testing.T) {
	jam := jamRow("j", ptr(at(16)), ptr(at(18)), 300)
	jam.Jam.DelayS = nil
	in := aroundIn(LatLon{50.12, 9.1}, 25000, jam)
	in.Chosen = &Span{Lo: 0, Hi: 3}
	in.Dir = SensePos
	a, ok := MotorwayAroundOf(in)
	if !ok || a.OnRoad || a.Entry == nil || a.Entry.J != 2 || a.Near != 2 || a.Next != nil {
		t.Fatalf("placement %+v", a)
	}
	j := a.Items[0].Jam
	if j.Where != "ahead" || j.LastExit != 3 || j.LastRest != nil {
		t.Fatalf("jam %+v", j)
	}
	if a.Trip == nil || a.Trip.End != 3 || a.Trip.Jams != 0 {
		t.Fatalf("trip %+v", a.Trip)
	}
	in.Dir = SenseNeg
	in.Chosen = &Span{Lo: 1, Hi: 3}
	if a, _ := MotorwayAroundOf(in); a.Trip.End != 1 || a.Items[0].Jam.Where != "other" {
		t.Fatalf("neg %+v", a.Trip)
	}
	in.Chosen = nil
	if a, _ := MotorwayAroundOf(in); a.Trip.End != 0 {
		t.Fatalf("neg to the road's end %+v", a.Trip)
	}
	// Ahead against the order: the last rest area and exit before the end.
	in.Rows = []AroundRow{jamRow("n", ptr(at(2)), ptr(at(1)), 60)}
	in.At = at(9)
	a, _ = MotorwayAroundOf(in)
	if j := a.Items[0].Jam; j.Where != "ahead" || j.LastRest == nil || *j.LastRest != "Rasthof Süd" || j.LastExit != -1 {
		t.Fatalf("neg jam %+v", j)
	}
	if a.Next == nil || a.Next.J != 2 {
		t.Fatalf("next behind: %+v", a.Next)
	}
	if n := NextEntry(in.Register.Junctions, at(19), SensePos, 4); n == nil || n.J != 3 {
		t.Fatalf("none ahead, the nearest: %+v", n)
	}
}

func TestMotorwayAroundOfEdges(t *testing.T) {
	// No line: no answer.
	in := aroundIn(at(1), 1000)
	in.Register.Line = nil
	if _, ok := MotorwayAroundOf(in); ok {
		t.Fatal("no line")
	}
	// Off the road with no Anschlussstelle: no answer.
	in = aroundIn(LatLon{50.1, 9.5}, 1000)
	for i := range in.Register.Junctions {
		in.Register.Junctions[i].Type = "AK"
	}
	if _, ok := MotorwayAroundOf(in); ok {
		t.Fatal("no entry")
	}
	if NearestEntry(in.Register.Junctions, at(0)) != nil {
		t.Fatal("an entry of none")
	}
	// A jam whose carriageway cannot be told, a jam with no point, a row
	// at the anchor, a register of no junction: no trip.
	none := jamRow("x", nil, nil, 0)
	unsure := jamRow("u", ptr(at(5)), nil, 0, "Nowhere → Elsewhere")
	byDir := jamRow("d", ptr(at(6)), nil, 0, "Alpha → Echo")
	here := AroundRow{Kind: AroundCamera, ID: ptr("c"), Points: []LatLon{at(4)}}
	in = aroundIn(at(4), 5000, none, unsure, byDir, here)
	a, _ := MotorwayAroundOf(in)
	for _, i := range a.Items {
		switch *i.Row.ID {
		case "u":
			if i.Jam.Sense != "" || i.Jam.Where != "" {
				t.Fatalf("unsure %+v", i.Jam)
			}
		case "d":
			if i.Jam.Sense != SensePos || i.Jam.Where != "ahead" {
				t.Fatalf("by direction %+v", i.Jam)
			}
		case "c":
			if i.Side != "" {
				t.Fatalf("at the anchor %+v", i)
			}
		}
	}
	reg := exitWorld()
	ch := Chainages(reg.Line)
	anchor, _ := SpotOn(reg.Line, ch, at(4))
	c := newAroundCtx(AroundInput{Register: reg, Dir: SensePos})
	c.in.Register.Junctions = nil
	if c.trip(anchor, true) != nil {
		t.Fatal("a trip on no junction")
	}
	c = newAroundCtx(AroundInput{Register: Register{Junctions: reg.Junctions}, Dir: SensePos})
	if c.trip(anchor, true) != nil {
		t.Fatal("a trip to an end off the line")
	}
	if j := c.jamAhead(anchor, true, AroundRow{Kind: AroundJam, Points: []LatLon{{10, 10}}}, ""); j.Where != "" {
		t.Fatalf("a jam off the line %+v", j)
	}
	// A DWD warning outside the radius, and a warning naming no hazard
	// before one that names one.
	in = aroundIn(at(10), 2000)
	in.Warnings = AroundDWDRows([]AroundDWDWarning{{Event: "X", Points: []LatLon{at(19)}}}, aroundNow)
	if a, _ := MotorwayAroundOf(in); len(a.Items) != 0 {
		t.Fatalf("a far warning %+v", a.Items)
	}
	in = aroundIn(at(10), 9000, jamRow("j", ptr(at(12)), ptr(at(13)), 0))
	in.Warnings = AroundDWDRows([]AroundDWDWarning{{Event: "HITZE", Points: []LatLon{at(12)}}, {Event: "NEBEL", Points: []LatLon{at(13)}}, {Event: "STURM", Points: []LatLon{at(12)}}}, aroundNow)
	in.Slippery = []LatLon{at(12), {10, 10}}
	a, _ = MotorwayAroundOf(in)
	if w := a.Items[0].Jam.Weather; w.Hazard != "fog" {
		t.Fatalf("hazard %+v", w)
	}
	// A warning at a point that is no junction: the junction nearest it.
	in = aroundIn(at(10), 9000)
	in.Warnings = AroundDWDRows([]AroundDWDWarning{{Event: "X", Points: []LatLon{at(12), at(11)}}}, aroundNow)
	if a, _ := MotorwayAroundOf(in); a.Items[0].Junction != 2 || a.Items[0].At != at(11) {
		t.Fatalf("warning at a plain point %+v", a.Items[0])
	}
}

func TestAroundRank(t *testing.T) {
	// A jam on the other side with weather ranks before a row, after one
	// ahead.
	in := aroundIn(at(10), 9000, jamRow("o", ptr(at(12)), ptr(at(11)), 0), AroundRow{Kind: AroundCamera, ID: ptr("c"), Points: []LatLon{at(10)}})
	in.Dir = SensePos
	in.Slippery = []LatLon{at(11)}
	a, _ := MotorwayAroundOf(in)
	if *a.Items[0].Row.ID != "o" {
		t.Fatalf("rank %v", kinds(a))
	}
	in.Slippery = nil
	if a, _ := MotorwayAroundOf(in); *a.Items[0].Row.ID != "c" {
		t.Fatalf("rank without weather %v", kinds(a))
	}
}

// A busy road: more rows than the list holds. Parking sites, however many
// and near, push no closure, works or warning off it; the order stays, and
// the places left are the nearest of the other rows. Without parking sites
// the list is its first rows, as the platform's.
func TestParkingPushesNoOperatorRowOffTheList(t *testing.T) {
	item := func(kind string, metres float64) AroundItem {
		return AroundItem{Row: AroundRow{Kind: kind}, Metres: metres}
	}
	var busy, bare Around
	for i := range 40 {
		busy.Items = append(busy.Items, item(AroundParking, float64(i)))
	}
	for _, i := range []AroundItem{item(AroundCharging, 100), item(AroundClosure, 200), item(AroundService, 300), item(AroundRoadworks, 400), item(AroundWarning, 500)} {
		busy.Items, bare.Items = append(busy.Items, i), append(bare.Items, i)
	}
	got := busy.Listed(30)
	if n := AroundCounts(got); len(got) != 30 || n[AroundParking] != 27 || n[AroundClosure] != 1 || n[AroundRoadworks] != 1 || n[AroundWarning] != 1 {
		t.Errorf("busy: %d rows, %v", len(got), n)
	}
	if !slices.IsSortedFunc(got, func(a, b AroundItem) int { return cmp.Compare(a.Metres, b.Metres) }) || got[26].Metres != 26 {
		t.Errorf("busy: not the nearest, in order: %+v", got)
	}
	// With no parking site: the first rows, a farther operator's row cut.
	if n := AroundCounts(bare.Listed(3)); n[AroundCharging] != 1 || n[AroundClosure] != 1 || n[AroundService] != 1 {
		t.Errorf("without parking: %v", n)
	}
	// The operator's rows alone fill it, and no more.
	busy.Items = busy.Items[:1]
	for i := range 40 {
		busy.Items = append(busy.Items, item(AroundRoadworks, float64(100+i)))
	}
	if got := busy.Listed(30); len(got) != 30 || got[0].Row.Kind != AroundRoadworks || got[29].Metres != 129 {
		t.Errorf("works alone: %d, first %+v", len(got), got[0])
	}
	if got := bare.Listed(5); len(got) != 5 {
		t.Errorf("a list that fits: %d", len(got))
	}
}

func TestAheadOf(t *testing.T) {
	reg := exitWorld()
	sig := ampel.Signal{Kind: ampel.SignalClosure, Scope: ampel.ScopeCarriageway}
	item := func(side string, kind string, dirs ...string) AroundItem {
		return AroundItem{Side: side, Row: AroundRow{Kind: kind, Points: []LatLon{at(10)}, Directions: dirs, Signal: &sig}}
	}
	for name, c := range map[string]struct {
		i    AroundItem
		dir  string
		want bool
	}{
		"no direction":      {item(SenseNeg, AroundClosure), "", true},
		"jam in":            {AroundItem{Jam: &JamAhead{Where: "in"}}, SensePos, true},
		"jam behind":        {AroundItem{Jam: &JamAhead{Where: "behind"}}, SensePos, false},
		"jam untold here":   {AroundItem{Jam: &JamAhead{}}, SensePos, true},
		"jam untold behind": {AroundItem{Side: SenseNeg, Jam: &JamAhead{}}, SensePos, false},
		"behind":            {item(SenseNeg, AroundClosure), SensePos, false},
		"a parking site":    {item(SensePos, AroundParking), SensePos, true},
		"no directions":     {item(SensePos, AroundClosure), SensePos, true},
		"its direction":     {item(SensePos, AroundWarning, "Alpha → Echo"), SensePos, true},
		"the other":         {item(SensePos, AroundRoadworks, "Echo → Alpha"), SensePos, false},
		"untold":            {item(SensePos, AroundClosure, "Nowhere → Elsewhere"), SensePos, true},
		"no point, untold":  {AroundItem{Side: SensePos, Row: AroundRow{Kind: AroundClosure, Directions: []string{"Nowhere → Elsewhere"}}}, SensePos, true},
	} {
		if got := AheadOf(reg, c.i, c.dir); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

func TestSenseOfCompass(t *testing.T) {
	js := exitWorld().Junctions
	for compass, want := range map[string]string{"north": SensePos, "south": SenseNeg, "east": "", "both": ""} {
		if got := SenseOfCompass(js, compass); got != want {
			t.Errorf("%s: %q", compass, got)
		}
	}
	east := []RegisterJunction{{Lat: 50, Lon: 9}, {Lat: 50, Lon: 10}}
	west := []RegisterJunction{{Lat: 50, Lon: 10}, {Lat: 50, Lon: 9}}
	south := []RegisterJunction{{Lat: 51, Lon: 9}, {Lat: 50, Lon: 9}}
	if SenseOfCompass(east, "west") != SenseNeg || SenseOfCompass(west, "west") != SensePos || SenseOfCompass(south, "south") != SensePos || SenseOfCompass(js[:1], "north") != "" {
		t.Fatal("compass")
	}
}

func TestJamHazardOfAndDark(t *testing.T) {
	for event, want := range map[string]string{"DICHTER NEBEL": "fog", "glätte": "ice", "ORKANBÖEN": "gusts", "STARKREGEN": "rain", "FROST": ""} {
		if got := JamHazardOf(event); got != want {
			t.Errorf("%s: %q", event, got)
		}
	}
	noon := time.Date(2026, 6, 21, 11, 0, 0, 0, time.UTC)
	if IsDark(50, 9, noon) || !IsDark(50, 9, noon.Add(12*time.Hour)) {
		t.Fatal("day and night")
	}
	if a := SunAltitudeDeg(50, 9, noon); a < 60 || a > 64 {
		t.Fatalf("midsummer noon at 50°N: %v", a)
	}
	if a := SunAltitudeDeg(50, -170, noon); a > 0 {
		t.Fatalf("night far west: %v", a)
	}
}

func TestPieceOf(t *testing.T) {
	reg := exitWorld()
	whole := reg.Line[0]
	two := [][]RegisterPoint{whole[:10], whole[11:]}
	if p := pieceOf(two, 1); p == nil || *p != (Span{3, 4}) {
		t.Fatalf("piece %+v", p)
	}
	// A spur: its piece is the main chain nearest its first point.
	spur := []RegisterPoint{{Code: 900, Lat: 50.005, Lon: 9.01, Junction: -1}, {Code: 901, Lat: 50.006, Lon: 9.02, Junction: -1}}
	three := [][]RegisterPoint{whole[:10], whole[11:], spur}
	if p := pieceOf(three, 2); p == nil || *p != (Span{0, 1}) {
		t.Fatalf("spur piece %+v", p)
	}
	plain := [][]RegisterPoint{{{Code: 1, Lat: 50, Lon: 9, Junction: -1}, {Code: 2, Lat: 50.1, Lon: 9, Junction: -1}}, {{Code: 3, Lat: 50.3, Lon: 9, Junction: -1}, {Code: 4, Lat: 50.4, Lon: 9, Junction: -1}}}
	if p := pieceOf(plain, 0); p != nil {
		t.Fatalf("a piece of no junction %+v", p)
	}
	if p := pieceOf(reg.Line, 0); p != nil {
		t.Fatalf("one chain %+v", p)
	}
}

func TestAroundRows(t *testing.T) {
	reg := exitWorld()
	title := "A1 | Alpha - Bravo"
	lat, lon := 50.03, 9.0
	listing := []RoadStatusLiveRow{{Kind: "closure", ID: "c1", Title: &title, Lat: &lat, Lon: &lon}}
	tt, ext := "JAM", "50.12,9,50.14,9"
	d := 120
	warnings := []MotorwayEventRow{{Road: "A1", Kind: "warning", ID: "j1", TrafficType: &tt, DelayS: &d, Extent: &ext, Lat: &lat, Lon: &lon},
		{Road: "A1", Kind: "warning", ID: "j2", TrafficType: &tt, SiteExtents: []*string{&ext}},
		{Road: "A1", Kind: "warning", ID: "w1", Lat: &lat, Lon: &lon},
		{Road: "A1", Kind: "warning", ID: "j3", TrafficType: &tt}}
	rows := AroundEventRows(reg, listing, warnings)
	var got []string
	for _, r := range rows {
		got = append(got, r.Kind+":"+*r.ID)
	}
	if !slices.Equal(got, []string{"closure:c1", "jam:j1", "jam:j2", "jam:j3", "warning:w1"}) {
		t.Fatalf("rows %v", got)
	}
	if rows[0].Signal.Kind != ampel.SignalClosure || rows[1].Jam == nil || *rows[1].Jam.DelayS != 120 || rows[1].Points[0] != (LatLon{50.12, 9}) {
		t.Fatalf("rows %+v", rows[:2])
	}
	stops := AroundStops([]ExitStop{{Kind: StopParking, ID: "p", At: at(1)}, {Kind: StopCharging, ID: "c", At: at(2)}})
	if stops[0].Kind != AroundParking || stops[1].Kind != AroundCharging {
		t.Fatalf("stops %+v", stops)
	}
	if s := AroundServices(reg); len(s) != 1 || *s[0].Name != "Rasthof Süd" || s[0].ID != nil {
		t.Fatalf("services %+v", s)
	}
	later := aroundNow.Add(time.Hour)
	ws := AroundDWDRows([]AroundDWDWarning{{Event: "NEBEL", Level: 2}, {Event: "X", From: &later}}, aroundNow)
	if ws[0].Signal == nil || ws[0].Hazard != "fog" || ws[1].Signal != nil {
		t.Fatalf("warnings %+v", ws)
	}
	if refOf(1) == nil {
		t.Fatal("refOf")
	}
}

func TestAroundMap(t *testing.T) {
	reg := exitWorld()
	in := aroundIn(at(10), 3000)
	a, _ := MotorwayAroundOf(in)
	f := AroundFrame(a, at(10), 3)
	if math.Abs(f.W-6.6) > 1e-9 || math.Abs(f.H-6.6) > 1e-9 {
		t.Fatalf("frame %+v", f)
	}
	off := LatLon{50.1, 9.2}
	in = aroundIn(off, 3000)
	a, _ = MotorwayAroundOf(in)
	if g := AroundFrame(a, off, 3); g.W <= 6.6 {
		t.Fatalf("an off-road frame holds the position: %+v", g)
	}
	line := AroundLine(reg.Line, f, 0)
	if len(line) != 1 || len(line[0]) != 5 || !line[0][2].Junction {
		t.Fatalf("line %+v", line)
	}
	if far := AroundLine(reg.Line, streets.Frame{X: -500, Y: -500, W: 1, H: 1}, 15); len(far) != 0 {
		t.Fatalf("a far frame %+v", far)
	}
	lines := []MapLine{
		{Road: "A1", Chains: [][]LatLon{{at(0), at(20)}}},
		{Road: "A9", Chains: [][]LatLon{{{50.1, 8.9}, {50.1, 9.1}}}},
		{Road: "A5", Chains: [][]LatLon{{{50.1, 8.9}, {50.1, 9.1}}, {{48, 8}, {48.1, 8}}}},
	}
	net := AroundNetwork(lines, "A1", f)
	if len(net) != 2 || net[0].Road != "A5" || len(net[0].Chains) != 1 {
		t.Fatalf("network %+v", net)
	}
	if o, ok := OtherRoad(lines, "A1", LatLon{50.1, 9.08}); !ok || o.Road != "A9" {
		t.Fatalf("other %+v %v", o, ok)
	}
	if _, ok := OtherRoad(lines, "A1", at(3)); ok {
		t.Fatal("the road is the nearest")
	}
	if _, ok := OtherRoad(lines[:1], "A1", at(3)); ok {
		t.Fatal("no other road")
	}
	w, s, e, n := TownBox(f, at(10))
	for _, q := range []LatLon{{s, w}, {n, e}} {
		if InFrame(f, FramePt(q)) {
			t.Fatalf("the town box does not hold the frame: %v", q)
		}
	}
	if !InFrame(f, FramePt(at(10))) {
		t.Fatal("the anchor is in its frame")
	}
}

// TestTheAroundFrameIsTheSameOnEveryMachine pins the recorded example's
// frame (getMotorwayAround, A10 west of Spandau) and the VG250 border point
// its clip cuts, to the last bit: the platform's JS arithmetic rounds every
// product, and a fused multiply-add (arm64) moved the frame's x and the
// clip's y in their last digits.
func TestTheAroundFrameIsTheSameOnEveryMachine(t *testing.T) {
	a := Around{OnRoad: true}
	a.Anchor.At = LatLon{Lat: 52.56529242836594, Lon: 13.12521395801488}
	f := AroundFrame(a, LatLon{Lat: 52.565, Lon: 13.125}, 5)
	if f.X != 494.05412645033914 || f.Y != 272.58821066933433 || f.W != 11 || f.H != 11 {
		t.Fatalf("frame %+v, want x 494.05412645033914, y 272.58821066933433, 11 by 11", f)
	}
	runs := vg250.Runs(RectOf(f))
	if len(runs) == 0 || len(runs[0].Runs) < 5 {
		t.Fatalf("runs %+v", runs)
	}
	if p := runs[0].Runs[4][0]; p.X != 505.05412645033914 || p.Y != 274.10736064404676 {
		t.Errorf("the border's clip point %+v, want x 505.05412645033914, y 274.10736064404676", p)
	}
}
