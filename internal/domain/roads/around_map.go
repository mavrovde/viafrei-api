package roads

import (
	"cmp"
	"math"
	"slices"

	"github.com/mavrovde/viafrei-api/internal/domain/mapframe"
	"github.com/mavrovde/viafrei-api/internal/domain/streets"
)

// The around block's map, as the platform's motorway page draws it
// (aroundBox, aroundMapSvg, map-context.ts): the frame, the road's line near
// it, and the other motorways cut to it, in the maps' km frame.

// FramePt is a point in the maps' km frame.
func FramePt(p LatLon) mapframe.Pt {
	f := frameOf(p)
	return mapframe.Pt{X: f.x, Y: f.y}
}

// AroundFrame is the zoomed map's view box (aroundBox): the radius around
// the anchor plus a tenth, grown off the road to hold the position plus a
// tenth of the radius.
func AroundFrame(a Around, at LatLon, radiusKm float64) streets.Frame {
	c := FramePt(a.Anchor.At)
	// float64(...) rounds each product: no fused multiply-add (arm64), as the platform's JS arithmetic.
	half := float64(radiusKm * (1 + AroundMargin))
	x0, y0, x1, y1 := c.X-half, c.Y-half, c.X+half, c.Y+half
	if !a.OnRoad {
		y := FramePt(at)
		pad := float64(radiusKm * AroundMargin)
		x0, y0 = min(x0, y.X-pad), min(y0, y.Y-pad)
		x1, y1 = max(x1, y.X+pad), max(y1, y.Y+pad)
	}
	return streets.Frame{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
}

// RectOf is a frame as a box.
func RectOf(f streets.Frame) mapframe.Rect {
	return mapframe.Rect{X0: f.X, Y0: f.Y, X1: f.X + f.W, Y1: f.Y + f.H}
}

// AroundLinePoint is a point of the road's line on the map: junction true
// at a junction's point.
type AroundLinePoint struct {
	Lat, Lon float64
	Junction bool
}

// AroundLine is the road's line near the frame: the location-code chains'
// points within marginKm of it, broken wherever a chain breaks or leaves the
// margin, a run kept only when it crosses the frame.
func AroundLine(line [][]RegisterPoint, f streets.Frame, marginKm float64) [][]AroundLinePoint {
	r := RectOf(f)
	in := func(q mapframe.Pt) bool {
		return q.X >= r.X0-marginKm && q.X <= r.X1+marginKm && q.Y >= r.Y0-marginKm && q.Y <= r.Y1+marginKm
	}
	out := [][]AroundLinePoint{}
	for _, ch := range line {
		var run []AroundLinePoint
		var pts []mapframe.Pt
		flush := func() {
			if len(run) > 1 && len(mapframe.ClipPolyline(pts, r)) > 0 {
				out = append(out, run)
			}
			run, pts = nil, nil
		}
		for _, p := range ch {
			q := FramePt(LatLon{p.Lat, p.Lon})
			if !in(q) {
				flush()
				continue
			}
			run, pts = append(run, AroundLinePoint{Lat: p.Lat, Lon: p.Lon, Junction: p.Junction >= 0}), append(pts, q)
		}
		flush()
	}
	return out
}

// NetworkRoad is another motorway's chains cut to a frame.
type NetworkRoad struct {
	Road   string
	Chains [][]mapframe.Pt
}

// AroundNetwork are the other motorways' chains cut to the frame, by road
// name; a motorway no chain of crosses it left out.
func AroundNetwork(lines []MapLine, road string, f streets.Frame) []NetworkRoad {
	r := RectOf(f)
	out := []NetworkRoad{}
	for _, l := range lines {
		if l.Road == road {
			continue
		}
		var runs [][]mapframe.Pt
		for _, ch := range l.Chains {
			pts := make([]mapframe.Pt, len(ch))
			for i, p := range ch {
				pts[i] = FramePt(p)
			}
			runs = append(runs, mapframe.ClipPolyline(pts, r)...)
		}
		if len(runs) > 0 {
			out = append(out, NetworkRoad{Road: l.Road, Chains: runs})
		}
	}
	slices.SortFunc(out, func(a, b NetworkRoad) int { return cmp.Compare(a.Road, b.Road) })
	return out
}

// OtherRoad is a different motorway nearer to a position than the road
// (nearestOtherRoad), from the overview lines simplified to 2 km: the
// nearest other, when it is more than 2 km nearer than the road; false when
// none is.
func OtherRoad(lines []MapLine, road string, at LatLon) (NearRoad, bool) {
	own := math.Inf(1)
	var other *NearRoad
	for _, n := range roadDistances(lines, at) {
		if n.Road == road {
			own = n.Metres
		} else if other == nil || n.Metres < other.Metres {
			o := n
			other = &o
		}
	}
	if other == nil || other.Metres+2000 >= own {
		return NearRoad{}, false
	}
	return *other, true
}

// TownBox is a box in degrees around the anchor certain to hold the frame
// (a tenth more than its extent, for the grid's turn, and 0.05°).
func TownBox(f streets.Frame, anchor LatLon) (west, south, east, north float64) {
	// The frame is at most a few hundred km across: a degree of latitude is
	// about 111 km, one of longitude 111 km × cos(latitude).
	c := FramePt(anchor)
	dx := max(c.X-f.X, f.X+f.W-c.X)
	dy := max(c.Y-f.Y, f.Y+f.H-c.Y)
	// float64(...) rounds each product: no fused multiply-add (arm64), as the platform's JS arithmetic.
	dLat := float64(dy/111*1.1) + 0.05
	dLon := float64(dx/float64(111*math.Cos(float64((math.Abs(anchor.Lat)+dLat)*math.Pi)/180))*1.1) + 0.05
	return anchor.Lon - dLon, anchor.Lat - dLat, anchor.Lon + dLon, anchor.Lat + dLat
}

// InFrame reports whether a frame point lies in the frame.
func InFrame(f streets.Frame, q mapframe.Pt) bool {
	return q.X >= f.X && q.X <= f.X+f.W && q.Y >= f.Y && q.Y <= f.Y+f.H
}
