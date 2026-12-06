// Package streets is the street layer the platform's maps draw under their
// marks: the OpenStreetMap streets of one map frame (osm_streets, ODbL 1.0,
// a share-alike database of its own), per road class, as SVG path data in
// the maps' km frame.
package streets

import (
	"math"
	"slices"
)

// Family is the street database's source family: OpenStreetMap's streets
// under ODbL 1.0, whose credit and share-alike offer the register states.
const Family = "osm_streets"

// OriginEKm and OriginNKm are the origin of the maps' km frame in EPSG:25832
// kilometres (the platform's VG2500 frame: x east of 280 km, y south of
// 6110 km).
const (
	OriginEKm = 280.0
	OriginNKm = 6110.0
)

// RawCap is the most path data one class may bring back: a class above it
// could never be drawn in the platform's byte budget, so it comes back as
// its length alone (STREETS_RAW_CAP).
const RawCap = 120_000

// MaxSideKm is the largest frame side asked: wider than Germany in the
// frame (about 870 km north to south), so every map the platform draws fits.
const MaxSideKm = 1000.0

// Band is a zoom band of the street layer: the largest frame side it
// serves and the road classes it draws (2 trunk, 3 primary, 4 secondary,
// 5 tertiary, 6 residential; class 1, the motorway, is never drawn: the
// maps' motorways are the location code list's alone).
type Band struct {
	Name    string
	MaxKm   float64
	Classes []int
}

// Bands are the platform's street bands, smallest frame first
// (STREET_BANDS): the place map to 20 km, a radius map to 80 km, a stretch
// of a motorway to 250 km, and a motorway's own map beyond.
var Bands = []Band{
	{Name: "place", MaxKm: 20, Classes: []int{2, 3, 4, 5, 6}},
	{Name: "radius", MaxKm: 80, Classes: []int{2, 3, 4}},
	{Name: "stretch", MaxKm: 250, Classes: []int{2}},
	{Name: "road", MaxKm: math.Inf(1), Classes: []int{2}},
}

// Frame is one map frame in the maps' km frame: X east and Y south of the
// origin, W wide and H high.
type Frame struct {
	X, Y, W, H float64
}

// Side is the frame's larger side, which chooses its band.
func (f Frame) Side() float64 { return max(f.W, f.H) }

// BandOf is the band a frame is drawn in (streetBand).
func BandOf(f Frame) Band {
	side := f.Side()
	i := slices.IndexFunc(Bands, func(b Band) bool { return side <= b.MaxKm })
	return Bands[i] // the last band holds every side
}

// Envelope is the frame's envelope in EPSG:25832 metres (west, south,
// east, north), the tolerance its streets are simplified to (2.5 m per km
// of its side, under two pixels of a page-wide map) and the offset that
// moves a point into the frame (the negated origin), as streetsParams
// writes them.
func (f Frame) Envelope() (w, s, e, n, tolM, offE, offN float64) {
	return (f.X + OriginEKm) * 1000, (OriginNKm - (f.Y + f.H)) * 1000, (f.X + f.W + OriginEKm) * 1000, (OriginNKm - f.Y) * 1000,
		f.Side() * 2.5, -OriginEKm, -OriginNKm
}

// Class is one road class of a frame: how many ways it collects, its path
// data (nil when it is over RawCap) and that data's length in bytes.
type Class struct {
	Class int
	Ways  int
	D     *string
	Bytes int
}

// Drawable is the classes a map can draw, most important first: the empty
// ones dropped, and the list ended at the first class over the raw cap,
// since a map draws its classes in order and stops at the first that does
// not fit (drawableStreets).
func Drawable(rows []Class) []Class {
	rows = slices.Clone(rows)
	slices.SortStableFunc(rows, func(a, b Class) int { return a.Class - b.Class })
	out := []Class{}
	for _, r := range rows {
		if r.D == nil && r.Bytes > 0 {
			break
		}
		if r.D != nil && *r.D != "" {
			out = append(out, r)
		}
	}
	return out
}
