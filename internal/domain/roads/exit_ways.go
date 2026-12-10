package roads

import (
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/text/unicode/norm"

	"github.com/mavrovde/viafrei-api/internal/domain/ampel"
	"github.com/mavrovde/viafrei-api/internal/domain/now"
)

// The bounds of an exit's both directions, as the platform's exit page
// sets them (exit-both-ways.ts, motorway-around.ts).
const (
	// ExitAroundM is how far either side of the junction, along the road,
	// the events of a carriageway are listed (EXIT_AROUND_KM).
	ExitAroundM = 10_000
	// ExitNextM is how far the next stop each way is looked for, along the
	// road and as the crow flies (RADIUS_MAX_KM).
	ExitNextM = 100_000
	// ExitListMax is how many closures and works, and how many warnings
	// and jams, the page reads at the road's sweep (PAGE_LIST_MAX).
	ExitListMax = 50
	// exitReachM is how far from the line an item may lie and still be
	// placed on it (AROUND_REACH_M); exitOnRoadM how far a position may lie
	// from it and be on the road (ON_ROAD_M); jamSenseM how far apart a
	// jam's end and head must lie along the line to tell its carriageway.
	exitReachM  = 5_000
	exitOnRoadM = 2_000
	jamSenseM   = 50
)

// The carriageways of a motorway: towards the last junction of its
// register's order (SensePos) or its first (SenseNeg).
const (
	SensePos = "pos"
	SenseNeg = "neg"
)

// ExitLive is whether the road operator's live lists were read: live
// (events listed), quiet (read, nothing on the road) or unread (stale or
// failed), as the platform's exit page says it.
type ExitLive string

// The live states.
const (
	ExitLiveRead   ExitLive = "live"
	ExitLiveQuiet  ExitLive = "quiet"
	ExitLiveUnread ExitLive = "unread"
)

// ExitSummary is the road's motorway summary row: when the worker last
// read the road operator, the sweep it summed up (nil when none) and its
// counts.
type ExitSummary struct {
	ReadAt                              *time.Time
	Tick                                *time.Time
	Closures, Jams, Warnings, Roadworks int
}

// ExitLiveInput is what the live half of the platform's motorway page is
// judged from (liveOf): the road's summary row (nil when the worker wrote
// none), else the road's newest sweep in the last half hour (zero when
// none), the newest sweep of any road (nil when none) and the counts at
// the road's sweep; and the listing's total of rows.
type ExitLiveInput struct {
	Summary *ExitSummary
	Tick    time.Time
	Newest  *time.Time
	Counts  []MotorwayCountRow
	Listed  int
}

// ExitLiveOf is the live state of the platform's motorway page (liveOf),
// a summary row read no longer than fresh ago answering first.
func ExitLiveOf(in ExitLiveInput, at time.Time, fresh time.Duration) ExitLive {
	if s := in.Summary; s != nil {
		switch {
		case s.ReadAt == nil || at.Sub(*s.ReadAt) > fresh:
			return ExitLiveUnread
		case s.Tick == nil || s.Closures+s.Jams+s.Warnings+s.Roadworks == 0 && in.Listed == 0:
			return ExitLiveQuiet
		}
		return ExitLiveRead
	}
	if in.Tick.IsZero() {
		if in.Newest != nil {
			return ExitLiveQuiet
		}
		return ExitLiveUnread
	}
	if c := CountsOf(in.Counts); c.Closures+c.Warnings+c.Roadworks == 0 && in.Listed == 0 {
		return ExitLiveQuiet
	}
	return ExitLiveRead
}

// ExitRead is what an exit's both directions are read from: the road's
// register with its junctions' towns (empty when the road has none), the
// live state's input, and at the sweep the road operator's closures and
// works (the road status listing) and its warnings. LiveFailed is the live
// half's read error, when that read failed: the page then reads the live
// half as unread (its liveOf says error), the register still answering.
type ExitRead struct {
	Register   Register
	Live       ExitLiveInput
	Listing    []RoadStatusLiveRow
	Warnings   []MotorwayEventRow
	LiveFailed error
}

// ExitEventsOf are the page's live items in its order: the closures (and
// the works the publisher blocks), the other works, each list folded by
// title (FoldExitEvents) and then by what a reader sees on the register r
// (FoldSeen), then the jams and the other warnings as listed.
func ExitEventsOf(r Register, listing []RoadStatusLiveRow, warnings []MotorwayEventRow) []ExitEvent {
	var closures, works, jams, others []ExitEvent
	for _, r := range listing {
		if e := ListingEvent(r); e.Kind == "closure" || e.Blocked {
			closures = append(closures, e)
		} else {
			works = append(works, e)
		}
	}
	for _, r := range warnings {
		if e := WarningEvent(r); e.Kind == "jam" {
			jams = append(jams, e)
		} else {
			others = append(others, e)
		}
	}
	return slices.Concat(FoldSeen(r, FoldExitEvents(closures)), FoldSeen(r, FoldExitEvents(works)), jams, others)
}

// ExitEvent is one live item of the road operator on the page: a closure,
// works, a jam or another warning, as the platform's page lists it. A
// closure or works item stands for every copy folded into it
// (FoldExitEvents): their ids, directions and points.
type ExitEvent struct {
	Kind    string
	ID      string
	IDs     []string
	Title   *string
	Blocked bool
	// Section and What are the title's stretch and words, Scope a closure's
	// or works' scope: the fold's key.
	Section, What *string
	Scope         ampel.ClosureScope
	// Stated are the windows a closure's or works' description states
	// (StatedWindowsOf), which the platform's seen fold reads.
	Stated []StatedWindow
	// At is the item's own point, its first copy's (nil: none); Directions
	// are the directions the copies name ("X → Y") and Points the copies'
	// points, each once.
	At         *LatLon
	Directions []string
	Points     []LatLon
	// Tail and Head are a jam's end and head from its extent; nil when it
	// sends none that chains.
	Tail, Head *LatLon
}

// ListingEvent is a row of the road operator's closures and works as the
// page's item: a closure, else works, blocked when the publisher says so.
func ListingEvent(r RoadStatusLiveRow) ExitEvent {
	kind := "roadworks"
	if r.Kind == "closure" {
		kind = "closure"
	}
	return exitEvent(kind, r.ID, r.Road, r.Title, r.Subtitle, r.Lat, r.Lon, kind == "roadworks" && r.Blocked != nil && *r.Blocked == "true", r.Description)
}

// WarningEvent is a row of the road operator's warnings as the page's
// item: a warning with a traffic type is a jam, its end and head the
// chained extent of its sites (JamDetailsOf's).
func WarningEvent(r MotorwayEventRow) ExitEvent {
	kind := "warning"
	if r.IsJam() {
		kind = "jam"
	}
	e := exitEvent(kind, r.ID, r.Road, r.Title, r.Subtitle, r.Lat, r.Lon, false, nil)
	if kind == "jam" {
		ext := r.SiteExtents
		if ext == nil {
			ext = []*string{r.Extent}
		}
		_, e.Tail, e.Head = jamExtent(ext)
	}
	return e
}

func exitEvent(kind, id, road string, title, subtitle *string, lat, lon *float64, blocked bool, description any) ExitEvent {
	t := ""
	if title != nil {
		t = *title
	}
	parts := now.TitlePartsOf(&road, t)
	e := ExitEvent{Kind: kind, ID: id, IDs: []string{id}, Title: title, Blocked: blocked, Section: parts.Section, What: parts.What, Directions: []string{}, Points: []LatLon{}}
	if d := operatorDirection(subtitle); d != "" {
		e.Directions = append(e.Directions, d)
	}
	if lat != nil && lon != nil {
		e.At = &LatLon{*lat, *lon}
		e.Points = append(e.Points, *e.At)
	}
	if kind == "closure" || kind == "roadworks" {
		lines := descriptionLines(description)
		e.Scope, e.Stated = ampel.ClosureScopeOf(lines, subtitle), StatedWindowsOf(lines)
	}
	return e
}

// FoldExitEvents folds identical messages into one row, as the platform's
// page folds its closures and works by their title (foldItems): the same
// kind, blocking, stretch, words and scope; a row with neither stretch nor
// words stays its own. The row keeps the first copy's fields and gathers
// every copy's id, direction and point, each once.
func FoldExitEvents(items []ExitEvent) []ExitEvent {
	out := []ExitEvent{}
	byKey := map[string]int{}
	for _, i := range items {
		key, ok := foldKeyOf(i)
		at, seen := byKey[key]
		if !ok || !seen {
			if ok {
				byKey[key] = len(out)
			}
			i.IDs, i.Directions, i.Points = slices.Clone(i.IDs), slices.Clone(i.Directions), slices.Clone(i.Points)
			out = append(out, i)
			continue
		}
		f := &out[at]
		f.IDs = append(f.IDs, i.ID)
		for _, d := range i.Directions {
			if !slices.Contains(f.Directions, d) {
				f.Directions = append(f.Directions, d)
			}
		}
		for _, p := range i.Points {
			if !slices.Contains(f.Points, p) {
				f.Points = append(f.Points, p)
			}
		}
	}
	return out
}

// foldKeyOf is the fold's key of an item; false when it names neither a
// stretch nor words.
func foldKeyOf(i ExitEvent) (string, bool) {
	s, w := textOf(i.Section), textOf(i.What)
	if s == "" && w == "" {
		return "", false
	}
	b := "0"
	if i.Blocked {
		b = "1"
	}
	return strings.Join([]string{i.Kind, b, s, w, string(i.Scope)}, "\x01"), true
}

func textOf(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// ExitStop is a place to stop the page may name as the next one: a Tank-
// und Rastanlage of the location code list (service), a parking row or a
// charger the map may draw.
type ExitStop struct {
	Kind string
	ID   string
	Name *string
	// Operator is a charger's operator; nil for any other stop or when
	// none is published.
	Operator *string
	Family   string
	At       LatLon
	// MaxPowerKw is a charger's most power; nil for any other stop.
	MaxPowerKw *float64
}

// The stops' kinds.
const (
	StopService  = "service"
	StopParking  = "parking"
	StopCharging = "charging"
)

// ExitInput is what an exit's both directions are judged from: the road's
// register with its towns, the junction asked (its index), the live state
// and the live items (closures and works folded), and the drawable parking
// rows and chargers, in the page's order.
type ExitInput struct {
	Register Register
	Exit     int
	Live     ExitLive
	Events   []ExitEvent
	Parking  []ExitStop
	Charging []ExitStop
}

// ExitPlaced is an item placed against the junction: how far along the
// road from it (positive towards the last junction), how far either way,
// the point it was placed by and the junction nearest that point (-1 when
// none is within JunctionReachM).
type ExitPlaced struct {
	AlongM, DistanceM float64
	By                LatLon
	Junction          int
}

// ExitWayEvent is an event listed on a carriageway.
type ExitWayEvent struct {
	ExitEvent
	ExitPlaced
}

// ExitWayStop is the next stop on a carriageway.
type ExitWayStop struct {
	ExitStop
	ExitPlaced
}

// ExitWay is one carriageway at the junction: towards the register's last
// junction (SensePos) or its first (SenseNeg).
type ExitWay struct {
	Sense string
	// Towards is the junction it runs towards; -1 when the register names
	// none.
	Towards int
	// Events are its events within ExitAroundM, nearest first; Next the
	// nearest stop ahead (one at the junction counts both ways) within
	// ExitNextM, nil when none is.
	Events []ExitWayEvent
	Next   *ExitWayStop
}

// ExitWays are an exit's both directions.
type ExitWays struct {
	Live     ExitLive
	Pos, Neg ExitWay
}

// ExitWaysOf is the platform's first block of an exit page (exitWaysOf): an
// event is listed under a carriageway when it lies within ExitAroundM of the
// junction along the road and runs on that carriageway (a jam by its
// extent, another item by the directions its publisher names); one whose
// carriageway cannot be told is listed under both. The live lists place
// nothing unless they were read live. False when the junction is not the
// register's or the road has no line to measure on.
func ExitWaysOf(in ExitInput) (ExitWays, bool) {
	reg := in.Register
	if in.Exit < 0 || in.Exit >= len(reg.Junctions) {
		return ExitWays{}, false
	}
	x := reg.Junctions[in.Exit]
	at := LatLon{x.Lat, x.Lon}
	ch := Chainages(reg.Line)
	anchor, ok := exitAnchor(reg, at, ch)
	if !ok {
		return ExitWays{}, false
	}
	place := func(points []LatLon) (ExitPlaced, bool) {
		var best *ExitPlaced
		for _, p := range points {
			s, _ := SpotOn(reg.Line, ch, p) // the anchor proved the line has a point
			if s.OffM > exitReachM {
				continue
			}
			a := s.Along - anchor.Along
			if math.Abs(a) > ExitNextM || metresBetween(at, p) > ExitNextM {
				continue
			}
			if best == nil || math.Abs(a) < math.Abs(best.AlongM) {
				best = &ExitPlaced{AlongM: a, DistanceM: math.Abs(a), By: p}
			}
		}
		if best == nil {
			return ExitPlaced{}, false
		}
		best.Junction = junctionOf(reg.Junctions, best.By)
		return *best, true
	}
	type placedEvent struct {
		ExitWayEvent
		senses []string
	}
	var near []placedEvent
	if in.Live == ExitLiveRead {
		for _, e := range in.Events {
			// A jam is placed at its end when its extent chains; a folded
			// row at the copy's point nearest the junction.
			own := e.At
			if e.Kind == "jam" && e.Tail != nil {
				own = e.Tail
			}
			if own == nil {
				continue
			}
			points := []LatLon{*own}
			if e.Kind != "jam" && len(e.Points) > 1 {
				points = e.Points
			}
			p, ok := place(points)
			if !ok || p.DistanceM > ExitAroundM {
				continue
			}
			near = append(near, placedEvent{ExitWayEvent{e, p}, eventSenses(reg, ch, e)})
		}
	}
	var stops []ExitWayStop
	for _, s := range slices.Concat(in.Parking, in.Charging, serviceStops(reg)) {
		if p, ok := place([]LatLon{s.At}); ok {
			stops = append(stops, ExitWayStop{s, p})
		}
	}
	slices.SortStableFunc(stops, func(a, b ExitWayStop) int { return byDistance(a.ExitPlaced, b.ExitPlaced) })
	way := func(sense string) ExitWay {
		w := ExitWay{Sense: sense, Towards: endOf(reg, sense), Events: []ExitWayEvent{}}
		for _, e := range near {
			if slices.Contains(e.senses, sense) {
				w.Events = append(w.Events, e.ExitWayEvent)
			}
		}
		slices.SortStableFunc(w.Events, func(a, b ExitWayEvent) int { return byDistance(a.ExitPlaced, b.ExitPlaced) })
		for _, s := range stops {
			if s.DistanceM < 1 || sense == SensePos && s.AlongM > 0 || sense == SenseNeg && s.AlongM < 0 {
				w.Next = &s
				break
			}
		}
		return w
	}
	return ExitWays{Live: in.Live, Pos: way(SensePos), Neg: way(SenseNeg)}, true
}

// byDistance orders placed items nearest first, then by their place along
// the road.
func byDistance(a, b ExitPlaced) int {
	if a.DistanceM != b.DistanceM {
		return cmpFloat(a.DistanceM, b.DistanceM)
	}
	return cmpFloat(a.AlongM, b.AlongM)
}

func cmpFloat(a, b float64) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}

// serviceStops are the register line's Tank- und Rastanlagen with a name,
// in line order.
func serviceStops(r Register) []ExitStop {
	out := []ExitStop{}
	for _, s := range r.Services {
		name := s.Name
		out = append(out, ExitStop{Kind: StopService, ID: "58:1:" + strconv.Itoa(s.Code), Name: &name, Family: TMCRegisterFamily, At: LatLon{s.Lat, s.Lon}})
	}
	return out
}

// endOf is the junction a carriageway runs towards: the register's last
// named junction (SensePos) or its first; -1 when it names none.
func endOf(r Register, sense string) int {
	var named []int
	for j, x := range r.Junctions {
		if jsTrim(x.Name) != "" {
			named = append(named, j)
		}
	}
	if len(named) == 0 {
		return -1
	}
	if sense == SensePos {
		return named[len(named)-1]
	}
	return named[0]
}

// eventSenses are the carriageways an event runs on; both when it cannot
// be told (eventSenses): a jam by its extent, another item by every
// direction its copies name, at every junction its points are nearest.
func eventSenses(r Register, ch [][]float64, e ExitEvent) []string {
	both := []string{SensePos, SenseNeg}
	if e.Kind == "jam" {
		if s := jamSense(r, ch, e); s != "" {
			return []string{s}
		}
		return both
	}
	if len(e.Directions) == 0 {
		return both
	}
	at := itemJunctions(r.Junctions, e.Points)
	var out []string
	for _, d := range e.Directions {
		for _, j := range at {
			s := SenseOf(r.Junctions, d, j)
			if s == "" {
				return both
			}
			if !slices.Contains(out, s) {
				out = append(out, s)
			}
		}
	}
	return out
}

// jamSense is a jam's carriageway (jamAhead's sense): from its end to its
// head along the line when they lie at least jamSenseM apart, else the
// direction its publisher names at the junction nearest its point; empty
// when neither tells.
func jamSense(r Register, ch [][]float64, e ExitEvent) string {
	item := e.At
	tail := e.Tail
	if tail == nil {
		tail = item
	}
	if tail != nil && e.Head != nil {
		t, okT := SpotOn(r.Line, ch, *tail)
		h, okH := SpotOn(r.Line, ch, *e.Head)
		if okT && okH && math.Abs(h.Along-t.Along) >= jamSenseM {
			if h.Along > t.Along {
				return SensePos
			}
			return SenseNeg
		}
	}
	if len(e.Directions) == 0 {
		return ""
	}
	j := -1
	if item != nil {
		j = junctionOf(r.Junctions, *item)
	}
	return SenseOf(r.Junctions, e.Directions[0], j)
}

// itemJunctions are the junctions an item is at: each distinct nearest
// junction of its points, in their order (-1 for a point near none); a
// row with no point is at none.
func itemJunctions(js []RegisterJunction, points []LatLon) []int {
	if len(points) == 0 {
		return []int{-1}
	}
	var out []int
	for _, p := range points {
		if j := junctionOf(js, p); !slices.Contains(out, j) {
			out = append(out, j)
		}
	}
	return out
}

// junctionOf is the nearest junction of the register to p within
// JunctionReachM, a later one winning a tie (junctionOf); -1 when none is
// that near.
func junctionOf(js []RegisterJunction, p LatLon) int {
	best, bestM := -1, float64(JunctionReachM)
	for i, j := range js {
		if m := metresBetween(p, LatLon{j.Lat, j.Lon}); m <= bestM {
			best, bestM = i, m
		}
	}
	return best
}

// exitAnchor is where the junction stands against the line (placementOf):
// its spot on the line when it lies within exitOnRoadM of it, else the
// spot of the nearest Anschlussstelle; false when the line is empty or the
// road has no Anschlussstelle to join at.
func exitAnchor(r Register, at LatLon, ch [][]float64) (LineSpot, bool) {
	nearest, ok := SpotOn(r.Line, ch, at)
	if !ok {
		return LineSpot{}, false
	}
	if nearest.OffM <= exitOnRoadM {
		return nearest, true
	}
	entry, bestM := -1, 0.0
	for j, x := range r.Junctions {
		if x.Type != "AS" {
			continue
		}
		if m := metresBetween(at, LatLon{x.Lat, x.Lon}); entry < 0 || m < bestM {
			entry, bestM = j, m
		}
	}
	if entry < 0 {
		return LineSpot{}, false
	}
	x := r.Junctions[entry]
	return SpotOn(r.Line, ch, LatLon{x.Lat, x.Lon})
}

// LineSpot is a point projected onto a motorway's line: the chain it lies
// on, its place along the whole road (metres), how far it lay from the
// line and the projected point.
type LineSpot struct {
	Chain       int
	Along, OffM float64
	At          LatLon
}

// Chainages are the metres along the road at each point of each chain of
// a line (chainagesOf): the main chains follow each other in road order,
// the gap between two counted as its straight line; a spur starts at the
// metres of the main point nearest its first point.
func Chainages(line [][]RegisterPoint) [][]float64 {
	pts := make([][]LCLPoint, len(line))
	for c, ch := range line {
		for _, p := range ch {
			pts[c] = append(pts[c], LCLPoint{Lat: p.Lat, Lon: p.Lon})
		}
	}
	spurs := spurIndexes(pts)
	out := make([][]float64, len(line))
	fill := func(ch []RegisterPoint, start float64) []float64 {
		ms := make([]float64, len(ch))
		m := start
		for i, p := range ch {
			if i > 0 {
				m += metresBetween(LatLon{ch[i-1].Lat, ch[i-1].Lon}, LatLon{p.Lat, p.Lon})
			}
			ms[i] = m
		}
		return ms
	}
	var end *struct {
		p LatLon
		m float64
	}
	for c, ch := range line {
		if spurs[c] || len(ch) == 0 {
			continue
		}
		start := 0.0
		if end != nil {
			start = end.m + metresBetween(end.p, LatLon{ch[0].Lat, ch[0].Lon})
		}
		out[c] = fill(ch, start)
		last := ch[len(ch)-1]
		end = &struct {
			p LatLon
			m float64
		}{LatLon{last.Lat, last.Lon}, out[c][len(ch)-1]}
	}
	for c, ch := range line {
		if !spurs[c] {
			continue
		}
		best, bestM := 0.0, math.Inf(1)
		for k, mc := range line {
			if spurs[k] {
				continue
			}
			for i, q := range mc {
				if d := metresBetween(LatLon{ch[0].Lat, ch[0].Lon}, LatLon{q.Lat, q.Lon}); d < bestM {
					best, bestM = out[k][i], d
				}
			}
		}
		out[c] = fill(ch, best)
	}
	return out
}

// SpotOn is the nearest point of the line to at, by projection onto each
// segment on a local plane (spotOn); false when the line has no point.
func SpotOn(line [][]RegisterPoint, ch [][]float64, at LatLon) (LineSpot, bool) {
	kx, ky := 111_320*math.Cos(at.Lat*math.Pi/180), 110_574.0
	var best *LineSpot
	for c, chain := range line {
		for i, p := range chain {
			t, last := 0.0, i+1 >= len(chain)
			if last && i > 0 {
				continue
			}
			lat, lon := p.Lat, p.Lon
			m0 := ch[c][i]
			m1 := m0
			if !last {
				q := chain[i+1]
				dx, dy := (q.Lon-p.Lon)*kx, (q.Lat-p.Lat)*ky
				// float64(...) rounds each product: no fused multiply-add (arm64), as the platform's JS arithmetic.
				if l2 := float64(dx*dx) + float64(dy*dy); l2 != 0 {
					t = math.Max(0, math.Min(1, (float64((at.Lon-p.Lon)*kx*dx)+float64((at.Lat-p.Lat)*ky*dy))/l2))
				}
				lat, lon, m1 = p.Lat+float64((q.Lat-p.Lat)*t), p.Lon+float64((q.Lon-p.Lon)*t), ch[c][i+1]
			}
			off := math.Hypot((at.Lon-lon)*kx, (at.Lat-lat)*ky)
			if best == nil || off < best.OffM {
				best = &LineSpot{Chain: c, Along: m0 + float64((m1-m0)*t), OffM: off, At: LatLon{lat, lon}}
			}
		}
	}
	if best == nil {
		return LineSpot{}, false
	}
	return *best, true
}

var (
	senseArrow = regexp.MustCompile(`^(.+?)[` + jsSpace + `]*→[` + jsSpace + `]*(.+)$`)
	headSplit  = regexp.MustCompile(`[` + jsSpace + `/,-]+`)
	headParens = regexp.MustCompile(`\(.*?\)`)
	headPrefix = regexp.MustCompile(`^(bad|st\.?|sankt|neu|alt|gross|klein|hohen)$`)
)

// SenseOf is the carriageway of a publisher's direction "X → Y" on the
// register (senseOf): where the junctions named after X and Y lie in its
// order; when only one end is found, against the junction the item is at
// (-1: none). Empty when neither can be placed.
func SenseOf(js []RegisterJunction, direction string, at int) string {
	m := senseArrow.FindStringSubmatch(direction)
	if m == nil {
		return ""
	}
	from, okF := placeIndex(js, m[1])
	to, okT := placeIndex(js, m[2])
	sense := func(ahead bool) string {
		if ahead {
			return SensePos
		}
		return SenseNeg
	}
	switch {
	case okF && okT && from != to:
		return sense(to > from)
	case at < 0:
		return ""
	case okT && to != float64(at):
		return sense(to > float64(at))
	case okF && from != float64(at):
		return sense(float64(at) > from)
	}
	return ""
}

// placeIndex is the mean index of the junctions whose name or town begins
// with the place's name (its head word); false when none does or the head
// is shorter than three characters.
func placeIndex(js []RegisterJunction, place string) (float64, bool) {
	want := headOf(place)
	if utf16Len(want) < 3 {
		return 0, false
	}
	sum, n := 0, 0
	for i, j := range js {
		if headOf(j.Name) == want || j.Town != nil && headOf(j.Town.Name) == want {
			sum, n = sum+i, n+1
		}
	}
	if n == 0 {
		return 0, false
	}
	return float64(sum) / float64(n), true
}

// headOf is the first word of a place name, lower case, without accents,
// ß as ss; "Bad", "St." and the like keep the word after them.
func headOf(name string) string {
	s := strings.ReplaceAll(norm.NFKD.String(strings.ToLower(name)), "ß", "ss")
	s = strings.Map(func(r rune) rune {
		if r >= 0x300 && r <= 0x36f {
			return -1
		}
		return r
	}, s)
	s = jsTrim(headParens.ReplaceAllString(s, " "))
	var parts []string
	for _, p := range headSplit.Split(s, -1) {
		if p != "" {
			parts = append(parts, p)
		}
	}
	if len(parts) == 0 {
		return ""
	}
	if headPrefix.MatchString(parts[0]) && len(parts) > 1 {
		return parts[0] + " " + parts[1]
	}
	return parts[0]
}
