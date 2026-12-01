// Package now is the domain of Germany now: the live tiles of the site's
// home, each a topic's figures in codes and numbers, built from the rows
// the store reads by the platform's rules.
package now

import (
	"cmp"
	"errors"
	"math"
	"slices"
	"strings"
	"time"
)

// Topic is one tile of Germany now.
type Topic string

// The topics Germany now answers.
const (
	Punctuality Topic = "punctuality"
	Station     Topic = "station"
)

// Topics are the topics in their documented order.
var Topics = []Topic{Punctuality, Station, Reports, Jams}

// ErrUnknownTopic is the error of a topic Germany now does not answer.
var ErrUnknownTopic = errors.New("now: unknown topic")

// Outcome is how a tile was answered.
type Outcome string

// The outcomes of a tile.
const (
	// OutcomeOK: it has figures.
	OutcomeOK Outcome = "ok"
	// OutcomeEmpty: it was read and holds nothing to state.
	OutcomeEmpty Outcome = "empty"
	// OutcomeUnavailable: its read failed.
	OutcomeUnavailable Outcome = "unavailable"
	// OutcomeTimeout: its read missed its deadline.
	OutcomeTimeout Outcome = "timeout"
	// OutcomeWithheld: the licence gate left nothing it may state.
	OutcomeWithheld Outcome = "withheld"
)

// The punctuality figures' rules.
const (
	// WindowMinutes is the window the punctuality figures cover.
	WindowMinutes = 30
	// LateAfterS is the delay past which a trip is late.
	LateAfterS = 300
	// implausibleTypicalS is the typical delay past which an area's share
	// is withheld as implausible.
	implausibleTypicalS = 600
	// cityCount is how many cities the punctuality tile lists.
	cityCount = 3
)

// Seen is a figure's newest instant (zero: never seen) and the age past
// which it is stale.
type Seen struct {
	At         time.Time
	StaleAfter time.Duration
}

// Stale says whether a figure seen as s is stale at at: never seen, or
// older than its limit.
func (s Seen) Stale(at time.Time) bool {
	return s.At.IsZero() || at.Sub(s.At) > s.StaleAfter
}

func seenAt(at *time.Time, staleAfter time.Duration) Seen {
	if at == nil {
		return Seen{StaleAfter: staleAfter}
	}
	return Seen{At: *at, StaleAfter: staleAfter}
}

func newest(ts ...*time.Time) *time.Time {
	var best *time.Time
	for _, t := range ts {
		if t != nil && (best == nil || t.After(*best)) {
			best = t
		}
	}
	return best
}

// AreaRow is one area's punctuality as the store reads it: the nation
// (level all), a Land (a two-digit key) or a kreisfreie Stadt (level city,
// its five-digit Kreis key, its gazetteer name and its place page's slug).
type AreaRow struct {
	Level, Area                      string
	Name                             *string
	Observed, Late, Skipped, Untimed int
	MedianWorstS                     *int
	Stops                            int
	Newest                           *time.Time
	Slug                             *string
}

// StationRow is one main station's last half hour as the store reads it.
type StationRow struct {
	Ord                                          int
	Dhid, Name                                   string
	StopsKnown, Observed, Late, Skipped, Untimed int
	MedianWorstS                                 *int
	Newest                                       *time.Time
	// Slug is the station page's slug, SlugFamily the family of the
	// register's row it came from; both nil when the register names none.
	Slug, SlugFamily *string
}

// Area is one area of the punctuality tile.
type Area struct {
	Code                              string
	Name                              *string
	Observed, Late, SharePct, Skipped int
	TypicalDelayMin                   *int
	Stops, Untimed                    int
	Withheld                          string
	Seen                              *Seen
	Slug                              *string
}

// PunctualityFigures are the punctuality tile's figures.
type PunctualityFigures struct {
	Reporting int
	Trips     *int
	Stops     int
	Lands     []Area
	Cities    []Area
}

// MainStation is one main station of the station tile.
type MainStation struct {
	Dhid, Name                                 string
	Observed, Late, SharePct, Skipped, Untimed int
	TypicalDelayMin                            *int
	StopsKnown                                 int
	Withheld                                   string
	Slug                                       *string
}

// StationFigures are the station tile's figures.
type StationFigures struct {
	Reporting int
	Stations  []MainStation
}

// Lands are the sixteen Länder by their two-digit key, in key order.
var Lands = []string{"01", "02", "03", "04", "05", "06", "07", "08", "09", "10", "11", "12", "13", "14", "15", "16"}

// Withheld is why an area's share may not be shown: untimed when more of
// its reported trips are untimed than counted (a timetable that gives
// every stop one time), implausible when its typical delay is over ten
// minutes; "" when it may.
func Withheld(observed, untimed int, medianWorstS *int) string {
	if untimed > observed {
		return "untimed"
	}
	if observed > 0 && medianWorstS != nil && *medianWorstS > implausibleTypicalS {
		return "implausible"
	}
	return ""
}

func sharePct(late, observed int) int {
	if observed == 0 {
		return 0
	}
	return int(math.Round(100 * float64(late) / float64(observed)))
}

func minutesOf(s *int) *int {
	if s == nil {
		return nil
	}
	m := int(math.Round(float64(*s) / 60))
	return &m
}

// BuildPunctuality builds the punctuality tile: all sixteen Länder in key
// order (a Land with nothing observed has zeros and no age), the three
// cities with the most observed trips whose share may be shown, the
// nation's trips counted once across Länder (null without its row), and
// the stops (the nation's, else the Länder's sum: a stop lies in one
// Land). The tile is seen at its Länder's newest observation.
func BuildPunctuality(rows []AreaRow, staleAfter time.Duration) (PunctualityFigures, Seen) {
	p := PunctualityFigures{Lands: []Area{}, Cities: []Area{}}
	lands := map[string]AreaRow{}
	var cities []AreaRow
	stopsAll := -1
	for _, r := range rows {
		switch r.Level {
		case "land":
			lands[r.Area] = r
		case "city":
			if r.Name != nil && r.Observed > 0 && Withheld(r.Observed, r.Untimed, r.MedianWorstS) == "" {
				cities = append(cities, r)
			}
		case "all":
			trips := r.Observed
			p.Trips, stopsAll = &trips, r.Stops
		}
	}
	var last []*time.Time
	stops := 0
	for _, ags := range Lands {
		r := lands[ags]
		seen := seenAt(r.Newest, staleAfter)
		a := Area{Code: ags, Observed: r.Observed, Late: r.Late, SharePct: sharePct(r.Late, r.Observed), Skipped: r.Skipped,
			Stops: r.Stops, Untimed: r.Untimed, Withheld: Withheld(r.Observed, r.Untimed, r.MedianWorstS), Seen: &seen}
		if r.Observed > 0 {
			a.TypicalDelayMin = minutesOf(r.MedianWorstS)
		}
		if r.Observed+r.Untimed > 0 {
			p.Reporting++
		}
		stops += r.Stops
		last = append(last, r.Newest)
		p.Lands = append(p.Lands, a)
	}
	p.Stops = stops
	if stopsAll >= 0 {
		p.Stops = stopsAll
	}
	slices.SortFunc(cities, func(a, b AreaRow) int {
		return cmp.Or(cmp.Compare(b.Observed, a.Observed), strings.Compare(a.Area, b.Area))
	})
	for _, r := range cities[:min(len(cities), cityCount)] {
		p.Cities = append(p.Cities, Area{Code: r.Area, Name: r.Name, Observed: r.Observed, Late: r.Late, SharePct: sharePct(r.Late, r.Observed),
			Skipped: r.Skipped, TypicalDelayMin: minutesOf(r.MedianWorstS), Stops: r.Stops, Untimed: r.Untimed, Slug: r.Slug})
	}
	return p, seenAt(newest(last...), staleAfter)
}

// BuildStations builds the main stations tile, in the stations' order:
// every station a row, one with nothing reported or withheld included.
func BuildStations(rows []StationRow, staleAfter time.Duration) (StationFigures, Seen) {
	s := StationFigures{Stations: []MainStation{}}
	rows = slices.Clone(rows)
	slices.SortFunc(rows, func(a, b StationRow) int { return cmp.Compare(a.Ord, b.Ord) })
	var last []*time.Time
	for _, r := range rows {
		m := MainStation{Dhid: r.Dhid, Name: r.Name, Observed: r.Observed, Late: r.Late, SharePct: sharePct(r.Late, r.Observed),
			Skipped: r.Skipped, Untimed: r.Untimed, StopsKnown: r.StopsKnown, Withheld: Withheld(r.Observed, r.Untimed, r.MedianWorstS), Slug: r.Slug}
		if r.Observed > 0 {
			m.TypicalDelayMin = minutesOf(r.MedianWorstS)
		}
		if r.Observed > 0 && m.Withheld == "" {
			s.Reporting++
		}
		last = append(last, r.Newest)
		s.Stations = append(s.Stations, m)
	}
	return s, seenAt(newest(last...), staleAfter)
}
