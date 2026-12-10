package roads

import (
	"math"
	"slices"
	"strings"
)

// The related motorways, as the platform's motorway page finds them
// (motorway-related): the spur that branches off a motorway and the road
// that bridges its interruption, by one national rule over the location
// code list's points of every motorway, per pair of motorways.
//
//   - spur / joins: an end of one motorway's main chain lies within
//     BranchM of the other's line, and the chain leaves that line
//     there (leavesNear). "spur" on the other motorway, "joins" on its own.
//   - bridge / bridged: a motorway's main chain breaks (two consecutive main
//     chains, the gap between their nearest ends), another's line passes
//     within BridgeM of both ends of the gap and leaves the
//     interrupted one elsewhere. "bridge" on the interrupted motorway,
//     "bridged" on the bridging one. A gap end a bridge used is not also
//     read as a spur of the same pair.
//
// One entry per other motorway: a bridge before a spur before a join, of
// one kind the nearest contact. A pair the national interchange read joins
// at an AK/AD is a crossing and left out (RelatedOf), unless the entry says
// more than a crossing row can (BeyondCrossing).
// RelatedReach are the distances of the rule, in metres, settings of the
// service (roads.related_*).
type RelatedReach struct {
	// BranchM is how close an end of one motorway lies to another's line
	// where it branches off (or joins) it.
	BranchM float64
	// LeavesM is how far from that line a point of the chain must lie for
	// the chain to leave it, within LeavesAlongM along the chain.
	LeavesM, LeavesAlongM float64
	// BridgeM is how close another's line passes to both ends of an
	// interruption to bridge it.
	BridgeM float64
}

// CrossedGapMinM is the gap a bridge between two crossed motorways spans
// at least to be kept: twice the bridge reach.
func (r RelatedReach) CrossedGapMinM() float64 { return 2 * r.BridgeM }

// relatedMPerDeg is the platform's metres per degree of the rule.
const relatedMPerDeg = 111_195.0

// RelatedKind is how a related motorway relates to the road.
type RelatedKind string

// The kinds, in the order the platform lists them.
const (
	RelatedSpur    RelatedKind = "spur"
	RelatedJoins   RelatedKind = "joins"
	RelatedBridge  RelatedKind = "bridge"
	RelatedBridged RelatedKind = "bridged"
)

var relatedOrder = []RelatedKind{RelatedSpur, RelatedJoins, RelatedBridge, RelatedBridged}

// RelatedJunction is a named junction of either motorway.
type RelatedJunction struct {
	Code int
	Type string
	No   *string
	Name string
	Lat  float64
	Lon  float64
}

// Related is one related motorway of a road.
type Related struct {
	Kind RelatedKind
	// Road is the other motorway.
	Road string
	// Here is this road's junction nearest the contact, There the other's
	// (the link's target); nil when the road has none named.
	Here, There *RelatedJunction
	// Gap is the interruption's two ends as the interrupted motorway names
	// them (bridge, bridged); nil otherwise.
	Gap *[2]RelatedJunction
	// Metres is the contact's distance to the other line.
	Metres float64
	// BeyondCrossing is whether the entry is kept for a pair the
	// interchange read joins: a spur or join at an outer end of the road
	// that ends there, or a bridge across a gap longer than
	// RelatedReach.CrossedGapMinM.
	BeyondCrossing bool
	// ThereLand is the Land of There, as a crossing's point has it (the
	// store's); Lamp and Stale the other motorway's lamp there, judged as a
	// crossing's (the answer's).
	ThereLand *string
	Lamp      *Lamp
	Stale     bool
}

// Judged reports whether the other motorway's lamp can be judged at the
// contact: it has a junction there.
func (r Related) Judged() bool { return r.There != nil }

type relPt struct{ lat, lon float64 }

type relRoad struct {
	road      string
	mains     [][]relPt
	all       [][]relPt
	junctions []RelatedJunction
	box       [4]float64
}

// relSegM is the distance from p to the segment a-b, metres (equirectangular
// at p's latitude).
func relSegM(p, a, b relPt) float64 {
	k := math.Cos(p.lat * math.Pi / 180)
	// float64(...) rounds each product: no fused multiply-add (arm64), as the platform's JS arithmetic.
	ax, ay := float64((a.lon-p.lon)*k*relatedMPerDeg), float64((a.lat-p.lat)*relatedMPerDeg)
	bx, by := float64((b.lon-p.lon)*k*relatedMPerDeg), float64((b.lat-p.lat)*relatedMPerDeg)
	dx, dy := bx-ax, by-ay
	l2 := float64(dx*dx) + float64(dy*dy)
	t := 0.0
	if l2 != 0 {
		t = math.Max(0, math.Min(1, -(float64(ax*dx)+float64(ay*dy))/l2))
	}
	return math.Hypot(ax+float64(t*dx), ay+float64(t*dy))
}

// relLineM is the distance from p to a road's line (every chain), metres;
// +Inf when p lies outside the road's box padded by reach.
func relLineM(p relPt, r relRoad, reach float64) float64 {
	pad := reach / relatedMPerDeg / math.Max(0.2, math.Cos(p.lat*math.Pi/180))
	if p.lat < r.box[0]-pad || p.lat > r.box[1]+pad || p.lon < r.box[2]-pad || p.lon > r.box[3]+pad {
		return math.Inf(1)
	}
	best := math.Inf(1)
	for _, ch := range r.all {
		if len(ch) == 1 {
			best = math.Min(best, relSegM(p, ch[0], ch[0]))
		}
		for i := 1; i < len(ch); i++ {
			best = math.Min(best, relSegM(p, ch[i-1], ch[i]))
		}
	}
	return best
}

// relNearest is a road's named junction nearest p; nil when it has none.
func relNearest(r relRoad, p relPt) *RelatedJunction {
	var best *RelatedJunction
	bestM := math.Inf(1)
	for i, j := range r.junctions {
		q := relPt{j.Lat, j.Lon}
		if m := relSegM(p, q, q); m < bestM {
			bestM, best = m, &r.junctions[i]
		}
	}
	if best == nil {
		return nil
	}
	v := *best
	return &v
}

// relRoadsOf are the roads of points, by name.
func relRoadsOf(points map[string][]LCLPoint) []relRoad {
	var out []relRoad
	for road, pts := range points {
		chains := orderedChains(pts)
		if len(chains) == 0 {
			continue
		}
		spurs := spurIndexes(chains)
		r := relRoad{road: road, box: [4]float64{math.Inf(1), math.Inf(-1), math.Inf(1), math.Inf(-1)}}
		for i, ch := range chains {
			c := make([]relPt, len(ch))
			for k, p := range ch {
				c[k] = relPt{p.Lat, p.Lon}
				r.box = [4]float64{math.Min(r.box[0], p.Lat), math.Max(r.box[1], p.Lat), math.Min(r.box[2], p.Lon), math.Max(r.box[3], p.Lon)}
			}
			r.all = append(r.all, c)
			if !spurs[i] {
				r.mains = append(r.mains, c)
			}
		}
		for _, j := range RegisterOf(pts).Junctions {
			r.junctions = append(r.junctions, RelatedJunction{Code: j.Code, Type: j.Type, No: j.No, Name: j.Name, Lat: j.Lat, Lon: j.Lon})
		}
		out = append(out, r)
	}
	slices.SortFunc(out, func(a, b relRoad) int { return strings.Compare(a.road, b.road) })
	return out
}

// leavesNear is whether a chain walked from its end (inward[0]) gets
// farther than LeavesM from a's line within LeavesAlongM (its
// next point always counts), or, the walk reaching the chain's other end
// first, whether that end lies outside BranchM of the line.
func leavesNear(inward []relPt, a relRoad, reach RelatedReach) bool {
	along := 0.0
	for i := 1; i < len(inward); i++ {
		along += relSegM(inward[i-1], inward[i], inward[i])
		if relLineM(inward[i], a, reach.LeavesM) > reach.LeavesM {
			return true
		}
		if along > reach.LeavesAlongM {
			return false
		}
	}
	return len(inward) > 1 && relLineM(inward[len(inward)-1], a, reach.LeavesM) > reach.BranchM
}

// relGapsOf are a road's interruptions: per pair of consecutive main
// chains, their two nearest ends.
func relGapsOf(r relRoad) [][2]relPt {
	var out [][2]relPt
	for i := 1; i < len(r.mains); i++ {
		a, b := r.mains[i-1], r.mains[i]
		var best [2]relPt
		bestM := math.Inf(1)
		for _, x := range []relPt{a[0], a[len(a)-1]} {
			for _, y := range []relPt{b[0], b[len(b)-1]} {
				if m := relSegM(x, y, y); m < bestM {
					bestM, best = m, [2]relPt{x, y}
				}
			}
		}
		out = append(out, best)
	}
	return out
}

func relRank(k RelatedKind) int {
	switch k {
	case RelatedBridge, RelatedBridged:
		return 0
	case RelatedSpur:
		return 1
	}
	return 2
}

// RelatedCandidates are every road's related motorways from the location
// code list's points of every motorway (by road), before the crossed pairs
// are taken out (RelatedOf); each road's in the platform's order: by kind
// (spur, joins, bridge, bridged), then road; under the distances reach.
func RelatedCandidates(points map[string][]LCLPoint, reach RelatedReach) map[string][]Related {
	rs := relRoadsOf(points)
	by := map[string]map[string]Related{}
	put := func(road string, e Related) {
		m := by[road]
		if m == nil {
			m = map[string]Related{}
			by[road] = m
		}
		had, ok := m[e.Road]
		if !ok || relRank(e.Kind) < relRank(had.Kind) || (relRank(e.Kind) == relRank(had.Kind) && e.Metres < had.Metres) {
			m[e.Road] = e
		}
	}
	type usedKey struct {
		p     relPt
		other string
	}
	used := map[usedKey]bool{}
	for _, a := range rs {
		for _, g := range relGapsOf(a) {
			g1, g2 := g[0], g[1]
			mid := relPt{(g1.lat + g2.lat) / 2, (g1.lon + g2.lon) / 2}
			gapM := relSegM(g1, g2, g2)
			e1, e2 := relNearest(a, g1), relNearest(a, g2)
			if e1 == nil {
				continue
			}
			for _, c := range rs {
				if c.road == a.road {
					continue
				}
				m1 := relLineM(g1, c, reach.BridgeM)
				if m1 > reach.BridgeM {
					continue
				}
				m2 := relLineM(g2, c, reach.BridgeM)
				if m2 > reach.BridgeM {
					continue
				}
				// The bridging road must leave the interrupted one somewhere.
				if !slices.ContainsFunc(a.mains, func(ch []relPt) bool {
					return slices.ContainsFunc(ch, func(p relPt) bool { return relLineM(p, c, reach.LeavesM) > reach.LeavesM })
				}) {
					continue
				}
				gap := &[2]RelatedJunction{*e1, *e2}
				beyond, m := gapM > reach.CrossedGapMinM(), math.Max(m1, m2)
				put(a.road, Related{Kind: RelatedBridge, Road: c.road, Here: e1, There: relNearest(c, g1), Gap: gap, Metres: m, BeyondCrossing: beyond})
				put(c.road, Related{Kind: RelatedBridged, Road: a.road, Here: relNearest(c, mid), There: e1, Gap: gap, Metres: m, BeyondCrossing: beyond})
				used[usedKey{g1, c.road}], used[usedKey{g2, c.road}] = true, true
			}
		}
	}
	for _, b := range rs {
		// The road's own two ends: the first point of its first main chain
		// and the last of its last.
		for ci, ch := range b.mains {
			type end struct {
				p      relPt
				inward []relPt
				outer  bool
			}
			back := slices.Clone(ch)
			slices.Reverse(back)
			ends := []end{{ch[0], ch, ci == 0}, {ch[len(ch)-1], back, ci == len(b.mains)-1}}
			if len(ch) == 1 {
				ends = []end{{ch[0], nil, ci == 0 || ci == len(b.mains)-1}}
			}
			for _, en := range ends {
				for _, a := range rs {
					if a.road == b.road || used[usedKey{en.p, a.road}] {
						continue
					}
					m := relLineM(en.p, a, reach.BranchM)
					if m > reach.BranchM || !leavesNear(en.inward, a, reach) {
						continue
					}
					put(a.road, Related{Kind: RelatedSpur, Road: b.road, Here: relNearest(a, en.p), There: relNearest(b, en.p), Metres: m, BeyondCrossing: en.outer})
					put(b.road, Related{Kind: RelatedJoins, Road: a.road, Here: relNearest(b, en.p), There: relNearest(a, en.p), Metres: m, BeyondCrossing: en.outer})
				}
			}
		}
	}
	out := make(map[string][]Related, len(by))
	for road, m := range by {
		l := make([]Related, 0, len(m))
		for _, e := range m {
			l = append(l, e)
		}
		slices.SortFunc(l, func(x, y Related) int {
			if d := slices.Index(relatedOrder, x.Kind) - slices.Index(relatedOrder, y.Kind); d != 0 {
				return d
			}
			return strings.Compare(x.Road, y.Road)
		})
		out[road] = l
	}
	return out
}

// RelatedOf are one road's related motorways: its candidates without the
// motorways crossed (the national interchange read joins them with it at
// an AK/AD), except an entry BeyondCrossing.
func RelatedOf(candidates []Related, crossed []string) []Related {
	var out []Related
	for _, e := range candidates {
		if !slices.Contains(crossed, e.Road) || e.BeyondCrossing {
			out = append(out, e)
		}
	}
	return out
}

// RelatedThere are the location codes of the other motorways' junctions
// of rs that have one.
func RelatedThere(rs []Related) []int {
	var out []int
	for _, e := range rs {
		if e.Judged() {
			out = append(out, e.There.Code)
		}
	}
	return out
}

// RelatedLands sets each entry's ThereLand from lands (by location code);
// an entry with no junction there, or one lands has no Land for (absent or
// empty), has none.
func RelatedLands(rs []Related, lands map[int]string) {
	for i, e := range rs {
		if !e.Judged() {
			continue
		}
		if l := lands[e.There.Code]; l != "" {
			rs[i].ThereLand = &l
		}
	}
}
