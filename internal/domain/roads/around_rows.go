package roads

import (
	"slices"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/ampel"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/weather"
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

// AroundOperatorKind is whether a row of the kind is the road operator's
// (a closure, roadworks, jam or warning), whose id names a situation.
func AroundOperatorKind(kind string) bool {
	switch kind {
	case AroundClosure, AroundRoadworks, AroundJam, AroundWarning:
		return true
	}
	return false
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
		out = append(out, AroundRow{Kind: kind, ID: refOf(s.ID), Name: stopName(s), Points: []LatLon{s.At}, Credits: []string{s.Family}})
	}
	return out
}

// stopName is the name the block gives a stop: a charger's operator, else
// its name (the platform's around list), a parking site's name; nil when
// it has none.
func stopName(s ExitStop) *string {
	if s.Kind == StopCharging && s.Operator != nil && *s.Operator != "" {
		return s.Operator
	}
	return s.Name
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
	To     *time.Time
	Points []LatLon
}

// AroundDWDRows are the DWD warnings of the block: no id, their event as
// the name, their road hazard, and a weather signal when in force at now.
func AroundDWDRows(ws []AroundDWDWarning, now time.Time) []AroundRow {
	out := make([]AroundRow, 0, len(ws))
	for _, w := range ws {
		row := AroundRow{Kind: AroundDWD, Name: refOf(w.Event), Points: w.Points, Hazard: JamHazardOf(w.Event)}
		if (w.From == nil || !w.From.After(now)) && (w.To == nil || w.To.After(now)) {
			row.Signal = &ampel.Signal{Kind: ampel.SignalWeather, Level: w.Level}
		}
		out = append(out, row)
	}
	return out
}

// SlipperyFromClass is the road-condition class from which a forecast hour
// is a slippery road (3 snow, 4 hoarfrost, 5 freezing wet, 6 black ice), the
// platform's SLIPPERY_FROM.
const SlipperyFromClass = 3

// slippery is whether a forecast hour forecasts a slippery road.
func slippery(h weather.RoadHour) bool { return h.Class != nil && *h.Class >= SlipperyFromClass }

// AroundCameraRows are the traffic-view cameras of the block: their id and
// label.
func AroundCameraRows(w Webcams) []AroundRow {
	out := make([]AroundRow, 0, len(w.Items))
	for _, c := range w.Items {
		out = append(out, AroundRow{Kind: AroundCamera, ID: refOf(c.ID), Name: refOf(c.Label), Points: []LatLon{pointOf(c.Location)}, Credits: []string{c.Family}})
	}
	return out
}

// AroundStationRows are the road-weather stations of the block with a slot
// for now (the card's), their id and name, a slippery signal when that slot
// forecasts a slippery road; and the points of the stations forecasting
// one in any slot still to come, which the jam's weather reads.
func AroundStationRows(rw RoadWeather, now time.Time) ([]AroundRow, []LatLon) {
	out := make([]AroundRow, 0, len(rw.Stations))
	var slip []LatLon
	for _, st := range rw.Stations {
		var next *weather.RoadHour
		firstSlippery := false
		for _, h := range st.Hours {
			if !SlotNotOver(h.ValidAt, now) {
				continue
			}
			if next == nil {
				next = &h
			}
			firstSlippery = firstSlippery || slippery(h)
		}
		if next == nil {
			continue
		}
		at := pointOf(st.Location)
		row := AroundRow{Kind: AroundRoadWeather, ID: refOf(st.ID), Name: refOf(st.Name), Points: []LatLon{at}, Credits: []string{st.Family, st.ForecastFamily}}
		if slippery(*next) {
			row.Signal = &ampel.Signal{Kind: ampel.SignalSlippery}
		}
		if firstSlippery {
			slip = append(slip, at)
		}
		out = append(out, row)
	}
	return out, slip
}

// AroundMessageRows are the police and Land messages and the bridges of the
// block that are placed: a message with the signal its words give (none for a
// recommendation), a bridge with its name and the signal of its state.
func AroundMessageRows(m Messages, b Bridges) []AroundRow {
	var out []AroundRow
	for _, x := range m.Items {
		if x.At == nil {
			continue
		}
		var delay *float64
		if x.DelayS != nil {
			d := float64(*x.DelayS)
			delay = &d
		}
		row := AroundRow{Kind: AroundMessage, Name: refOf(x.Title), Points: []LatLon{pointOf(*x.At)}, ByCode: x.ByCode, Credits: x.Credits}
		if Kind(x.Kind) != KindRecommendation {
			row.Signal = refOf(ampel.MessageSignal(ampel.Message{Kind: x.Kind, What: x.Title, PlaceText: x.Place, DetailText: x.Detail, DelayS: delay}))
		}
		out = append(out, row)
	}
	for _, x := range b.Items {
		if x.At == nil {
			continue
		}
		row := AroundRow{Kind: AroundBridge, Name: refOf(x.Name), NameBy: x.NameBy, Points: []LatLon{pointOf(*x.At)}, ByCode: x.ByCode, Credits: []string{x.Family}}
		if sig, ok := ampel.BridgeSignal(ampel.BridgeState(x.State)); ok {
			row.Signal = &sig
		}
		out = append(out, row)
	}
	return out
}

func pointOf(p geo.Point) LatLon { return LatLon{Lat: p.Lat, Lon: p.Lon} }

func refOf[T any](v T) *T { return &v }

// AroundLands are the Länder whose police the block's lamp reads: those of
// the junctions in the radius's stretch, else the Land of the entry
// junction, else the road's (the platform's landsOf and aroundAmpel).
func AroundLands(reg Register, a Around, road []string) []string {
	var own []string
	if s := a.Stretch; s != nil {
		for _, j := range reg.Junctions[s.Lo : s.Hi+1] {
			if j.Land != nil && !slices.Contains(own, *j.Land) {
				own = append(own, *j.Land)
			}
		}
		if len(own) > 0 {
			return own
		}
		return road
	}
	if e := a.Entry; e != nil && reg.Junctions[e.J].Land != nil {
		return []string{*reg.Junctions[e.J].Land}
	}
	return road
}

// AroundSight is the sight the block's lamp is judged with (the platform's
// sightOf): the road operator's group as its live read stands, the weather
// warnings' group (fresh when read), and the police per Land of lands from
// the messages' sight, missing for a Land it does not hold, one missing
// entry when no Land is known.
func AroundSight(operator ampel.Sight, weatherRead bool, police []PoliceSight, lands []string) []ampel.SightEntry {
	w := ampel.SightMissing
	if weatherRead {
		w = ampel.SightFresh
	}
	out := []ampel.SightEntry{{Group: ampel.GroupOperator, State: operator}, {Group: ampel.GroupWeather, State: w}}
	if len(lands) == 0 {
		return append(out, ampel.SightEntry{Group: ampel.GroupMessages, State: ampel.SightMissing})
	}
	for _, l := range lands {
		st := ampel.SightMissing
		if k := slices.IndexFunc(police, func(p PoliceSight) bool { return p.Land == l }); k >= 0 {
			st = police[k].Sight
		}
		out = append(out, ampel.SightEntry{Group: ampel.GroupMessages, State: st, Land: l})
	}
	return out
}

// OperatorSight is the road operator's sight as the page's live state
// stands: fresh when read (events or quiet), stale when its summary is too
// old, missing when unread otherwise, failed or not permitted.
func OperatorSight(permitted bool, failed error, in ExitLiveInput, at time.Time, fresh time.Duration) ampel.Sight {
	if !permitted || failed != nil {
		return ampel.SightMissing
	}
	switch ExitLiveOf(in, at, fresh) {
	case ExitLiveRead, ExitLiveQuiet:
		return ampel.SightFresh
	}
	if in.Summary != nil && in.Summary.ReadAt != nil {
		return ampel.SightStale
	}
	return ampel.SightMissing
}
