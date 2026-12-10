package roads

import (
	"slices"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/ampel"
)

// AroundEventRows are the road operator's rows of the around block, in the
// page's order (ExitEventsOf): the closures (and works the publisher
// blocks) and the other works, each folded as the page folds them, with
// their signal; then the jams with their extent, delay and length, and the
// other warnings, as listed.
func AroundEventRows(reg Register, listing []RoadStatusLiveRow, warnings []MotorwayEventRow) []AroundRow {
	var out []AroundRow
	for _, e := range ExitEventsOf(reg, listing, nil) {
		sig := ampel.WorksSignal(ampel.SignalKind(e.Kind), e.Blocked, e.Scope)
		out = append(out, AroundRow{Kind: e.Kind, ID: refOf(e.ID), Points: e.Points, Directions: e.Directions, Signal: &sig})
	}
	var jams, others []AroundRow
	for _, r := range warnings {
		e := WarningEvent(r)
		sig := r.signal()
		row := AroundRow{Kind: e.Kind, ID: refOf(e.ID), Points: e.Points, Directions: e.Directions, Signal: &sig}
		if e.Kind != AroundJam {
			others = append(others, row)
			continue
		}
		ext := r.SiteExtents
		if ext == nil {
			ext = []*string{r.Extent}
		}
		length, _, _ := jamExtent(ext)
		row.Jam = &AroundJamFacts{Tail: e.Tail, Head: e.Head, DelayS: r.DelayS, LengthM: length}
		if e.Tail != nil {
			// A jam is placed at its end.
			row.Points = append([]LatLon{*e.Tail}, row.Points...)
		}
		jams = append(jams, row)
	}
	return slices.Concat(out, jams, others)
}

// AroundStops are the parking sites and chargers of the block, each with
// its site id.
func AroundStops(stops []ExitStop) []AroundRow {
	out := make([]AroundRow, 0, len(stops))
	for _, s := range stops {
		kind := AroundParking
		if s.Kind == StopCharging {
			kind = AroundCharging
		}
		out = append(out, AroundRow{Kind: kind, ID: refOf(s.ID), Points: []LatLon{s.At}})
	}
	return out
}

// AroundServices are the register's Tank- und Rastanlagen: no id, their name.
func AroundServices(reg Register) []AroundRow {
	out := make([]AroundRow, 0, len(reg.Services))
	for _, s := range reg.Services {
		out = append(out, AroundRow{Kind: AroundService, Name: refOf(s.Name), Points: []LatLon{{s.Lat, s.Lon}}})
	}
	return out
}

// AroundDWDWarning is a DWD warning on the road as the block reads it: its
// event, level, start, and the road's location-code points its area holds.
type AroundDWDWarning struct {
	Event  string
	Level  int
	From   *time.Time
	Points []LatLon
}

// AroundDWDRows are the DWD warnings of the block: no id, their event as
// the name, their road hazard, and a weather signal when in force at now.
func AroundDWDRows(ws []AroundDWDWarning, now time.Time) []AroundRow {
	out := make([]AroundRow, 0, len(ws))
	for _, w := range ws {
		row := AroundRow{Kind: AroundDWD, Name: refOf(w.Event), Points: w.Points, Hazard: JamHazardOf(w.Event)}
		if w.From == nil || !w.From.After(now) {
			row.Signal = &ampel.Signal{Kind: ampel.SignalWeather, Level: w.Level}
		}
		out = append(out, row)
	}
	return out
}

func refOf[T any](v T) *T { return &v }
