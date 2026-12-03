package places

import (
	"github.com/mavrovde/viafrei-api/internal/domain/ampel"
)

// The facts card and the largest towns card of a Land page, as the
// platform's Land page states them: the Land's area, its capitals and the
// Länder it borders, from the platform's table of the sixteen, and its
// largest Gemeinden, each with the motorway operator's situations placed
// at it.

// AreaFamily is the family of the Länder's areas: the Destatis
// Gemeindeverzeichnis figure "Bundesländer mit Hauptstädten nach Fläche,
// Bevölkerung und Bevölkerungsdichte am 31.12.2024", to two decimals as
// printed.
const AreaFamily = "destatis_gv_laender"

// LandTownsShown are the most towns a Land page lists, the largest first.
const LandTownsShown = 10

// Capital is a capital of a Land: its name as the platform's table names it
// and its Gemeinde's official key.
type Capital struct {
	Name, AGS string
}

// LandFacts are one Land's reference facts: its area in km², its capitals
// (Bremen: Bremen and Bremerhaven, the two cities of the Land) and the
// Länder it borders, by their two-digit key in key order.
type LandFacts struct {
	AreaKm2    float64
	Capitals   []Capital
	Neighbours []string
}

// landFacts is the platform's table of the sixteen, by two-digit key.
var landFacts = map[string]LandFacts{
	"01": {15804.31, []Capital{{"Kiel", "01002000"}}, []string{"02", "03", "13"}},
	"02": {755.09, []Capital{{"Hamburg", "02000000"}}, []string{"01", "03"}},
	"03": {47709.9, []Capital{{"Hannover", "03241001"}}, []string{"01", "02", "04", "05", "06", "12", "13", "15", "16"}},
	"04": {419.61, []Capital{{"Bremen", "04011000"}, {"Bremerhaven", "04012000"}}, []string{"03"}},
	"05": {34112.65, []Capital{{"Düsseldorf", "05111000"}}, []string{"03", "06", "07"}},
	"06": {21115.64, []Capital{{"Wiesbaden", "06414000"}}, []string{"03", "05", "07", "08", "09", "16"}},
	"07": {19857.96, []Capital{{"Mainz", "07315000"}}, []string{"05", "06", "08", "10"}},
	"08": {35747.85, []Capital{{"Stuttgart", "08111000"}}, []string{"06", "07", "09"}},
	"09": {70541.77, []Capital{{"München", "09162000"}}, []string{"06", "08", "14", "16"}},
	"10": {2572.01, []Capital{{"Saarbrücken", "10041100"}}, []string{"07"}},
	"11": {891.12, []Capital{{"Berlin", "11000000"}}, []string{"12"}},
	"12": {29654.36, []Capital{{"Potsdam", "12054000"}}, []string{"03", "11", "13", "14", "15"}},
	"13": {23294.83, []Capital{{"Schwerin", "13004000"}}, []string{"01", "03", "12"}},
	"14": {18449.89, []Capital{{"Dresden", "14612000"}}, []string{"09", "12", "15", "16"}},
	"15": {20554.84, []Capital{{"Magdeburg", "15003000"}}, []string{"03", "12", "14", "16"}},
	"16": {16202.39, []Capital{{"Erfurt", "16051000"}}, []string{"03", "06", "09", "14", "15"}},
}

// FactsOf are the facts of the Land of the two-digit key code; false for
// any other key.
func FactsOf(code string) (LandFacts, bool) {
	f, ok := landFacts[code]
	return f, ok
}

// TownCounts are the motorway operator's situations in force placed at a
// town (their nearest Gemeinde centre), by kind, and the longest delay of
// its jams (nil when none states one).
type TownCounts struct {
	Closures, Jams, Warnings, Roadworks int
	WorstJamDelayS                      *int
}

// Lamp is the town's lamp, as the platform's Land page judges a town: the
// lamp rule over its situations (a closure and roadworks of the
// carriageway, a jam with its delay, any other a warning) with the
// operator's events read fresh, so green when none is placed at it.
func (c TownCounts) Lamp() ampel.Lamp {
	var signals []ampel.Signal
	add := func(n int, s ampel.Signal) {
		for range n {
			signals = append(signals, s)
		}
	}
	add(c.Closures, ampel.Signal{Kind: ampel.SignalClosure, Scope: ampel.ScopeCarriageway})
	add(c.Roadworks, ampel.Signal{Kind: ampel.SignalRoadworks, Scope: ampel.ScopeCarriageway})
	add(c.Warnings, ampel.Signal{Kind: ampel.SignalWarning})
	// The worst jam decides the jams' colour: one with its delay, the rest
	// with none stated (amber).
	if c.Jams > 0 {
		var worst *float64
		if c.WorstJamDelayS != nil {
			d := float64(*c.WorstJamDelayS)
			worst = &d
		}
		signals = append(signals, ampel.Signal{Kind: ampel.SignalJam, DelayS: worst})
		add(c.Jams-1, ampel.Signal{Kind: ampel.SignalJam})
	}
	return ampel.Of(signals, []ampel.SightEntry{{Group: ampel.GroupOperator, State: ampel.SightFresh}}).Lamp
}

// LandTown is one of a Land's largest towns: its place id, official key,
// name, population (nil when none is stated) and place page slug (nil when
// none is stored), and its situations (nil when not read).
type LandTown struct {
	ID, AGS, Name string
	Population    *int
	Slug          *string
	Counts        *TownCounts
}

// LandCapital is a capital with its place id and slug, when the gazetteer
// holds its Gemeinde (empty and nil otherwise).
type LandCapital struct {
	Capital
	ID   string
	Slug *string
}

// LandTownsRead is the read of a Land's towns: its largest, the largest
// first, and its capitals' Gemeinden by official key.
type LandTownsRead struct {
	Towns    []LandTown
	Capitals map[string]LandCapital
	// Operator is the newest confirmation of the motorway operator's
	// family when its situations were read; nil otherwise.
	Operator *ampel.Confirmation
	// Extent is the box of the Land's Gemeinde centres; nil when the
	// gazetteer holds none of the Land.
	Extent *LandExtent
}

// LandExtent is the box around a Land's open, keyed BKG Gemeinden with a
// point, as the platform's Land page frames its map: the least and the
// greatest latitude and longitude of their centres.
type LandExtent struct {
	Lat0, Lon0, Lat1, Lon1 float64
}
