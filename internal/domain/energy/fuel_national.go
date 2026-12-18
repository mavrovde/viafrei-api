package energy

import (
	"slices"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
)

// The national fuel figure the site's home page shows, as today's fuel
// tile computes it (BuildFuelSummary's rows): per MTS-K grade, the median of
// the current prices rounded half-up to the tenth of a cent, the cheapest
// current price as published with its station's words, how many stations
// it was taken over and their observation window. Consumer information for
// the site alone: no station id, no position, no history, no figure per
// Land, brand or town, no ranking.

// FuelNationalGrades are the grades the figure may state, in code order.
var FuelNationalGrades = []string{"diesel", "e10", "e5"}

// FuelNationalGrade is one grade of the figure: its code, the median and
// the cheapest price (decimal text in euros), the cheapest station's words
// and the Gemeinde its town names (nil: the town stays text), when its
// price was observed, and the sample: how many stations, from its oldest to
// its newest observation.
type FuelNationalGrade struct {
	Product                                      string
	Median, Price                                string
	Brand, Name, Street, HouseNo, Postcode, City *string
	Town                                         *FuelTown
	ObservedAt                                   time.Time
	Stations                                     int
	From, To                                     time.Time
}

// FuelNational is the figure at the instant At over the window WindowS
// (seconds) it was read over: the grades stated, in code order, and the credits of
// the families it reads.
type FuelNational struct {
	At      time.Time
	WindowS int64
	Grades  []FuelNationalGrade
	Credits []provenance.Family
}

// BuildFuelNational is the figure of the summary rows over window: each
// grade of FuelNationalGrades holding a median and a cheapest price whose
// sample is at least minStations stations, in the rows' order; a grade
// sampled over fewer is left out, never estimated.
func BuildFuelNational(rows []FuelSummaryRow, window time.Duration, minStations int) FuelNational {
	n := FuelNational{WindowS: int64(window / time.Second), Grades: []FuelNationalGrade{}}
	for _, r := range rows {
		if !slices.Contains(FuelNationalGrades, r.Product) || r.StationCount < minStations || r.Median == nil || r.Price == nil ||
			r.ObservedAt == nil || r.WindowFrom == nil || r.WindowTo == nil {
			continue
		}
		n.Grades = append(n.Grades, FuelNationalGrade{Product: r.Product, Median: *r.Median, Price: *r.Price, Brand: r.Brand, Name: r.Name,
			Street: r.Street, HouseNo: r.HouseNo, Postcode: r.Postcode, City: r.City, Town: FuelTownOf(r.City, r.TownPlaces),
			ObservedAt: *r.ObservedAt, Stations: r.StationCount, From: *r.WindowFrom, To: *r.WindowTo})
	}
	return n
}

// Towns are the Gemeinden the figure names, one per grade naming one, for
// their slugs to be set.
func (n *FuelNational) Towns() []*FuelTown {
	var out []*FuelTown
	for i := range n.Grades {
		if t := n.Grades[i].Town; t != nil {
			out = append(out, t)
		}
	}
	return out
}
