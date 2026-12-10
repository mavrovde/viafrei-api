package roads

import (
	"encoding/json"
	"math"
	"os"
	"slices"
	"testing"
)

type relatedGoldenJunction struct {
	Code int     `json:"code"`
	Type string  `json:"type"`
	No   *string `json:"no"`
	Name string  `json:"name"`
}

type relatedGoldenEntry struct {
	Kind           string                  `json:"kind"`
	Road           string                  `json:"road"`
	Here           *relatedGoldenJunction  `json:"here"`
	There          *relatedGoldenJunction  `json:"there"`
	Gap            []relatedGoldenJunction `json:"gap"`
	Metres         float64                 `json:"metres"`
	BeyondCrossing bool                    `json:"beyondCrossing"`
}

// relatedGolden is test/parity/around/golden.json's related part: the
// platform's own related-motorway rule (relatedCandidates, relatedOf) on
// its synthetic motorways.
type relatedGolden struct {
	Related struct {
		Points []struct {
			Road    string  `json:"road"`
			Code    int     `json:"code"`
			Type    int     `json:"type"`
			Subtype int     `json:"subtype"`
			No      *string `json:"no"`
			Name    string  `json:"name"`
			Next    int     `json:"next"`
			Lat     float64 `json:"lat"`
			Lon     float64 `json:"lon"`
		} `json:"points"`
		Interchanges []struct {
			Road  string `json:"road"`
			Meets string `json:"meets"`
		} `json:"interchanges"`
		Candidates map[string][]relatedGoldenEntry `json:"candidates"`
		Shown      map[string][]relatedGoldenEntry `json:"shown"`
	} `json:"related"`
}

// relatedReach is the default rule of the roads.related_* settings, the
// platform's.
var relatedReach = RelatedReach{BranchM: 1500, LeavesM: 3000, LeavesAlongM: 15000, BridgeM: 2000}

func goldenJunction(j *RelatedJunction) *relatedGoldenJunction {
	if j == nil {
		return nil
	}
	return &relatedGoldenJunction{Code: j.Code, Type: j.Type, No: j.No, Name: j.Name}
}

// sameRelated compares the entries to the platform's, the metres within a
// centimetre.
func sameRelated(t *testing.T, what string, got []Related, want []relatedGoldenEntry) {
	t.Helper()
	if len(got) != len(want) {
		t.Errorf("%s: %d entries, the platform %d: %v", what, len(got), len(want), got)
		return
	}
	for i, w := range want {
		g := got[i]
		var gap []relatedGoldenJunction
		if g.Gap != nil {
			gap = []relatedGoldenJunction{*goldenJunction(&g.Gap[0]), *goldenJunction(&g.Gap[1])}
		}
		ok := string(g.Kind) == w.Kind && g.Road == w.Road && g.BeyondCrossing == w.BeyondCrossing && math.Abs(g.Metres-w.Metres) < parityM &&
			equalJSON(goldenJunction(g.Here), w.Here) && equalJSON(goldenJunction(g.There), w.There) && equalJSON(gap, w.Gap)
		if !ok {
			t.Errorf("%s[%d]: %+v (here %+v, there %+v), the platform %+v (here %+v, there %+v)", what, i, g, g.Here, g.There, w, w.Here, w.There)
		}
	}
}

func equalJSON(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

// TestRelatedMotorwaysMatchThePlatform: the related motorways of every road
// of the golden's motorways (a spur and its join, a bridge and the road it
// bridges, twice), before and after the crossed pairs are taken out, are
// the platform's.
func TestRelatedMotorwaysMatchThePlatform(t *testing.T) {
	raw, err := os.ReadFile("../../../test/parity/around/golden.json")
	if err != nil {
		t.Fatal(err)
	}
	var g relatedGolden
	if err := json.Unmarshal(raw, &g); err != nil {
		t.Fatal(err)
	}
	points := map[string][]LCLPoint{}
	for _, p := range g.Related.Points {
		points[p.Road] = append(points[p.Road], LCLPoint{Code: p.Code, Type: p.Type, Subtype: p.Subtype, Next: p.Next, Name: p.Name, Lat: p.Lat, Lon: p.Lon, No: p.No})
	}
	cands := RelatedCandidates(points, relatedReach)
	kinds := map[RelatedKind]bool{}
	for road, want := range g.Related.Candidates {
		sameRelated(t, road, cands[road], want)
		for _, e := range cands[road] {
			kinds[e.Kind] = true
		}
		// The crossed: the interchange read's motorways met, either way.
		var crossed []string
		for _, r := range g.Related.Interchanges {
			if r.Road == road {
				crossed = append(crossed, r.Meets)
			}
			if r.Meets == road {
				crossed = append(crossed, r.Road)
			}
		}
		sameRelated(t, road+" shown", RelatedOf(cands[road], crossed), g.Related.Shown[road])
	}
	if len(kinds) != 4 {
		t.Errorf("the golden holds the kinds %v, not all four", kinds)
	}
}

// chainOf is a road's chain of named junctions linked by their offsets,
// codes from first.
func chainOf(first int, pts ...LatLon) []LCLPoint {
	out := make([]LCLPoint, len(pts))
	for i, p := range pts {
		out[i] = LCLPoint{Code: first + i, Type: 1, Subtype: 3, Name: "P", Lat: p.Lat, Lon: p.Lon}
		if i < len(pts)-1 {
			out[i].Next = first + i + 1
		}
	}
	return out
}

// TestRelatedCandidatesEdges: a road with no point, or with no named
// junction, relates to nothing by its gap; a chain of one point never
// branches; a chain alongside another for longer than the leave walk does
// not branch off it; a short chain whose far end is out of reach does.
func TestRelatedCandidatesEdges(t *testing.T) {
	line := func(lat float64, from, to float64, n int) []LatLon {
		out := make([]LatLon, n)
		for i := range out {
			out[i] = LatLon{Lat: lat, Lon: from + (to-from)*float64(i)/float64(n-1)}
		}
		return out
	}
	// A gap with no named junction: no bridge.
	unnamed := append(chainOf(100, line(50, 8, 8.4, 5)...), chainOf(200, line(50, 8.6, 9, 5)...)...)
	for i := range unnamed {
		unnamed[i].Name = ""
	}
	got := RelatedCandidates(map[string][]LCLPoint{
		"A1":  unnamed,
		"A2":  chainOf(300, line(50.01, 8.3, 8.7, 9)...),
		"A3":  nil,
		"A4":  chainOf(400, LatLon{Lat: 50.005, Lon: 8.1}),
		"A5":  chainOf(500, line(50.01, 7.0, 8.5, 31)...),
		"A6":  chainOf(600, LatLon{Lat: 50.012, Lon: 8.95}, LatLon{Lat: 50.2, Lon: 8.95}),
		"A99": chainOf(900, line(53, 7, 8, 3)...),
	}, relatedReach)
	for _, e := range got["A1"] {
		if e.Kind == RelatedBridge {
			t.Errorf("a gap with no named junction bridged: %+v", e)
		}
	}
	if len(got["A99"]) != 0 || len(got["A4"]) != 0 || got["A3"] != nil {
		t.Errorf("far, single-point or empty roads related: %v %v %v", got["A99"], got["A4"], got["A3"])
	}
	// A5 runs beside A2 (1.1 km) for 22 km before its end: its end does not
	// branch off A2 within the walk.
	if slices.ContainsFunc(got["A5"], func(e Related) bool { return e.Road == "A2" && e.Kind == RelatedJoins }) {
		t.Errorf("a road alongside branches: %+v", got["A5"])
	}
	// A6 is two points: its far end is out of A1's reach, so it joins A1.
	if !slices.ContainsFunc(got["A6"], func(e Related) bool { return e.Road == "A1" && e.Kind == RelatedJoins }) {
		t.Errorf("a short spur does not join: %+v", got["A6"])
	}
	// The crossed filter keeps an entry beyond the crossing.
	keep := []Related{{Road: "A1", BeyondCrossing: true}, {Road: "A1"}, {Road: "A2"}}
	if r := RelatedOf(keep, []string{"A1"}); len(r) != 2 || !r[0].BeyondCrossing || r[1].Road != "A2" || r[1].Judged() {
		t.Errorf("crossed filter %+v", r)
	}
	// B1 is broken between 8.4 and 8.6 E. B2, one point, is near one end
	// of the gap only; B3 runs all along B1 (the same course); B4 bridges
	// the gap and its first end also branches off B1: one entry, the
	// bridge. (B1's own end joins B2's point, which it leaves.)
	b1 := append(chainOf(1000, line(50, 8, 8.4, 5)...), chainOf(1100, line(50, 8.6, 9, 5)...)...)
	got = RelatedCandidates(map[string][]LCLPoint{
		"B1": b1,
		"B2": chainOf(1200, LatLon{Lat: 50.005, Lon: 8.41}),
		"B3": chainOf(1300, line(49.99, 7.9, 9.1, 31)...),
		"B4": chainOf(1400, LatLon{Lat: 50.01, Lon: 8.38}, LatLon{Lat: 50.01, Lon: 8.5}, LatLon{Lat: 50.01, Lon: 8.62}, LatLon{Lat: 50.3, Lon: 8.65}),
	}, relatedReach)
	b4 := slices.IndexFunc(got["B1"], func(e Related) bool { return e.Road == "B4" })
	if b4 < 0 || got["B1"][b4].Kind != RelatedBridge || slices.ContainsFunc(got["B1"], func(e Related) bool { return e.Road == "B3" }) {
		t.Errorf("B1 %+v", got["B1"])
	}
}

// TestRelatedLandsAreTheOtherJunctions: the codes and Länder of the other
// motorways' junctions, none for an entry without one.
func TestRelatedLandsAreTheOtherJunctions(t *testing.T) {
	rs := []Related{{Road: "A1", There: &RelatedJunction{Code: 1}}, {Road: "A2"}, {Road: "A3", There: &RelatedJunction{Code: 3}}}
	if c := RelatedThere(rs); !slices.Equal(c, []int{1, 3}) {
		t.Errorf("codes %v", c)
	}
	RelatedLands(rs, map[int]string{1: "05"})
	if rs[0].ThereLand == nil || *rs[0].ThereLand != "05" || rs[1].ThereLand != nil || rs[2].ThereLand != nil {
		t.Errorf("lands %+v", rs)
	}
}
