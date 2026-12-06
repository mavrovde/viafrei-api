package roads

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/ampel"
)

// exitWorld is a straight motorway north along longitude 9 from latitude
// 50: 21 points 0.01° apart (1 112 m), named junctions Alpha (AS, point 0),
// Bravo (AK, 5), Charlie (AS, 10), Delta (AS, 15, its town Foxtown) and
// Echo (AD, 20), and a Tank- und Rastanlage at point 4.
func exitWorld() Register {
	names := map[int]struct{ name, typ string }{0: {"Alpha", "AS"}, 5: {"Bravo", "AK"}, 10: {"Charlie", "AS"}, 15: {"Delta", "AS"}, 20: {"Echo", "AD"}}
	var r Register
	var chain []RegisterPoint
	for i := range 21 {
		lat := 50 + 0.01*float64(i)
		j := -1
		if n, ok := names[i]; ok {
			j = len(r.Junctions)
			r.Junctions = append(r.Junctions, RegisterJunction{Code: 100 + i, Name: n.name, Type: n.typ, Lat: lat, Lon: 9})
		}
		chain = append(chain, RegisterPoint{Code: 100 + i, Lat: lat, Lon: 9, Junction: j})
	}
	r.Junctions[3].Town = &Town{Name: "Foxtown"}
	r.Line = [][]RegisterPoint{chain}
	r.Services = []ServicePoint{{Code: 104, Name: "Rasthof Süd", Lat: 50.04, Lon: 9}}
	return r
}

func at(i float64) LatLon { return LatLon{50 + 0.01*i, 9} }

func event(kind, id string, p *LatLon, dirs ...string) ExitEvent {
	e := ExitEvent{Kind: kind, ID: id, IDs: []string{id}, Directions: dirs, Points: []LatLon{}}
	if p != nil {
		e.At = p
		e.Points = []LatLon{*p}
	}
	return e
}

func ptr[T any](v T) *T { return &v }

func ids(es []ExitWayEvent) []string {
	out := []string{}
	for _, e := range es {
		out = append(out, e.ID)
	}
	return out
}

func TestExitLiveOf(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	fresh := 30 * time.Minute
	recent, old := now.Add(-time.Minute), now.Add(-time.Hour)
	for name, c := range map[string]struct {
		in   ExitLiveInput
		want ExitLive
	}{
		"a summary never read":        {ExitLiveInput{Summary: &ExitSummary{Tick: &recent, Jams: 1}}, ExitLiveUnread},
		"a stale summary":             {ExitLiveInput{Summary: &ExitSummary{ReadAt: &old, Tick: &old, Jams: 1}}, ExitLiveUnread},
		"a summary of no sweep":       {ExitLiveInput{Summary: &ExitSummary{ReadAt: &recent}}, ExitLiveQuiet},
		"a summary of nothing":        {ExitLiveInput{Summary: &ExitSummary{ReadAt: &recent, Tick: &recent}}, ExitLiveQuiet},
		"a summary of nothing listed": {ExitLiveInput{Summary: &ExitSummary{ReadAt: &recent, Tick: &recent}, Listed: 2}, ExitLiveRead},
		"a summary of a jam":          {ExitLiveInput{Summary: &ExitSummary{ReadAt: &recent, Tick: &recent, Jams: 1}}, ExitLiveRead},
		"no sweep, others swept":      {ExitLiveInput{Newest: &recent}, ExitLiveQuiet},
		"no sweep at all":             {ExitLiveInput{}, ExitLiveUnread},
		"a sweep of nothing":          {ExitLiveInput{Tick: recent, Counts: []MotorwayCountRow{{Kind: "warning"}}}, ExitLiveQuiet},
		"a sweep with a listing":      {ExitLiveInput{Tick: recent, Listed: 1}, ExitLiveRead},
		"a sweep with a warning":      {ExitLiveInput{Tick: recent, Counts: []MotorwayCountRow{{Kind: "warning", N: 1, Jams: 1}}}, ExitLiveRead},
	} {
		if got := ExitLiveOf(c.in, now, fresh); got != c.want {
			t.Errorf("%s: %s, want %s", name, got, c.want)
		}
	}
}

func TestTheLiveRowsAsItems(t *testing.T) {
	lat, lon := 50.1, 9.0
	l := ListingEvent(RoadStatusLiveRow{Road: "A7", Kind: "closure", ID: "c1", Title: ptr("A7 | Alpha - Bravo"), Subtitle: ptr(" Alpha -> Echo"), Lat: &lat, Lon: &lon,
		Description: []any{"Abfahrt gesperrt"}})
	if l.Kind != "closure" || *l.Section != "Alpha - Bravo" || l.What != nil || !slices.Equal(l.Directions, []string{"Alpha → Echo"}) || *l.At != (LatLon{lat, lon}) || l.Scope != ampel.ScopeRamp || l.Blocked {
		t.Errorf("closure: %+v", l)
	}
	w := ListingEvent(RoadStatusLiveRow{Road: "A7", Kind: "roadworks", ID: "w1", Blocked: ptr("true")})
	if w.Kind != "roadworks" || !w.Blocked || w.At != nil || len(w.Points) != 0 || len(w.Directions) != 0 || w.Scope != ampel.ScopeCarriageway {
		t.Errorf("works: %+v", w)
	}
	if w := ListingEvent(RoadStatusLiveRow{Kind: "roadworks", Blocked: ptr("false")}); w.Blocked {
		t.Error("works the publisher does not block are blocked")
	}
	j := WarningEvent(MotorwayEventRow{Road: "A7", Kind: "warning", ID: "j1", TrafficType: ptr("stationaryTraffic"), Extent: ptr("50.1,9,50.12,9")})
	if j.Kind != "jam" || *j.Tail != (LatLon{50.1, 9}) || *j.Head != (LatLon{50.12, 9}) || j.Scope != "" {
		t.Errorf("jam: %+v", j)
	}
	j = WarningEvent(MotorwayEventRow{Kind: "warning", TrafficType: ptr("x"), Extent: ptr("50.1,9,50.12,9"), SiteExtents: []*string{ptr("50.2,9,50.21,9")}})
	if *j.Tail != (LatLon{50.2, 9}) {
		t.Errorf("a jam's sites chain before its own extent: %+v", j)
	}
	if w := WarningEvent(MotorwayEventRow{Kind: "warning", Extent: ptr("50.1,9,50.12,9")}); w.Kind != "warning" || w.Tail != nil {
		t.Errorf("warning: %+v", w)
	}
}

// The page's order: the closures and the blocked works, the other works,
// the jams, the other warnings.
func TestExitEventsOfIsThePagesOrder(t *testing.T) {
	got := ExitEventsOf(Register{}, []RoadStatusLiveRow{
		{Kind: "roadworks", ID: "w1", Title: ptr("A7 | Baustelle")}, {Kind: "closure", ID: "c1", Title: ptr("A7 | Sperrung")},
		{Kind: "roadworks", ID: "b1", Title: ptr("A7 | Vollsperrung"), Blocked: ptr("true")},
	}, []MotorwayEventRow{{Kind: "warning", ID: "o1"}, {Kind: "warning", ID: "j1", TrafficType: ptr("stationaryTraffic")}})
	var ids []string
	for _, e := range got {
		ids = append(ids, e.ID)
	}
	if !slices.Equal(ids, []string{"c1", "b1", "w1", "j1", "o1"}) {
		t.Errorf("order %v", ids)
	}
}

func TestFoldExitEvents(t *testing.T) {
	sec := ptr("Alpha - Bravo")
	a := event("closure", "a", ptr(at(1)), "Alpha → Echo")
	a.Section = sec
	b := event("closure", "b", ptr(at(2)), "Echo → Alpha")
	b.Section = sec
	c := event("closure", "c", ptr(at(1)), "Alpha → Echo")
	c.Section = sec
	blocked := b
	blocked.ID, blocked.IDs, blocked.Blocked = "d", []string{"d"}, true
	unnamed1, unnamed2 := event("closure", "e", nil), event("closure", "f", nil)
	got := FoldExitEvents([]ExitEvent{a, unnamed1, b, c, blocked, unnamed2})
	if len(got) != 4 || got[0].ID != "a" || !slices.Equal(got[0].IDs, []string{"a", "b", "c"}) ||
		!slices.Equal(got[0].Directions, []string{"Alpha → Echo", "Echo → Alpha"}) || !slices.Equal(got[0].Points, []LatLon{at(1), at(2)}) {
		t.Fatalf("fold: %+v", got)
	}
	if got[1].ID != "e" || got[2].ID != "d" || !slices.Equal(got[2].IDs, []string{"d"}) || got[3].ID != "f" {
		t.Errorf("the rows that do not fold: %+v", got[1:])
	}
	if len(a.IDs) != 1 || len(a.Points) != 1 {
		t.Error("the fold changed its input")
	}
	w := event("roadworks", "g", nil)
	w.What = ptr("Fahrbahnerneuerung")
	if k, ok := foldKeyOf(w); !ok || k != "roadworks\x010\x01\x01Fahrbahnerneuerung\x01" {
		t.Errorf("key %q %v", k, ok)
	}
}

func TestSenseOf(t *testing.T) {
	js := exitWorld().Junctions
	for _, c := range []struct {
		dir  string
		at   int
		want string
	}{
		{"Alpha → Echo", -1, SensePos},
		{"Echo → Alpha", -1, SenseNeg},
		{"Foxtown → Alpha", -1, SenseNeg},
		{"Nowhere → Echo", 2, SensePos},
		{"Nowhere → Alpha", 2, SenseNeg},
		{"Nowhere → Charlie", 2, ""},
		{"Alpha → Nowhere", 2, SensePos},
		{"Echo → Nowhere", 2, SenseNeg},
		{"Charlie → Nowhere", 2, ""},
		{"Nowhere → Echo", -1, ""},
		{"Alpha → Alpha", 0, ""},
		{"Alpha - Echo", 2, ""},
		{"Al → Echo", 2, SensePos},
	} {
		if got := SenseOf(js, c.dir, c.at); got != c.want {
			t.Errorf("%q at %d: %q, want %q", c.dir, c.at, got, c.want)
		}
	}
	for in, want := range map[string]string{
		"Hamburg-Othmarschen": "hamburg", "Bad Hersfeld": "bad hersfeld", "Bad": "bad", "St. Pauli (Hafen)": "st. pauli",
		"Großenkneten": "grossenkneten", "Würzburg/Heidingsfeld": "wurzburg", " (x) ": "", "Köln, Süd": "koln",
	} {
		if got := headOf(in); got != want {
			t.Errorf("headOf(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestChainagesAndSpots(t *testing.T) {
	p := func(lat, lon float64) RegisterPoint { return RegisterPoint{Lat: lat, Lon: lon, Junction: -1} }
	// Two pieces 0.1° apart, a spur off the first and an empty chain.
	line := [][]RegisterPoint{{p(50, 9), p(50.01, 9), p(50.02, 9)}, {}, {p(50.012, 9.001), p(50.012, 9.002)}, {p(50.12, 9), p(50.13, 9), p(50.14, 9)}}
	ch := Chainages(line)
	step := metresBetween(LatLon{50, 9}, LatLon{50.01, 9})
	gap := metresBetween(LatLon{50.02, 9}, LatLon{50.12, 9})
	if ch[1] != nil || ch[0][2] != ch[0][1]+metresBetween(LatLon{50.01, 9}, LatLon{50.02, 9}) || ch[0][1] != step {
		t.Errorf("first piece: %v", ch)
	}
	if ch[3][0] != ch[0][2]+gap {
		t.Errorf("the gap is not counted: %v", ch[3])
	}
	if ch[2][0] != ch[0][1] {
		t.Errorf("the spur does not start at its nearest main point: %v", ch[2])
	}
	s, ok := SpotOn(line, ch, LatLon{50.005, 9.001})
	if !ok || s.Chain != 0 || s.At.Lat != 50.005 || s.Along < step/2-1 || s.Along > step/2+1 || s.OffM < 60 || s.OffM > 80 {
		t.Errorf("spot %+v", s)
	}
	if s, _ := SpotOn(line, ch, LatLon{49.9, 9}); s.Along != 0 || s.At != (LatLon{50, 9}) {
		t.Errorf("before the line: %+v", s)
	}
	single := [][]RegisterPoint{{p(50, 9)}, {p(50.1, 9), p(50.1, 9)}}
	sc := Chainages(single)
	if s, _ := SpotOn(single, sc, LatLon{50.01, 9}); s.Chain != 0 || s.Along != 0 {
		t.Errorf("a one-point chain: %+v", s)
	}
	if s, _ := SpotOn(single, sc, LatLon{50.09, 9}); s.Chain != 1 || s.At != (LatLon{50.1, 9}) {
		t.Errorf("a zero-length segment: %+v", s)
	}
	if _, ok := SpotOn(nil, nil, LatLon{50, 9}); ok {
		t.Error("an empty line places a point")
	}
}

func TestExitWaysOfRefusesWhatItCannotMeasure(t *testing.T) {
	r := exitWorld()
	for name, in := range map[string]ExitInput{
		"no such junction":    {Register: r, Exit: 5},
		"a negative index":    {Register: r, Exit: -1},
		"no line":             {Register: Register{Junctions: r.Junctions}, Exit: 2},
		"off the road, no AS": {Register: Register{Junctions: []RegisterJunction{{Name: "Far", Type: "AK", Lat: 51, Lon: 9}}, Line: r.Line}, Exit: 0},
	} {
		if _, ok := ExitWaysOf(in); ok {
			t.Errorf("%s: answered", name)
		}
	}
}

func TestExitWaysOfListsEachCarriageway(t *testing.T) {
	r := exitWorld()
	jam := event("jam", "jam-pos", ptr(at(12)), "Echo → Alpha")
	jam.Tail, jam.Head = ptr(at(12)), ptr(at(13))
	shortJam := event("jam", "jam-short", ptr(at(8)), "Echo → Alpha")
	shortJam.Tail, shortJam.Head = ptr(at(8)), ptr(LatLon{50.08001, 9})
	tailOnly := event("jam", "jam-tail", nil)
	tailOnly.Tail = ptr(at(7))
	plainJam := event("jam", "jam-plain", ptr(at(11)))
	revJam := event("jam", "jam-neg", nil)
	revJam.At, revJam.Tail, revJam.Head = ptr(at(6)), nil, ptr(at(5))
	revJam.Points = []LatLon{*revJam.At}
	folded := event("closure", "folded", ptr(at(30)), "Alpha → Echo", "Echo → Alpha")
	folded.Points = append(folded.Points, at(4))
	events := []ExitEvent{
		event("closure", "pos-12", ptr(at(12)), "Alpha → Echo"),
		event("roadworks", "neg-9", ptr(at(9)), "Echo → Alpha"),
		event("warning", "both-10", ptr(at(10))),
		event("warning", "unplaced-dir", ptr(at(14)), "Nowhere → Elsewhere"),
		event("closure", "far-19", ptr(at(19)), "Alpha → Echo"),
		event("closure", "off-line", ptr(LatLon{50.1, 9.1}), "Alpha → Echo"),
		event("closure", "no-point", nil, "Alpha → Echo"),
		event("closure", "beyond", ptr(at(200))),
		folded, jam, shortJam, tailOnly, plainJam, revJam,
	}
	w, ok := ExitWaysOf(ExitInput{Register: r, Exit: 2, Live: ExitLiveRead, Events: events})
	if !ok || w.Live != ExitLiveRead {
		t.Fatal("not answered")
	}
	if w.Pos.Sense != SensePos || w.Pos.Towards != 4 || w.Neg.Sense != SenseNeg || w.Neg.Towards != 0 {
		t.Errorf("towards: %+v %+v", w.Pos, w.Neg)
	}
	if got, want := ids(w.Pos.Events), []string{"both-10", "jam-plain", "pos-12", "jam-pos", "jam-tail", "unplaced-dir", "folded"}; !slices.Equal(got, want) {
		t.Errorf("pos: %v, want %v", got, want)
	}
	if got, want := ids(w.Neg.Events), []string{"both-10", "neg-9", "jam-plain", "jam-short", "jam-tail", "jam-neg", "unplaced-dir", "folded"}; !slices.Equal(got, want) {
		t.Errorf("neg: %v, want %v", got, want)
	}
	for _, e := range append(w.Pos.Events, w.Neg.Events...) {
		switch e.ID {
		case "pos-12":
			if e.AlongM < 2223 || e.AlongM > 2225 || e.DistanceM != e.AlongM || e.Junction != 2 || e.By != at(12) {
				t.Errorf("pos-12 placed %+v", e.ExitPlaced)
			}
		case "folded":
			if e.By != at(4) || e.AlongM > -6671 || e.Junction != 1 {
				t.Errorf("folded placed at %+v", e.ExitPlaced)
			}
		case "jam-tail":
			if e.By != at(7) {
				t.Errorf("a jam is placed at its end: %+v", e.ExitPlaced)
			}
		}
	}
	quiet, _ := ExitWaysOf(ExitInput{Register: r, Exit: 2, Live: ExitLiveQuiet, Events: events})
	if len(quiet.Pos.Events)+len(quiet.Neg.Events) != 0 || quiet.Live != ExitLiveQuiet {
		t.Errorf("a quiet read listed %v %v", ids(quiet.Pos.Events), ids(quiet.Neg.Events))
	}
}

func TestExitWaysOfNamesTheNextStop(t *testing.T) {
	r := exitWorld()
	parking := ExitStop{Kind: StopParking, ID: "p", At: at(13)}
	charger := ExitStop{Kind: StopCharging, ID: "c", At: at(13), MaxPowerKw: ptr(300.0)}
	far := ExitStop{Kind: StopCharging, ID: "far", At: at(120)}
	w, _ := ExitWaysOf(ExitInput{Register: r, Exit: 2, Parking: []ExitStop{parking}, Charging: []ExitStop{charger, far}})
	if w.Live != "" || w.Pos.Next == nil || w.Pos.Next.ID != "p" || w.Neg.Next == nil || w.Neg.Next.Kind != StopService || *w.Neg.Next.Name != "Rasthof Süd" ||
		w.Neg.Next.ID != "58:1:104" || w.Neg.Next.Family != TMCRegisterFamily || w.Neg.Next.Junction != 1 {
		t.Errorf("next: %+v %+v", w.Pos.Next, w.Neg.Next)
	}
	atJunction := ExitStop{Kind: StopCharging, ID: "here", At: at(10)}
	w, _ = ExitWaysOf(ExitInput{Register: r, Exit: 2, Charging: []ExitStop{atJunction}})
	if w.Pos.Next.ID != "here" || w.Neg.Next.ID != "here" {
		t.Errorf("a stop at the junction is not next both ways: %+v %+v", w.Pos.Next, w.Neg.Next)
	}
	r.Services = nil
	w, _ = ExitWaysOf(ExitInput{Register: r, Exit: 4, Charging: []ExitStop{far}})
	if w.Pos.Next != nil || w.Neg.Next != nil || len(w.Pos.Events) != 0 {
		t.Errorf("a stop past %d m: %+v %+v", ExitNextM, w.Pos.Next, w.Neg.Next)
	}
}

func TestExitWaysOfOffTheLineAndUnnamed(t *testing.T) {
	r := exitWorld()
	// A junction 3 km off the line is anchored at the nearest Anschlussstelle.
	r.Junctions = append(r.Junctions, RegisterJunction{Name: "Abseits", Type: "AK", Lat: 50.155, Lon: 9.045})
	w, ok := ExitWaysOf(ExitInput{Register: r, Exit: 5, Charging: []ExitStop{{Kind: StopCharging, ID: "c", At: at(16)}}})
	if !ok || w.Pos.Next == nil || w.Pos.Next.AlongM < 1111 || w.Pos.Next.AlongM > 1113 {
		t.Errorf("off the line: %+v", w.Pos.Next)
	}
	for k := range r.Junctions {
		r.Junctions[k].Name = " "
	}
	if w, _ := ExitWaysOf(ExitInput{Register: r, Exit: 2}); w.Pos.Towards != -1 || w.Neg.Towards != -1 {
		t.Errorf("towards an unnamed junction: %d %d", w.Pos.Towards, w.Neg.Towards)
	}
	if got := itemJunctions(r.Junctions, nil); !slices.Equal(got, []int{-1}) {
		t.Errorf("no point: %v", got)
	}
	if got := junctionOf(r.Junctions, LatLon{55, 9}); got != -1 {
		t.Errorf("far from every junction: %d", got)
	}
	if got := fmt.Sprint(byDistance(ExitPlaced{DistanceM: 1, AlongM: 1}, ExitPlaced{DistanceM: 1, AlongM: -1}), cmpFloat(1, 1)); got != "1 0" {
		t.Errorf("order %s", got)
	}
}

func TestExitWaysOfLooksNoFurtherThanTheNextBound(t *testing.T) {
	// A road of 13 points 0.1° (11 km) apart: a charger at its far end lies
	// beyond ExitNextM along it.
	var chain []RegisterPoint
	for i := range 13 {
		chain = append(chain, RegisterPoint{Lat: 50 + 0.1*float64(i), Lon: 9, Junction: -1})
	}
	r := Register{Junctions: []RegisterJunction{{Name: "Start", Type: "AS", Lat: 50, Lon: 9}}, Line: [][]RegisterPoint{chain}}
	w, ok := ExitWaysOf(ExitInput{Register: r, Exit: 0, Charging: []ExitStop{{Kind: StopCharging, ID: "end", At: LatLon{51.2, 9}}, {Kind: StopCharging, ID: "near", At: LatLon{50.8, 9}}}})
	if !ok || w.Pos.Next == nil || w.Pos.Next.ID != "near" || w.Neg.Next != nil {
		t.Errorf("next: %+v %+v", w.Pos.Next, w.Neg.Next)
	}
}
