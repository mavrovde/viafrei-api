package roads

import (
	"cmp"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/ampel"
)

// What lies around a position on one motorway, as the platform's motorway
// page's "around you" block reads it (aroundOf): every row within a radius
// of the position, measured along the motorway's own line (its register's
// location-code chains) from an anchor, ordered by position, with the way on
// for a position off the road. No clock but the one passed in, no language:
// a value in, a value out. The position is a rounded cell or a chosen
// Gemeinde's centroid, used for this answer only.

// The around block's fixed figures, the platform's (motorway-around.ts).
// Its bounds are settings of the API (roads.around_*, AroundSettings),
// whose defaults are the platform's: the configuration is their one source.
const (
	// AroundReferenceKmh is the stated reference speed of the time to a
	// jam's end (REFERENCE_KMH).
	AroundReferenceKmh = 100
	// AroundJamWeatherBeforeM is how far before a jam's end weather still
	// counts as on the jam's stretch (JAM_WEATHER_BEFORE_M).
	AroundJamWeatherBeforeM = 2_000
)

// The kinds of an around row, as the API names them.
const (
	AroundClosure     = "closure"
	AroundRoadworks   = "roadworks"
	AroundJam         = "jam"
	AroundWarning     = "warning"
	AroundParking     = "parking"
	AroundCharging    = "charging"
	AroundService     = "service"
	AroundCamera      = "camera"
	AroundRoadWeather = "roadWeather"
	AroundDWD         = "dwd"
	AroundMessage     = "message"
	AroundBridge      = "bridge"
)

// AroundKinds are the kinds, in the order the counts name them.
var AroundKinds = []string{AroundClosure, AroundRoadworks, AroundJam, AroundWarning, AroundParking, AroundCharging,
	AroundService, AroundCamera, AroundRoadWeather, AroundDWD, AroundMessage, AroundBridge}

// AroundMargin is the around map's frame margin around the radius, a
// tenth (map-context.ts).
const AroundMargin = 0.1

// AroundSettings are the around block's bounds, each a setting
// (roads.around_*) whose default is the platform's (motorway-around.ts,
// motorway-around-html.ts, map-context.ts).
type AroundSettings struct {
	// OnRoadM: a position within this distance of the line is on the
	// motorway (ON_ROAD_M). ReachM: a row farther than this from the line
	// is not placed on it (AROUND_REACH_M).
	OnRoadM, ReachM float64
	// IPAreaM: a position from an IP lookup is an area of this radius, on
	// the road only when all of it is (IP_AREA_M).
	IPAreaM float64
	// ListMax: at most this many rows are listed; the counts count every
	// one (AROUND_LIST_MAX).
	ListMax int
	// LineMarginKm: the road's line is drawn where it lies within this
	// distance of the map's frame.
	LineMarginKm float64
	// VG250BelowKm: VG250's borders are drawn below this radius
	// (VG2500_MIN_RADIUS_KM); from it the client draws VG2500.
	VG250BelowKm float64
	// TownsMax: at most this many towns of the frame, largest first
	// (MAP_TOWNS_MAX).
	TownsMax int
}

// AroundJamFacts are what a jam row carries beyond its point: its end and
// head from its extent (nil when it sends none that chains), its delay and
// its length as published (nil when none).
type AroundJamFacts struct {
	Tail, Head *LatLon
	DelayS     *int
	LengthM    *float64
}

// AroundRow is one row the block may place: its kind, its key as the
// motorway page's own reads name it (nil for a service area and a DWD
// warning), its name (a service area's, a bridge's, a DWD warning's event;
// nil else), its points (the first its own, the others a folded row's
// copies; a jam at its end when its extent is sent), the directions its
// publisher names ("X → Y"), a jam's facts, and the Ampel signal it gives
// when it lies ahead (nil: none).
type AroundRow struct {
	Kind string
	ID   *string
	Name *string
	// NameBy is HeadlineByViaFrei for a name of ViaFrei's own; empty else.
	NameBy string
	Points []LatLon
	// ByCode is a message's (AlongMessage).
	ByCode     bool
	Directions []string
	Jam        *AroundJamFacts
	Signal     *ampel.Signal
	// Hazard is a DWD warning's road hazard by its event word (JamHazardOf);
	// empty when it names none.
	Hazard string
	// Credits are the families a listed row credits beside those the
	// answer credits for its kind; none for the road operator's rows,
	// the services and the DWD warnings.
	Credits []string
}

// Span is a stretch of a register's junctions by their indexes, lo ≤ hi.
type Span struct{ Lo, Hi int }

// AroundInput is what the block is judged from: the road's register, the
// position, the radius, the carriageway the address chose (SensePos,
// SenseNeg or empty) and its stretch (nil: none), the rows (closures,
// works, jams, warnings, parking, charging, cameras, road-weather stations,
// messages, bridges), the DWD warnings each with the line points its area
// holds, the road-weather stations forecasting a slippery road, and the
// instant.
type AroundInput struct {
	Register Register
	At       LatLon
	RadiusM  float64
	Dir      string
	Chosen   *Span
	Rows     []AroundRow
	Warnings []AroundRow
	Slippery []LatLon
	// AreaM is how far the position may lie from where it was asked (an
	// IP lookup's area; zero for a point): it is on the road only when
	// all of that area is (onRoadOf).
	AreaM float64
	Now   time.Time
	Set   AroundSettings
}

// AroundReach is a junction and how far it lies, as the crow flies.
type AroundReach struct {
	J      int
	Metres float64
}

// JamWeather is weather on a jam's stretch: the hazard (empty: none named)
// and where it is said (dwd: a warning; road: a road-weather station).
type JamWeather struct {
	Hazard string
	Source string
}

// JamAhead is what a jam means to a person at the anchor (jamAhead).
type JamAhead struct {
	// Sense is the jam's carriageway; empty when it cannot be told.
	Sense string
	// Where: in, ahead, behind, other, or empty.
	Where string
	// ToEndM and ToEndMin are to the jam's end (ahead only).
	ToEndM   *float64
	ToEndMin *int
	// LastExit is the last Anschlussstelle before the end (-1: none);
	// LastRest the last rest area's name before it (nil: none).
	LastExit int
	LastRest *string
	Weather  *JamWeather
	Dark     bool
}

// AroundItem is one row placed: signed metres along the road from the
// anchor (+ towards the register's last junction), how far, its side (empty
// at the anchor), its nearest junction (-1: none), its point, and for a jam
// what it means.
type AroundItem struct {
	Row      AroundRow
	Along    float64
	Metres   float64
	Side     string
	Junction int
	At       LatLon
	Jam      *JamAhead
}

// AroundTrip is "Ihre Fahrt": from the anchor to the end of the chosen
// stretch (or of the road) in the chosen direction, the jams met and their
// delay.
type AroundTrip struct {
	Dir    string
	End    int
	Jams   int
	DelayS int
}

// Around is the block's answer.
type Around struct {
	OnRoad  bool
	Nearest LineSpot
	Entry   *AroundReach
	Anchor  LineSpot
	// Items are every row inside the radius, in the block's order.
	Items []AroundItem
	// Stretch is the radius as a stretch of the junctions; Piece the piece
	// of a motorway held in pieces the anchor lies on; both nil for none.
	Stretch, Piece *Span
	Trip           *AroundTrip
	// Near is the junction nearest the position (-1: none); Next on the road
	// the next Anschlussstelle in the chosen direction, or the nearest.
	Near int
	Next *AroundReach
}

// NearestEntry is the nearest Anschlussstelle (an AS, never a Kreuz or
// Dreieck) as the crow flies from at; nil when the register has none.
func NearestEntry(js []RegisterJunction, at LatLon) *AroundReach {
	var best *AroundReach
	for j, x := range js {
		if x.Type != "AS" {
			continue
		}
		if m := metresBetween(at, LatLon{x.Lat, x.Lon}); best == nil || m < best.Metres {
			best = &AroundReach{J: j, Metres: m}
		}
	}
	return best
}

// NextEntry is the Anschlussstelle a person at at joins at: with a chosen
// direction and the junction nearest the position, the nearest one ahead
// in it (none ahead: the nearest at all); else the nearest (nextEntry).
func NextEntry(js []RegisterJunction, at LatLon, dir string, from int) *AroundReach {
	if dir == "" || from < 0 {
		return NearestEntry(js, at)
	}
	var best *AroundReach
	for j, x := range js {
		if x.Type != "AS" || (dir == SensePos && j < from) || (dir == SenseNeg && j > from) {
			continue
		}
		if m := metresBetween(at, LatLon{x.Lat, x.Lon}); best == nil || m < best.Metres {
			best = &AroundReach{J: j, Metres: m}
		}
	}
	if best == nil {
		return NearestEntry(js, at)
	}
	return best
}

// sideOf is the side of a signed distance: empty under a metre.
func sideOf(along float64) string {
	switch {
	case math.Abs(along) < 1:
		return ""
	case along > 0:
		return SensePos
	}
	return SenseNeg
}

// JamHazardOf is the first road hazard a DWD event word names, in the
// order of danger at a jam's end (weatherHazardOf): fog, ice, gusts, rain;
// empty for none. A plain frost warning names no road surface.
func JamHazardOf(event string) string {
	e := strings.ToUpper(event)
	for _, h := range jamHazards {
		if h.re.MatchString(e) {
			return h.name
		}
	}
	return ""
}

var jamHazards = []struct {
	name string
	re   *regexp.Regexp
}{
	{"fog", regexp.MustCompile(`NEBEL|SICHT`)},
	{"ice", regexp.MustCompile(`SCHNEE|GLÄTTE|GLAETTE|EIS|GLATTEIS`)},
	{"gusts", regexp.MustCompile(`STURM|ORKAN|BÖEN|BOEEN`)},
	{"rain", regexp.MustCompile(`REGEN|NIEDERSCHLAG|HOCHWASSER`)},
}

// SunAltitudeDeg is the sun's centre in degrees above the horizon at a
// point and instant, uncorrected for refraction: the NOAA solar-position
// approximation the platform uses (sun.ts).
func SunAltitudeDeg(lat, lon float64, at time.Time) float64 {
	rad := math.Pi / 180
	ms := float64(at.UnixMilli())
	jd := ms/86_400_000 + 2_440_587.5
	t := (jd - 2_451_545) / 36_525
	// float64(...) rounds each product: no fused multiply-add (arm64), as the platform's JS arithmetic.
	l0 := math.Mod(280.46646+float64(t*(36_000.76983+float64(t*0.0003032))), 360)
	m := 357.52911 + float64(t*(35_999.05029-float64(0.0001537*t)))
	c := float64(math.Sin(m*rad)*(1.914602-float64(t*(0.004817+float64(0.000014*t))))) + float64(math.Sin(2*m*rad)*(0.019993-float64(0.000101*t))) + float64(math.Sin(3*m*rad)*0.000289)
	omega := 125.04 - float64(1934.136*t)
	lambda := l0 + c - 0.00569 - float64(0.00478*math.Sin(omega*rad))
	eps0 := 23 + (26+(21.448-float64(t*(46.815+float64(t*(0.00059-float64(t*0.001813))))))/60)/60
	eps := eps0 + float64(0.00256*math.Cos(omega*rad))
	decl := math.Asin(math.Sin(eps*rad) * math.Sin(lambda*rad))
	e := 0.016708634 - float64(t*(0.000042037+float64(0.0000001267*t)))
	y := math.Pow(math.Tan(eps/2*rad), 2)
	eqTime := float64(4 / rad * (float64(y*math.Sin(2*l0*rad)) - float64(2*e*math.Sin(m*rad)) + float64(4*e*y*math.Sin(m*rad)*math.Cos(2*l0*rad)) - float64(0.5*y*y*math.Sin(4*l0*rad)) - float64(1.25*e*e*math.Sin(2*m*rad))))
	u := at.UTC()
	minutes := float64(u.Hour()*60+u.Minute()) + (float64(u.Second())+float64(u.Nanosecond()/1e6)/1000)/60
	trueSolar := math.Mod(math.Mod(minutes+eqTime+float64(4*lon), 1440)+1440, 1440)
	// trueSolar lies in [0, 1440): the hour angle is its quarter less 180°.
	hourAngle := float64(trueSolar/4) - 180
	cosZen := float64(math.Sin(lat*rad)*math.Sin(decl)) + float64(math.Cos(lat*rad)*math.Cos(decl)*math.Cos(hourAngle*rad))
	return 90 - math.Acos(math.Max(-1, math.Min(1, cosZen)))/rad
}

// IsDark is after sunset or before sunrise at a point: the sun's upper limb
// below the horizon (−0.833°, refraction included).
func IsDark(lat, lon float64, at time.Time) bool { return SunAltitudeDeg(lat, lon, at) < -0.833 }

// aroundCtx is the line and its chainages one answer measures on.
type aroundCtx struct {
	in   AroundInput
	line [][]RegisterPoint
	ch   [][]float64
	// flat are the line's points with their chainages, in chain order.
	flat []flatPoint
}

// flatPoint is a point of the line and its chainage.
type flatPoint struct {
	RegisterPoint
	along float64
}

func newAroundCtx(in AroundInput) aroundCtx {
	c := aroundCtx{in: in, line: in.Register.Line, ch: Chainages(in.Register.Line)}
	for k, chain := range c.line {
		for i, p := range chain {
			c.flat = append(c.flat, flatPoint{p, c.ch[k][i]})
		}
	}
	return c
}

// linePoints are the line's points a warning's points name (the road's
// location-code points its area holds), each by its position.
func (c aroundCtx) linePoints(pts []LatLon) []flatPoint {
	var out []flatPoint
	for _, f := range c.flat {
		if slices.Contains(pts, LatLon{f.Lat, f.Lon}) {
			out = append(out, f)
		}
	}
	return out
}

func (c aroundCtx) spot(p LatLon) (LineSpot, bool) { return SpotOn(c.line, c.ch, p) }

// jamAhead is a jam's criteria against the anchor (jamAhead).
func (c aroundCtx) jamAhead(anchor LineSpot, onRoad bool, row AroundRow, dir string) JamAhead {
	reg := c.in.Register
	var tail, head *LatLon
	if row.Jam != nil {
		tail, head = row.Jam.Tail, row.Jam.Head
	}
	var item *LatLon
	if len(row.Points) > 0 {
		p := row.Points[0]
		item = &p
	}
	var tailSpot, headSpot *LineSpot
	if t := cmp.Or(tail, item); t != nil {
		if s, ok := c.spot(*t); ok {
			tailSpot = &s
		}
	}
	if head != nil {
		if s, ok := c.spot(*head); ok {
			headSpot = &s
		}
	}
	sense := ""
	if tailSpot != nil && headSpot != nil && math.Abs(headSpot.Along-tailSpot.Along) >= jamSenseM {
		sense = SenseNeg
		if headSpot.Along > tailSpot.Along {
			sense = SensePos
		}
	} else if len(row.Directions) > 0 {
		j := -1
		if item != nil {
			j = junctionOf(reg.Junctions, *item)
		}
		sense = SenseOf(reg.Junctions, row.Directions[0], j)
	}
	out := JamAhead{Sense: sense, LastExit: -1}
	if end := cmp.Or(tail, item); end != nil {
		out.Dark = IsDark(end.Lat, end.Lon, c.in.Now)
	}
	if sense == "" || tailSpot == nil {
		return out
	}
	sgn := 1.0
	if sense == SenseNeg {
		sgn = -1
	}
	// float64(...) rounds each product: no fused multiply-add (arm64), as the platform's JS arithmetic.
	from, to := tailSpot.Along-float64(sgn*AroundJamWeatherBeforeM), tailSpot.Along
	if headSpot != nil {
		to = headSpot.Along
	}
	onStretch := func(along float64) bool { return along >= math.Min(from, to) && along <= math.Max(from, to) }
	for _, w := range c.in.Warnings {
		if !slices.ContainsFunc(c.linePoints(w.Points), func(f flatPoint) bool { return onStretch(f.along) }) {
			continue
		}
		if out.Weather == nil || (out.Weather.Hazard == "" && w.Hazard != "") {
			out.Weather = &JamWeather{Hazard: w.Hazard, Source: "dwd"}
		}
	}
	if out.Weather == nil || out.Weather.Hazard == "" {
		for _, p := range c.in.Slippery {
			if s, ok := c.spot(p); ok && onStretch(s.Along) {
				out.Weather = &JamWeather{Hazard: "ice", Source: "road"}
			}
		}
	}
	if dir != "" && sense != dir {
		out.Where = "other"
		return out
	}
	d := (tailSpot.Along - anchor.Along) * sgn
	if onRoad && headSpot != nil && d <= 0 && (headSpot.Along-anchor.Along)*sgn >= 0 {
		out.Where = "in"
		return out
	}
	if d <= 0 {
		out.Where = "behind"
		return out
	}
	between := func(along float64) bool { return (along-anchor.Along)*sgn > 0 && (tailSpot.Along-along)*sgn > 0 }
	exitAlong := 0.0
	for j, x := range reg.Junctions {
		if x.Type != "AS" {
			continue
		}
		s, ok := c.spot(LatLon{x.Lat, x.Lon})
		if !ok || !between(s.Along) {
			continue
		}
		if out.LastExit < 0 || (s.Along-exitAlong)*sgn > 0 {
			out.LastExit, exitAlong = j, s.Along
		}
	}
	restAlong := 0.0
	names := map[int]string{}
	for _, sv := range reg.Services {
		names[sv.Code] = sv.Name
	}
	for _, f := range c.flat {
		name := names[f.Code]
		if name == "" || !between(f.along) {
			continue
		}
		if out.LastRest == nil || (f.along-restAlong)*sgn > 0 {
			out.LastRest, restAlong = &name, f.along
		}
	}
	minutes := max(1, int(math.Round(d/(AroundReferenceKmh*1000.0/60))))
	out.Where, out.ToEndM, out.ToEndMin = "ahead", &d, &minutes
	return out
}

// trip is "Ihre Fahrt" (tripOf): the jams on the chosen carriageway the trip
// still meets, the one the person is in and each whose end lies between the
// anchor and the trip's end, and their delay; nil without a direction.
func (c aroundCtx) trip(anchor LineSpot, onRoad bool) *AroundTrip {
	reg, dir := c.in.Register, c.in.Dir
	if dir == "" || len(reg.Junctions) == 0 {
		return nil
	}
	end := 0
	switch {
	case c.in.Chosen != nil && dir == SensePos:
		end = c.in.Chosen.Hi
	case c.in.Chosen != nil:
		end = c.in.Chosen.Lo
	case dir == SensePos:
		end = len(reg.Junctions) - 1
	}
	ej := reg.Junctions[end]
	es, ok := c.spot(LatLon{ej.Lat, ej.Lon})
	if !ok {
		return nil
	}
	sgn := 1.0
	if dir == SenseNeg {
		sgn = -1
	}
	out := &AroundTrip{Dir: dir, End: end}
	for _, r := range c.in.Rows {
		if r.Kind != AroundJam {
			continue
		}
		a := c.jamAhead(anchor, onRoad, r, dir)
		if a.Where != "in" && (a.Where != "ahead" || *a.ToEndM > (es.Along-anchor.Along)*sgn) {
			continue
		}
		out.Jams++
		if r.Jam != nil && r.Jam.DelayS != nil {
			out.DelayS += *r.Jam.DelayS
		}
	}
	return out
}

// pieceOf is the piece a chain belongs to by its first and last junction;
// nil when the motorway has one main chain (a spur is no piece).
func pieceOf(line [][]RegisterPoint, chain int) *Span {
	pts := make([][]LCLPoint, len(line))
	for c, ch := range line {
		for _, p := range ch {
			pts[c] = append(pts[c], LCLPoint{Lat: p.Lat, Lon: p.Lon})
		}
	}
	spurs := spurIndexes(pts)
	var main []int
	for i, c := range line {
		if len(c) > 0 && !spurs[i] {
			main = append(main, i)
		}
	}
	if len(main) < 2 {
		return nil
	}
	k := chain
	if spurs[chain] {
		p0, best := line[chain][0], math.Inf(1)
		for _, i := range main {
			for _, q := range line[i] {
				if d := metresBetween(LatLon{p0.Lat, p0.Lon}, LatLon{q.Lat, q.Lon}); d < best {
					best, k = d, i
				}
			}
		}
	}
	var out *Span
	for _, p := range line[k] {
		if p.Junction < 0 {
			continue
		}
		if out == nil {
			out = &Span{Lo: p.Junction, Hi: p.Junction}
		}
		out.Lo, out.Hi = min(out.Lo, p.Junction), max(out.Hi, p.Junction)
	}
	return out
}

// MotorwayAroundOf is what lies around a position on the motorway (aroundOf); false
// when the register has no line, or the position is off the road and the
// road has no Anschlussstelle to join at.
func MotorwayAroundOf(in AroundInput) (Around, bool) {
	reg := in.Register
	c := newAroundCtx(in)
	nearest, ok := c.spot(in.At)
	if !ok {
		return Around{}, false
	}
	a := Around{OnRoad: nearest.OffM+in.AreaM <= in.Set.OnRoadM, Nearest: nearest, Anchor: nearest, Near: junctionOf(reg.Junctions, in.At)}
	if !a.OnRoad {
		a.Entry = NearestEntry(reg.Junctions, in.At)
		if a.Entry == nil {
			return Around{}, false
		}
		x := reg.Junctions[a.Entry.J]
		a.Anchor, _ = c.spot(LatLon{x.Lat, x.Lon})
		a.Near = a.Entry.J
	} else {
		a.Next = NextEntry(reg.Junctions, in.At, in.Dir, a.Near)
	}
	r := in.RadiusM
	crow := func(p LatLon) bool { return metresBetween(in.At, p) <= r }
	for _, row := range in.Rows {
		var best *LatLon
		bestAlong := 0.0
		for _, p := range row.Points {
			s, ok := c.spot(p)
			if !ok || s.OffM > in.Set.ReachM {
				continue
			}
			along := s.Along - a.Anchor.Along
			if math.Abs(along) > r || !crow(p) {
				continue
			}
			if best == nil || math.Abs(along) < math.Abs(bestAlong) {
				q := p
				best, bestAlong = &q, along
			}
		}
		if best == nil {
			continue
		}
		item := AroundItem{Row: row, Along: bestAlong, Metres: math.Abs(bestAlong), Side: sideOf(bestAlong), Junction: junctionOf(reg.Junctions, *best), At: *best}
		if row.Kind == AroundJam {
			j := c.jamAhead(a.Anchor, a.OnRoad, row, in.Dir)
			item.Jam = &j
		}
		a.Items = append(a.Items, item)
	}
	// The DWD warnings: each at its warned line point nearest the anchor
	// among those the radius rule admits.
	for _, w := range in.Warnings {
		var best *flatPoint
		for _, f := range c.linePoints(w.Points) {
			if math.Abs(f.along-a.Anchor.Along) > r || !crow(LatLon{f.Lat, f.Lon}) {
				continue
			}
			if best == nil || math.Abs(f.along-a.Anchor.Along) < math.Abs(best.along-a.Anchor.Along) {
				best = &f
			}
		}
		if best == nil {
			continue
		}
		along, at := best.along-a.Anchor.Along, LatLon{best.Lat, best.Lon}
		j := best.Junction
		if j < 0 {
			j = junctionOf(reg.Junctions, at)
		}
		a.Items = append(a.Items, AroundItem{Row: w, Along: along, Metres: math.Abs(along), Side: sideOf(along), Junction: j, At: at})
	}
	rank := func(i AroundItem) int {
		j := i.Jam
		switch {
		case j == nil:
			return 4
		case j.Where == "in":
			return 0
		case j.Where == "ahead" && j.Weather != nil:
			return 1
		case j.Where == "ahead":
			return 2
		case j.Weather != nil:
			return 3
		}
		return 4
	}
	slices.SortStableFunc(a.Items, func(x, y AroundItem) int {
		return cmp.Or(rank(x)-rank(y), cmp.Compare(x.Metres, y.Metres), cmp.Compare(x.Along, y.Along))
	})
	for j, x := range reg.Junctions {
		s, ok := c.spot(LatLon{x.Lat, x.Lon})
		if !ok || math.Abs(s.Along-a.Anchor.Along) > r || !crow(LatLon{x.Lat, x.Lon}) {
			continue
		}
		if a.Stretch == nil {
			a.Stretch = &Span{Lo: j, Hi: j}
		}
		a.Stretch.Lo, a.Stretch.Hi = min(a.Stretch.Lo, j), max(a.Stretch.Hi, j)
	}
	a.Piece = pieceOf(reg.Line, a.Anchor.Chain)
	a.Trip = c.trip(a.Anchor, a.OnRoad)
	return a, true
}

// AheadOf is whether an item counts for the Ampel of a chosen direction
// (aheadOf): every item without one; with one, a jam in or ahead (or one
// whose place cannot be told, on that side or at the anchor), and any other
// on that side or at the anchor whose publisher's directions run that way
// or cannot be told.
func AheadOf(reg Register, i AroundItem, dir string) bool {
	if dir == "" {
		return true
	}
	if i.Jam != nil {
		return i.Jam.Where == "in" || i.Jam.Where == "ahead" || (i.Jam.Where == "" && (i.Side == "" || i.Side == dir))
	}
	if i.Side != "" && i.Side != dir {
		return false
	}
	switch i.Row.Kind {
	case AroundClosure, AroundRoadworks, AroundWarning:
	default:
		return true
	}
	if len(i.Row.Directions) == 0 {
		return true
	}
	j := -1
	if len(i.Row.Points) > 0 {
		j = junctionOf(reg.Junctions, i.Row.Points[0])
	}
	return slices.ContainsFunc(i.Row.Directions, func(d string) bool {
		s := SenseOf(reg.Junctions, d, j)
		return s == "" || s == dir
	})
}

// AroundAccount is the block's Ampel (aroundAmpel): the lamp rule over the
// signals of the items ahead in the chosen direction and the sight given,
// every reason with its count.
func AroundAccount(reg Register, a Around, dir string, sight []ampel.SightEntry) Account {
	var signals []ampel.Signal
	for _, i := range a.Items {
		if i.Row.Signal != nil && AheadOf(reg, i, dir) {
			signals = append(signals, *i.Row.Signal)
		}
	}
	ampel.SortSignals(signals)
	l := ampel.Of(signals, sight)
	out := Account{Lamp: Lamp(l.Lamp), Sight: slices.Clone(sight)}
	for _, r := range l.Reasons {
		name := ReasonOf(r)
		if k := slices.IndexFunc(out.Reasons, func(c ReasonCount) bool { return c.Reason == name }); k >= 0 {
			out.Reasons[k].Count++
			continue
		}
		out.Reasons = append(out.Reasons, ReasonCount{Reason: name, Lamp: Lamp(r.Lamp), Count: 1})
	}
	if len(out.Reasons) > 0 {
		first := out.Reasons[0].Reason
		out.Reason = &first
	}
	return out
}

// Listed are the items the block lists, at most limit, in its order: the
// first ones, except that a parking site never takes the place of a row of the
// road operator (AroundOperatorKind: a closure, works, a jam, a warning).
// Every such row that would be listed with no parking site around is, and the
// other rows fill the places left.
func (a Around) Listed(limit int) []AroundItem {
	if len(a.Items) <= limit {
		return a.Items
	}
	listed, others, left := make([]bool, len(a.Items)), 0, limit
	for i, x := range a.Items {
		if x.Row.Kind == AroundParking {
			continue
		}
		if others++; others > limit {
			break
		}
		if AroundOperatorKind(x.Row.Kind) {
			listed[i] = true
			left--
		}
	}
	out := make([]AroundItem, 0, limit)
	for i, x := range a.Items {
		if !listed[i] {
			if left == 0 {
				continue
			}
			left--
		}
		out = append(out, x)
	}
	return out
}

// AroundCounts are the items of each kind, every one.
func AroundCounts(items []AroundItem) map[string]int {
	out := map[string]int{}
	for _, i := range items {
		out[i.Row.Kind]++
	}
	return out
}

// SenseOfCompass is the register's carriageway a compass direction names,
// as the site asks it (compassOf): the sense towards the register's last
// junction is the compass of the line from its first junction to its last,
// by the larger of the two differences; its opposite the other sense.
// Empty for both, a perpendicular compass, or a register of fewer than two
// junctions.
func SenseOfCompass(js []RegisterJunction, compass string) string {
	if len(js) < 2 {
		return ""
	}
	a, b := js[0], js[len(js)-1]
	dLat := b.Lat - a.Lat
	dLon := (b.Lon - a.Lon) * math.Cos((a.Lat+b.Lat)/2*math.Pi/180)
	pos := "east"
	switch {
	case math.Abs(dLat) >= math.Abs(dLon) && dLat >= 0:
		pos = "north"
	case math.Abs(dLat) >= math.Abs(dLon):
		pos = "south"
	case dLon < 0:
		pos = "west"
	}
	opposite := map[string]string{"north": "south", "south": "north", "east": "west", "west": "east"}
	switch compass {
	case pos:
		return SensePos
	case opposite[pos]:
		return SenseNeg
	}
	return ""
}
