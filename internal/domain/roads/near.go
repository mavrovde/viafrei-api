package roads

import (
	"cmp"
	"math"
	"slices"
)

// The motorways around a position, as the platform's motorway index lists
// them around a remembered place: each motorway's distance from the point
// in kilometres of the maps' frame, measured to its overview line (the
// location-code chains in the frame, simplified to OverviewToleranceKm and
// rounded to whole kilometres), the motorways within the radius nearest
// first, NearListMax at most.

// NearListMax is the most motorways listed around a position; NearRadius*
// the radius the platform accepts, in whole kilometres.
const (
	NearListMax         = 8
	NearRadiusMinKm     = 1
	NearRadiusMaxKm     = 100
	NearRadiusDefaultKm = 25
	// OverviewToleranceKm is the overview line's simplification, km of the
	// frame.
	OverviewToleranceKm = 2
	// CellLatDeg and CellLonDeg are the rounded cell grid a position must
	// lie on: no finer position is taken.
	CellLatDeg = 0.005
	CellLonDeg = 0.0075
)

// NearQuery is a position on the cell grid, or a chosen Gemeinde by its
// AGS (its centroid then the position), and a radius in whole km.
type NearQuery struct {
	At       LatLon
	AGS      string
	RadiusKm int
}

// OnCellGrid reports whether p lies on the rounded cell grid, as the
// platform's route accepts a position (within a millionth of a step).
func OnCellGrid(p LatLon) bool {
	on := func(v, step float64) bool { return math.Abs(v/step-math.Round(v/step)) < 1e-6 }
	return math.Abs(p.Lat) <= 90 && math.Abs(p.Lon) <= 180 && on(p.Lat, CellLatDeg) && on(p.Lon, CellLonDeg)
}

// NearRoad is one motorway around a position and its distance in metres.
type NearRoad struct {
	Road   string
	Metres float64
}

// framePt is a point of the maps' frame: km east of 280 km, km south of
// 6110 km north (EPSG:25832).
type framePt struct{ x, y float64 }

// The projection: ETRS89 / UTM zone 32N, Snyder's series, as the platform's
// maps project.
const (
	utmA   = 6_378_137.0
	utmF   = 1 / 298.257222101
	utmK0  = 0.9996
	utmE2  = utmF * (2 - utmF)
	utmEP2 = utmE2 / (1 - utmE2)
)

// utm32 is a point in UTM 32N metres.
func utm32(lat, lon float64) (e, n float64) {
	phi, lam := lat*math.Pi/180, lon*math.Pi/180
	sin, cos, tan := math.Sin(phi), math.Cos(phi), math.Tan(phi)
	// float64(...) rounds each product: no fused multiply-add (arm64), as the platform's JS arithmetic.
	nn := utmA / math.Sqrt(1-float64(utmE2*sin*sin))
	t := float64(tan * tan)
	c := float64(utmEP2 * cos * cos)
	aa := float64((lam - 9*math.Pi/180) * cos)
	e4 := float64(utmE2 * utmE2)
	e6 := float64(e4 * utmE2)
	m := float64(utmA * (float64((1-utmE2/4-float64(3*e4)/64-float64(5*e6)/256)*phi) -
		float64((float64(3*utmE2)/8+float64(3*e4)/32+float64(45*e6)/1024)*math.Sin(2*phi)) +
		float64((float64(15*e4)/256+float64(45*e6)/1024)*math.Sin(4*phi)) -
		float64((float64(35*e6)/3072)*math.Sin(6*phi))))
	//nolint:staticcheck // QF1005: the powers stay math.Pow, the platform's ** (an expanded product rounds differently)
	e = float64(utmK0*nn*(aa+float64((1-t+c)*math.Pow(aa, 3))/6+float64((5-float64(18*t)+float64(t*t)+float64(72*c)-float64(58*utmEP2))*math.Pow(aa, 5))/120)) + 500_000
	n = utmK0 * (m + float64(nn*tan*(float64(float64(aa*aa)/2)+float64((5-t+float64(9*c)+float64(4*c*c))*math.Pow(aa, 4))/24+float64((61-float64(58*t)+float64(t*t)+float64(600*c)-float64(330*utmEP2))*math.Pow(aa, 6))/720)))
	return e, n
}

// frameOf is a point in the maps' frame.
func frameOf(p LatLon) framePt {
	e, n := utm32(p.Lat, p.Lon)
	return framePt{e/1000 - 280, 6110 - n/1000}
}

// simplify is Douglas-Peucker over a polyline, as the platform's overview.
func simplify(pts []framePt, tol float64) []framePt {
	if len(pts) <= 2 {
		return slices.Clone(pts)
	}
	keep := make([]bool, len(pts))
	keep[0], keep[len(pts)-1] = true, true
	stack := [][2]int{{0, len(pts) - 1}}
	for len(stack) > 0 {
		ab := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		p, q := pts[ab[0]], pts[ab[1]]
		dx, dy := q.x-p.x, q.y-p.y
		l := math.Hypot(dx, dy)
		best, at := -1.0, -1
		for k := ab[0] + 1; k < ab[1]; k++ {
			r := pts[k]
			var d float64
			if l == 0 {
				d = math.Hypot(r.x-p.x, r.y-p.y)
			} else {
				// float64(...) rounds each product: no fused multiply-add (arm64), as the platform's JS arithmetic.
				d = math.Abs(float64(dy*r.x)-float64(dx*r.y)+float64(q.x*p.y)-float64(q.y*p.x)) / l
			}
			if d > best {
				best, at = d, k
			}
		}
		if best > tol && at > 0 {
			keep[at] = true
			stack = append(stack, [2]int{ab[0], at}, [2]int{at, ab[1]})
		}
	}
	out := []framePt{}
	for i, p := range pts {
		if keep[i] {
			out = append(out, p)
		}
	}
	return out
}

// overviewRuns are a line's chains as the overview draws them: each
// simplified, rounded to whole km, repeated points dropped; a chain of
// fewer than two points left out.
func overviewRuns(chains [][]LatLon) [][]framePt {
	var out [][]framePt
	for _, ch := range chains {
		full := make([]framePt, len(ch))
		for i, p := range ch {
			full[i] = frameOf(p)
		}
		var run []framePt
		for _, p := range simplify(full, OverviewToleranceKm) {
			r := framePt{math.Round(p.x), math.Round(p.y)}
			if len(run) == 0 || run[len(run)-1] != r {
				run = append(run, r)
			}
		}
		if len(run) >= 2 {
			out = append(out, run)
		}
	}
	return out
}

// MotorwaysNear are the motorways of lines whose overview line lies within
// radiusKm of at, nearest first (ties in the motorways' order), at most
// NearListMax, each with its distance in metres of the frame.
func MotorwaysNear(lines []MapLine, at LatLon, radiusKm int) []NearRoad {
	out := []NearRoad{}
	for _, n := range roadDistances(lines, at) {
		if n.Metres <= float64(radiusKm)*1000 {
			out = append(out, n)
		}
	}
	slices.SortFunc(out, func(a, b NearRoad) int { return cmp.Or(cmp.Compare(a.Metres, b.Metres), CompareRoads(a.Road, b.Road)) })
	return out[:min(len(out), NearListMax)]
}

// roadDistances are the motorways of lines with an overview line, each with
// its overview line's distance from at in metres of the frame, in the
// lines' order (roadDistancesKm).
func roadDistances(lines []MapLine, at LatLon) []NearRoad {
	q := frameOf(at)
	seg := func(a, b framePt) float64 {
		dx, dy := b.x-a.x, b.y-a.y
		// float64(...) rounds each product: no fused multiply-add (arm64), as the platform's JS arithmetic.
		l2 := float64(dx*dx) + float64(dy*dy)
		t := 0.0
		if l2 != 0 {
			t = math.Max(0, math.Min(1, (float64((q.x-a.x)*dx)+float64((q.y-a.y)*dy))/l2))
		}
		return math.Hypot(q.x-(a.x+float64(t*dx)), q.y-(a.y+float64(t*dy)))
	}
	out := []NearRoad{}
	for _, l := range lines {
		best := math.Inf(1)
		runs := overviewRuns(l.Chains)
		for _, run := range runs {
			for i := range run {
				n := run[min(i+1, len(run)-1)]
				best = math.Min(best, seg(run[i], n))
			}
		}
		if len(runs) > 0 {
			out = append(out, NearRoad{Road: l.Road, Metres: best * 1000})
		}
	}
	return out
}
