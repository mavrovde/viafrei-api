package roads

import (
	"math"
	"strconv"
	"strings"
	"time"
)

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
	// Near, when set, lists only the motorways around its position
	// (MotorwaysNear), nearest first, at most Limit of them.
	Near *NearQuery
	// Search, when not empty, lists only the motorways the index search
	// names (IndexSearchOf): a motorway number, or a junction or a town.
	Search string
}

// AroundOf are the motorways of ms that near lists, in its order, each
// with its distance, at most limit of them.
func AroundOf(ms []Motorway, near []NearRoad, limit int) []Motorway {
	at := make(map[string]int, len(ms))
	for i, m := range ms {
		at[m.Road] = i
	}
	out := []Motorway{}
	for _, n := range near {
		i, ok := at[n.Road]
		if !ok || len(out) == limit {
			continue
		}
		m := ms[i]
		d := int(math.Round(n.Metres))
		m.DistanceM = &d
		out = append(out, m)
	}
	return out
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
	// DistanceM is, for a catalogue asked around a position (Near), its
	// distance from it in metres (MotorwaysNear, rounded); nil else.
	DistanceM *int
	// Hits are, for a catalogue searched (Search), the junctions a name
	// search matched in the order of the road; empty (not nil) for a
	// number search; nil without a search.
	Hits []Junction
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
	// Km is its kilometre along the road and Order its place in the road's
	// order, from 1, as the register lays the road out (RegisterOf); both
	// nil for a junction the register does not hold.
	Km    *float64
	Order *int
	// Type is its type as the register names it (AK, AD, AS; empty for
	// another subtype or a junction the register does not hold): what the
	// index search reads beside its name.
	Type string
}

// PlaceExits sets the kilometre, order and type of each of exits (ids
// "<country>:<table>:<location code>") from the road's register r.
func PlaceExits(r Register, exits []Junction) {
	at := make(map[string]int, len(r.Junctions))
	for i, j := range r.Junctions {
		at[strconv.Itoa(j.Code)] = i
	}
	for k, e := range exits {
		code := e.ID[strings.LastIndex(e.ID, ":")+1:]
		if i, ok := at[code]; ok {
			order := i + 1
			exits[k].Km, exits[k].Order, exits[k].Type = r.Junctions[i].Km, &order, r.Junctions[i].Type
		}
	}
}
