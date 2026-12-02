package roads

import (
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/weather"
)

var rwNow = time.Date(2026, 3, 30, 10, 30, 20, 0, time.UTC)

var rwRuns = RoadWeatherRuns{Stale: 4 * time.Hour, Unavailable: 24 * time.Hour}

// rwStation is a station at lon on lat 50 at distance m, with hours valid
// at the offsets from rwNow, of a run ran before rwNow.
func rwStation(id, name string, lon float64, m int, ran time.Duration, offsets ...time.Duration) weather.RoadStation {
	st := weather.RoadStation{ID: id, Name: name, Location: geo.Point{Lat: 50, Lon: lon}, DistanceM: m}
	for _, o := range offsets {
		st.Hours = append(st.Hours, weather.RoadHour{ValidAt: rwNow.Add(o), RunAt: rwNow.Add(-ran)})
	}
	return st
}

func rwExits() []Junction {
	return []Junction{{ID: "j1", Lat: 50, Lon: 7.0}, {ID: "j2", Lat: 50, Lon: 7.5}, {ID: "j3", Lat: 50, Lon: 8.0}}
}

func rwIDs(c RoadWeather) []string {
	var out []string
	for _, s := range c.Stations {
		out = append(out, s.ID)
	}
	return out
}

func TestTheRoadWeatherListsTheStationsWithAnHourNotOverInJunctionOrder(t *testing.T) {
	r := RoadWeatherRead{Exits: rwExits(), Stations: []weather.RoadStation{
		rwStation("a", "Zeta", 8.0, 10, time.Hour, 0, time.Hour),
		rwStation("b", "Beta", 7.0, 20, time.Hour, time.Hour),
		rwStation("c", "Alpha", 8.0, 30, time.Hour, time.Hour),
		// Only an hour before now's minute: not listed.
		rwStation("d", "Over", 7.5, 5, time.Hour, -21*time.Second),
		// Beyond reach of any junction: last.
		rwStation("e", "Fern", 10.0, 40, time.Hour, time.Hour),
	}}
	c := RoadWeatherOf(r, rwNow, rwRuns, 12)
	if got := rwIDs(c); len(got) != 4 || got[0] != "b" || got[1] != "c" || got[2] != "a" || got[3] != "e" {
		t.Fatalf("order %v", got)
	}
	if c.Stations[0].Junction == nil || c.Stations[0].Junction.ID != "j1" || c.Stations[3].Junction != nil {
		t.Errorf("junctions %+v", c.Stations)
	}
	if c.RunAt == nil || !c.RunAt.Equal(rwNow.Add(-time.Hour)) || c.Stale || !c.Available {
		t.Errorf("run %v %v", c.RunAt, c.Stale)
	}
}

func TestTheRoadWeatherKeepsTheNearestThenDropsThoseWithNoHour(t *testing.T) {
	r := RoadWeatherRead{Exits: rwExits(), Stations: []weather.RoadStation{
		rwStation("a", "A", 7.0, 30, time.Hour, time.Hour),
		rwStation("b", "B", 7.0, 10, time.Hour, -time.Hour),
		rwStation("c", "C", 7.0, 20, time.Hour, time.Hour),
	}}
	// The two nearest are b and c; b has no hour not over, and a does not
	// take its place.
	if got := rwIDs(RoadWeatherOf(r, rwNow, rwRuns, 2)); len(got) != 1 || got[0] != "c" {
		t.Errorf("kept %v", got)
	}
	// A tie keeps the order read.
	r.Stations[2].DistanceM = 30
	if got := rwIDs(RoadWeatherOf(r, rwNow, rwRuns, 2)); len(got) != 1 || got[0] != "a" {
		t.Errorf("tie %v", got)
	}
}

func TestTheRoadWeatherJudgesTheNewestRun(t *testing.T) {
	r := RoadWeatherRead{Exits: rwExits(), Stations: []weather.RoadStation{
		rwStation("a", "A", 7.0, 10, 5*time.Hour, time.Hour),
		rwStation("b", "B", 7.0, 20, 4*time.Hour, time.Hour),
	}}
	if c := RoadWeatherOf(r, rwNow, rwRuns, 12); c.Stale || c.RunAt == nil || !c.RunAt.Equal(rwNow.Add(-4*time.Hour)) {
		t.Errorf("at the stale age %v %v", c.RunAt, c.Stale)
	}
	r.Stations[1].Hours[0].RunAt = rwNow.Add(-4*time.Hour - time.Second)
	if c := RoadWeatherOf(r, rwNow, rwRuns, 12); !c.Stale {
		t.Errorf("past the stale age %v", c.Stale)
	}
	r.Stations[0].Hours[0].RunAt = rwNow.Add(-24 * time.Hour)
	r.Stations[1].Hours[0].RunAt = rwNow.Add(-24 * time.Hour)
	if c := RoadWeatherOf(r, rwNow, rwRuns, 12); len(c.Stations) != 2 || !c.Available {
		t.Errorf("at the unavailable age %v", rwIDs(c))
	}
	r.Stations[1].Hours[0].RunAt = rwNow.Add(-24*time.Hour - time.Second)
	r.Stations[0].Hours[0].RunAt = rwNow.Add(-24*time.Hour - time.Second)
	// past it the forecast is not offered, though stations answer
	r.Checked = true
	if c := RoadWeatherOf(r, rwNow, rwRuns, 12); len(c.Stations) != 0 || c.RunAt != nil || c.Stations == nil || c.Available {
		t.Errorf("past the unavailable age %+v", c)
	}
}

func TestTheRoadWeatherOfNothingIsEmpty(t *testing.T) {
	// no station read: the forecast is offered when it was checked, and
	// not when it was not; the card is empty either way
	if c := RoadWeatherOf(RoadWeatherRead{}, rwNow, rwRuns, 12); c.Stations == nil || len(c.Stations) != 0 || c.RunAt != nil || c.Available {
		t.Errorf("not offered %+v", c)
	}
	if c := RoadWeatherOf(RoadWeatherRead{Checked: true}, rwNow, rwRuns, 12); c.Stations == nil || len(c.Stations) != 0 || c.RunAt != nil || !c.Available {
		t.Errorf("no station along %+v", c)
	}
	r := RoadWeatherRead{Checked: true, Stations: []weather.RoadStation{rwStation("a", "A", 7.0, 10, time.Hour, -time.Hour)}}
	if c := RoadWeatherOf(r, rwNow, rwRuns, 12); len(c.Stations) != 0 || c.RunAt != nil || !c.Available {
		t.Errorf("no hour not over %+v", c)
	}
}

func TestTheRoadWeatherOrdersNamesInGerman(t *testing.T) {
	r := RoadWeatherRead{Stations: []weather.RoadStation{
		rwStation("a", "Zell", 7.0, 10, time.Hour, time.Hour),
		rwStation("b", "Ölbach", 7.0, 20, time.Hour, time.Hour),
		rwStation("c", "Pfalz", 7.0, 30, time.Hour, time.Hour),
	}}
	if got := rwIDs(RoadWeatherOf(r, rwNow, rwRuns, 12)); got[0] != "b" || got[1] != "c" || got[2] != "a" {
		t.Errorf("%v", got)
	}
}

func TestASlotIsNotOverFromNowsMinute(t *testing.T) {
	if !SlotNotOver(rwNow.Truncate(time.Minute), rwNow) || SlotNotOver(rwNow.Truncate(time.Minute).Add(-time.Nanosecond), rwNow) {
		t.Error("the minute's edge")
	}
}
