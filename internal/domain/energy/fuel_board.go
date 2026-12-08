package energy

import (
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
)

// The national fuel board the site prints, as the platform's board builds
// it: every Land in key order with at most FuelBoardPerLand stations
// priced in the held window, the current ones first. It is consumer
// information about current prices, carried to the site alone: no station
// id, no position, no figure per Land but how many stations it holds.
const (
	// FuelBoardPerLand is the most stations a Land lists: a board, not a
	// list of the country. A constant, never configuration.
	FuelBoardPerLand = 3
	// FuelPriceHeldS is the held window in seconds: a station priced inside
	// it is on the board, three days.
	FuelPriceHeldS = 259200
	// FuelTownPlacesMax is the most Gemeinden a station's town may name.
	FuelTownPlacesMax = 5
)

// The credits the board carries, as the site prints them beside it: the
// prices' line and, the Länder being derived from the gazetteer, the
// gazetteer's as the register words it for its last retrieval (the year is
// that retrieval's, not the current one); and the MTS-K note, German,
// verbatim. Each is the register's string, compared by a test.
const (
	FuelBoardAttribution    = "Tankstellenpreise: Tankerkönig.de — MTS-K, CC BY 4.0, bearbeitet"
	FuelBoardAttributionURL = "https://creativecommons.tankerkoenig.de"
	FuelBoardGazetteerText  = "Verwaltungseinheiten: © BKG (2026) dl-de/by-2-0, Datenquellen: https://sgx.geodatenzentrum.de/web_public/gdz/datenquellen/datenquellen_gn250.pdf (Daten verändert)"
	MTSKConsumerNote        = "Hinweis zu den Kraftstoffpreisdaten (MTS-K): Diese Daten dürfen ausschließlich zum Zweck der Verbraucherinformation verwendet werden; daher ist insbesondere eine Verwendung der Daten zur Information der Mineralölwirtschaft und/oder ihrer IT-Dienstleister nicht erlaubt."
)

// FuelTown is a Gemeinde a station's town may name: its key and name.
type FuelTown struct {
	AGS  string `json:"ags"`
	Name string `json:"name"`
	// Slug is the Gemeinde's stored page slug (nil: none stored), set after
	// the read (FuelBoard.Towns).
	Slug *string `json:"-"`
}

// FuelBoardRow is one station of the board as read: its Land (nil when it
// could not be placed), its words, its newest price per grade as the
// publisher's text, when it was seen, whether that is inside the cache
// window, how many stations its Land holds and the Gemeinden its town may
// name.
type FuelBoardRow struct {
	Land                                   *string
	Brand, Name, Street, HouseNo, Postcode *string
	City                                   *string
	E5, E10, Diesel                        *string
	ObservedAt                             time.Time
	Current                                bool
	LandCount                              int
	TownPlaces                             []FuelTown
}

// FuelBoardStation is one station on the board, with the Gemeinde its town
// names (nil: the town stays text).
type FuelBoardStation struct {
	FuelBoardRow
	Town *FuelTown
}

// FuelBoardLand is one Land on the board: its key and names, how many stations it
// holds a price for (coverage, not a price figure) and at most
// FuelBoardPerLand of them.
type FuelBoardLand struct {
	AGS, Name, NameEn string
	Held              int
	Stations          []FuelBoardStation
}

// FuelBoard is the board: every Land, the stations no Land was derived for
// counted, and its two windows.
type FuelBoard struct {
	// At is the instant the board is about.
	At       time.Time
	Lands    []FuelBoardLand
	Unplaced int
	// WindowS is the cache window: a price inside it is current and ranked.
	WindowS int64
	// HeldS is the held window every count names.
	HeldS int64
	// Summary is the national summary shown above the board.
	Summary FuelSummary
	// Credits are the families the board and its summary credit, each with
	// its register line: the prices' families, then the gazetteer's.
	Credits []provenance.Family
}

// BuildFuelBoard is the board of rows (read in the board's own order) as
// the platform builds it: every Land in key order, each with its first
// FuelBoardPerLand stations, the held count of its first row, and the
// unplaced count from the row of no Land.
func BuildFuelBoard(rows []FuelBoardRow, window time.Duration) FuelBoard {
	w := int64(window / time.Second)
	b := FuelBoard{Lands: make([]FuelBoardLand, 0, len(places.Laender)), WindowS: w, HeldS: max(FuelPriceHeldS, w)}
	byLand := map[string][]FuelBoardRow{}
	for _, r := range rows {
		if r.Land == nil {
			b.Unplaced = r.LandCount
			continue
		}
		byLand[*r.Land] = append(byLand[*r.Land], r)
	}
	for _, land := range places.Laender {
		l := FuelBoardLand{AGS: land.AGS, Name: land.Name, NameEn: land.NameEn, Stations: []FuelBoardStation{}}
		rs := byLand[land.AGS]
		if len(rs) > 0 {
			l.Held = rs[0].LandCount
		}
		for _, r := range rs[:min(len(rs), FuelBoardPerLand)] {
			l.Stations = append(l.Stations, FuelBoardStation{FuelBoardRow: r, Town: FuelTownOf(r.City, r.TownPlaces)})
		}
		b.Lands = append(b.Lands, l)
	}
	return b
}

// FuelTownOf is the Gemeinde a station's town names among the stored
// places, as TownOf links it. The stored places carry no distance (a
// distance to five known points is a position): they were bounded by
// SiteTownMaxM where they were derived, so each is weighed at distance 0.
func FuelTownOf(city *string, places []FuelTown) *FuelTown {
	cands := make([]TownCandidate, len(places))
	for i, p := range places {
		cands[i] = TownCandidate{AGS: p.AGS, Name: p.Name}
	}
	t := TownOf(city, cands)
	if t == nil {
		return nil
	}
	return &FuelTown{AGS: t.AGS, Name: t.Name}
}

// The national summary the board's page shows above the board, as today's
// fuel tile builds it: per MTS-K grade, the cheapest current price among
// the stations ViaFrei observes with its station and when it was observed,
// and the median of those current prices with how many stations it was
// taken over and its window; never a series, a figure per Land or brand,
// a station id or a position. The figures describe a sample, never the
// country: FuelSummaryQualifier says so in the answer's language.

// FuelSummaryRow is one grade of the summary as read: its code, label and
// unit, the cheapest current price with its station's words, Land, stored
// Gemeinden and observation instant (all nil when nothing current is held),
// the median with its sample and window, and the newest price held at all.
type FuelSummaryRow struct {
	Product, Label, Unit                   string
	Price                                  *string
	Brand, Name, Street, HouseNo, Postcode *string
	City, Land                             *string
	TownPlaces                             []FuelTown
	ObservedAt                             *time.Time
	Median                                 *string
	StationCount                           int
	WindowFrom, WindowTo                   *time.Time
	LastSeen                               *time.Time
}

// FuelSummaryGrade is one grade of the summary, with the Gemeinde its
// cheapest station's town names (nil: the town stays text).
type FuelSummaryGrade struct {
	FuelSummaryRow
	Town *FuelTown
}

// FuelSample is the sample the summary names beside the median: how many
// stations it was taken over and its window, from its first observation to
// the newest the summary shows.
type FuelSample struct {
	Stations int
	From, To time.Time
}

// FuelSummary is the summary: every grade, in code order, and its sample
// (nil when no grade holds a median, or its window is unknown).
type FuelSummary struct {
	Grades []FuelSummaryGrade
	Sample *FuelSample
}

// BuildFuelSummary is the summary of rows as today's tile builds it: each
// grade with its town; the sample of the first grade (in code order) that
// holds a median, its window ending at the newest observation the summary
// shows (a shown grade's cheapest or newest price) when that is newer than
// the median's own end.
func BuildFuelSummary(rows []FuelSummaryRow) FuelSummary {
	s := FuelSummary{Grades: make([]FuelSummaryGrade, 0, len(rows))}
	var newest *time.Time
	later := func(t *time.Time) {
		if t != nil && (newest == nil || t.After(*newest)) {
			newest = t
		}
	}
	var med *FuelSummaryRow
	for i, r := range rows {
		s.Grades = append(s.Grades, FuelSummaryGrade{FuelSummaryRow: r, Town: FuelTownOf(r.City, r.TownPlaces)})
		if r.Price == nil && r.Median == nil {
			continue
		}
		later(r.LastSeen)
		later(r.ObservedAt)
		if med == nil && r.Median != nil {
			med = &rows[i]
		}
	}
	if med == nil || med.WindowFrom == nil || med.WindowTo == nil {
		return s
	}
	to := *med.WindowTo
	if newest != nil && newest.After(to) {
		to = *newest
	}
	s.Sample = &FuelSample{Stations: med.StationCount, From: *med.WindowFrom, To: to}
	return s
}

// FuelSummaryQualifier is the sentence the summary is shown with, in the
// answer's language: today's tile's words.
func FuelSummaryQualifier(language string) string {
	if language == "en" {
		return "These figures describe the stations ViaFrei observes — a sample, not every filling station in Germany. Each price is our last observation, with the time we made it."
	}
	return "Diese Zahlen beschreiben die von ViaFrei beobachteten Tankstellen — eine Stichprobe, nicht jede Tankstelle in Deutschland. Jeder Preis ist unsere letzte Beobachtung, mit dem Zeitpunkt der Beobachtung."
}

// Towns are the Gemeinden the board and its summary name, each once per
// station or grade naming it, for their slugs to be set.
func (b *FuelBoard) Towns() []*FuelTown {
	var out []*FuelTown
	for i := range b.Lands {
		for j := range b.Lands[i].Stations {
			if t := b.Lands[i].Stations[j].Town; t != nil {
				out = append(out, t)
			}
		}
	}
	for i := range b.Summary.Grades {
		if t := b.Summary.Grades[i].Town; t != nil {
			out = append(out, t)
		}
	}
	return out
}
