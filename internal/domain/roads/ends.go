package roads

import (
	"math"
	"slices"
	"strings"
)

// LCLPoint is one point of a motorway in the BASt location code list: its
// code, its type (1 a junction) and subtype, its name, its position and the
// code of the next point in the positive direction (0 when none), and its
// junction number in the register (nil when it has none).
type LCLPoint struct {
	Code, Type, Subtype, Next int
	Name                      string
	Lat, Lon                  float64
	No                        *string
}

// Ends are a motorway's two end junctions by their register names, in the
// order of the road.
type Ends struct {
	From, To string
}

// stubMaxPoints is the most points of a SHORT chain; spurTouchM how close a
// short chain must come to a longer one to be a spur off it (a connector, an
// airport branch).
const (
	stubMaxPoints = 2
	spurTouchM    = 1000.0
)

// EndsOf names a motorway's two ends: its first and last named junction in
// the order of the road (RoadOrder); nil when it has fewer than two named
// junctions or both ends carry one name.
func EndsOf(points []LCLPoint) *Ends {
	var js []LCLPoint
	for _, p := range RoadOrder(points) {
		if p.Type == 1 && strings.TrimSpace(p.Name) != "" {
			js = append(js, p)
		}
	}
	if len(js) < 2 {
		return nil
	}
	from, to := strings.TrimSpace(js[0].Name), strings.TrimSpace(js[len(js)-1].Name)
	if from == to {
		return nil
	}
	return &Ends{From: from, To: to}
}

// RoadOrder lays a motorway's points in the order of the road: its main
// chains end to end (orderedChains), and each spur's points right after the
// main point it branches from, so a spur is never read as the road's start
// or end.
func RoadOrder(points []LCLPoint) []LCLPoint {
	chains := orderedChains(points)
	spurs := spurIndexes(chains)
	var out []LCLPoint
	for i, ch := range chains {
		if !spurs[i] {
			out = append(out, ch...)
		}
	}
	if len(out) == 0 {
		return slices.Concat(chains...)
	}
	onMain := make([]bool, len(out))
	for i := range onMain {
		onMain[i] = true
	}
	for i, ch := range chains {
		if !spurs[i] {
			continue
		}
		best, bestM := 0, math.Inf(1)
		for k, q := range out {
			if !onMain[k] {
				continue
			}
			if m := pointsApart(ch[0], q); m < bestM {
				best, bestM = k, m
			}
		}
		out = slices.Insert(out, best+1, ch...)
		onMain = slices.Insert(onMain, best+1, make([]bool, len(ch))...)
	}
	return out
}

// orderedChains are a motorway's chains of positive-direction neighbours,
// each kept apart, laid in the direction of the longest chain by where each
// starts along it, the spurs after the road's own pieces. A cycle or a
// repeated code is never followed twice; what is left on a cycle starts at
// its smallest code.
func orderedChains(points []LCLPoint) [][]LCLPoint {
	byCode := map[int]LCLPoint{}
	var codes []int
	for _, p := range points {
		if _, ok := byCode[p.Code]; !ok {
			byCode[p.Code] = p
			codes = append(codes, p.Code)
		}
	}
	slices.Sort(codes)
	next := func(p LCLPoint) (int, bool) {
		_, ok := byCode[p.Next]
		return p.Next, p.Next != 0 && ok && p.Next != p.Code
	}
	pointedTo := map[int]bool{}
	for _, c := range codes {
		if n, ok := next(byCode[c]); ok {
			pointedTo[n] = true
		}
	}
	used := map[int]bool{}
	// The walk stops at the chain's end or at a point already walked (a ring). Its loop condition holds no
	// logical operator: inverted, `ok && !used[cur]` walked a ring for ever, and that mutant ran the mutation
	// shard out of its time; a negated guard here returns at once and the tests see the empty chain.
	walk := func(start int) []LCLPoint {
		var out []LCLPoint
		cur, ok := start, true
		for ok {
			if used[cur] {
				return out
			}
			used[cur] = true
			p := byCode[cur]
			out = append(out, p)
			cur, ok = next(p)
		}
		return out
	}
	var chains [][]LCLPoint
	for _, c := range codes {
		if !pointedTo[c] {
			chains = append(chains, walk(c))
		}
	}
	for _, c := range codes {
		if !used[c] {
			chains = append(chains, walk(c))
		}
	}
	chains = slices.DeleteFunc(chains, func(c []LCLPoint) bool { return len(c) == 0 })
	if len(chains) == 0 {
		return nil
	}
	longest := slices.Clone(chains)
	slices.SortStableFunc(longest, func(x, y []LCLPoint) int {
		if len(x) != len(y) {
			return len(y) - len(x)
		}
		return x[0].Code - y[0].Code
	})
	a, b := longest[0][0], longest[0][len(longest[0])-1]
	dx, dy := b.Lon-a.Lon, b.Lat-a.Lat
	// float64(...) rounds each product: no fused multiply-add (arm64), as the platform's JS arithmetic.
	along := func(p LCLPoint) float64 { return float64((p.Lon-a.Lon)*dx) + float64((p.Lat-a.Lat)*dy) }
	slices.SortStableFunc(chains, func(x, y []LCLPoint) int {
		if d := along(x[0]) - along(y[0]); d != 0 {
			if d < 0 {
				return -1
			}
			return 1
		}
		return x[0].Code - y[0].Code
	})
	spurs := spurIndexes(chains)
	var road, branches [][]LCLPoint
	for i, c := range chains {
		if spurs[i] {
			branches = append(branches, c)
		} else {
			road = append(road, c)
		}
	}
	return append(road, branches...)
}

// spurIndexes are the chains that are spurs: a short chain with a point
// within spurTouchM of a longer chain branches off it; a short chain away
// from every longer one is a piece of the road like any other.
func spurIndexes(chains [][]LCLPoint) map[int]bool {
	var long []LCLPoint
	for _, c := range chains {
		if len(c) > stubMaxPoints {
			long = append(long, c...)
		}
	}
	out := map[int]bool{}
	if len(long) == 0 {
		return out
	}
	for i, c := range chains {
		if len(c) == 0 || len(c) > stubMaxPoints {
			continue
		}
		if slices.ContainsFunc(c, func(p LCLPoint) bool {
			return slices.ContainsFunc(long, func(q LCLPoint) bool { return pointsApart(p, q) <= spurTouchM })
		}) {
			out[i] = true
		}
	}
	return out
}

// pointsApart is the great-circle distance of two points.
func pointsApart(a, b LCLPoint) float64 {
	return metresBetween(LatLon{a.Lat, a.Lon}, LatLon{b.Lat, b.Lon})
}

// Segments are a motorway's line as the platform's speed corridor takes it:
// each pair of consecutive points of one of its chains (orderedChains) is a
// segment from (Lon1, Lat1) to (Lon2, Lat2), and a chain of one point is a
// segment of that point alone; in chain order.
type Segments struct {
	Lon1, Lat1, Lon2, Lat2 []float64
}

// Line is a motorway's line as the corridor reads that ask per point take
// it: every point of its chains, as the platform's corridorOf flattens them.
type Line struct {
	Lons, Lats []float64
}

// LineOf is the line of a motorway's points.
func LineOf(points []LCLPoint) Line {
	var l Line
	for _, chain := range orderedChains(points) {
		for _, p := range chain {
			l.Lons, l.Lats = append(l.Lons, p.Lon), append(l.Lats, p.Lat)
		}
	}
	return l
}

// SegmentsOf are the segments of a motorway's points.
func SegmentsOf(points []LCLPoint) Segments {
	var s Segments
	for _, chain := range orderedChains(points) {
		if len(chain) == 1 {
			chain = []LCLPoint{chain[0], chain[0]}
		}
		for k := 1; k < len(chain); k++ {
			s.Lon1, s.Lat1 = append(s.Lon1, chain[k-1].Lon), append(s.Lat1, chain[k-1].Lat)
			s.Lon2, s.Lat2 = append(s.Lon2, chain[k].Lon), append(s.Lat2, chain[k].Lat)
		}
	}
	return s
}
