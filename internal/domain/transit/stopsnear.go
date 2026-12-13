package transit

import (
	"cmp"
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

// NearStop is one stop listed around a position: a stop family, or two
// same-named families within SameStopM merged into the nearer (DELFI files
// some stops once per side of the street).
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
	// Survey asks each stop's step-free survey (StopBoard.Survey).
	Survey bool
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

// PickStops are the stops listed around a position, as today's pickFamilies:
// one row per family, same-named twins within SameStopM merged into the
// nearer, by distance (then name, German order), at most limit, with the
// nearest family serving rail or S-Bahn first wherever it lies.
func PickStops(rows []StopNear, limit int) []NearStop {
	var fams []NearStop
	seen := map[string]bool{}
	for _, r := range rows {
		if !seen[r.Root] {
			seen[r.Root] = true
			fams = append(fams, NearStop{StopNear: r, Roots: []string{r.Root}, Families: []string{r.Family}})
		}
	}
	slices.SortStableFunc(fams, func(a, b NearStop) int {
		return cmp.Or(cmp.Compare(a.Metres, b.Metres), cmp.Compare(a.Root, b.Root))
	})
	var kept []NearStop
	for _, f := range fams {
		i := slices.IndexFunc(kept, func(k NearStop) bool {
			return k.Name == f.Name && geo.MetresBetween(k.At, f.At) <= SameStopM
		})
		if i < 0 {
			kept = append(kept, f)
			continue
		}
		k := &kept[i]
		k.Roots = append(k.Roots, f.Root)
		k.Families = union(k.Families, f.Families)
		k.Modes = union(k.Modes, f.Modes)
		k.Lines = union(k.Lines, f.Lines)
		k.StopIDs = union(k.StopIDs, f.StopIDs)
	}
	german := collate.New(language.German)
	slices.SortStableFunc(kept, func(a, b NearStop) int {
		return cmp.Or(cmp.Compare(a.Metres, b.Metres), german.CompareString(a.Name, b.Name))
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
