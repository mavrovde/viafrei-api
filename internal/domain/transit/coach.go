package transit

import (
	"math"
	"strings"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
)

// CoachQuery asks for the long-distance coach and private train departures
// from the stops within RadiusM of At: those leaving from Now until
// Now+Window, one planned up to Late before Now counted while its
// prediction still lies ahead; at most Limit.
type CoachQuery struct {
	At      geo.Point
	RadiusM int
	Limit   int
	Now     time.Time
	Window  time.Duration
	// Late is how long before Now a late departure may have been planned;
	// RealtimeFloor the least age a prediction source may have and still be
	// current, three of its cadences when that is longer.
	Late, RealtimeFloor time.Duration
}

// CoachDeparture is one departure as read.
type CoachDeparture struct {
	// Family is the source of the stop, RealtimeFamily of the prediction,
	// "" without one; Timetable are the sources of the trip, its times, its
	// day, its route and its operator.
	Family, RealtimeFamily string
	Timetable              []string
	StopID                 string
	Stop                   string
	StopAt                 geo.Point
	DistanceM              int
	Planned                time.Time
	RouteName, TripName    *string
	RouteType              *int
	Operator               *string
	// Destination is the trip's last stop.
	Destination *string
	// DelayS and ExpectedAt are the prediction, SaidAt when it was made.
	DelayS     *int
	ExpectedAt *time.Time
	SaidAt     *time.Time
	Cancelled  bool
}

// CoachRead are the departures of a CoachQuery and the families that hold
// predictions, whether or not one is for a listed departure.
type CoachRead struct {
	Departures []CoachDeparture
	Predicting []string
}

// The vehicles of a CoachDeparture.
const (
	VehicleCoach = "coach"
	VehicleTrain = "train"
)

// Vehicle is what the departure runs with: the timetable's route types 2 and 100 to
// 199 are rail, every other one is a coach.
func (d CoachDeparture) Vehicle() string {
	if t := d.RouteType; t != nil && (*t == 2 || *t >= 100 && *t < 200) {
		return VehicleTrain
	}
	return VehicleCoach
}

// Line is the line as a board shows it: the route's name, else the trip's,
// without the brand before a line number ("FlixTrain FLX10" is FLX10); ""
// when neither is published.
func (d CoachDeparture) Line() string {
	for _, n := range []*string{d.RouteName, d.TripName} {
		if n == nil {
			continue
		}
		f := strings.Fields(*n)
		if len(f) == 0 {
			continue
		}
		if last := f[len(f)-1]; strings.ContainsAny(last, "0123456789") {
			return last
		}
		return strings.Join(f, " ")
	}
	return ""
}

// Expected is when the departure is predicted to leave, nil without a
// prediction or when it is cancelled.
func (d CoachDeparture) Expected() *time.Time {
	if d.Cancelled {
		return nil
	}
	if d.ExpectedAt != nil {
		return d.ExpectedAt
	}
	if d.DelayS != nil {
		at := d.Planned.Add(time.Duration(*d.DelayS) * time.Second)
		return &at
	}
	return nil
}

// DelayMin is the predicted delay in whole minutes, negative when early;
// nil without a prediction.
func (d CoachDeparture) DelayMin() *int {
	at := d.Expected()
	if at == nil {
		return nil
	}
	m := int(math.Round(at.Sub(d.Planned).Minutes()))
	return &m
}

// Leaves is when the departure leaves the list: its prediction, else its
// planned time.
func (d CoachDeparture) Leaves() time.Time {
	if at := d.Expected(); at != nil {
		return *at
	}
	return d.Planned
}
