package roads

import (
	"maps"
	"slices"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/answers"

	"github.com/mavrovde/viafrei-api/internal/domain/ampel"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
)

// The parts of what lies along a motorway, as the platform's motorway page
// shows them each in its own card: the police and Land messages, the bridge
// states, the border crossings, the signed detours, the lorry networks and
// the traffic-view webcams.
const (
	AlongMessages = "messages"
	AlongBridges  = "bridges"
	AlongBorders  = "borders"
	AlongDetours  = "detours"
	AlongLorry    = "lorry_network"
	AlongWebcams  = "webcams"
)

// The outcome of one part: ok (rows listed), empty (read, none to list),
// unavailable (its read failed, or its source is not current), timeout (its
// read did not finish within the part deadline) or withheld (the key may
// read none of its sources).
const (
	OutcomeOK          = "ok"
	OutcomeEmpty       = "empty"
	OutcomeUnavailable = "unavailable"
	OutcomeTimeout     = "timeout"
	OutcomeWithheld    = "withheld"
)

// WebcamFamilies are the sources of traffic cameras.
func WebcamFamilies() []string { return answers.Current().Reading(answers.ReadWebcams) }

// WebcamsCorridorM is how far from the motorway's line a camera is along
// it, WebcamsMax how many the card lists, WebcamsFreshIntervals how many of
// its cadences the camera ledger may go unchecked and still name a camera:
// the platform's motorway page's.
const (
	WebcamsCorridorM      = 1_000
	WebcamsMax            = 20
	WebcamsFreshIntervals = 3
)

// WebcamRow is one open camera within the corridor: its id, its location
// label, its point and its distance from the nearest point of the line.
type WebcamRow struct {
	Family, ID, Label string
	Location          geo.Point
	DistanceM         float64
}

// WebcamsRead is what the store reads for the webcams part: the cameras
// nearest first, each family's newest check (nil when none) and the road's
// junctions in road order.
type WebcamsRead struct {
	Rows   []WebcamRow
	Checks map[string]*ampel.Confirmation
	Exits  []Junction
}

// Webcam is a camera along the motorway with the junction nearest it
// within JunctionReachM (nil when none is).
type Webcam struct {
	WebcamRow
	Junction *Junction
}

// Webcams is the webcams part: its outcome, the cameras listed, their
// sources, and when the source checked longest ago was last checked.
type Webcams struct {
	Outcome   string
	Items     []Webcam
	CheckedAt *time.Time
	Families  []string
}

// WebcamsOf judges the read as the platform's motorway page does: a source's
// cameras only while it was checked inside WebcamsFreshIntervals of its
// cadence (a paused refresh keeps the cameras it holds), one with no cadence
// never; each at its nearest junction.
func WebcamsOf(r WebcamsRead, now time.Time) Webcams {
	out := Webcams{Outcome: OutcomeUnavailable, Items: []Webcam{}, Families: []string{}}
	for _, f := range slices.Sorted(maps.Keys(r.Checks)) {
		c := r.Checks[f]
		if c == nil || c.At == nil || c.IntervalS == nil || *c.IntervalS <= 0 || !ampel.Alive(c, now, WebcamsFreshIntervals, nil) {
			continue
		}
		out.Outcome, out.Families = OutcomeEmpty, append(out.Families, f)
		if out.CheckedAt == nil || c.At.Before(*out.CheckedAt) {
			out.CheckedAt = c.At
		}
	}
	for _, w := range r.Rows {
		if !slices.Contains(out.Families, w.Family) {
			continue
		}
		c := Webcam{WebcamRow: w}
		if k := NearestJunction(r.Exits, w.Location); k >= 0 {
			j := r.Exits[k]
			c.Junction = &j
		}
		out.Outcome, out.Items = OutcomeOK, append(out.Items, c)
	}
	return out
}
