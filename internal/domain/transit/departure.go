package transit

import (
	"cmp"
	"math"
	"slices"
	"time"
)

// Departure is one departure of a station's board: a scheduled call with
// the newest live figure the platform holds for it.
type Departure struct {
	// JourneyID is the trip and its service day; one train is one journey.
	JourneyID   string
	StopPointID string
	CallOrder   int
	Line        *string
	// LineColor and LineTextColor are the line's colour and the colour of
	// text on it, as its timetable states them and LineColour answers
	// them; nil where it states none.
	LineColor     *string
	LineTextColor *string
	Mode          Mode
	// RouteType is the timetable's route type code.
	RouteType   int
	TrainNumber *string
	// OtherNames are the further names of a train DB's board lists under
	// several numbers (oneTrainOnce); none for every other.
	OtherNames []string
	// Category is the train category (ICE, RE, S); nil off the railway.
	Category *string
	// Headsign is the destination the trip is signed for; nil when it is
	// signed for none. Destination is what the board shows: the headsign,
	// else the name of the trip's last stop.
	Headsign    *string
	Destination *string
	// Origin is, on an arrivals row, the name of the trip's first stop;
	// nil on a departures row and where the timetable names none.
	Origin    *string
	PlannedAt time.Time
	// Platform is the live platform where one is reported, else the
	// planned one; PlannedPlatform is the plan's.
	Platform        *string
	PlannedPlatform *string
	PlatformChanged bool
	// Live is true when a live figure stands for the call; Source names the
	// realtime source it is from, nil without one.
	Live       bool
	Source     *string
	Cancelled  bool
	DelayMin   *int
	ExpectedAt *time.Time
	// NoForecast marks a live source that holds the call but gives no
	// figure for it.
	NoForecast bool
	Family     string
	// Families are every source family that contributed to the row.
	Families []string
}

// TripUpdatesFamily is the family the DELFI Trip Updates' figures on a
// board are credited to. A board's calls carry it beside the timetable's
// family, whatever domain the register files it under, so a board answers
// it as one of its own families.
const TripUpdatesFamily = "tripupdates"

// DepartureQuery asks the board of a station: the departures planned in
// [From, From+Window), of the given modes (none: every mode) and train
// categories (none: every category), at most Limit.
type DepartureQuery struct {
	StationID  string
	From       time.Time
	Window     time.Duration
	Modes      []Mode
	Categories []string
	Limit      int
	// Arrivals asks the arrivals board: the trips arriving in the window.
	Arrivals bool
	// Filter is the board's filters (BoardFilter), applied after the modes
	// and categories.
	Filter BoardFilter
	// Choices asks what each choice of the filters would keep.
	Choices bool
}

// NeedsPlacement tells whether the board reads the station's placement:
// for its choices, and for each filter whose rows a place decides (the
// travel mode of a train at a bus stand, a place, a move between places,
// a step-free track). The name and line filters read none.
func (q DepartureQuery) NeedsPlacement() bool {
	f := q.Filter
	return q.Choices || f.Travel != "" || f.Platform != "" || f.Issues || f.StepFree
}

// Placement is what the board's places and step-free filter read of the
// station: its track register and the tracks reachable step-free now, each
// nil when not known.
type Placement struct {
	Tracks, StepFree map[string]bool
}

// BoardAnswer is a station's board: the rows shown, how many departures
// of the asked modes and categories the window holds (Matched), how many it
// holds of every mode and category (MatchedAll), and how many of those the
// filter left out, per route type (Dropped).
type BoardAnswer struct {
	Rows       []Departure
	Matched    int
	MatchedAll int
	Dropped    map[int]int
	// Choices are what each choice of the board's filters would keep, over
	// the rows of the asked modes and categories.
	Choices BoardChoices
}

// Board is the board of a station from its departing calls in the window
// (calls a passenger can board, of trips that call somewhere outside the
// station after it), as the platform's departure board reads them:
//
//   - one line to one destination at one instant is one departure, whatever
//     stop point published it (a row with no line or no headsign keeps its
//     stop point in its key);
//   - one destination from one platform at one instant is one vehicle,
//     whatever the line is called (a row with no headsign or no platform is
//     its own key);
//   - in both, the lowest journey id is kept;
//   - the rows are those of the asked modes and categories, by planned
//     instant, then line (none last), then journey, then call; at most
//     limit.
func Board(calls []Departure, q DepartureQuery) BoardAnswer {
	return PlacedBoard(calls, q, Placement{})
}

// PlacedBoard is Board with the board's filters (q.Filter) applied to the
// rows of the asked modes and categories, as today's station board filters
// them, at the station placed by p; Matched counts the rows they keep, and
// Choices what each choice would keep.
func PlacedBoard(calls []Departure, q DepartureQuery, p Placement) BoardAnswer {
	sorted := slices.Clone(calls)
	slices.SortStableFunc(sorted, func(a, b Departure) int {
		return cmp.Or(a.PlannedAt.Compare(b.PlannedAt), cmp.Compare(a.JourneyID, b.JourneyID), cmp.Compare(a.CallOrder, b.CallOrder))
	})
	// an arrival's end is where it comes from: one line from one origin at
	// one instant is one arrival, as today's arrivals board reads it
	end := func(d Departure) *string {
		if q.Arrivals {
			return d.Origin
		}
		return d.Headsign
	}
	sameLine := keep(sorted, func(d Departure) string {
		k := text(d.Line) + "\x00" + text(end(d))
		if d.Line == nil || end(d) == nil {
			k += "\x00" + d.StopPointID
		}
		return k
	})
	uniq := keep(sameLine, func(d Departure) string {
		dest, plat := "j"+d.JourneyID, "j"+d.JourneyID
		if e := end(d); e != nil {
			dest = "h" + *e
		}
		if d.PlannedPlatform != nil {
			plat = "p" + *d.PlannedPlatform
		}
		return dest + "\x00" + plat
	})
	out := BoardAnswer{Rows: []Departure{}, MatchedAll: len(uniq), Dropped: map[int]int{}}
	for _, d := range uniq {
		if !asked(d, q) {
			out.Dropped[d.RouteType]++
			continue
		}
		out.Rows = append(out.Rows, d)
	}
	placed := make([]Placed, len(out.Rows))
	for i, d := range out.Rows {
		placed[i] = PlaceRow(d, p.Tracks, q.Arrivals)
	}
	out.Choices = ChoicesOf(placed, q.Filter, p.Tracks, p.StepFree)
	// the window's rows before any filter, the modes and categories too
	out.Choices.Total = out.MatchedAll
	out.Rows = out.Rows[:0]
	for _, r := range FilterRows(placed, out.Choices.Applied, p.StepFree) {
		out.Rows = append(out.Rows, r.Row)
	}
	out.Matched = len(out.Rows)
	slices.SortStableFunc(out.Rows, func(a, b Departure) int {
		return cmp.Or(a.PlannedAt.Compare(b.PlannedAt), lineOrder(a.Line, b.Line), cmp.Compare(a.JourneyID, b.JourneyID), cmp.Compare(a.CallOrder, b.CallOrder))
	})
	if len(out.Rows) > q.Limit {
		out.Rows = out.Rows[:q.Limit]
	}
	return out
}

// keep keeps, of the rows that share an instant and a key, the first: rows
// come in instant then journey order, so the lowest journey id.
func keep(rows []Departure, key func(Departure) string) []Departure {
	out := []Departure{}
	seen := map[string]bool{}
	for _, d := range rows {
		k := d.PlannedAt.UTC().Format(time.RFC3339Nano) + "\x00" + key(d)
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, d)
	}
	return out
}

func asked(d Departure, q DepartureQuery) bool {
	if len(q.Modes) > 0 && !slices.Contains(q.Modes, d.Mode) {
		return false
	}
	return len(q.Categories) == 0 || (d.Category != nil && slices.Contains(q.Categories, *d.Category))
}

func text(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// lineOrder orders lines ascending, a missing line last.
func lineOrder(a, b *string) int {
	switch {
	case a == nil && b == nil:
		return 0
	case a == nil:
		return 1
	case b == nil:
		return -1
	}
	return cmp.Compare(*a, *b)
}

// DelayMinOf is a live delay in whole minutes as the platform states it,
// Math.round(delay_s / 60): half a minute rounds up, -90 s is -1 (the
// contract's delay_min rounds it away from zero, to -2). Nil without a
// figure.
func DelayMinOf(delayS *int) *int {
	if delayS == nil {
		return nil
	}
	m := int(math.Floor(float64(*delayS)/60 + 0.5))
	return &m
}
