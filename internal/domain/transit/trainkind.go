package transit

import (
	"slices"
	"strings"
	"time"
)

// What kind of train a long-distance train of the timetable is. The timetable
// gives its number and the number of its line ("13"), seldom its kind, and a
// number alone is no name a passenger knows. The railway's own boards say the
// kind ("ICE 377"), at every station the train still calls at.

// NamedTrain is a train as one of the railway's boards names it: its number,
// its kind and when it is planned to leave that station.
type NamedTrain struct {
	Number, Category string
	PlannedAt        time.Time
}

var berlin, _ = time.LoadLocation("Europe/Berlin")

// trainNumber is the number of the train d as people write it, without the
// zeros the timetable fills it up with; "" for none.
func trainNumber(d Departure) string {
	n := strings.TrimSpace(deref(d.TrainNumber))
	if strings.Trim(n, "0123456789") != "" {
		return ""
	}
	return strings.TrimLeft(n, "0")
}

// TrainsWithoutKind names the kind of each long-distance train whose line says
// it ("IC", "FLX10") and returns the numbers of the others that have none, each
// once.
func TrainsWithoutKind(rows []Departure) []string {
	var out []string
	for i := range rows {
		d := &rows[i]
		if d.Category != nil || TravelOf(*d) != TravelLong {
			continue
		}
		if m := longName.FindStringSubmatch(strings.TrimSpace(deref(d.Line))); m != nil {
			d.Category = &m[1]
			continue
		}
		if n := trainNumber(*d); n != "" && !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	return out
}

// NameTrains sets the kind of each long-distance train without one that the
// railway's boards name by its number on the day it leaves (Europe/Berlin), and
// credits them: a number is another train on another day. Only the kinds of the
// long-distance trains (longName) are taken: of a regional train the boards
// write the line behind the kind ("RB 13"), which is no number of a train. A
// train they name not, or in two ways, keeps none.
func NameTrains(rows []Departure, named []NamedTrain) {
	type run struct{ number, day string }
	dayOf := func(at time.Time) string { return at.In(berlin).Format(time.DateOnly) }
	kinds := map[run][]string{}
	for _, t := range named {
		k := run{t.Number, dayOf(t.PlannedAt)}
		if longName.MatchString(t.Category) && !slices.Contains(kinds[k], t.Category) {
			kinds[k] = append(kinds[k], t.Category)
		}
	}
	for i := range rows {
		d := &rows[i]
		if d.Category != nil || TravelOf(*d) != TravelLong {
			continue
		}
		if k := kinds[run{trainNumber(*d), dayOf(d.PlannedAt)}]; len(k) == 1 {
			d.Category = &k[0]
			if f := TrainBoardFamily(); !slices.Contains(d.Families, f) {
				d.Families = append(slices.Clone(d.Families), f)
			}
		}
	}
}
