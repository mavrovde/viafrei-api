package roads

import (
	"math"
	"slices"
	"testing"
)

// The frame is the platform's (values from its projection).
func TestTheFrameIsThePlatformsProjection(t *testing.T) {
	for _, c := range []struct {
		p    LatLon
		x, y float64
	}{{LatLon{51, 9}, 220, 460.1751114275994}, {LatLon{52.52, 13.405}, 518.8128027311757, 282.0000995076898}} {
		if f := frameOf(c.p); math.Abs(f.x-c.x) > 1e-9 || math.Abs(f.y-c.y) > 1e-9 {
			t.Errorf("%v: %v", c.p, f)
		}
	}
}

func TestSimplifyKeepsWhatLeavesTheTolerance(t *testing.T) {
	pts := []framePt{{0, 0}, {1, 0.5}, {2, 0}, {3, 5}, {4, 0}}
	if got := simplify(pts, 2); !slices.Equal(got, []framePt{{0, 0}, {3, 5}, {4, 0}}) {
		t.Errorf("%v", got)
	}
	if got := simplify(pts[:2], 2); !slices.Equal(got, pts[:2]) {
		t.Errorf("short %v", got)
	}
	// a closed loop: every point measured from the one end
	if got := simplify([]framePt{{0, 0}, {3, 0}, {0, 0}}, 2); len(got) != 3 {
		t.Errorf("loop %v", got)
	}
}

func TestTheCellGridIsThePlatforms(t *testing.T) {
	for p, want := range map[LatLon]bool{{52.52, 13.4025}: true, {52.521, 13.4025}: false, {52.52, 13.404}: false, {91, 0}: false, {0, 180.0075}: false} {
		if OnCellGrid(p) != want {
			t.Errorf("%v", p)
		}
	}
}

// The motorways within the radius of a point, by their overview lines,
// nearest first, ties in road order, eight at most.
func TestMotorwaysNearAreByTheirOverviewLines(t *testing.T) {
	at := LatLon{51, 9}
	east := func(km float64) []LatLon { // a north-south line km east of at
		d := km / (111.32 * math.Cos(51*math.Pi/180))
		return []LatLon{{50.9, 9 + d}, {51.1, 9 + d}}
	}
	lines := []MapLine{
		{Road: "A7", Chains: [][]LatLon{east(5)}},
		{Road: "A44", Chains: [][]LatLon{east(-5)}},
		{Road: "A4", Chains: [][]LatLon{east(30)}},
		{Road: "A1", Chains: [][]LatLon{{{51, 9}, {51.0001, 9}}}}, // one point once rounded: no line
	}
	got := MotorwaysNear(lines, at, 25)
	if len(got) != 2 || got[0].Road != "A7" || got[1].Road != "A44" || math.Abs(got[0].Metres-5000) > 600 {
		t.Fatalf("%+v", got)
	}
	var many []MapLine
	for i := range 10 {
		many = append(many, MapLine{Road: "A" + string(rune('1'+i)), Chains: [][]LatLon{east(1)}})
	}
	if got := MotorwaysNear(many, at, 25); len(got) != NearListMax || got[0].Road != "A1" {
		t.Fatalf("many %+v", got)
	}
}

// AroundOf keeps the catalogue's motorways the near list names, in its
// order, each with its distance rounded, at most limit.
func TestAroundOfKeepsTheNearMotorwaysInTheirOrder(t *testing.T) {
	ms := []Motorway{{Road: "A1"}, {Road: "A7"}, {Road: "A44"}}
	near := []NearRoad{{"A44", 2999.6}, {"A9", 3500}, {"A7", 5000}, {"A1", 9000}}
	got := AroundOf(ms, near, 2)
	if len(got) != 2 || got[0].Road != "A44" || *got[0].DistanceM != 3000 || got[1].Road != "A7" || ms[2].DistanceM != nil {
		t.Fatalf("%+v", got)
	}
	if got := AroundOf(nil, near, 8); got == nil || len(got) != 0 {
		t.Fatalf("none %+v", got)
	}
}
