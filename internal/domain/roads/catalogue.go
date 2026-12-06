package roads

import "time"

// CatalogueDefaultLimit is how many motorways the catalogue lists when its
// caller names no limit.
const CatalogueDefaultLimit = 200

// CatalogueQuery asks for the motorways: all of them, those of one Land, or
// one road with its junctions.
type CatalogueQuery struct {
	State string
	Road  string
	Limit int
	// WithExits asks every motorway listed with its junctions, as one road
	// asked alone carries them.
	WithExits bool
	// SummaryFresh is how old the motorway summary may be and still count
	// a motorway's situations now; 0 counts none.
	SummaryFresh time.Duration
}

// Motorway is one motorway of the catalogue.
type Motorway struct {
	Road      string
	Name      string
	LengthKm  *float64
	States    []string
	Junctions int
	// Situations counts its situations in force now, not withdrawn.
	Situations int
	Family     string
	// Registers are the families of the junctions its junction count and
	// Länder are read from (the motorway location table).
	Registers []string
	// Sources are the families of the situations it counts, the families
	// an answer listing it credits.
	Sources []string
	// Ends are its two end junctions in the order of the road, nil when the
	// register holds none.
	Ends *Ends
	// Counts are its situations now by the four kinds the motorway summary
	// counts, nil when the summary is not current or holds no row of it;
	// WorstDelayS the longest delay a jam on it states, nil when none does.
	Counts      *SituationCounts
	WorstDelayS *int
	// Exits are its junctions in number order, when one road was asked for
	// or every road's (WithExits).
	Exits []Junction
	// Lamp is its motorway Ampel now, as its own conditions answer states
	// it (LampOf over every situation on it and the warnings it crosses).
	Lamp Lamp
	// Meets are the motorways it meets at an interchange or triangle, in
	// road order (CompareRoads); empty when none.
	Meets []string
}

// SituationCounts are a motorway's situations now by kind: closures, jams,
// warnings and roadworks, as the motorway summary counts them.
type SituationCounts struct {
	Closures, Jams, Warnings, Roadworks int
}

// Junction is one numbered junction of a motorway.
type Junction struct {
	ID, Name, Kind string
	Number         *string
	State          *string
	Lat, Lon       float64
}
