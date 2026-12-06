package roads

import (
	"time"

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

// WebcamsFamily is the source family of Hamburg's traffic-view cameras.
const WebcamsFamily = "hh_verkehrskameras"

// WebcamsCorridorM is how far from the motorway's line a camera is along
// it, WebcamsMax how many the card lists, WebcamsFreshIntervals how many of
// its cadences the camera ledger may go unchecked and still name a camera:
// the platform's motorway page's.
const (
	WebcamsCorridorM      = 1_000
	WebcamsMax            = 20
	WebcamsFreshIntervals = 3
)

// WebcamsViewOn is where a person views the images: the Hamburg traffic
// portal the record links to. The record's link is plain http, which the
// portal answers with a permanent redirect to this same path over https;
// the answer names the address the portal serves (read 2026-12-06).
const WebcamsViewOn = "https://geoportal-hamburg.de/verkehrsportal/"

// WebcamRow is one open camera within the corridor: its id, its location
// label, its point and its distance from the nearest point of the line.
type WebcamRow struct {
	ID, Label string
	Location  geo.Point
	DistanceM float64
}

// WebcamsRead is what the store reads for the webcams part: the cameras
// nearest first, the camera ledger's newest check (nil when none) and the
// road's junctions in road order.
type WebcamsRead struct {
	Rows  []WebcamRow
	Check *ampel.Confirmation
	Exits []Junction
}

// Webcam is a camera along the motorway with the junction nearest it
// within JunctionReachM (nil when none is).
type Webcam struct {
	WebcamRow
	Junction *Junction
}

// Webcams is the webcams part: its outcome, the cameras listed, and when
// the camera ledger was last checked.
type Webcams struct {
	Outcome   string
	Items     []Webcam
	CheckedAt *time.Time
}

// WebcamsOf judges the read as the platform's motorway page does: the
// cameras only while the camera ledger was checked inside
// WebcamsFreshIntervals of its cadence (a paused refresh keeps the cameras
// it holds), a ledger with no cadence never; each at its nearest junction.
func WebcamsOf(r WebcamsRead, now time.Time) Webcams {
	c := r.Check
	if c == nil || c.At == nil || c.IntervalS == nil || *c.IntervalS <= 0 || !ampel.Alive(c, now, WebcamsFreshIntervals, nil) {
		return Webcams{Outcome: OutcomeUnavailable, Items: []Webcam{}}
	}
	out := Webcams{Outcome: OutcomeEmpty, Items: make([]Webcam, len(r.Rows)), CheckedAt: c.At}
	for i, w := range r.Rows {
		out.Items[i] = Webcam{WebcamRow: w}
		if k := NearestJunction(r.Exits, w.Location); k >= 0 {
			j := r.Exits[k]
			out.Items[i].Junction = &j
		}
	}
	if len(out.Items) > 0 {
		out.Outcome = OutcomeOK
	}
	return out
}
