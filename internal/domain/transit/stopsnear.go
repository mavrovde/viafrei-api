package transit

import (
	"cmp"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
)

// The stops around a position, as today's departures around a place pick
// them (stops-near): each mode's nearest stop families within the radius,
// StopsPerMode of each, in StopModes' order.
const (
	StopsRadiusM = 5_000
	StopsPerMode = 8
	// SameStopM is how close two same-named families must lie to be one
	// stop (the EVA pairing radius).
	SameStopM = 300
	// StopFoldM is how far beyond the radius the platforms of a stop within
	// it are read, so that its lines, stops and alerts are those of all of
	// them (99.8 % of the stop places on prod are smaller).
	StopFoldM = 300
)

// StopModes are the modes the stops around a position are found for, in
// listing order (STATION_MODES).
var StopModes = []string{"rail", "sbahn", "subway", "tram", "bus"}

// StopNear is one stop family a mode's probe found: its root stop
// (source:id), name, modes, distance and point, and its source family.
type StopNear struct {
	Root   string
	Name   string
	Modes  []string
	Metres float64
	At     geo.Point
	Family string
	// Lines are the lines that call at the family, as the timetable's
	// stop index lists them; StopIDs its stops' ids (without the
	// timetable's prefix), which the service alerts name.
	Lines, StopIDs []string
}

// NearStop is one stop listed around a position: every stop family found of
// one stop place (StopPlaceOf: a timetable without parent stations gives
// each platform as a family of its own), with the same-named families within
// SameStopM (DELFI files some stops once per side of the street), merged
// into the nearest, whose root, name, distance and point are the stop's.
type NearStop struct {
	StopNear
	Roots []string
	// Families are the source families of all merged stops, nearest first.
	Families []string
}

// StopBoardsQuery asks for the stops around At with their next departures:
// at most Limit stops within RadiusM, PerStop departures each, planned in
// the window from From of Window, of Modes (every mode when empty).
type StopBoardsQuery struct {
	At      geo.Point
	RadiusM int
	Limit   int
	PerStop int
	From    time.Time
	Window  time.Duration
	Modes   []Mode
	// Key asks the one stop that holds this page key (StopOfKey) in place
	// of the stops listed; "" asks the list.
	Key string
	// Survey asks each stop's step-free survey (StopBoard.Survey).
	Survey bool
	// NoTripUpdates tells that the key may not read the Trip Updates' family
	// (TripUpdatesFamily), so a departure with its figure is left out.
	NoTripUpdates bool
}

// union is a with each of b it does not hold appended, a not changed.
func union(a, b []string) []string {
	for _, v := range b {
		if !slices.Contains(a, v) {
			a = append(slices.Clone(a), v)
		}
	}
	return a
}

// StopLine is one line calling at a listed stop and its travel mode.
type StopLine struct {
	Line string
	Mode Mode
}

// StopLines are the lines of s as the platform's badges list them: German
// order, numbers by their value ("2" before "10"), each with the mode of a
// departure of it among calls (the stop's calls in the window, every mode),
// else the stop's first mode the answer knows, else bus.
func StopLines(s NearStop, calls []Departure) []StopLine {
	byLine := map[string]Mode{}
	for _, d := range calls {
		if d.Line == nil || d.Mode == Other {
			continue
		}
		if l := strings.TrimSpace(*d.Line); byLine[l] == "" {
			byLine[l] = d.Mode
		}
	}
	first := Mode("bus")
	if i := slices.IndexFunc(s.Modes, func(m string) bool { return MapMode(m) != Other }); i >= 0 {
		first = MapMode(s.Modes[i])
	}
	order := collate.New(language.German, collate.Numeric)
	lines := slices.Clone(s.Lines)
	slices.SortStableFunc(lines, func(a, b string) int { return order.CompareString(a, b) })
	out := make([]StopLine, len(lines))
	for i, l := range lines {
		out[i] = StopLine{Line: l, Mode: cmp.Or(byLine[l], first)}
	}
	return out
}

// StopBoard is one listed stop with its departures as its board shows them.
type StopBoard struct {
	Stop  NearStop
	Board BoardAnswer
	// Lines are the stop's lines with their modes (StopLines).
	Lines []StopLine
	// Alerts are the service alerts in force that name one of its stops
	// (StationAlerts over its stop ids), one per message.
	Alerts []StationAlert
	// Slug is the page slug of the DB register station the stop family is
	// (StationSlug); nil when none.
	Slug *string
	// Survey is what the step-free survey that speaks for the stop
	// counted there (StopSurvey); nil when not asked or none counts.
	Survey *Survey
}

// PickStops are the stops listed around a position: the stops of rows within
// radiusM (foldStops), each mode's StopsPerMode nearest of StopModes, then by
// distance (then name, German order) at most limit of them, with the nearest
// stop serving rail or S-Bahn first wherever it lies. The rows are folded
// before either cut, so the platforms of one bus station are one stop and
// take one place (viafrei-web#358).
func PickStops(rows []StopNear, radiusM float64, limit int) []NearStop {
	stops := foldStops(rows, radiusM)
	german := collate.New(language.German)
	slices.SortStableFunc(stops, func(a, b NearStop) int {
		return cmp.Or(cmp.Compare(a.Metres, b.Metres), german.CompareString(a.Name, b.Name))
	})
	taken := map[string]int{}
	kept := slices.DeleteFunc(stops, func(s NearStop) bool {
		in := false
		for _, m := range StopModes {
			if slices.Contains(s.Modes, m) && taken[m] < StopsPerMode {
				taken[m]++
				in = true
			}
		}
		return !in
	})
	s := slices.IndexFunc(kept, func(f NearStop) bool {
		return slices.Contains(f.Modes, "rail") || slices.Contains(f.Modes, "sbahn")
	})
	if s < 0 {
		return kept[:min(limit, len(kept))]
	}
	rest := slices.Delete(slices.Clone(kept), s, s+1)
	return append([]NearStop{kept[s]}, rest[:min(limit-1, len(rest))]...)
}

// StopOfKey is the stop of rows within radiusM that the page key names, its
// own or that of a stop place folded into it (NearStop.PageKeys), wherever
// the cuts of PickStops fall; none when no stop there holds it.
func StopOfKey(rows []StopNear, radiusM float64, key string) []NearStop {
	stops := foldStops(rows, radiusM)
	i := slices.IndexFunc(stops, func(s NearStop) bool { return slices.Contains(s.PageKeys(), key) })
	if i < 0 {
		return nil
	}
	return stops[i : i+1]
}

// PageKeys are the page keys of the stop places s holds (StopPageKey), each
// once: its own first, then those of the places folded into it. Every stop
// place around a point is in the keys of exactly one stop there.
func (s NearStop) PageKeys() []string {
	keys := []string{}
	for _, r := range s.Roots {
		if k, ok := StopPageKey(r); ok && !slices.Contains(keys, k) {
			keys = append(keys, k)
		}
	}
	return keys
}

// foldStops are the stops of rows within radiusM, nearest first. The families
// of one stop place are one (a family that names none is alone), named as
// most of its platforms are (placeName): one platform named like the railway
// station does not make a bus station the railway station's. A stop place is
// then merged into a nearer one of its name within SameStopM. So a stop place
// is one stop's alone.
//
// Only the rows within radiusM say what the stops are, so that a read which
// takes rows beyond it (StopFoldM) finds the same stops as one which does
// not; a row beyond it adds its lines, stops and modes to its stop place.
// Families equally far keep the order of rows, which every read of the stops
// around a point gives alike (by mode, then timetable and id).
func foldStops(rows []StopNear, radiusM float64) []NearStop {
	var fams []StopNear
	seen := map[string]bool{}
	for _, r := range rows {
		if !seen[r.Root] {
			seen[r.Root] = true
			fams = append(fams, r)
		}
	}
	slices.SortStableFunc(fams, func(a, b StopNear) int {
		return cmp.Compare(a.Metres, b.Metres)
	})
	var places [][]StopNear
	at := map[string]int{}
	for _, f := range fams {
		place := cmp.Or(StopPlaceOf(f.Root), f.Root)
		i, held := at[place]
		switch {
		case held:
			places[i] = append(places[i], f)
		case f.Metres <= radiusM:
			at[place] = len(places)
			places = append(places, []StopNear{f})
		}
	}
	var stops []NearStop
	for _, p := range places {
		near := p[0]
		near.Name = placeName(p, radiusM)
		i := slices.IndexFunc(stops, func(k NearStop) bool {
			return k.Name == near.Name && geo.MetresBetween(k.At, near.At) <= SameStopM
		})
		if i < 0 {
			i = len(stops)
			stops = append(stops, NearStop{StopNear: near, Families: []string{near.Family}})
		}
		k := &stops[i]
		for _, f := range p {
			k.Roots = append(k.Roots, f.Root)
			k.Families = union(k.Families, []string{f.Family})
			k.Modes = union(k.Modes, f.Modes)
			k.Lines = union(k.Lines, f.Lines)
			k.StopIDs = union(k.StopIDs, f.StopIDs)
		}
	}
	return stops
}

// trackName is a platform's name that ends in its track.
var trackName = regexp.MustCompile(` Gl\. \d+$`)

// placeName is the name most of a stop place's platforms within radiusM
// carry, of platforms nearest first; where names tie the longer, which says
// more ("Gößnitz (Thür.), Bahnhof (Bus)" before "Gößnitz"), then the nearest.
// A track's name ("Magdeburg Gl. 6") is no stop's where a platform has another.
func placeName(platforms []StopNear, radiusM float64) string {
	name, most, count := "", 0, map[string]int{}
	for _, f := range platforms {
		if f.Metres <= radiusM {
			count[f.Name]++
		}
	}
	named := maps.Clone(count)
	maps.DeleteFunc(named, func(n string, _ int) bool { return trackName.MatchString(n) })
	if len(named) > 0 {
		count = named
	}
	for _, f := range platforms {
		if n := count[f.Name]; n > most || n == most && len(f.Name) > len(name) {
			name, most = f.Name, n
		}
	}
	return name
}

// CallStops finds the listed stop of each call: the one that holds the stop
// place the call's stop point is of; -1 where another stop of rows within
// radiusM, not listed, holds it; else the one the call was read for, given.
// The calls of a listed stop are read over its whole station (StationRoots),
// which may hold two stop places (de:08212:1003 and de:08212:1003_G): each has
// its own calls, whether both are listed, one is, or one is asked by its key.
func CallStops(listed []NearStop, rows []StopNear, radiusM float64) func(stopPoint string, given int) int {
	at := map[string]int{}
	place := func(id string) string {
		timetable, _ := cutTimetable(id)
		return timetable + StopPlaceOf(id)
	}
	hold := func(s NearStop, i int) {
		for _, r := range s.Roots {
			if StopPlaceOf(r) != "" {
				at[place(r)] = i
			}
		}
	}
	for _, s := range foldStops(rows, radiusM) {
		hold(s, -1)
	}
	for i, s := range listed {
		hold(s, i)
	}
	return func(stopPoint string, given int) int {
		if i, ok := at[place(stopPoint)]; ok {
			return i
		}
		return given
	}
}

// StationRoots are the roots of s to read its calls by: one of each station
// (timetable, country, Kreis and station of the DHID), since a root's calls
// are read over its whole station, and each root of another shape.
func StationRoots(s NearStop) []string {
	var out []string
	seen := map[string]bool{}
	for _, r := range s.Roots {
		key := r
		if StopPlaceOf(r) != "" {
			timetable, id := cutTimetable(r)
			key = timetable + strings.Join(strings.SplitN(id, ":", 4)[:3], ":")
		}
		if !seen[key] {
			seen[key] = true
			out = append(out, r)
		}
	}
	return out
}
