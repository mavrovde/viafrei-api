package roads

import (
	"reflect"
	"slices"
	"testing"
	"time"
)

func ip(n int) *int { return &n }

func sp(s string) *string { return &s }

// The facts read as the platform's entryFactsOf reads them: numbers or
// numeric strings, the senses at the moment else every record's, the lane
// rule, the management types flattened, the line's two ends.
func TestEntryFactsOf(t *testing.T) {
	if EntryFactsOf(nil) != nil || EntryFactsOf("x") != nil {
		t.Error("no object is no facts")
	}
	f := EntryFactsOf(map[string]any{
		"pri": 12345.0, "sec": "678", "sensesNow": []any{[]any{"positive"}, "positive"}, "senses": []any{"negative"},
		"restricted": 1.0, "total": 3.0, "inuse": 2.0, "shoulder": "closed", "speed": "80", "mgmt": []any{[]any{"laneClosures", "narrowLanes"}, []any{"laneClosures"}},
		"works": "  Fahrbahnerneuerung ", "line": "50.1 8.1 50.2 8.2 50.3 8.3",
	})
	want := &EntryFacts{LcdFrom: ip(12345), LcdTo: ip(678), Senses: []string{"positive"}, LanesRestricted: ip(1), LanesTotal: ip(3), LanesClosed: ip(1),
		HardShoulderClosed: true, SpeedKmh: ip(80), Management: []string{"laneClosures", "narrowLanes"}, WorksType: sp("Fahrbahnerneuerung"),
		Ends: []LatLon{{50.1, 8.1}, {50.3, 8.3}}}
	if !reflect.DeepEqual(f, want) {
		t.Errorf("facts: %+v", f)
	}
	// An old value: every record's senses, the closed lanes counted, no
	// works, a one-point line; junk numbers are none.
	f = EntryFactsOf(map[string]any{"senses": []any{"negative", "negative", " ", 3.0}, "closed": []any{"lane1", "lane2", "lane1", "x"},
		"works": " ", "line": "50 8", "pri": "", "sec": "x", "speed": true, "total": 2.0, "inuse": 3.0})
	if !slices.Equal(f.Senses, []string{"negative"}) || f.LanesClosed != nil || f.WorksType != nil || len(f.Ends) != 1 || f.LcdFrom != nil || f.LcdTo != nil || f.SpeedKmh != nil {
		t.Errorf("old: %+v", f)
	}
	f = EntryFactsOf(map[string]any{"closed": []any{"lane1", "lane2", "lane1"}, "line": "50 x 8 9"})
	if *f.LanesClosed != 2 || len(f.Ends) != 0 || f.HardShoulderClosed {
		t.Errorf("listed: %+v", f)
	}
	f = EntryFactsOf(map[string]any{"width": 0.0, "total": 2.0, "closed": []any{"x"}, "line": "50"})
	if *f.LanesClosed != 2 || len(f.Ends) != 0 {
		t.Errorf("width 0: %+v", f)
	}
	if f = EntryFactsOf(map[string]any{"line": 5.0}); len(f.Ends) != 0 || f.LanesClosed != nil {
		t.Errorf("no line: %+v", f)
	}
}

// The impact from the publisher's fields only, in the platform's order.
func TestRecordImpact(t *testing.T) {
	codes := func(is []Impact) []string {
		var out []string
		for _, i := range is {
			out = append(out, i.Code)
		}
		return out
	}
	for _, c := range []struct {
		name string
		typ  *string
		f    *EntryFacts
		want []string
	}{
		{"nothing", nil, nil, nil},
		{"closed", sp("roadworks"), &EntryFacts{Management: []string{"roadClosed", "narrowLanes", "contraflow", "singleAlternateLineTraffic"}, HardShoulderClosed: true, SpeedKmh: ip(60)},
			[]string{"full_closure", "narrow_lanes", "contraflow", "alternate_one_lane", "hard_shoulder_closed", "speed_limit"}},
		{"carriageway", sp("reroutingManagement"), &EntryFacts{Management: []string{"laneOrCarriagewayClosed"}, SpeedKmh: ip(130)}, []string{"carriageway_closed", "detour_signed"}},
		{"lanes", sp("abnormalTraffic"), &EntryFacts{LanesClosed: ip(1), LanesTotal: ip(3)}, []string{"lanes_closed", "jam"}},
		{"listed", sp("accident"), &EntryFacts{Management: []string{"laneClosures"}, LanesRestricted: ip(2), SpeedKmh: ip(0)}, []string{"lanes_closed", "danger"}},
		{"restricted", sp("other"), &EntryFacts{LanesRestricted: ip(1), LanesClosed: ip(0)}, []string{"lanes_restricted"}},
	} {
		if got := codes(RecordImpact(c.typ, c.f)); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v", c.name, got)
		}
	}
	if i := RecordImpact(nil, &EntryFacts{LanesClosed: ip(1), LanesTotal: ip(3)}); *i[0].N != 1 || *i[0].Of != 3 {
		t.Errorf("counts: %+v", i)
	}
	if i := RecordImpact(nil, &EntryFacts{SpeedKmh: ip(80)}); *i[0].Kmh != 80 {
		t.Errorf("speed: %+v", i)
	}
}

// A plan is placed by its location codes, else its point or its line's
// ends, else its title's two ends; one direction negative reads against the
// register.
func TestPlacePlan(t *testing.T) {
	r := reg()
	names := func(p Placement) string {
		if !p.Placed() {
			return ""
		}
		return p.From.Name + "-" + p.To.Name
	}
	for _, c := range []struct {
		name  string
		r     Register
		at    *LatLon
		title *string
		f     *EntryFacts
		want  string
	}{
		{"junction codes", r, nil, nil, &EntryFacts{LcdFrom: ip(4), LcdTo: ip(1)}, "Nord-Offenbach"},
		{"a point code", r, nil, nil, &EntryFacts{LcdFrom: ip(2), LcdTo: ip(99)}, "Nord-Mitte"},
		{"unknown code, a point", r, &LatLon{50, 9.3}, nil, &EntryFacts{LcdFrom: ip(99)}, "Offenbach-Offenbach"},
		{"a point code off any chain", Register{Junctions: r.Junctions}, nil, sp("A3 von Mitte (AK) nach Süd (AD) Arbeiten"), &EntryFacts{LcdFrom: ip(2)}, "Mitte-Süd"},
		{"line ends", r, nil, nil, &EntryFacts{Ends: []LatLon{{50, 9.2}, {50, 9.4}}}, "Mitte-Süd"},
		{"title ends", r, nil, sp("Erneuerung - A3 von Nord (AS) nach Mitte (AK) Erneuerung 1.0"), nil, "Nord-Mitte"},
		{"negative", r, nil, nil, &EntryFacts{LcdFrom: ip(1), LcdTo: ip(3), Senses: []string{"negative"}}, "Mitte-Nord"},
		{"both", r, nil, nil, &EntryFacts{LcdFrom: ip(1), LcdTo: ip(3), Senses: []string{"negative", "both"}}, "Nord-Mitte"},
		{"two senses", r, nil, nil, &EntryFacts{LcdFrom: ip(1), LcdTo: ip(3), Senses: []string{"negative", "positive"}}, "Nord-Mitte"},
		{"nothing", r, nil, sp("Arbeiten"), &EntryFacts{}, ""},
		{"no title", r, nil, nil, nil, ""},
		{"no register", Register{}, &LatLon{50, 9.3}, nil, nil, ""},
	} {
		if got := names(PlacePlan(c.r, c.at, c.title, c.f)); got != c.want {
			t.Errorf("%s: %q", c.name, got)
		}
	}
	one := Register{Junctions: r.Junctions[:1], Line: r.Line}
	if p := PlacePlan(one, nil, nil, &EntryFacts{LcdFrom: ip(1), Senses: []string{"negative"}}); names(p) != "Nord-Nord" {
		t.Errorf("one junction: %q", names(p))
	}
}

// Where is the cleaned section, else the works name, never the bare road.
func TestPlanWhereOf(t *testing.T) {
	if w := PlanWhereOf(sp("A 3"), sp("Montabaur - Dernbach: null"), "A3"); *w != "Montabaur - Dernbach" {
		t.Errorf("name: %v", *w)
	}
	if w := PlanWhereOf(sp("AS Nord"), sp("x"), "A3"); *w != "AS Nord" {
		t.Errorf("section: %v", *w)
	}
	if PlanWhereOf(nil, sp("null"), "A3") != nil {
		t.Error("nothing")
	}
}

// The rows judged: strategies by StrategiesOf, each plan with its place,
// window, facts and impact, the plans counted beyond those listed.
func TestMotorwayPlansOf(t *testing.T) {
	from, to := time.Date(2026, 12, 7, 20, 0, 0, 0, time.UTC), time.Date(2026, 12, 8, 5, 0, 0, 0, time.UTC)
	lat, lon := 50.0, 9.3
	rows := []StrategyRow{
		{Family: "routing_bab", SourceID: "s", PublicationID: "1", Road: "A3", EventType: sp("reroutingManagement"), NowInForce: true, Words: sp("Umleitung über A5 - null")},
		{Family: "roadworks_akd", SourceID: "a", PublicationID: "2", Road: "A3", EventType: sp("roadworks"), Name: sp("A3 von Nord (AS) nach Mitte (AK) Arbeiten"),
			Section: sp("A3"), WindowFrom: &from, WindowTo: &to, NowInForce: false, OnRoad: ip(5), Windows: ip(3), Lat: &lat, Lon: &lon,
			Facts: map[string]any{"mgmt": []any{"roadClosed"}}},
		{Family: "roadworks_akd", SourceID: "a", PublicationID: "3", Road: "A3", NowInForce: true, OnRoad: ip(5)},
		{Family: "other", SourceID: "o", PublicationID: "4", Road: "A3"},
	}
	r := reg()
	p := MotorwayPlansOf(rows, []SourceCheck{{Family: "routing_bayern"}}, &r)
	if len(p.Strategies) != 1 || *p.Strategies[0].Words != "Umleitung über A5" || len(p.Plans) != 2 || p.More != 3 || !p.Placed || len(p.Stale) != 1 {
		t.Fatalf("judged: %+v", p)
	}
	a := p.Plans[0]
	if a.ID != "a#2" || *a.Where != "A3 von Nord (AS) nach Mitte (AK) Arbeiten" || a.MoreWindows != 2 || a.Now || a.At.Lon != 9.3 ||
		a.Impact[0].Code != "full_closure" || a.Place.From.Name != "Offenbach" || !a.From.Equal(from) {
		t.Errorf("plan: %+v", a)
	}
	if *a.What.Measure != "Arbeiten" || !slices.Equal(a.What.Terms, []string{"works"}) || a.What.Code != nil || a.Direction.Kind != "unknown" || a.Place.By != "viafrei" || a.Place.Point.Lon != 9.3 {
		t.Errorf("plan entry: %+v", a)
	}
	if b := p.Plans[1]; b.Where != nil || b.What.Measure != nil || b.Place.Point != nil || b.Direction.Kind != "unknown" || b.At != nil || b.Facts != nil || b.MoreWindows != 0 || len(b.Impact) != 0 || b.Place.Placed() || !b.Now {
		t.Errorf("bare plan: %+v", b)
	}
	none := MotorwayPlansOf(nil, nil, nil)
	if none.Plans == nil || none.Stale == nil || none.More != 0 || none.Placed {
		t.Errorf("none: %+v", none)
	}
	rows[1].Facts = map[string]any{"senses": []any{"negative"}, "works": "Offenbach, Grünpflege"}
	if q := MotorwayPlansOf(rows[1:2], nil, &r); q.Plans[0].Direction.Kind != "toward" || *q.Plans[0].Direction.Toward != "Alpha" || *q.Plans[0].What.Measure != "Grünpflege" {
		t.Errorf("toward: %+v", q.Plans[0])
	}
	if q := MotorwayPlansOf(rows[1:2], nil, nil); q.Placed || q.Plans[0].Place.Placed() || q.Plans[0].Place.Point.Lat != 50 || q.Plans[0].Direction.Kind != "unknown" {
		t.Errorf("no register: %+v", q)
	}
	if !slices.Equal(PlanReadFamilies(), []string{"routing_bab", "routing_bayern", "routing_dvl_ni", "roadworks_akd"}) {
		t.Errorf("families: %v", PlanReadFamilies())
	}
}
