// Package mapframe is the geometry of the platform's maps in their km frame
// (ETRS89 / UTM 32N, km east of 280 and south of 6110, y pointing south):
// a point, a box, and a polyline cut to a box, as the platform's map context
// cuts them (map-context.ts).
package mapframe

// Pt is a point of the frame, in km.
type Pt struct{ X, Y float64 }

// Rect is a box of the frame by its corners, X0 ≤ X1 and Y0 ≤ Y1.
type Rect struct{ X0, Y0, X1, Y1 float64 }

// clipSegment cuts one segment to a box (Liang–Barsky): the part kept and
// where along the segment it starts and ends; false when none is.
func clipSegment(a, b Pt, r Rect) (Pt, Pt, float64, float64, bool) {
	dx, dy := b.X-a.X, b.Y-a.Y
	t0, t1 := 0.0, 1.0
	p := [4]float64{-dx, dx, -dy, dy}
	q := [4]float64{a.X - r.X0, r.X1 - a.X, a.Y - r.Y0, r.Y1 - a.Y}
	for k := range 4 {
		if p[k] == 0 {
			if q[k] < 0 {
				return Pt{}, Pt{}, 0, 0, false
			}
			continue
		}
		t := q[k] / p[k]
		if p[k] < 0 {
			t0 = max(t0, t)
		} else {
			t1 = min(t1, t)
		}
		if t0 > t1 {
			return Pt{}, Pt{}, 0, 0, false
		}
	}
	// float64(...) rounds each product: no fused multiply-add (arm64), as the platform's JS arithmetic.
	return Pt{a.X + float64(t0*dx), a.Y + float64(t0*dy)}, Pt{a.X + float64(t1*dx), a.Y + float64(t1*dy)}, t0, t1, true
}

// ClipPolyline is a polyline cut to a box (clipPolyline): the runs inside
// it, each broken where the line leaves the box; a run of fewer than two
// points is dropped. A chain's own breaks are the caller's.
func ClipPolyline(pts []Pt, r Rect) [][]Pt {
	var out [][]Pt
	var run []Pt
	flush := func() {
		if len(run) > 1 {
			out = append(out, run)
		}
		run = nil
	}
	for i := 0; i+1 < len(pts); i++ {
		a, b, t0, t1, ok := clipSegment(pts[i], pts[i+1], r)
		if !ok {
			flush()
			continue
		}
		if len(run) == 0 || t0 > 0 {
			flush()
			run = append(run, a)
		}
		run = append(run, b)
		if t1 < 1 {
			flush()
		}
	}
	flush()
	return out
}
